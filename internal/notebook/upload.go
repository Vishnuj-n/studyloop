package notebook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"ai-tutor/internal/embeddings"

	"github.com/google/uuid"
	pdfreader "github.com/ledongthuc/pdf"
)

// UploadConfig holds paths and limits for file uploads
type UploadConfig struct {
	UploadDir   string
	MaxFileSize int64 // in bytes
}

// Service handles notebook file uploads and storage
type Service struct {
	config     UploadConfig
	readFile   func(string) ([]byte, error)
	openPDF    func(string) (*os.File, *pdfreader.Reader, error)
	extractPDF func(string, *ExtractedDocument) error
}

const (
	DefaultChunkTargetWords = 500
	chunkLowerBoundWords    = 350
	chunkUpperBoundWords    = 650
)

// Option customizes Service dependencies for testing and advanced setups.
type Option func(*Service)

// WithExtractPDFFunc overrides PDF extraction logic.
// Called from upload_test.go; exported as a test seam.
func WithExtractPDFFunc(fn func(string, *ExtractedDocument) error) Option { //nolint:deadcode,unused
	return func(s *Service) {
		if fn != nil {
			s.extractPDF = fn
		}
	}
}

// NewService creates a new notebook service
func NewService(uploadDir string, opts ...Option) *Service {
	// Ensure directory exists
	_ = os.MkdirAll(uploadDir, 0o755) // ignore error, non-fatal
	s := &Service{
		config: UploadConfig{
			UploadDir:   uploadDir,
			MaxFileSize: 75 * 1024 * 1024, // 75MB default
		},
		readFile: os.ReadFile,
		openPDF:  pdfreader.Open,
	}
	s.extractPDF = s.extractPDFDocument

	for _, opt := range opts {
		opt(s)
	}

	return s
}

// UploadResult contains info about uploaded file
type UploadResult struct {
	ID       string
	FileName string
	FilePath string
	FileType string
	Size     int64
}

// ExtractedSection is a normalized content section from an uploaded notebook.
type ExtractedSection struct {
	Heading string
	Text    string
	PageNum int
}

// ExtractedDocument represents normalized notebook content ready for chunking.
type ExtractedDocument struct {
	Title      string
	PageCount  int
	WordCount  int
	IsMarkdown bool
	Sections   []ExtractedSection
}

// SaveUploadedFile saves an uploaded file and returns metadata
// fileData is the raw file bytes, fileName is the user-provided name
func (s *Service) SaveUploadedFile(fileData []byte, fileName string) (*UploadResult, error) {
	ext, fileType, err := validateUploadFileType(fileName)
	if err != nil {
		return nil, err
	}

	// Check file size
	if int64(len(fileData)) > s.config.MaxFileSize {
		return nil, fmt.Errorf("file too large: %d bytes (max %d)", len(fileData), s.config.MaxFileSize)
	}

	id, filePath := s.buildUploadPath(ext)

	// Write file to disk
	if err := os.WriteFile(filePath, fileData, 0o644); err != nil {
		return nil, fmt.Errorf("failed to write file: %w", err)
	}

	return &UploadResult{
		ID:       id,
		FileName: fileName,
		FilePath: filePath,
		FileType: fileType,
		Size:     int64(len(fileData)),
	}, nil
}

