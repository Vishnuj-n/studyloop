package utils

import (
	"fmt"
	"io"
	"os"
)

// CopyFile safely streams a regular file from srcPath to dstPath without an arbitrary size cap.
// If maxBytes > 0, it rejects files larger than maxBytes.
// On copy error or size mismatch, any partially written destination file is removed.
func CopyFile(srcPath, dstPath string, maxBytes int64) (int64, error) {
	source, err := os.Open(srcPath)
	if err != nil {
		return 0, fmt.Errorf("failed to open source file: %w", err)
	}
	defer func() { _ = source.Close() }()

	fi, err := source.Stat()
	if err != nil {
		return 0, fmt.Errorf("failed to stat source file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("source file is not a regular file")
	}
	if maxBytes > 0 && fi.Size() > maxBytes {
		return 0, fmt.Errorf("file too large: %d bytes (max %d)", fi.Size(), maxBytes)
	}

	destination, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, fmt.Errorf("failed to create destination file: %w", err)
	}

	copied, err := io.CopyN(destination, source, fi.Size())
	if err != nil {
		_ = destination.Close()
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("failed to copy file: %w", err)
	}
	if copied != fi.Size() {
		_ = destination.Close()
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("incomplete file copy: wrote %d of %d bytes", copied, fi.Size())
	}
	if err := destination.Close(); err != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("failed to finalize file: %w", err)
	}

	return copied, nil
}
