package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"eventsalsa.dev/choreo/lint"
	"eventsalsa.dev/choreo/spec"
)

const maxDiskDocBytes = 4 << 20 // 4 MiB

// Server implements a JSON-RPC 2.0 Language Server over Content-Length framed streams.
type Server struct {
	in             *bufio.Reader
	out            io.Writer
	openDocs       map[string][]byte
	diskDocs       map[string][]byte
	publishedFiles map[string]bool
	lastWS         *spec.Workspace
	lastFiles      map[string]*spec.File
	lastIdx        *symbolIndex
	rootDir        string
	activePath     string
	writeMu        sync.Mutex
	mu             sync.Mutex
	autoPinnedRoot bool
	shutdown       bool
}

type docContext struct {
	ws      *spec.Workspace
	idx     *symbolIndex
	fileAST *spec.File
	path    string
	src     []byte
}

// NewServer constructs a Language Server reading requests from in and writing responses to out.
func NewServer(in io.Reader, out io.Writer) *Server {
	return &Server{
		in:             bufio.NewReader(in),
		out:            out,
		openDocs:       make(map[string][]byte),
		diskDocs:       make(map[string][]byte),
		publishedFiles: make(map[string]bool),
		lastFiles:      make(map[string]*spec.File),
	}
}

// Run processes JSON-RPC 2.0 messages until exit notification, EOF, or context cancellation.
func (s *Server) Run(ctx context.Context) error {
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		raw, err := ReadMessage(s.in)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}

		var req RequestMessage
		if uErr := json.Unmarshal(raw, &req); uErr != nil {
			if sendErr := s.sendError(json.RawMessage("null"), -32700, fmt.Sprintf("parse error: %v", uErr)); sendErr != nil {
				return sendErr
			}
			continue
		}

		if req.Method == "exit" {
			s.mu.Lock()
			wasShutdown := s.shutdown
			s.mu.Unlock()
			if !wasShutdown {
				return errors.New("choreo lsp: exit called before shutdown")
			}
			return nil
		}

		if handleErr := s.dispatch(&req); handleErr != nil {
			return handleErr
		}
	}
}

func (s *Server) dispatch(req *RequestMessage) error {
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return s.handleNotification(req.Method, req.Params)
	}

	res, rpcErr := s.handleRequest(req.Method, req.Params)
	if rpcErr != nil {
		return s.sendError(req.ID, rpcErr.Code, rpcErr.Message)
	}
	return s.sendResult(req.ID, res)
}

