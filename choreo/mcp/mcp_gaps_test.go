package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/viewer"
)

func TestTransport_MaxMessageBounds(t *testing.T) {
	t.Parallel()

	oversized := bytes.Repeat([]byte("x"), maxMessageBytes+1)
	if _, err := ReadMessage(bufio.NewReader(bytes.NewReader(append(oversized, '\n')))); err == nil {
		t.Fatal("expected ReadMessage to reject message exceeding maxMessageBytes")
	}

	var out bytes.Buffer
	if err := WriteMessage(&out, oversized); err == nil {
		t.Fatal("expected WriteMessage to reject payload exceeding maxMessageBytes")
	}
}

func TestServer_ProtocolNegotiationAndErrorEnvelopes(t *testing.T) {
	t.Parallel()

	if _, err := NewServer(strings.NewReader(""), &bytes.Buffer{}, Config{Roots: []string{filepath.Join(t.TempDir(), "missing")}}); err == nil {
		t.Fatal("expected NewServer to fail on missing root directory")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	srv, err := NewServer(strings.NewReader(""), &bytes.Buffer{}, Config{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() { _ = srv.Close() }()
	if runErr := srv.Run(ctx); !errors.Is(runErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", runErr)
	}

	resps := runSession(t, Config{},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2099-01-01","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":"not-an-object"}`,
		`{"jsonrpc":"1.0","id":4,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":5,"method":""}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":""}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"does_not_exist","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"resources/read","params":{"uri":""}}`,
	)
	if len(resps) != 8 {
		t.Fatalf("got %d responses, want 8", len(resps))
	}

	var oldInit, fallbackInit InitializeResult
	if err := json.Unmarshal([]byte(mustMarshalJSON(t, resps[0].Result)), &oldInit); err != nil {
		t.Fatalf("unmarshal oldInit: %v", err)
	}
	if oldInit.ProtocolVersion != "2024-11-05" {
		t.Fatalf("oldInit version = %q, want 2024-11-05", oldInit.ProtocolVersion)
	}
	if err := json.Unmarshal([]byte(mustMarshalJSON(t, resps[1].Result)), &fallbackInit); err != nil {
		t.Fatalf("unmarshal fallbackInit: %v", err)
	}
	if fallbackInit.ProtocolVersion != latestProtocolVersion {
		t.Fatalf("fallbackInit version = %q, want %q", fallbackInit.ProtocolVersion, latestProtocolVersion)
	}

	wantCodes := map[int]int{
		2: errInvalidParams,
		3: errInvalidRequest,
		4: errInvalidRequest,
		5: errInvalidParams,
		6: errInvalidParams,
		7: errInvalidParams,
	}
	for idx, want := range wantCodes {
		if resps[idx].Error == nil || resps[idx].Error.Code != want {
			t.Fatalf("resp[%d]: got error %+v, want code %d", idx, resps[idx].Error, want)
		}
	}
}

func TestServer_ResourcesListAndNotFound(t *testing.T) {
	t.Parallel()

	// Bundled server: list before and after render, plus mismatched/unknown URIs.
	resps := runSession(t, Config{CDNAssets: false},
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`,
		callReq(t, 2, "choreo_render", map[string]any{
			"files": []InlineFile{{Path: "specs/ordering.choreo", Content: validSpecFile}},
		}),
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"ui://choreo/viewer?cdn=1"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"choreo://renders/missing.html"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"unknown://item"}}`,
	)
	if len(resps) != 6 {
		t.Fatalf("got %d responses, want 6", len(resps))
	}

	var beforeList, afterList ListResourcesResult
	if err := json.Unmarshal([]byte(mustMarshalJSON(t, resps[0].Result)), &beforeList); err != nil {
		t.Fatalf("unmarshal beforeList: %v", err)
	}
	if len(beforeList.Resources) != 2 ||
		beforeList.Resources[0].URI != grammarResourceURI ||
		beforeList.Resources[1].URI != viewer.AppResourceURI {
		t.Fatalf("unexpected initial resources list: %+v", beforeList.Resources)
	}

	renderRes := decodeToolResult(t, resps[1])
	if renderRes.IsError || len(renderRes.Content) < 2 {
		t.Fatalf("expected successful render with resource_link, got: %+v", renderRes)
	}
	renderURI := renderRes.Content[1].URI

	if err := json.Unmarshal([]byte(mustMarshalJSON(t, resps[2].Result)), &afterList); err != nil {
		t.Fatalf("unmarshal afterList: %v", err)
	}
	if len(afterList.Resources) != 3 || afterList.Resources[2].URI != renderURI {
		t.Fatalf("expected retained render %q in resources/list, got: %+v", renderURI, afterList.Resources)
	}

	for _, idx := range []int{3, 4, 5} {
		if resps[idx].Error == nil || resps[idx].Error.Code != errResourceNotFound {
			t.Fatalf("resp[%d]: expected errResourceNotFound, got %+v", idx, resps[idx].Error)
		}
	}

	// CDN server rejects non-CDN viewer URI and advertises ?cdn=1 in list.
	cdnResps := runSession(t, Config{CDNAssets: true},
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"ui://choreo/viewer"}}`,
	)
	var cdnList ListResourcesResult
	if err := json.Unmarshal([]byte(mustMarshalJSON(t, cdnResps[0].Result)), &cdnList); err != nil {
		t.Fatalf("unmarshal cdnList: %v", err)
	}
	if len(cdnList.Resources) != 2 || cdnList.Resources[1].URI != viewer.AppResourceURI+"?cdn=1" {
		t.Fatalf("unexpected CDN resources list: %+v", cdnList.Resources)
	}
	if cdnResps[1].Error == nil || cdnResps[1].Error.Code != errResourceNotFound {
		t.Fatalf("expected errResourceNotFound for non-CDN URI on CDN server, got %+v", cdnResps[1].Error)
	}
}

func TestServer_MultiFileInlineAndValidationErrors(t *testing.T) {
	t.Parallel()

	actorsFile := InlineFile{
		Path: "specs/ordering/customer.choreo",
		Content: `context ordering {
  actor Customer {
    dispatches PlaceOrder
  }
}
`,
	}
	ctxFile := InlineFile{
		Path: "specs/ordering/ordering.choreo",
		Content: `context ordering {
  aggregate Order
  event OrderPlaced v1 {
    aggregate Order
  }
  command PlaceOrder {
    aggregate Order
    rejects "empty"
    emits OrderPlaced
  }
}
`,
	}
	scenarioFile := InlineFile{
		Path: "specs/ordering/scenarios/happy.choreo",
		Content: `scenario "happy" {
  step ordering.PlaceOrder by Customer
}
`,
	}

	// Multi-file happy flow across lint, fmt (unchanged), and compact render summary.
	resps := runSession(t, Config{},
		callReq(t, 1, "choreo_lint", map[string]any{
			"files":  []InlineFile{actorsFile, ctxFile, scenarioFile},
			"strict": true,
		}),
		callReq(t, 2, "choreo_fmt", map[string]any{
			"files": []InlineFile{actorsFile},
		}),
		callReq(t, 3, "choreo_render", map[string]any{
			"files": []InlineFile{actorsFile, ctxFile, scenarioFile},
		}),
	)

	if lintOK := decodeToolResult(t, resps[0]); lintOK.IsError {
		t.Fatalf("expected multi-file strict lint pass, got: %+v", lintOK)
	}
	fmtRes := decodeToolResult(t, resps[1])
	var parsedFmt fmtResult
	if err := json.Unmarshal([]byte(mustMarshalJSON(t, fmtRes.StructuredContent)), &parsedFmt); err != nil {
		t.Fatalf("unmarshal fmtResult: %v", err)
	}
	if parsedFmt.Changed {
		t.Fatalf("expected already-formatted file to report changed=false, got: %+v", parsedFmt)
	}
	renderRes := decodeToolResult(t, resps[2])
	if renderRes.IsError {
		t.Fatalf("expected multi-file render pass, got: %+v", renderRes)
	}
	summaryText := renderRes.Content[0].Text
	if len(summaryText) > 512 || strings.Contains(strings.ToLower(summaryText), "<html") || strings.Contains(strings.ToLower(summaryText), "<script") {
		t.Fatalf("render text summary must stay compact without HTML: %q", summaryText)
	}

	// Tool validation / error flows.
	badResps := runSession(t, Config{},
		// Ambiguous / missing inputs
		callReq(t, 1, "choreo_lint", map[string]any{}),
		callReq(t, 2, "choreo_lint", map[string]any{
			"files": []InlineFile{actorsFile},
			"path":  "specs/actors.choreo",
		}),
		callReq(t, 3, "choreo_lint", map[string]any{
			"files":      []InlineFile{actorsFile},
			"base_files": []InlineFile{actorsFile},
			"base_path":  "specs",
		}),
		// Baseline parse error
		callReq(t, 4, "choreo_lint", map[string]any{
			"files":      []InlineFile{actorsFile},
			"base_files": []InlineFile{{Path: "base.choreo", Content: "context {"}},
		}),
		// Head parse error on lint, fmt, render
		callReq(t, 5, "choreo_lint", map[string]any{
			"files": []InlineFile{{Path: "bad.choreo", Content: "context {"}},
		}),
		callReq(t, 6, "choreo_fmt", map[string]any{
			"files": []InlineFile{{Path: "bad.choreo", Content: "context {"}},
		}),
		callReq(t, 7, "choreo_render", map[string]any{
			"files": []InlineFile{{Path: "bad.choreo", Content: "context {"}},
		}),
		// Invalid theme & output_path without -root
		callReq(t, 8, "choreo_render", map[string]any{
			"files": []InlineFile{actorsFile, ctxFile},
			"theme": "neon-rainbow",
		}),
		callReq(t, 9, "choreo_render", map[string]any{
			"files":       []InlineFile{actorsFile, ctxFile},
			"output_path": "out.html",
		}),
		// Unknown field and malformed envelope
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"choreo_lint","arguments":{"unknown":true}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"choreo_lint","arguments":{"strict":true} {"extra":1}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"choreo_fmt","arguments":{"bad":1}}}`,
		`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"choreo_render","arguments":{"bad":1}}}`,
		// Missing fmt input
		callReq(t, 14, "choreo_fmt", map[string]any{}),
	)
	for i := range 9 {
		res := decodeToolResult(t, badResps[i])
		if !res.IsError {
			t.Fatalf("badResps[%d]: expected isError=true, got %+v", i, res)
		}
	}
	if !strings.Contains(decodeToolResult(t, badResps[4]).Content[0].Text, "CHOREO001") {
		t.Fatal("expected CHOREO001 on lint parse error")
	}
	if !strings.Contains(decodeToolResult(t, badResps[8]).Content[0].Text, "-root") {
		t.Fatal("expected -root hint when output_path is passed without roots")
	}
	for _, idx := range []int{9, 11, 12} {
		if badResps[idx].Error == nil || badResps[idx].Error.Code != errInvalidParams {
			t.Fatalf("badResps[%d]: expected errInvalidParams, got %+v", idx, badResps[idx].Error)
		}
	}
	if badResps[10].Error == nil || badResps[10].Error.Code != errParse {
		t.Fatalf("badResps[10]: expected errParse, got %+v", badResps[10].Error)
	}
	if _, err := decodeArgs[lintArgs](json.RawMessage(`{"strict":true} {"extra":1}`)); err == nil {
		t.Fatal("expected decodeArgs to reject trailing JSON token")
	}
	if !decodeToolResult(t, badResps[13]).IsError {
		t.Fatal("expected isError=true on empty choreo_fmt args")
	}
}

func TestServer_InlineLimitsAndDiagnosticTruncation(t *testing.T) {
	t.Parallel()

	// Empty path, duplicate path, too many files, oversized single file, oversized total.
	if _, err := validateInlineFiles([]InlineFile{{Path: " ", Content: ""}}); err == nil {
		t.Fatal("expected error for empty inline file path")
	}
	if _, err := validateInlineFiles([]InlineFile{{Path: "a.choreo", Content: ""}, {Path: "a.choreo", Content: ""}}); err == nil {
		t.Fatal("expected error for duplicate inline file path")
	}
	tooMany := make([]InlineFile, maxInlineFiles+1)
	for i := range tooMany {
		tooMany[i] = InlineFile{Path: fmt.Sprintf("f%d.choreo", i)}
	}
	if _, err := validateInlineFiles(tooMany); err == nil {
		t.Fatal("expected error when exceeding maxInlineFiles")
	}
	if _, err := validateInlineFiles([]InlineFile{{Path: "big.choreo", Content: strings.Repeat("a", maxSpecFileBytes+1)}}); err == nil {
		t.Fatal("expected error when exceeding maxSpecFileBytes")
	}
	if _, err := validateInlineFiles([]InlineFile{
		{Path: "a.choreo", Content: strings.Repeat("a", maxSpecFileBytes)},
		{Path: "b.choreo", Content: strings.Repeat("b", maxSpecFileBytes)},
		{Path: "c.choreo", Content: "c"},
	}); err == nil {
		t.Fatal("expected error when exceeding maxTotalInlineBytes")
	}

	// Trigger > 25 diagnostics and verify brief text truncation.
	var many strings.Builder
	many.WriteString("context noisy {\n")
	for i := range 30 {
		fmt.Fprintf(&many, "  command Cmd%d {}\n", i)
	}
	many.WriteString("}\n")

	resps := runSession(t, Config{},
		callReq(t, 1, "choreo_lint", map[string]any{
			"files":  []InlineFile{{Path: "noisy.choreo", Content: many.String()}},
			"strict": true,
		}),
	)
	res := decodeToolResult(t, resps[0])
	if !res.IsError || !strings.Contains(res.Content[0].Text, "more diagnostic(s)") {
		t.Fatalf("expected truncated diagnostics summary, got: %q", res.Content[0].Text)
	}
}

func TestRootSet_MultiRootSkipDirsAndSymlinkWrites(t *testing.T) {
	t.Parallel()

	rootA := t.TempDir()
	rootB := t.TempDir()
	outside := t.TempDir()

	// Populate rootA with real specs plus every skipped dir category and a non-Zed grammars dir.
	writeFile := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	writeFile(filepath.Join(rootA, "specs", "a.choreo"), "context a {}\n")
	writeFile(filepath.Join(rootA, "specs", ".hidden", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "node_modules", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "vendor", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "dist", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "target", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "testdata", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "nested-repo", ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(filepath.Join(rootA, "specs", "nested-repo", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "zed-ext", "extension.toml"), "id = \"x\"\n")
	writeFile(filepath.Join(rootA, "specs", "zed-ext", "grammars", "skip.choreo"), "bad syntax {")
	writeFile(filepath.Join(rootA, "specs", "grammars", "keep.choreo"), "context b {}\n")
	writeFile(filepath.Join(rootA, "empty", "readme.txt"), "none")
	writeFile(filepath.Join(rootA, "big", "huge.choreo"), strings.Repeat(" ", maxSpecFileBytes+1))
	writeFile(filepath.Join(rootB, "base", "b.choreo"), "context c {}\n")

	// Symlinked directory and target file pointing outside rootA.
	if err := os.Symlink(outside, filepath.Join(rootA, "symdir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	outsideTarget := filepath.Join(outside, "target.html")
	writeFile(outsideTarget, "original")
	if err := os.Symlink(outsideTarget, filepath.Join(rootA, "symfile.html")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}

	rs, err := OpenRootSet([]string{rootA, rootA, rootB})
	if err != nil {
		t.Fatalf("OpenRootSet: %v", err)
	}
	defer func() { _ = rs.Close() }()

	// Skipped dirs ignored, non-Zed grammars dir kept.
	loaded, err := rs.LoadSpecPath("specs")
	if err != nil {
		t.Fatalf("LoadSpecPath(specs): %v", err)
	}
	if len(loaded) != 2 || loaded[0].Path != "specs/a.choreo" || loaded[1].Path != "specs/grammars/keep.choreo" {
		t.Fatalf("unexpected walked specs: %+v", loaded)
	}
	// Single file read + cross-root read in rootB.
	single, err := rs.LoadSpecPath("base/b.choreo")
	if err != nil || len(single) != 1 || single[0].Content != "context c {}\n" {
		t.Fatalf("LoadSpecPath(base/b.choreo): got %+v err=%v", single, err)
	}

	// Failure cases on reads and writes.
	if _, err := rs.LoadSpecPath(" "); err == nil {
		t.Fatal("expected error for empty read path")
	}
	if _, err := rs.LoadSpecPath("empty"); err == nil {
		t.Fatal("expected error for dir without .choreo files")
	}
	if _, err := rs.LoadSpecPath("big/huge.choreo"); err == nil {
		t.Fatal("expected error for oversized disk .choreo file")
	}
	if _, err := rs.WriteFile(" ", []byte("x")); err == nil {
		t.Fatal("expected error for empty output_path")
	}
	if _, err := rs.WriteFile(".", []byte("x")); err == nil {
		t.Fatal("expected error for directory output_path '.'")
	}
	if _, err := rs.WriteFile("out.html", []byte("x")); err == nil {
		t.Fatal("expected error for ambiguous relative output_path with multiple roots")
	}
	if _, err := rs.WriteFile(filepath.Join(rootA, "symdir", "evil.html"), []byte("x")); err == nil {
		t.Fatal("expected symlink dir write escape to fail")
	}
	if _, err := rs.WriteFile(filepath.Join(rootA, "symfile.html"), []byte("x")); err == nil {
		t.Fatal("expected symlink file write escape to fail")
	}
	gotOutside, err := os.ReadFile(outsideTarget)
	if err != nil || string(gotOutside) != "original" {
		t.Fatalf("outside target was modified or unreadable: %q err=%v", string(gotOutside), err)
	}

	// Absolute write into rootB succeeds.
	written, err := rs.WriteFile(filepath.Join(rootB, "nested", "map.html"), []byte("<html>b</html>"))
	if err != nil || !strings.HasPrefix(written, rootB) {
		t.Fatalf("WriteFile in rootB failed: %q err=%v", written, err)
	}

	// base_path compatibility check + read-only choreo_fmt on disk.
	unformatted := "context c{event E v1\ncommand C{emits E}\nactor Dan{dispatches C}}\n"
	unfmtPath := filepath.Join(rootB, "unfmt.choreo")
	writeFile(unfmtPath, unformatted)

	resps := runSession(t, Config{Roots: []string{rootA, rootB}},
		callReq(t, 1, "choreo_fmt", map[string]any{"path": "unfmt.choreo"}),
		callReq(t, 2, "choreo_lint", map[string]any{
			"files":     []InlineFile{{Path: "head.choreo", Content: "context c {}\n"}},
			"base_path": "base/b.choreo",
		}),
	)
	if fmtRes := decodeToolResult(t, resps[0]); fmtRes.IsError {
		t.Fatalf("choreo_fmt path failed: %+v", fmtRes)
	}
	afterDisk, err := os.ReadFile(unfmtPath)
	if err != nil || string(afterDisk) != unformatted {
		t.Fatalf("choreo_fmt must not mutate file on disk: got %q err=%v", string(afterDisk), err)
	}
	if lintRes := decodeToolResult(t, resps[1]); lintRes.IsError {
		t.Fatalf("choreo_lint with base_path failed: %+v", lintRes)
	}

	// Nil Close is safe.
	var nilRS *RootSet
	if err := nilRS.Close(); err != nil {
		t.Fatalf("nil RootSet.Close: %v", err)
	}
}

func TestRenderStore_ByteCapSkipAndConcurrency(t *testing.T) {
	t.Parallel()

	store := NewRenderStore()
	tooBig := make([]byte, maxStoredRenderBytes+1)
	if _, _, stored := store.Put(tooBig, "Huge"); stored {
		t.Fatal("expected artifact exceeding maxStoredRenderBytes to be skipped")
	}

	chunkA := make([]byte, 6<<20)
	chunkB := make([]byte, 6<<20)
	chunkC := make([]byte, 6<<20)
	chunkA[0] = 'A'
	chunkB[0] = 'B'
	chunkC[0] = 'C'

	uriA, _, okA := store.Put(chunkA, "A")
	uriB, _, okB := store.Put(chunkB, "B")
	uriC, _, okC := store.Put(chunkC, "C")
	if !okA || !okB || !okC {
		t.Fatal("expected 6 MiB renders to be stored")
	}
	if _, exists := store.Get(uriA); exists {
		t.Fatal("expected oldest 6 MiB render to be evicted by byte cap")
	}
	if _, exists := store.Get(uriB); !exists {
		t.Fatal("expected second 6 MiB render to remain")
	}
	if _, exists := store.Get(uriC); !exists {
		t.Fatal("expected newest 6 MiB render to remain")
	}

	// Concurrent stress under -race.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 10 {
				u, _, _ := store.Put([]byte(fmt.Sprintf("g%d-i%d", id, i)), "Concurrent")
				_, _ = store.Get(u)
				_ = store.List()
			}
		}(g)
	}
	wg.Wait()
}

func TestValidateInlineFiles_CanonicalizesAndRejectsInvalidPaths(t *testing.T) {
	t.Parallel()

	dupCases := []struct {
		name  string
		files []InlineFile
		want  string
	}{
		{
			name:  "dot-slash alias",
			files: []InlineFile{{Path: "a.choreo"}, {Path: "./a.choreo"}},
			want:  "a.choreo",
		},
		{
			name:  "parent-segment alias",
			files: []InlineFile{{Path: "a.choreo"}, {Path: "dir/../a.choreo"}},
			want:  "a.choreo",
		},
		{
			name:  "double-slash and dot-segment alias",
			files: []InlineFile{{Path: "specs/./a.choreo"}, {Path: "specs//a.choreo"}},
			want:  "specs/a.choreo",
		},
		{
			name:  "absolute virtual path alias",
			files: []InlineFile{{Path: "/ws/a.choreo"}, {Path: "/ws/dir/../a.choreo"}},
			want:  "/ws/a.choreo",
		},
	}
	for _, tc := range dupCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := validateInlineFiles(tc.files)
			if err == nil || !strings.Contains(err.Error(), "duplicate") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateInlineFiles(%+v) error = %v, want duplicate error mentioning %q", tc.files, err, tc.want)
			}
		})
	}

	for _, bad := range []string{".", "./", "dir/..", "..", "../a.choreo", "dir/../../a.choreo"} {
		if _, err := validateInlineFiles([]InlineFile{{Path: bad}}); err == nil {
			t.Fatalf("validateInlineFiles(%q) succeeded, want error", bad)
		}
	}

	got, err := validateInlineFiles([]InlineFile{
		{Path: " ./z.choreo ", Content: "z"},
		{Path: "dir/../a.choreo", Content: "a"},
		{Path: "/ws/sub/../b.choreo", Content: "b"},
	})
	if err != nil {
		t.Fatalf("validateInlineFiles valid canonicalization failed: %v", err)
	}
	wantPaths := []string{"/ws/b.choreo", "a.choreo", "z.choreo"}
	if len(got) != len(wantPaths) {
		t.Fatalf("got %d files, want %d", len(got), len(wantPaths))
	}
	for i, want := range wantPaths {
		if got[i].Path != want {
			t.Fatalf("got[%d].Path = %q, want %q", i, got[i].Path, want)
		}
	}
}

