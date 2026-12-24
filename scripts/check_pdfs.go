//go:build ignore

package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ai-tutor/internal/notebook"

	pdfreader "github.com/ledongthuc/pdf"
)

type pdfCheckResult struct {
	Path            string
	RelPath         string
	Header          string
	HeaderOffset    int
	HeaderDiagnosis string
	OpenOK          bool
	PageCount       int
	OpenErr         string
	BookmarkOK      bool
	BookmarkCount   int
	BookmarkErr     string
}

func (r pdfCheckResult) passed() bool {
	return r.OpenOK && r.BookmarkOK
}

func main() {
	dirFlag := flag.String("dir", "", "Directory containing PDF files to check (required)")
	outFlag := flag.String("out", "pdf_compatibility_report.md", "Path to write the Markdown report")
	recursiveFlag := flag.Bool("recursive", true, "Scan subdirectories recursively")
	timeoutFlag := flag.Duration("timeout", 30*time.Second, "Timeout per PDF for pdfcpu bookmark export")
	flag.Parse()

	dir := strings.TrimSpace(*dirFlag)
	if dir == "" && flag.NArg() > 0 {
		dir = strings.TrimSpace(flag.Arg(0))
	}
	if dir == "" {
		fmt.Fprintln(os.Stderr, "Usage: go run scripts/check_pdfs.go -dir <path> [-out report.md] [-recursive=true]")
		os.Exit(1)
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving directory: %v\n", err)
		os.Exit(1)
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		fmt.Fprintf(os.Stderr, "Error: %q is not a readable directory\n", absDir)
		os.Exit(1)
	}

	pdfcpuPath, pdfcpuErr := exec.LookPath("pdfcpu")
	if pdfcpuErr != nil {
		fmt.Fprintf(os.Stderr, "Warning: pdfcpu not found on PATH (%v); bookmark checks will be reported as errors.\n", pdfcpuErr)
	}

	pdfs, err := collectPDFs(absDir, *recursiveFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error scanning directory: %v\n", err)
		os.Exit(1)
	}
	if len(pdfs) == 0 {
		fmt.Printf("No PDF files found in %s\n", absDir)
		return
	}

	fmt.Printf("Checking %d PDF file(s) in %s...\n\n", len(pdfs), absDir)

	results := make([]pdfCheckResult, 0, len(pdfs))
	openPass, bmPass, allPass := 0, 0, 0

	for i, path := range pdfs {
		rel, relErr := filepath.Rel(absDir, path)
		if relErr != nil {
			rel = filepath.Base(path)
		}

		res := checkPDF(path, rel, pdfcpuPath, pdfcpuErr, *timeoutFlag)
		results = append(results, res)

		if res.OpenOK {
			openPass++
		}
		if res.BookmarkOK {
			bmPass++
		}
		if res.passed() {
			allPass++
			fmt.Printf("[%d/%d] PASS  %s (pages=%d, bookmarks=%d)\n", i+1, len(pdfs), rel, res.PageCount, res.BookmarkCount)
			continue
		}

		status := "FAIL"
		if res.OpenOK && !res.BookmarkOK {
			status = "WARN"
		}
		fmt.Printf("[%d/%d] %-4s  %s | open=%v | bookmarks=%v | %s\n",
			i+1, len(pdfs), status, rel, res.OpenOK, res.BookmarkOK, res.HeaderDiagnosis)
	}

	outPath := strings.TrimSpace(*outFlag)
	if err := writeMarkdownReport(outPath, absDir, results, openPass, bmPass, allPass); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing report %s: %v\n", outPath, err)
		os.Exit(1)
	}

	fmt.Printf("\nDone. %d/%d fully passed, %d/%d upload-header OK, %d/%d bookmarks OK.\n",
		allPass, len(pdfs), openPass, len(pdfs), bmPass, len(pdfs))
	fmt.Printf("Report written to: %s\n", outPath)
}