// SaveUploadedFileFromPath copies a user-selected local file into notebook storage.
func (s *Service) SaveUploadedFileFromPath(sourcePath string) (*UploadResult, error) {
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath == "" {
		return nil, fmt.Errorf("file path is required")
	}

	info, err := os.Stat(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("failed to access file: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("file path points to a directory")
	}
	if info.Size() > s.config.MaxFileSize {
		return nil, fmt.Errorf("file too large: %d bytes (max %d)", info.Size(), s.config.MaxFileSize)
	}

	fileName := filepath.Base(sourcePath)
	ext, fileType, err := validateUploadFileType(fileName)
	if err != nil {
		return nil, err
	}

	id, destinationPath := s.buildUploadPath(ext)

	source, err := os.Open(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open source file: %w", err)
	}
	defer func() { _ = source.Close() }()
	fi, err := source.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat source file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("source file is not a regular file")
	}
	if fi.Size() > s.config.MaxFileSize {
		return nil, fmt.Errorf("file too large: %d bytes (max %d)", fi.Size(), s.config.MaxFileSize)
	}

	destination, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("failed to create destination file: %w", err)
	}
	defer func() { _ = destination.Close() }()

	copied, err := io.CopyN(destination, source, fi.Size())
	if err != nil {
		_ = destination.Close()
		_ = os.Remove(destinationPath)
		return nil, fmt.Errorf("failed to copy file: %w", err)
	}
	if copied != fi.Size() {
		_ = destination.Close()
		_ = os.Remove(destinationPath)
		return nil, fmt.Errorf("failed to copy file: copied %d bytes, expected %d", copied, fi.Size())
	}

	return &UploadResult{
		ID:       id,
		FileName: fileName,
		FilePath: destinationPath,
		FileType: fileType,
		Size:     fi.Size(),
	}, nil
}

func (s *Service) buildUploadPath(ext string) (string, string) {
	id := uuid.New().String()
	// Use pure UUID for compact, collision-free file naming on disk while preserving extension
	uniqueFileName := fmt.Sprintf("%s%s", id, ext)
	filePath := filepath.Join(s.config.UploadDir, uniqueFileName)
	return id, filePath
}

func validateUploadFileType(fileName string) (string, string, error) {
	ext := strings.ToLower(filepath.Ext(fileName))
	fileType := strings.TrimPrefix(ext, ".")
	validTypes := map[string]bool{
		"pdf": true,
		"txt": true,
		"md":  true,
	}
	if !validTypes[fileType] {
		return "", "", fmt.Errorf("unsupported file type: %s", fileType)
	}
	return ext, fileType, nil
}

// GetFilePath returns the full path to a notebook file
func (s *Service) GetFilePath(notebookID string) (string, error) {
	// For now, we'd need to look this up in DB
	// This is a placeholder - actual implementation would query DB
	path := filepath.Join(s.config.UploadDir, notebookID)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return "", fmt.Errorf("file not found: %s", notebookID)
	}
	return path, nil
}

// ErrFileOutsideUploadDir indicates the target file is outside the sandbox and must not be deleted.
var ErrFileOutsideUploadDir = errors.New("invalid file path: outside upload directory")

// DeleteFile removes a notebook file from disk
func (s *Service) DeleteFile(filePath string) error {
	// Ensure path is within upload directory (security check)
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return err
	}

	absUploadDir, err := filepath.Abs(s.config.UploadDir)
	if err != nil {
		return err
	}

	if !strings.HasPrefix(absPath, absUploadDir) {
		return ErrFileOutsideUploadDir
	}

	return os.Remove(absPath)
}

// ExtractDocument loads and normalizes notebook text content for ingestion.
func (s *Service) ExtractDocument(filePath string, fileType string) (*ExtractedDocument, error) {
	return s.ExtractDocumentRange(filePath, fileType, 0, 0)
}

