package lsp

import (
	"bufio"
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

func TestLSP_HandlersStrictInitAndNotifications(t *testing.T) {
	t.Parallel()

	t.Run("initialize rejects invalid non-empty rootUri", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		srv := NewServer(strings.NewReader(""), &out)
		params, err := json.Marshal(InitializeParams{RootURI: "http://example.com/not-file"})
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		res, respErr := srv.handleInitialize(params)
		if res != nil || respErr == nil || respErr.Code != -32602 {
			t.Fatalf("handleInitialize = (%v, %+v), want (nil, -32602)", res, respErr)
		}
	})

	t.Run("initialize falls back to rootPath when rootUri is empty", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		var out bytes.Buffer
		srv := NewServer(strings.NewReader(""), &out)
		params, err := json.Marshal(InitializeParams{RootPath: tmp})
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		res, respErr := srv.handleInitialize(params)
		if res == nil || respErr != nil {
			t.Fatalf("handleInitialize = (%v, %+v), want success", res, respErr)
		}
		if srv.rootDir != normalizeLSPPath(tmp) {
			t.Fatalf("rootDir = %q, want %q", srv.rootDir, normalizeLSPPath(tmp))
		}
	})

	t.Run("document notifications emit showMessage error on malformed JSON or invalid URI", func(t *testing.T) {
		t.Parallel()
		methods := []string{
			"textDocument/didOpen",
			"textDocument/didChange",
			"textDocument/didSave",
			"textDocument/didClose",
		}
		for _, method := range methods {
			t.Run(method+"/malformed_json", func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				srv := NewServer(strings.NewReader(""), &out)
				if err := srv.handleNotification(method, json.RawMessage("{invalid")); err != nil {
					t.Fatalf("handleNotification(%s): %v", method, err)
				}
				assertShowMessageError(t, out.String(), "invalid")
			})
			t.Run(method+"/empty_uri", func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				srv := NewServer(strings.NewReader(""), &out)
				if err := srv.handleNotification(method, json.RawMessage(`{"textDocument":{"uri":""}}`)); err != nil {
					t.Fatalf("handleNotification(%s): %v", method, err)
				}
				assertShowMessageError(t, out.String(), "URI")
			})
			t.Run(method+"/invalid_uri", func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				srv := NewServer(strings.NewReader(""), &out)
				if err := srv.handleNotification(method, json.RawMessage(`{"textDocument":{"uri":"http://bad/doc.choreo"}}`)); err != nil {
					t.Fatalf("handleNotification(%s): %v", method, err)
				}
				assertShowMessageError(t, out.String(), "URI")
			})
		}
	})

	t.Run("didChange with valid URI and empty contentChanges is silent no-op", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		uri := URIForPath(filepath.Join(tmp, "doc.choreo"))
		params, err := json.Marshal(DidChangeTextDocumentParams{
			TextDocument:   VersionedTextDocumentIdentifier{URI: uri, Version: 1},
			ContentChanges: nil,
		})
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		var out bytes.Buffer
		srv := NewServer(strings.NewReader(""), &out)
		if err := srv.handleNotification("textDocument/didChange", params); err != nil {
			t.Fatalf("handleNotification(didChange): %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("expected silent no-op, got output %q", out.String())
		}
	})
}

func assertShowMessageError(t *testing.T, raw, wantSub string) {
	t.Helper()
	idx := strings.Index(raw, "\r\n\r\n")
	if idx < 0 {
		t.Fatalf("expected window/showMessage notification, got %q", raw)
	}
	var note struct {
		Method string            `json:"method"`
		Params ShowMessageParams `json:"params"`
	}
	if err := json.Unmarshal([]byte(raw[idx+4:]), &note); err != nil {
		t.Fatalf("unmarshal notification %q: %v", raw, err)
	}
	if note.Method != "window/showMessage" || note.Params.Type != MessageTypeError || !strings.Contains(note.Params.Message, wantSub) {
		t.Fatalf("unexpected notification: %+v (want substring %q)", note, wantSub)
	}
}

func TestReadMessage_RejectsMalformedHeaders(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "missing colon", input: "Content-Length 2\r\n\r\n{}", want: "missing colon"},
		{name: "empty header name", input: ": 2\r\n\r\n{}", want: "empty header name"},
		{name: "whitespace header name", input: "   \t: 2\r\n\r\n{}", want: "empty header name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ReadMessage(bufio.NewReader(strings.NewReader(tc.input))); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ReadMessage error = %v, want substring %q", err, tc.want)
			}
		})
	}

	t.Run("accepts valid message", func(t *testing.T) {
		t.Parallel()
		const payload = `{"jsonrpc":"2.0"}`
		var wire bytes.Buffer
		if err := WriteMessage(&wire, []byte(payload)); err != nil {
			t.Fatalf("WriteMessage: %v", err)
		}
		got, err := ReadMessage(bufio.NewReader(&wire))
		if err != nil || string(got) != payload {
			t.Fatalf("ReadMessage = (%q, %v), want (%q, nil)", got, err, payload)
		}
	})
}
