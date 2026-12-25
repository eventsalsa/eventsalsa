package mcp

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestReadRootFileBounded_SizeLimitsAndDirectory(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	exactPath := filepath.Join(rootDir, "exact.choreo")
	if err := os.WriteFile(exactPath, bytes.Repeat([]byte("a"), maxSpecFileBytes), 0o600); err != nil {
		t.Fatalf("write exact file: %v", err)
	}
	overPath := filepath.Join(rootDir, "over.choreo")
	if err := os.WriteFile(overPath, bytes.Repeat([]byte("b"), maxSpecFileBytes+1), 0o600); err != nil {
		t.Fatalf("write oversized file: %v", err)
	}
	subDir := filepath.Join(rootDir, "subdir")
	if err := os.Mkdir(subDir, 0o750); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}

	root, err := os.OpenRoot(rootDir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	got, err := readRootFileBounded(root, "exact.choreo")
	if err != nil {
		t.Fatalf("expected exact-limit file to succeed, got %v", err)
	}
	if len(got) != maxSpecFileBytes {
		t.Fatalf("read %d bytes, want %d", len(got), maxSpecFileBytes)
	}

	if _, err := readRootFileBounded(root, "over.choreo"); err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected size-limit error for over.choreo, got %v", err)
	}

	if _, err := readRootFileBounded(root, "subdir"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected non-regular-file error for subdir, got %v", err)
	}
}

func TestReadBounded_CapsStreamRead(t *testing.T) {
	t.Parallel()

	src := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("x"), maxSpecFileBytes+1024))}
	_, err := readBounded(src, "growing.choreo")
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected size-limit error, got %v", err)
	}
	if src.n != maxSpecFileBytes+1 {
		t.Fatalf("read %d bytes from stream, want exactly %d", src.n, maxSpecFileBytes+1)
	}
}