// ExtractDocumentRange loads and normalizes notebook text content for ingestion with optional page range bounds [startPage, endPage].
func (s *Service) ExtractDocumentRange(filePath string, fileType string, startPage, endPage int) (*ExtractedDocument, error) {
	fileType = strings.ToLower(fileType)

	doc := &ExtractedDocument{
		Title: filepath.Base(filePath),
	}

	switch fileType {
	case "txt":
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to read txt file: %w", err)
		}
		content := embeddings.NormalizeWhitespace(string(raw))
		if content == "" {
			return nil, fmt.Errorf("document has no readable content")
		}
		doc.PageCount = 1
		doc.WordCount = len(strings.Fields(content))
		if (startPage <= 0 || startPage <= 1) && (endPage <= 0 || endPage >= 1) {
			doc.Sections = []ExtractedSection{{
				Heading: "Document",
				Text:    content,
				PageNum: 1,
			}}
		}

	case "md":
		doc.IsMarkdown = true
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to read markdown file: %w", err)
		}
		content := string(raw)
		if strings.TrimSpace(content) == "" {
			return nil, fmt.Errorf("document has no readable content")
		}
		sections := splitMarkdownByHeadings(content)
		if len(sections) == 0 {
			doc.PageCount = 1
			doc.WordCount = len(strings.Fields(content))
			if (startPage <= 0 || startPage <= 1) && (endPage <= 0 || endPage >= 1) {
				doc.Sections = []ExtractedSection{{
					Heading: "Document",
					Text:    content,
					PageNum: 1,
				}}
			}
		} else {
			doc.PageCount = len(sections)
			doc.WordCount = 0
			doc.Sections = make([]ExtractedSection, 0, len(sections))
			for i, sec := range sections {
				pageNum := i + 1
				if startPage > 0 && pageNum < startPage {
					continue
				}
				if endPage > 0 && pageNum > endPage {
					continue
				}
				doc.Sections = append(doc.Sections, ExtractedSection{
					Heading: sec.Heading,
					Text:    sec.Text,
					PageNum: pageNum,
				})
				doc.WordCount += len(strings.Fields(sec.Text))
			}
		}

	case "pdf":
		if startPage <= 0 && endPage <= 0 {
			if err := s.extractPDF(filePath, doc); err != nil {
				return nil, err
			}
		} else {
			if err := s.extractPDFRange(filePath, doc, startPage, endPage); err != nil {
				return nil, err
			}
		}

	case "youtube":
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to read youtube notebook file: %w", err)
		}
		var ingestResult YouTubeIngestResult
		if err := json.Unmarshal(raw, &ingestResult); err != nil {
			return nil, fmt.Errorf("failed to parse youtube notebook json: %w", err)
		}
		doc.Title = ingestResult.Title
		doc.PageCount = len(ingestResult.Chapters)
		if doc.PageCount <= 0 {
			doc.PageCount = 1
		}
		doc.WordCount = 0
		doc.Sections = make([]ExtractedSection, 0, len(ingestResult.Chapters))
		for i, ch := range ingestResult.Chapters {
			pageNum := i + 1
			if startPage > 0 && pageNum < startPage {
				continue
			}
			if endPage > 0 && pageNum > endPage {
				continue
			}
			doc.Sections = append(doc.Sections, ExtractedSection{
				Heading: ch.Title,
				Text:    ch.Transcript,
				PageNum: pageNum,
			})
			doc.WordCount += len(strings.Fields(ch.Transcript))
		}


	default:
		return nil, fmt.Errorf("unsupported file type: %s", fileType)
	}

	if doc.PageCount <= 0 {
		doc.PageCount = 1
	}

	return doc, nil
}

