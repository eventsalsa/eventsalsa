package lsp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/choreo/spec"
)

func TestReadDocSafe_Errors(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	missing := filepath.Join(tmp, "missing.choreo")
	if _, err := readDocSafe(missing); err == nil {
		t.Fatal("expected error for missing document")
	}

	dirPath := filepath.Join(tmp, "dir.choreo")
	if err := os.Mkdir(dirPath, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := readDocSafe(dirPath); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("expected directory error, got %v", err)
	}

	hugePath := filepath.Join(tmp, "huge.choreo")
	if err := os.WriteFile(hugePath, make([]byte, maxDiskDocBytes+1), 0o600); err != nil {
		t.Fatalf("write huge: %v", err)
	}
	if _, err := readDocSafe(hugePath); err == nil || !strings.Contains(err.Error(), "maximum allowed size") {
		t.Fatalf("expected size limit error, got %v", err)
	}
}

func TestGroupDiagnosticsByFile_FilelessAndReadErrors(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	openPath := normalizeLSPPath(filepath.Join(tmp, "open.choreo"))
	missingPath := normalizeLSPPath(filepath.Join(tmp, "missing.choreo"))

	ws := &spec.Workspace{
		Files: []*spec.File{
			{Path: openPath},
			{Path: missingPath},
		},
	}
	overlays := map[string][]byte{
		openPath: []byte("context orders {}\n"),
	}
	diags := []spec.Diagnostic{
		{
			Code:     "CHOREO001",
			Severity: spec.SeverityError,
			Message:  "workspace-level error",
		},
		{
			Code:     "CHOREO002",
			Severity: spec.SeverityWarning,
			Message:  "file-scoped warning",
			Span:     spec.Span{File: openPath, Start: spec.Position{Line: 1, Column: 1}, End: spec.Position{Line: 1, Column: 5}},
		},
	}

	_, _, grouped, fileless, readErrs := groupDiagnosticsByFile(ws, overlays, diags)

	if len(grouped[openPath]) != 1 || grouped[openPath][0].Code != "CHOREO002" {
		t.Fatalf("expected only file-scoped diagnostic on %s, got %+v", openPath, grouped[openPath])
	}
	if len(fileless) != 1 || fileless[0].Code != "CHOREO001" || fileless[0].Message != "workspace-level error" {
		t.Fatalf("expected file-less diagnostic to be separated instead of re-parented, got %+v", fileless)
	}
	if len(readErrs) != 1 || !strings.Contains(readErrs[0].Error(), missingPath) {
		t.Fatalf("expected read error for missing disk file %s, got %+v", missingPath, readErrs)
	}

	// Verify file-less diagnostic formatting and window/showMessage emission helper.
	var out bytes.Buffer
	srv := NewServer(strings.NewReader(""), &out)
	if err := srv.showMessage(MessageTypeError, formatFilelessDiagnostic(&fileless[0])); err != nil {
		t.Fatalf("showMessage: %v", err)
	}
	body := out.String()
	idx := strings.Index(body, "\r\n\r\n")
	if idx < 0 {
		t.Fatalf("missing LSP frame header in %q", body)
	}
	var note struct {
		Method string            `json:"method"`
		Params ShowMessageParams `json:"params"`
	}
	if err := json.Unmarshal([]byte(body[idx+4:]), &note); err != nil {
		t.Fatalf("unmarshal showMessage notification: %v", err)
	}
	if note.Method != "window/showMessage" || note.Params.Type != MessageTypeError || !strings.Contains(note.Params.Message, "workspace-level error") {
		t.Fatalf("unexpected showMessage notification: %+v", note)
	}
}