func (s *Server) sendResult(id json.RawMessage, result any) error {
	payload, err := json.Marshal(ResponseMessage{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
	if err != nil {
		return fmt.Errorf("marshal response: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteMessage(s.out, payload)
}

func (s *Server) sendError(id json.RawMessage, code int, msg string) error {
	payload, err := json.Marshal(ResponseMessage{
		JSONRPC: "2.0",
		ID:      id,
		Error: &ResponseError{
			Code:    code,
			Message: msg,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal error response: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteMessage(s.out, payload)
}

func (s *Server) sendNotification(method string, params any) error {
	payload, err := json.Marshal(NotificationMessage{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return fmt.Errorf("marshal notification %s: %w", method, err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteMessage(s.out, payload)
}

type pubItem struct {
	uri   string
	diags []Diagnostic
}

func (s *Server) showMessage(msgType int, message string) error {
	return s.sendNotification("window/showMessage", ShowMessageParams{
		Type:    msgType,
		Message: message,
	})
}

func (s *Server) reloadAndPublish() error {
	rootDir, overlays, passExplicit, active := s.snapshotLoadInputs()
	if !active {
		prevPublished := s.commitWorkspaceState(nil, make(map[string]*spec.File), nil, make(map[string][]byte), nil)
		return s.publishDiagnostics(buildPublishList(nil, prevPublished))
	}
	ws, parseDiags, err := spec.LoadOverlay(rootDir, overlays, passExplicit...)
	if err != nil || ws == nil {
		prevPublished := s.commitWorkspaceState(nil, make(map[string]*spec.File), nil, make(map[string][]byte), nil)
		if pubErr := s.publishDiagnostics(buildPublishList(nil, prevPublished)); pubErr != nil {
			return pubErr
		}
		msg := "choreo lsp: workspace load returned nil workspace"
		if err != nil {
			msg = fmt.Sprintf("choreo lsp: failed to load workspace: %v", err)
		}
		return s.showMessage(MessageTypeError, msg)
	}

	allDiags := make([]spec.Diagnostic, 0, len(parseDiags))
	allDiags = append(allDiags, parseDiags...)
	lintDiags, lintErr := lint.Analyze(ws, lint.Config{})
	if lintErr != nil {
		prevPublished := s.commitWorkspaceState(nil, make(map[string]*spec.File), nil, make(map[string][]byte), nil)
		if pubErr := s.publishDiagnostics(buildPublishList(nil, prevPublished)); pubErr != nil {
			return pubErr
		}
		return s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: lint failed: %v", lintErr))
	}
	allDiags = append(allDiags, lintDiags...)

	filesByPath, docSrc, grouped, fileless, readErrs := groupDiagnosticsByFile(ws, overlays, allDiags)
	idx := buildSymbolIndex(ws)

	prevPublished := s.commitWorkspaceState(ws, filesByPath, idx, docSrc, grouped)
	if pubErr := s.publishDiagnostics(buildPublishList(grouped, prevPublished)); pubErr != nil {
		return pubErr
	}
	for _, rErr := range readErrs {
		if msgErr := s.showMessage(MessageTypeError, fmt.Sprintf("choreo lsp: %v", rErr)); msgErr != nil {
			return msgErr
		}
	}
	for i := range fileless {
		d := &fileless[i]
		msgType := MessageTypeError
		if d.Severity == spec.SeverityWarning {
			msgType = MessageTypeWarning
		}
		if msgErr := s.showMessage(msgType, formatFilelessDiagnostic(d)); msgErr != nil {
			return msgErr
		}
	}
	return nil
}

func formatFilelessDiagnostic(d *spec.Diagnostic) string {
	if d.Code != "" {
		return fmt.Sprintf("choreo lsp: %s: %s", d.Code, d.Message)
	}
	return fmt.Sprintf("choreo lsp: %s", d.Message)
}

func (s *Server) publishDiagnostics(items []pubItem) error {
	for _, item := range items {
		if sendErr := s.sendNotification("textDocument/publishDiagnostics", PublishDiagnosticsParams{
			URI:         item.uri,
			Diagnostics: item.diags,
		}); sendErr != nil {
			return sendErr
		}
	}
	return nil
}

func (s *Server) snapshotLoadInputs() (rootDir string, overlays map[string][]byte, passExplicit []string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rootDir = resolveScopeRoot(s.rootDir, s.activePath)
	overlays = make(map[string][]byte, len(s.openDocs))
	explicit := make([]string, 0, len(s.openDocs))
	for k, v := range s.openDocs {
		if rootDir != "" && !isPathWithin(rootDir, k) {
			continue
		}
		overlays[k] = append([]byte(nil), v...)
		explicit = append(explicit, k)
	}
	if rootDir == "" && len(explicit) == 0 {
		return "", nil, nil, false
	}
	if rootDir == "" {
		passExplicit = explicit
	}
	return rootDir, overlays, passExplicit, true
}

func resolveScopeRoot(workspaceRoot, activePath string) string {
	wsRoot := normalizeLSPPath(workspaceRoot)
	docPath := normalizeLSPPath(activePath)
	if docPath == "" {
		return wsRoot
	}

	docDir := filepath.Dir(docPath)
	if wsRoot != "" && !isPathWithin(wsRoot, docDir) {
		wsRoot = ""
	}

	specsRoot, serviceRoot := findSpecAndServiceRoots(docDir, wsRoot)
	switch {
	case specsRoot != "":
		return specsRoot
	case serviceRoot != "":
		return serviceRoot
	case wsRoot != "":
		return wsRoot
	default:
		return docDir
	}
}

func findSpecAndServiceRoots(docDir, wsRoot string) (specsRoot, serviceRoot string) {
	for cur := docDir; cur != ""; {
		if specsRoot == "" && isTopLevelSpecsDir(cur, wsRoot) {
			specsRoot = cur
		}
		if parent, ok := internalParentRoot(cur, wsRoot); ok {
			return specsRoot, parent
		}
		if pathExists(filepath.Join(cur, "go.mod")) {
			return specsRoot, cur
		}
		if atWalkBoundary(cur, docDir, wsRoot) {
			return specsRoot, ""
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return specsRoot, ""
		}
		cur = parent
	}
	return specsRoot, ""
}

func isTopLevelSpecsDir(dir, wsRoot string) bool {
	return filepath.Base(dir) == "specs" && !hasPathComponentWithin(dir, wsRoot, "internal")
}

func internalParentRoot(dir, wsRoot string) (string, bool) {
	if filepath.Base(dir) != "internal" || dir == wsRoot {
		return "", false
	}
	parent := filepath.Dir(dir)
	if wsRoot != "" && !isPathWithin(wsRoot, parent) {
		return "", false
	}
	return parent, true
}

func atWalkBoundary(cur, docDir, wsRoot string) bool {
	return cur == wsRoot || (wsRoot == "" && cur != docDir && pathExists(filepath.Join(cur, ".git")))
}

func isPathWithin(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func hasPathComponentWithin(cur, boundary, name string) bool {
	for dir := filepath.Dir(cur); dir != ""; {
		if filepath.Base(dir) == name && dir != boundary {
			return true
		}
		if dir == boundary {
			return false
		}
		if boundary == "" && pathExists(filepath.Join(dir, ".git")) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return false
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func groupDiagnosticsByFile(
	ws *spec.Workspace,
	overlays map[string][]byte,
	allDiags []spec.Diagnostic,
) (
	filesByPath map[string]*spec.File,
	docSrc map[string][]byte,
	grouped map[string][]Diagnostic,
	fileless []spec.Diagnostic,
	readErrs []error,
) {
	filesByPath = make(map[string]*spec.File, len(ws.Files))
	docSrc = make(map[string][]byte, len(ws.Files))
	grouped = make(map[string][]Diagnostic, len(ws.Files))

	for _, f := range ws.Files {
		if f == nil || f.Path == "" {
			continue
		}
		norm := normalizeLSPPath(f.Path)
		filesByPath[norm] = f
		grouped[norm] = []Diagnostic{}
		if ov, exists := overlays[norm]; exists {
			docSrc[norm] = ov
		} else {
			src, err := readDocSafe(norm)
			if err != nil {
				readErrs = append(readErrs, fmt.Errorf("read document %s: %w", norm, err))
			}
			docSrc[norm] = src
		}
	}

	for i := range allDiags {
		d := &allDiags[i]
		norm := normalizeLSPPath(d.Span.File)
		if norm == "" {
			fileless = append(fileless, *d)
			continue
		}
		grouped[norm] = append(grouped[norm], toLSPDiagnostic(docSrc[norm], d))
	}
	return filesByPath, docSrc, grouped, fileless, readErrs
}

func (s *Server) commitWorkspaceState(
	ws *spec.Workspace,
	filesByPath map[string]*spec.File,
	idx *symbolIndex,
	docSrc map[string][]byte,
	grouped map[string][]Diagnostic,
) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.lastWS = ws
	s.lastFiles = filesByPath
	s.lastIdx = idx
	s.diskDocs = docSrc

	prevPublished := make([]string, 0, len(s.publishedFiles))
	for p := range s.publishedFiles {
		prevPublished = append(prevPublished, p)
	}
	nextPublished := make(map[string]bool, len(grouped))
	for p := range grouped {
		nextPublished[p] = true
	}
	s.publishedFiles = nextPublished
	sort.Strings(prevPublished)
	return prevPublished
}

func buildPublishList(grouped map[string][]Diagnostic, prevPublished []string) []pubItem {
	paths := make([]string, 0, len(grouped))
	for p := range grouped {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	pubs := make([]pubItem, 0, len(paths)+len(prevPublished))
	for _, p := range paths {
		pubs = append(pubs, pubItem{uri: URIForPath(p), diags: grouped[p]})
	}
	for _, p := range prevPublished {
		if _, active := grouped[p]; !active {
			pubs = append(pubs, pubItem{uri: URIForPath(p), diags: []Diagnostic{}})
		}
	}
	return pubs
}

func toLSPDiagnostic(src []byte, d *spec.Diagnostic) Diagnostic {
	sev := 1
	if d.Severity == spec.SeverityWarning {
		sev = 2
	}
	return Diagnostic{
		Code:     d.Code,
		Source:   "choreo",
		Message:  d.Message,
		Range:    SpanToRange(src, d.Span),
		Severity: sev,
	}
}

func (s *Server) documentSource(path string) ([]byte, error) {
	norm := normalizeLSPPath(path)
	s.mu.Lock()
	if src, ok := s.openDocs[norm]; ok {
		s.mu.Unlock()
		return src, nil
	}
	if src, ok := s.diskDocs[norm]; ok {
		s.mu.Unlock()
		return src, nil
	}
	s.mu.Unlock()
	return readDocSafe(norm)
}

func (s *Server) currentIndexAndSrc(rawURI string) (docContext, error) {
	path, err := PathFromURI(rawURI)
	if err != nil {
		return docContext{}, err
	}
	normPath := normalizeLSPPath(path)
	s.mu.Lock()
	dc := docContext{
		path:    normPath,
		ws:      s.lastWS,
		idx:     s.lastIdx,
		fileAST: s.lastFiles[normPath],
	}
	doc, isOpen := s.openDocs[normPath]
	if isOpen {
		dc.src = doc
	} else if diskDoc, ok := s.diskDocs[normPath]; ok {
		dc.src = diskDoc
	}
	s.mu.Unlock()

	if !isOpen && len(dc.src) == 0 && normPath != "" {
		src, readErr := readOptionalDiskDoc(normPath)
		if readErr != nil {
			return docContext{}, readErr
		}
		dc.src = src
	}
	if (dc.ws == nil || (dc.fileAST == nil && len(dc.src) > 0)) && normPath != "" {
		s.mu.Lock()
		if s.activePath == "" || dc.fileAST == nil {
			s.activePath = normPath
		}
		s.mu.Unlock()
		if reloadErr := s.reloadAndPublish(); reloadErr != nil {
			return docContext{}, reloadErr
		}
		s.mu.Lock()
		dc.ws = s.lastWS
		dc.idx = s.lastIdx
		dc.fileAST = s.lastFiles[normPath]
		s.mu.Unlock()
	}
	return dc, nil
}

func readOptionalDiskDoc(normPath string) ([]byte, error) {
	src, readErr := readDocSafe(normPath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read document %s: %w", normPath, readErr)
	}
	return src, nil
}

func readDocSafe(norm string) ([]byte, error) {
	if norm == "" {
		return nil, nil
	}
	clean := filepath.Clean(norm)
	info, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", clean, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("read %q: path is a directory", clean)
	}
	if info.Size() > maxDiskDocBytes {
		return nil, fmt.Errorf("read %q: exceeds maximum allowed size (%d bytes)", clean, maxDiskDocBytes)
	}
	// #nosec G304 -- normalized document path from LSP workspace
	//nolint:gosec // G304: normalized document path from LSP workspace
	data, err := os.ReadFile(clean)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", clean, err)
	}
	return data, nil
}