// ExtractDocumentSample extracts only a lightweight sample of the document for syllabus drafting.
// This is much faster than full extraction as it only reads a small subset of pages.
func (s *Service) ExtractDocumentSample(filePath string, fileType string, maxPages int) (*ExtractedDocument, error) {
	fileType = strings.ToLower(fileType)
	if maxPages <= 0 {
		return nil, fmt.Errorf("max pages must be positive")
	}

	doc := &ExtractedDocument{
		Title: filepath.Base(filePath),
	}

	switch fileType {
	case "txt":
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to read txt file: %w", err)
		}
		content := embeddings.NormalizeWhitespace(string(raw))
		if content == "" {
			return nil, fmt.Errorf("document has no readable content")
		}
		doc.PageCount = 1
		doc.WordCount = len(strings.Fields(content))
		doc.Sections = []ExtractedSection{{
			Heading: "Document",
			Text:    content,
			PageNum: 1,
		}}

	case "md":
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to read markdown file: %w", err)
		}
		content := string(raw)
		if strings.TrimSpace(content) == "" {
			return nil, fmt.Errorf("document has no readable content")
		}
		sections := splitMarkdownByHeadings(content)
		if len(sections) == 0 {
			doc.PageCount = 1
			doc.Sections = []ExtractedSection{{
				Heading: "Document",
				Text:    content,
				PageNum: 1,
			}}
		} else {
			limit := min(maxPages, len(sections))
			doc.PageCount = len(sections)
			doc.Sections = make([]ExtractedSection, limit)
			for i := 0; i < limit; i++ {
				doc.Sections[i] = ExtractedSection{
					Heading: sections[i].Heading,
					Text:    sections[i].Text,
					PageNum: i + 1,
				}
			}
		}

	case "pdf":
		if err := s.extractPDFSample(filePath, doc, maxPages); err != nil {
			return nil, err
		}

	case "youtube":
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to read youtube notebook file: %w", err)
		}
		var ingestResult YouTubeIngestResult
		if err := json.Unmarshal(raw, &ingestResult); err != nil {
			return nil, fmt.Errorf("failed to parse youtube notebook json: %w", err)
		}
		doc.Title = ingestResult.Title
		doc.PageCount = len(ingestResult.Chapters)
		if doc.PageCount <= 0 {
			doc.PageCount = 1
		}
		limit := min(maxPages, len(ingestResult.Chapters))
		doc.Sections = make([]ExtractedSection, limit)
		for i := 0; i < limit; i++ {
			ch := ingestResult.Chapters[i]
			title := ch.Title
			if title == "" {
				title = fmt.Sprintf("Segment %d", i+1)
			}
			doc.Sections[i] = ExtractedSection{
				Heading: fmt.Sprintf("%s (%02d:%02d - %02d:%02d)", title, ch.StartSeconds/60, ch.StartSeconds%60, ch.EndSeconds/60, ch.EndSeconds%60),
				Text:    ch.Transcript,
				PageNum: i + 1,
			}
		}


	default:
		return nil, fmt.Errorf("unsupported file type: %s", fileType)
	}

	if doc.PageCount <= 0 {
		doc.PageCount = 1
	}

	return doc, nil
}

// FileMetadata represents extracted metadata from file
type FileMetadata struct {
	PageCount int
	WordCount int
	Title     string
}

// ExtractMetadata returns metadata derived from normalized extraction output.
func (s *Service) ExtractMetadata(filePath string, fileType string) (*FileMetadata, error) {
	fileType = strings.ToLower(fileType)
	title := filepath.Base(filePath)

	switch fileType {
	case "txt", "md":
		raw, err := s.readFile(filePath)
		if err != nil {
			return nil, err
		}
		wordCount := len(strings.Fields(embeddings.NormalizeWhitespace(string(raw))))
		return &FileMetadata{Title: title, PageCount: 1, WordCount: wordCount}, nil
	case "pdf":
		file, reader, err := s.openPDF(filePath)
		if err != nil {
			return nil, formatPDFParseError(err)
		}
		defer func() {
			_ = file.Close()
		}()

		pageCount := reader.NumPage()
		if pageCount <= 0 {
			pageCount = 1
		}

		// Lightweight metadata path for PDFs: avoid full text extraction.
		return &FileMetadata{Title: title, PageCount: pageCount, WordCount: 0}, nil
	default:
		return nil, fmt.Errorf("unsupported file type: %s", fileType)
	}

}

func optimalPDFWorkers(pageCount int) int {
	if pageCount <= 1 {
		return 1
	}
	// Scale with host CPU cores (2x cores for optimal work-stealing throughput),
	// but never spawn more workers than there are pages to process.
	maxWorkers := runtime.NumCPU() * 2
	if maxWorkers < 2 {
		maxWorkers = 2
	}
	if pageCount < maxWorkers {
		return pageCount
	}
	return maxWorkers
}

func formatPDFParseError(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "invalid header") || strings.Contains(msg, "missing %%EOF") || strings.Contains(msg, "startxref") {
		return fmt.Errorf("%w — try Deep PDF (Pro) or re-save/repair this PDF in a PDF viewer", err)
	}
	return err
}