func collectPDFs(root string, recursive bool) ([]string, error) {
	var files []string
	if !recursive {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if strings.EqualFold(filepath.Ext(entry.Name()), ".pdf") {
				files = append(files, filepath.Join(root, entry.Name()))
			}
		}
		return files, nil
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".pdf") {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

func checkPDF(path, rel, pdfcpuPath string, pdfcpuErr error, timeout time.Duration) pdfCheckResult {
	res := pdfCheckResult{
		Path:    path,
		RelPath: rel,
	}

	res.Header, res.HeaderOffset, res.HeaderDiagnosis = inspectPDFHeader(path)

	// 1. Check the exact parser used by ExtractMetadata during upload (github.com/ledongthuc/pdf).
	f, rdr, err := pdfreader.Open(path)
	if err != nil {
		res.OpenErr = err.Error()
	} else {
		res.OpenOK = true
		res.PageCount = rdr.NumPage()
		_ = f.Close()
	}

	// 2. Check pdfcpu bookmark export (used by DraftSyllabusChapters).
	if pdfcpuPath == "" {
		res.BookmarkErr = fmt.Sprintf("pdfcpu not found: %v", pdfcpuErr)
		return res
	}

	raw, bmErr := exportBookmarks(pdfcpuPath, path, timeout)
	if bmErr != nil {
		res.BookmarkErr = bmErr.Error()
		return res
	}

	res.BookmarkOK = true
	res.BookmarkCount = len(notebook.ExtractFullPDFCPUBookmarkNodes(raw))
	return res
}

func inspectPDFHeader(path string) (header string, offset int, diagnosis string) {
	f, err := os.Open(path)
	if err != nil {
		return "", -1, fmt.Sprintf("could not open file: %v", err)
	}
	defer func() { _ = f.Close() }()

	buf := make([]byte, 1024)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return "", -1, fmt.Sprintf("could not read header: %v", err)
	}
	buf = buf[:n]

	idx := bytes.Index(buf, []byte("%PDF-"))
	if idx < 0 {
		preview := buf
		if len(preview) > 16 {
			preview = preview[:16]
		}
		return fmt.Sprintf("%q", preview), -1, "no %PDF- magic header found in first 1024 bytes"
	}

	end := idx + 10
	if end > len(buf) {
		end = len(buf)
	}
	rawHeader := buf[idx:end]
	header = fmt.Sprintf("%q", rawHeader)

	var issues []string
	if idx > 0 {
		issues = append(issues, fmt.Sprintf("leading bytes before %%PDF- (offset=%d)", idx))
	}
	if len(rawHeader) >= 8 && rawHeader[5] == '2' {
		issues = append(issues, "PDF 2.x version (rejected by ledongthuc/pdf)")
	}
	if len(rawHeader) >= 9 && rawHeader[8] != '\r' && rawHeader[8] != '\n' {
		issues = append(issues, fmt.Sprintf("byte 8 is %q instead of CR/LF (rejected by ledongthuc/pdf)", rawHeader[8]))
	}
	if len(issues) == 0 {
		return header, idx, "valid standard PDF 1.x header"
	}
	return header, idx, strings.Join(issues, "; ")
}

func exportBookmarks(pdfcpuPath, absPath string, timeout time.Duration) ([]byte, error) {
	tmpFile, err := os.CreateTemp("", "pdfcpu-check-*.json")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, pdfcpuPath, "bookmarks", "export", absPath, tmpPath)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("pdfcpu timed out after %s", timeout)
	}
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}

	return os.ReadFile(tmpPath)
}

func writeMarkdownReport(outPath, absDir string, results []pdfCheckResult, openPass, bmPass, allPass int) error {
	var sb strings.Builder
	total := len(results)
	failedCount := total - allPass

	sb.WriteString("# PDF Compatibility & Bookmark Report\n\n")
	fmt.Fprintf(&sb, "- **Directory:** `%s`\n", absDir)
	fmt.Fprintf(&sb, "- **Generated:** %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&sb, "- **Total PDFs:** %d\n", total)
	fmt.Fprintf(&sb, "- **Fully Passed (upload + bookmarks):** %d\n", allPass)
	fmt.Fprintf(&sb, "- **Upload Check Passed (`ledongthuc/pdf`):** %d / %d\n", openPass, total)
	fmt.Fprintf(&sb, "- **Bookmark Check Passed (`pdfcpu`):** %d / %d\n", bmPass, total)
	fmt.Fprintf(&sb, "- **Issues Found:** %d\n\n", failedCount)

	if failedCount == 0 {
		sb.WriteString("All PDFs passed both upload header validation and bookmark export.\n")
		return os.WriteFile(outPath, []byte(sb.String()), 0o644)
	}

	sb.WriteString("## Problematic PDFs\n\n")
	sb.WriteString("| File | Header | Diagnosis | `ledongthuc/pdf` | `pdfcpu` Bookmarks |\n")
	sb.WriteString("| --- | --- | --- | --- | --- |\n")

	for _, r := range results {
		if r.passed() {
			continue
		}
		openStatus := fmt.Sprintf("OK (%d pages)", r.PageCount)
		if !r.OpenOK {
			openStatus = "FAIL: " + sanitizeCell(r.OpenErr)
		}
		bmStatus := fmt.Sprintf("OK (%d nodes)", r.BookmarkCount)
		if !r.BookmarkOK {
			bmStatus = "FAIL: " + sanitizeCell(r.BookmarkErr)
		}
		fmt.Fprintf(&sb, "| `%s` | `%s` | %s | %s | %s |\n",
			sanitizeCell(r.RelPath),
			sanitizeCell(r.Header),
			sanitizeCell(r.HeaderDiagnosis),
			openStatus,
			bmStatus,
		)
	}

	return os.WriteFile(outPath, []byte(sb.String()), 0o644)
}

func sanitizeCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.TrimSpace(s)
}