func TestRenderStore_ReuseRefreshesEvictionOrder(t *testing.T) {
	t.Parallel()

	t.Run("count cap preserves reused latest render", func(t *testing.T) {
		t.Parallel()
		store := NewRenderStore()
		uris := make([]string, maxStoredRenders)
		names := make([]string, maxStoredRenders)
		for i := range maxStoredRenders {
			uris[i], names[i], _ = store.Put([]byte(fmt.Sprintf("doc-%d", i)), "T")
		}

		// Reuse doc-0 with a renderResult so it becomes latest and moves to the tail.
		reusedURI, reusedName, stored := store.putWithResult([]byte("doc-0"), "T", &renderResult{OK: true, Title: "doc-0"})
		if !stored || reusedURI != uris[0] || reusedName != names[0] {
			t.Fatalf("unexpected reuse result: uri=%q name=%q stored=%t", reusedURI, reusedName, stored)
		}
		listed := store.List()
		if len(listed) != maxStoredRenders || listed[0].URI != uris[1] || listed[len(listed)-1].URI != uris[0] {
			t.Fatalf("expected reused doc-0 at tail and doc-1 at head, got: %+v", listed)
		}

		// Adding one more render evicts doc-1 rather than doc-0.
		store.Put([]byte("doc-new"), "T")
		if _, exists := store.Get(uris[1]); exists {
			t.Fatal("expected least-recently-used doc-1 to be evicted")
		}
		if _, exists := store.Get(uris[0]); !exists {
			t.Fatal("expected reused doc-0 to remain retained")
		}
		_, latestURI, latestName, ok := store.latest()
		if !ok || latestURI != uris[0] || latestName != names[0] {
			t.Fatalf("latest() = (uri=%q, name=%q, ok=%t), want (%q, %q, true)", latestURI, latestName, ok, uris[0], names[0])
		}
	})

	t.Run("byte cap preserves reused latest render", func(t *testing.T) {
		t.Parallel()
		store := NewRenderStore()
		chunkA := make([]byte, 6<<20)
		chunkB := make([]byte, 6<<20)
		chunkC := make([]byte, 6<<20)
		chunkA[0] = 'A'
		chunkB[0] = 'B'
		chunkC[0] = 'C'

		uriA, nameA, okA := store.Put(chunkA, "A")
		uriB, _, okB := store.Put(chunkB, "B")
		if !okA || !okB {
			t.Fatal("expected initial 6 MiB renders to be stored")
		}
		store.putWithResult(chunkA, "A", &renderResult{OK: true, Title: "A"})
		store.Put(chunkC, "C")

		if _, exists := store.Get(uriB); exists {
			t.Fatal("expected least-recently-used 6 MiB render B to be evicted")
		}
		if _, exists := store.Get(uriA); !exists {
			t.Fatal("expected reused 6 MiB render A to remain retained")
		}
		_, latestURI, latestName, ok := store.latest()
		if !ok || latestURI != uriA || latestName != nameA {
			t.Fatalf("latest() = (uri=%q, name=%q, ok=%t), want (%q, %q, true)", latestURI, latestName, ok, uriA, nameA)
		}
	})
}