func (s *Service) extractPDFRange(filePath string, doc *ExtractedDocument, startPage, endPage int) error {
	data, err := s.readFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read pdf file: %w", err)
	}

	bytesReader := bytes.NewReader(data)
	initReader, err := pdfreader.NewReader(bytesReader, int64(len(data)))
	if err != nil {
		return fmt.Errorf("failed to parse pdf: %w", formatPDFParseError(err))
	}

	totalPages := initReader.NumPage()
	doc.PageCount = totalPages

	minP := 1
	if startPage > 0 {
		minP = startPage
	}
	maxP := totalPages
	if endPage > 0 && endPage < totalPages {
		maxP = endPage
	}

	pageCount := maxP - minP + 1
	if pageCount <= 0 {
		return nil
	}

	numWorkers := optimalPDFWorkers(pageCount)

	type task struct {
		idx     int
		pageNum int
	}

	results := make([]ExtractedSection, pageCount)
	tasks := make(chan task, pageCount)
	for i := 0; i < pageCount; i++ {
		tasks <- task{idx: i, pageNum: minP + i}
	}
	close(tasks)

	var wg sync.WaitGroup
	var errOnce sync.Once
	var workerErr error

	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rdr := bytes.NewReader(data)
			r, err := pdfreader.NewReader(rdr, int64(len(data)))
			if err != nil {
				errOnce.Do(func() { workerErr = err })
				return
			}

			for t := range tasks {
				page := r.Page(t.pageNum)
				if page.V.IsNull() {
					continue
				}
				text, pageErr := page.GetPlainText(nil)
				if pageErr != nil {
					errOnce.Do(func() {
						workerErr = fmt.Errorf("failed to read pdf page %d: %w", t.pageNum, pageErr)
					})
					return
				}

				normalized := embeddings.NormalizeWhitespace(text)
				if normalized != "" {
					results[t.idx] = ExtractedSection{
						Heading: fmt.Sprintf("Page %d", t.pageNum),
						Text:    normalized,
						PageNum: t.pageNum,
					}
				}
			}
		}()
	}

	wg.Wait()
	if workerErr != nil {
		return workerErr
	}

	for _, sec := range results {
		if sec.Text != "" {
			doc.WordCount += len(strings.Fields(sec.Text))
			doc.Sections = append(doc.Sections, sec)
		}
	}

	if len(doc.Sections) > 0 {
		return nil
	}

	plainReader, plainErr := initReader.GetPlainText()
	if plainErr != nil {
		return fmt.Errorf("pdf did not contain extractable text: %w", plainErr)
	}

	var buf bytes.Buffer
	if _, copyErr := io.Copy(&buf, plainReader); copyErr != nil {
		return fmt.Errorf("failed to read plain pdf text: %w", copyErr)
	}

	normalized := embeddings.NormalizeWhitespace(buf.String())
	if normalized == "" {
		return fmt.Errorf("pdf did not contain extractable text")
	}

	doc.WordCount = len(strings.Fields(normalized))
	doc.Sections = append(doc.Sections, ExtractedSection{
		Heading: "Document",
		Text:    normalized,
		PageNum: 1,
	})

	if doc.PageCount == 0 {
		doc.PageCount = 1
	}

	return nil
}

func (s *Service) extractPDFSample(filePath string, doc *ExtractedDocument, maxPages int) error {
	return s.extractPDFRange(filePath, doc, 1, maxPages)
}

func (s *Service) extractPDFDocument(filePath string, doc *ExtractedDocument) error {
	return s.extractPDFRange(filePath, doc, 0, 0)
}

type wordSpan struct {
	start int
	end   int
	text  string
}