func TestBuildRenderResponse_OversizedInlineHTMLOmitsDanglingURI(t *testing.T) {
	t.Parallel()

	srv, err := NewServer(strings.NewReader(""), &bytes.Buffer{}, Config{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer func() { _ = srv.Close() }()

	oversized := bytes.Repeat([]byte("h"), maxStoredRenderBytes+1)
	payload := viewer.Payload{Snapshot: &choreo.Snapshot{}}

	res, rpcErr := srv.buildRenderResponse(&renderArgs{Title: "Huge", InlineHTML: true}, false, payload, oversized)
	if rpcErr != nil || res.IsError {
		t.Fatalf("buildRenderResponse(inline_html=true) failed: isError=%t err=%+v", res.IsError, rpcErr)
	}
	if len(res.Content) != 2 {
		t.Fatalf("got %d content items, want 2", len(res.Content))
	}
	if res.Content[0].Type != "text" || !strings.Contains(res.Content[0].Text, "not stored") {
		t.Fatalf("unexpected summary content item: %q", res.Content[0].Text)
	}
	if res.Content[1].Type != "text" || len(res.Content[1].Text) != len(oversized) || res.Content[1].Text != string(oversized) {
		t.Fatalf("expected inline HTML as plain text content of length %d, got type=%q len=%d", len(oversized), res.Content[1].Type, len(res.Content[1].Text))
	}
	for i, item := range res.Content {
		if item.Type == "resource_link" || item.Type == "resource" || item.Resource != nil || strings.HasPrefix(item.URI, renderURIPrefix) {
			t.Fatalf("content[%d] must not reference an unstored resource URI: type=%q uri=%q hasResource=%t", i, item.Type, item.URI, item.Resource != nil)
		}
	}
	if got := srv.renders.List(); len(got) != 0 {
		t.Fatalf("expected empty RenderStore after oversized render, got %d item(s)", len(got))
	}
	if _, _, _, ok := srv.renders.latest(); ok {
		t.Fatal("expected no latest render after oversized render")
	}

	// Without inline_html, only the summary item is returned.
	noInline, rpcErr := srv.buildRenderResponse(&renderArgs{Title: "Huge"}, false, payload, oversized)
	if rpcErr != nil || noInline.IsError || len(noInline.Content) != 1 || noInline.Content[0].Type != "text" {
		t.Fatalf("unexpected oversized non-inline response: len=%d isError=%t err=%+v", len(noInline.Content), noInline.IsError, rpcErr)
	}
}

func TestOpenRootSet_StrictValidation(t *testing.T) {
	t.Parallel()

	for _, empty := range [][]string{nil, {}} {
		rs, err := OpenRootSet(empty)
		if err != nil {
			t.Fatalf("OpenRootSet(%v): %v", empty, err)
		}
		if !rs.Empty() {
			t.Fatalf("expected empty RootSet for %v", empty)
		}
		if err := rs.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}

	rootA := t.TempDir()
	for _, dirs := range [][]string{
		{""},
		{"   "},
		{rootA, ""},
		{rootA, " \t "},
	} {
		rs, err := OpenRootSet(dirs)
		if err == nil || !strings.Contains(err.Error(), "cannot be empty") {
			if rs != nil {
				_ = rs.Close()
			}
			t.Fatalf("OpenRootSet(%q) = (%v, %v), want empty-entry error", dirs, rs, err)
		}
	}
}

func TestResolveReadTarget_StrictErrors(t *testing.T) {
	t.Parallel()

	rootA := t.TempDir()
	rootB := t.TempDir()

	writeFile := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	// Regular file at rootA/notadir triggers ENOTDIR (non-ErrNotExist) while rootB has the file.
	writeFile(filepath.Join(rootA, "notadir"), "file")
	writeFile(filepath.Join(rootB, "notadir", "sub.choreo"), "context b {}\n")

	// Ambiguous relative path exists in both roots.
	writeFile(filepath.Join(rootA, "same.choreo"), "context a {}\n")
	writeFile(filepath.Join(rootB, "same.choreo"), "context b {}\n")

	rs, err := OpenRootSet([]string{rootA, rootB})
	if err != nil {
		t.Fatalf("OpenRootSet: %v", err)
	}
	defer func() { _ = rs.Close() }()

	if _, err := rs.LoadSpecPath("notadir/sub.choreo"); err == nil || !strings.Contains(err.Error(), rootA) {
		t.Fatalf("expected non-ErrNotExist stat error from %s to propagate immediately, got %v", rootA, err)
	}

	_, err = rs.LoadSpecPath("same.choreo")
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), rootA) || !strings.Contains(err.Error(), rootB) {
		t.Fatalf("expected ambiguity error listing both roots (%s, %s), got %v", rootA, rootB, err)
	}

	loaded, err := rs.LoadSpecPath(filepath.Join(rootB, "same.choreo"))
	if err != nil || len(loaded) != 1 || loaded[0].Content != "context b {}\n" {
		t.Fatalf("absolute disambiguated read failed: %+v err=%v", loaded, err)
	}
}