// SplitPageIntoChunks splits page-local text near punctuation/newline boundaries around targetWords.
// It never crosses page boundaries because callers provide one page body at a time.
func SplitPageIntoChunks(text string, targetWords int) []string {
	if targetWords <= 0 {
		targetWords = DefaultChunkTargetWords
	}

	spans := tokenizeWordSpans(text)
	if len(spans) == 0 {
		return nil
	}

	chunks := make([]string, 0)
	for start := 0; start < len(spans); {
		if len(spans)-start <= targetWords {
			chunk := embeddings.NormalizeWhitespace(text[spans[start].start:spans[len(spans)-1].end])
			if chunk != "" {
				chunks = append(chunks, chunk)
			}
			break
		}

		lowerBound := chunkLowerBoundWords
		upperBound := chunkUpperBoundWords
		if targetWords > 0 {
			lowerBound = int(float64(targetWords) * 0.7)
			upperBound = int(float64(targetWords) * 1.3)
		}

		lower := start + lowerBound
		if lower <= start {
			lower = start + 1
		}
		if lower > len(spans) {
			lower = len(spans)
		}

		upper := start + upperBound
		if upper > len(spans) {
			upper = len(spans)
		}
		if upper < lower {
			upper = lower
		}

		bestEnd := -1
		bestDistance := math.MaxInt32
		for end := lower; end <= upper; end++ {
			if !isPreferredBoundary(text, spans, end) {
				continue
			}
			distance := absInt((end - start) - targetWords)
			if distance < bestDistance {
				bestDistance = distance
				bestEnd = end
			}
		}

		if bestEnd < 0 {
			bestEnd = start + targetWords
			if bestEnd > len(spans) {
				bestEnd = len(spans)
			}
		}

		chunk := embeddings.NormalizeWhitespace(text[spans[start].start:spans[bestEnd-1].end])
		if chunk != "" {
			chunks = append(chunks, chunk)
		}

		start = bestEnd
	}

	return chunks
}

func tokenizeWordSpans(text string) []wordSpan {
	spans := make([]wordSpan, 0)
	i := 0
	for i < len(text) {
		for i < len(text) && isWhitespaceByte(text[i]) {
			i++
		}
		if i >= len(text) {
			break
		}
		start := i
		for i < len(text) && !isWhitespaceByte(text[i]) {
			i++
		}
		end := i
		spans = append(spans, wordSpan{
			start: start,
			end:   end,
			text:  text[start:end],
		})
	}
	return spans
}

func isWhitespaceByte(b byte) bool {
	return b == ' ' || b == '\n' || b == '\r' || b == '\t' || b == '\f' || b == '\v'
}

func isPreferredBoundary(text string, spans []wordSpan, end int) bool {
	if end <= 0 || end > len(spans) {
		return false
	}
	if end == len(spans) {
		return true
	}

	prev := spans[end-1]
	next := spans[end]
	if hasTerminalPeriod(prev.text) {
		return true
	}
	gap := text[prev.end:next.start]
	return strings.Contains(gap, "\n")
}

func hasTerminalPeriod(token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	i := len(token) - 1
	for i >= 0 {
		switch token[i] {
		case '"', '\'', ')', ']', '}':
			i--
			continue
		}
		break
	}
	if i < 0 {
		return false
	}
	return token[i] == '.'
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

type markdownSection struct {
	Heading string
	Text    string
}

// splitMarkdownByHeadings splits markdown content by top-level H1 headings (# Heading).
// Subheadings (##, ###, etc.) remain as content within their parent chapter.
func splitMarkdownByHeadings(content string) []markdownSection {
	lines := strings.Split(content, "\n")
	sections := make([]markdownSection, 0)
	var currentHeading string
	var currentText strings.Builder

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		// Only split on top-level H1 headings (# Heading), not subheadings (##, ###)
		if strings.HasPrefix(trimmed, "# ") && !strings.HasPrefix(trimmed, "##") {
			// Save previous section if it has content
			if currentHeading != "" || currentText.Len() > 0 {
				sections = append(sections, markdownSection{
					Heading: currentHeading,
					Text:    strings.TrimSpace(currentText.String()),
				})
			}
			// Start new section
			currentHeading = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			currentText.Reset()
		} else {
			currentText.WriteString(line)
			currentText.WriteString("\n")
		}
	}

	// Add final section
	if currentHeading != "" || currentText.Len() > 0 {
		sections = append(sections, markdownSection{
			Heading: currentHeading,
			Text:    strings.TrimSpace(currentText.String()),
		})
	}

	return sections
}
