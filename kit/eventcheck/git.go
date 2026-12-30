package eventcheck

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

type baselineKind int

const (
	baselineFS baselineKind = iota
	baselineGit
)

type baselineTarget struct {
	dir       string
	gitWork   string
	ref       string
	tag       string
	subdir    string
	hasSubdir bool
	kind      baselineKind
}

type gitBlobEntry struct {
	sha         string
	module      string
	eventsDir   string
	relToRoot   string
	relToEvents string
}

func loadBaseline(headDir, against string, headSnap *snapshot, mode DiscoveryMode) (*snapshot, error) {
	target, err := resolveBaselineTarget(headDir, against)
	if err != nil {
		return nil, err
	}
	if target.kind == baselineFS {
		return discoverDirWithSingleModule(target.dir, headSnap.singleModule, mode)
	}
	return loadGitBaseline(headDir, &target, headSnap, mode)
}

func resolveBaselineTarget(headDir, against string) (baselineTarget, error) {
	trimmed := strings.TrimSpace(against)
	if strings.Contains(trimmed, "#") {
		return parseGitFragmentTarget(headDir, trimmed)
	}
	cleaned := filepath.Clean(trimmed)
	if isDirPath(cleaned) {
		if filepath.Base(cleaned) == ".git" {
			return baselineTarget{}, fmt.Errorf("kit/eventcheck: git baseline %q requires #branch=<name> or #ref=<ref>", against)
		}
		return baselineTarget{
			kind: baselineFS,
			dir:  cleaned,
		}, nil
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") {
		return baselineTarget{}, fmt.Errorf("kit/eventcheck: baseline directory %q does not exist", trimmed)
	}
	if err := validateGitRef(trimmed); err != nil {
		return baselineTarget{}, fmt.Errorf("kit/eventcheck: invalid baseline %q: %w", against, err)
	}
	return baselineTarget{
		kind:    baselineGit,
		gitWork: pickGitWorkDir(headDir, ""),
		ref:     trimmed,
	}, nil
}

func parseGitFragmentTarget(headDir, spec string) (baselineTarget, error) {
	repoPart, frag, _ := strings.Cut(spec, "#")
	target := baselineTarget{kind: baselineGit}

	for _, rawKV := range strings.Split(frag, ",") {
		kv := strings.TrimSpace(rawKV)
		if kv == "" {
			continue
		}
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(v) == "" {
			return baselineTarget{}, fmt.Errorf("kit/eventcheck: invalid git baseline parameter %q in %q", kv, spec)
		}
		if err := applyGitFragParam(&target, strings.TrimSpace(k), strings.TrimSpace(v), spec); err != nil {
			return baselineTarget{}, err
		}
	}

	if target.ref == "" && target.tag == "" {
		return baselineTarget{}, fmt.Errorf("kit/eventcheck: git baseline %q must specify branch, ref, or tag", spec)
	}

	repoClean := strings.TrimSpace(repoPart)
	target.gitWork = pickGitWorkDir(headDir, repoClean)
	return target, nil
}

func applyGitFragParam(target *baselineTarget, key, val, spec string) error {
	switch key {
	case "branch", "ref":
		if err := validateGitRef(val); err != nil {
			return fmt.Errorf("kit/eventcheck: invalid git %s %q: %w", key, val, err)
		}
		target.ref = val
	case "tag":
		if err := validateGitRef(val); err != nil {
			return fmt.Errorf("kit/eventcheck: invalid git tag %q: %w", val, err)
		}
		target.tag = val
	case "subdir":
		cleanedSub := filepath.ToSlash(filepath.Clean(val))
		if cleanedSub == "." {
			cleanedSub = ""
		}
		if strings.HasPrefix(cleanedSub, "/") || strings.HasPrefix(cleanedSub, "..") {
			return fmt.Errorf("kit/eventcheck: invalid git subdir %q", val)
		}
		target.subdir = cleanedSub
		target.hasSubdir = true
	default:
		return fmt.Errorf("kit/eventcheck: unsupported git baseline parameter %q in %q", key, spec)
	}
	return nil
}

func pickGitWorkDir(headDir, repoPart string) string {
	switch {
	case repoPart == "":
		return headDir
	case repoPart == ".git":
		if _, err := os.Stat(".git"); err == nil {
			absCwd := evalSymlinksOrAbs(".")
			absHead := evalSymlinksOrAbs(headDir)
			if rel, rErr := filepath.Rel(absCwd, absHead); rErr == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				return "."
			}
		}
		return headDir
	case filepath.Base(filepath.Clean(repoPart)) == ".git":
		return filepath.Dir(filepath.Clean(repoPart))
	default:
		return filepath.Clean(repoPart)
	}
}

func validateGitRef(ref string) error {
	if ref == "" {
		return errors.New("empty git ref")
	}
	if strings.HasPrefix(ref, "-") {
		return errors.New("git ref cannot start with '-'")
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return fmt.Errorf("unexpected character %q in git ref", r)
		}
	}
	return nil
}

func loadGitBaseline(headDir string, target *baselineTarget, headSnap *snapshot, mode DiscoveryMode) (*snapshot, error) {
	ctx := context.Background()

	workDir, topLevel, err := resolveGitTopLevel(ctx, target.gitWork)
	if err != nil {
		return nil, err
	}

	treeOID, err := resolveGitTreeOID(ctx, workDir, target)
	if err != nil {
		return nil, err
	}

	prefix := target.subdir
	if !target.hasSubdir && topLevel != "" {
		prefix, err = computeRepoRelPrefix(topLevel, headDir)
		if err != nil {
			return nil, err
		}
	}

	blobs, err := listGitEventBlobs(ctx, workDir, treeOID, prefix, headSnap, mode)
	if err != nil {
		return nil, err
	}

	snap := &snapshot{
		modules:      make(map[string]bool),
		moduleDirs:   make(map[string]string),
		singleEvents: headSnap.singleEvents,
		singleModule: headSnap.singleModule,
	}
	for _, b := range blobs {
		snap.modules[b.module] = true
		if b.eventsDir != "" {
			snap.moduleDirs[b.module] = b.eventsDir
		}
	}
	if len(blobs) == 0 {
		return snap, nil
	}

	vfiles, err := readGitBlobsBatch(ctx, workDir, blobs)
	if err != nil {
		return nil, err
	}
	for i := range vfiles {
		vfiles[i].Dir = canonicalBackendDir(path.Dir(joinBackendDir(prefix, vfiles[i].RelToRoot)))
	}
	fset := token.NewFileSet()
	resolver, err := buildGitResolver(ctx, workDir, treeOID, prefix, fset)
	if err != nil {
		return nil, err
	}
	events, err := analyzeEventFilesWithResolver(vfiles, resolver)
	if err != nil {
		return nil, err
	}
	snap.events = events
	return snap, nil
}

func resolveGitTopLevel(ctx context.Context, gitWork string) (workDir, topLevel string, err error) {
	if !isDirPath(gitWork) {
		return "", "", fmt.Errorf("kit/eventcheck: %q is not inside a git repository", gitWork)
	}
	out, runErr := runGit(ctx, gitWork, nil, "rev-parse", "--show-toplevel")
	if runErr == nil {
		top := strings.TrimSpace(string(out))
		return top, top, nil
	}
	// Handle bare repositories where --show-toplevel is unsupported.
	bareOut, bareErr := runGit(ctx, gitWork, nil, "rev-parse", "--is-bare-repository")
	if bareErr == nil && strings.TrimSpace(string(bareOut)) == "true" {
		return gitWork, "", nil
	}
	return "", "", fmt.Errorf("kit/eventcheck: locate git repository for %q: %w", gitWork, runErr)
}

func resolveGitTreeOID(ctx context.Context, workDir string, target *baselineTarget) (string, error) {
	var exprs []string
	if target.tag != "" {
		exprs = []string{"refs/tags/" + target.tag + "^{tree}", target.tag + "^{tree}"}
	} else {
		exprs = []string{target.ref + "^{tree}"}
	}

	var lastErr error
	for _, expr := range exprs {
		out, err := runGit(ctx, workDir, nil, "rev-parse", "--verify", "--end-of-options", expr)
		if err == nil {
			oid := strings.TrimSpace(string(out))
			if oid != "" {
				return oid, nil
			}
		}
		lastErr = err
	}
	name := target.ref
	if target.tag != "" {
		name = target.tag
	}
	return "", fmt.Errorf("kit/eventcheck: resolve git baseline %q: %w", name, lastErr)
}

func computeRepoRelPrefix(topLevel, headDir string) (string, error) {
	topReal := evalSymlinksOrAbs(topLevel)
	headReal := evalSymlinksOrAbs(headDir)
	rel, err := filepath.Rel(topReal, headReal)
	if err != nil {
		return "", fmt.Errorf("kit/eventcheck: compute relative path from %s to %s: %w", topLevel, headDir, err)
	}
	if rel == "." {
		return "", nil
	}
	slashed := filepath.ToSlash(rel)
	if slashed == ".." || strings.HasPrefix(slashed, "../") {
		return "", fmt.Errorf("kit/eventcheck: target directory %s is outside git repository %s (specify subdir=... to select a baseline path)", headDir, topLevel)
	}
	return strings.Trim(slashed, "/"), nil
}

func evalSymlinksOrAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if realPath, rErr := filepath.EvalSymlinks(abs); rErr == nil {
		return realPath
	}
	return abs
}

type parsedTreeBlob struct {
	sha       string
	relToRoot string
	size      int64
}

type gitInspectTarget struct {
	sha          string
	relPath      string
	modDir       string
	modToScanRel string
	size         int64
	isGoMod      bool
}

func listGitEventBlobs(
	ctx context.Context,
	workDir, treeOID, prefix string,
	headSnap *snapshot,
	mode DiscoveryMode,
) ([]gitBlobEntry, error) {
	args := []string{"ls-tree", "-l", "-r", "-z", treeOID}
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	out, err := runGit(ctx, workDir, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: ls-tree %s: %w", treeOID, err)
	}
	if len(out) == 0 {
		return nil, nil
	}

	records := bytes.Split(out, []byte{0})
	extDirs := collectExtensionTomlDirs(records, prefix)

	if mode != DiscoveryEventmapGen && headSnap.singleEvents {
		return selectSingleDirGitBlobs(records, prefix, extDirs, headSnap)
	}

	allBlobs := parseGitTreeBlobs(records, prefix, extDirs)
	if len(allBlobs) == 0 {
		return nil, nil
	}

	inspectTargets, err := collectGitInspectTargets(ctx, workDir, treeOID, prefix, allBlobs)
	if err != nil {
		return nil, err
	}

	var collector sniffCollector
	if sErr := sniffGitBlobs(ctx, workDir, inspectTargets, &collector); sErr != nil {
		return nil, sErr
	}

	sniffedDirs, err := collector.resolve()
	if err != nil {
		return nil, err
	}
	if mode == DiscoveryEventmapGen {
		return selectBlobsInEventDirs(allBlobs, sniffedDirs)
	}

	domainEventDirs, fallbackDirs := classifyGitEventDirs(allBlobs)
	if primaryDirs := mergeEventRootDirs(sniffedDirs, domainEventDirs); len(primaryDirs) > 0 {
		return selectBlobsInEventDirs(allBlobs, primaryDirs)
	}
	return selectBlobsInEventDirs(allBlobs, normalizeEventRootDirs(fallbackDirs))
}

func selectSingleDirGitBlobs(
	records [][]byte,
	prefix string,
	extDirs map[string]bool,
	headSnap *snapshot,
) ([]gitBlobEntry, error) {
	var entries []gitBlobEntry
	for _, rec := range records {
		b, ok := parseSingleTreeRecord(rec, prefix, extDirs)
		if !ok || !isValidEventSubpath(b.relToRoot) {
			continue
		}
		if err := validateGitEventBlobSize(b.relToRoot, b.size); err != nil {
			return nil, err
		}
		entries = append(entries, gitBlobEntry{
			sha:         b.sha,
			module:      headSnap.singleModule,
			eventsDir:   prefix,
			relToRoot:   b.relToRoot,
			relToEvents: b.relToRoot,
		})
	}
	return entries, nil
}

func validateGitEventBlobSize(relPath string, size int64) error {
	if size < 0 {
		return fmt.Errorf("kit/eventcheck: invalid blob size %d for %s", size, relPath)
	}
	if size > maxGoFileBytes {
		return fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", relPath, maxGoFileBytes)
	}
	return nil
}

func parseGitTreeBlobs(records [][]byte, prefix string, extDirs map[string]bool) []parsedTreeBlob {
	blobs := make([]parsedTreeBlob, 0, len(records))
	for _, rec := range records {
		b, ok := parseSingleTreeRecord(rec, prefix, extDirs)
		if !ok || b.size < 0 {
			continue
		}
		dir := path.Dir(b.relToRoot)
		if dir != "." && hasIgnoredRelDir(dir) {
			continue
		}
		blobs = append(blobs, b)
	}
	return blobs
}

func parseSingleTreeRecord(rec []byte, prefix string, extDirs map[string]bool) (parsedTreeBlob, bool) {
	if len(rec) == 0 {
		return parsedTreeBlob{}, false
	}
	meta, rawPath, hasTab := bytes.Cut(rec, []byte{'\t'})
	if !hasTab {
		return parsedTreeBlob{}, false
	}
	fields := strings.Fields(string(meta))
	if len(fields) < 4 || fields[1] != "blob" || fields[0] == "120000" {
		return parsedTreeBlob{}, false
	}
	size, sizeErr := strconv.ParseInt(fields[3], 10, 64)
	if sizeErr != nil {
		return parsedTreeBlob{}, false
	}
	relToRoot := stripTreePrefix(string(rawPath), prefix)
	if relToRoot == "" || isUnderZedGrammarsCache(relToRoot, extDirs) {
		return parsedTreeBlob{}, false
	}
	return parsedTreeBlob{
		sha:       fields[2],
		relToRoot: relToRoot,
		size:      size,
	}, true
}

func collectGitInspectTargets(
	ctx context.Context,
	workDir, treeOID, prefix string,
	allBlobs []parsedTreeBlob,
) ([]gitInspectTarget, error) {
	var targets []gitInspectTarget
	for _, b := range allBlobs {
		base := path.Base(b.relToRoot)
		if base == "go.mod" {
			if b.size > maxGoModBytes {
				return nil, fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", b.relToRoot, maxGoModBytes)
			}
			modDir := path.Dir(b.relToRoot)
			if modDir == "." {
				modDir = ""
			}
			targets = append(targets, gitInspectTarget{
				sha:     b.sha,
				relPath: b.relToRoot,
				modDir:  modDir,
				size:    b.size,
				isGoMod: true,
			})
			continue
		}
		if isEventGoFileName(base) {
			if b.size > maxGoFileBytes {
				return nil, fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", b.relToRoot, maxGoFileBytes)
			}
			targets = append(targets, gitInspectTarget{
				sha:     b.sha,
				relPath: b.relToRoot,
				size:    b.size,
			})
		}
	}

	ancestors, err := listAncestorGitGoMods(ctx, workDir, treeOID, prefix)
	if err != nil {
		return nil, err
	}
	targets = append(targets, ancestors...)
	return targets, nil
}

func listAncestorGitGoMods(ctx context.Context, workDir, treeOID, prefix string) ([]gitInspectTarget, error) {
	trimmedPrefix := strings.Trim(prefix, "/")
	if trimmedPrefix == "" {
		return nil, nil
	}
	ancestorPaths := []string{"go.mod"}
	parts := strings.Split(trimmedPrefix, "/")
	for i := 1; i < len(parts); i++ {
		ancestorPaths = append(ancestorPaths, strings.Join(parts[:i], "/")+"/go.mod")
	}

	args := append([]string{"ls-tree", "-l", "-z", treeOID, "--"}, ancestorPaths...)
	out, err := runGit(ctx, workDir, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: ls-tree ancestor go.mod files in %s: %w", treeOID, err)
	}
	if len(out) == 0 {
		return nil, nil
	}

	var targets []gitInspectTarget
	for _, rec := range bytes.Split(out, []byte{0}) {
		b, ok := parseSingleTreeRecord(rec, "", nil)
		if !ok || b.size < 0 {
			continue
		}
		if b.size > maxGoModBytes {
			return nil, fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", b.relToRoot, maxGoModBytes)
		}
		modToScan := trimmedPrefix
		if dir := path.Dir(b.relToRoot); dir != "." {
			modToScan = strings.TrimPrefix(trimmedPrefix, dir+"/")
		}
		targets = append(targets, gitInspectTarget{
			sha:          b.sha,
			relPath:      b.relToRoot,
			modToScanRel: modToScan,
			size:         b.size,
			isGoMod:      true,
		})
	}
	return targets, nil
}

func sniffGitBlobs(
	ctx context.Context,
	workDir string,
	targets []gitInspectTarget,
	collector *sniffCollector,
) error {
	if len(targets) == 0 {
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// #nosec G204 -- invokes fixed "git" binary with constant args and validated workDir
	//nolint:gosec // G204: invokes fixed "git" binary with constant args and validated workDir
	cmd := exec.CommandContext(runCtx, "git", "-C", workDir, "cat-file", "--batch")
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("kit/eventcheck: git cat-file stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return fmt.Errorf("kit/eventcheck: git cat-file stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("kit/eventcheck: start git cat-file: %w", err)
	}

	writeErrCh := make(chan error, 1)
	go func() {
		writeErrCh <- writeGitBatchSHAs(stdinPipe, targets)
	}()

	readErr := readSniffedBatchStream(stdoutPipe, targets, collector)
	if readErr != nil {
		// Cancel git and close both pipes so neither the child nor the writer
		// goroutine blocks on a full pipe buffer before cmd.Wait returns.
		cancel()
		_ = stdoutPipe.Close()
		_ = stdinPipe.Close()
	}
	waitErr := cmd.Wait()
	writeErr := <-writeErrCh

	return formatSniffBatchError(ctx, readErr, writeErr, waitErr, stderr.String())
}

func writeGitBatchSHAs(stdin io.WriteCloser, targets []gitInspectTarget) error {
	bw := bufio.NewWriter(stdin)
	for _, t := range targets {
		if _, err := bw.WriteString(t.sha + "\n"); err != nil {
			_ = stdin.Close()
			return err
		}
	}
	flushErr := bw.Flush()
	closeErr := stdin.Close()
	if flushErr != nil {
		return flushErr
	}
	return closeErr
}

func formatSniffBatchError(ctx context.Context, readErr, writeErr, waitErr error, stderrMsg string) error {
	if readErr != nil {
		if ctx.Err() != nil && (errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF)) {
			return fmt.Errorf("kit/eventcheck: git cat-file --batch: %w", ctx.Err())
		}
		return readErr
	}
	if writeErr != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("kit/eventcheck: git cat-file --batch: %w", ctx.Err())
		}
		return fmt.Errorf("kit/eventcheck: write git cat-file batch input: %w", writeErr)
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("kit/eventcheck: git cat-file --batch: %w", ctx.Err())
		}
		if msg := strings.TrimSpace(stderrMsg); msg != "" {
			return fmt.Errorf("kit/eventcheck: git cat-file --batch: %w: %s", waitErr, msg)
		}
		return fmt.Errorf("kit/eventcheck: git cat-file --batch: %w", waitErr)
	}
	return nil
}

func readSniffedBatchStream(r io.Reader, targets []gitInspectTarget, collector *sniffCollector) error {
	br := bufio.NewReader(r)
	for _, t := range targets {
		content, err := readNextBatchBlob(br, t.relPath, t.size)
		if err != nil {
			return err
		}
		if t.isGoMod {
			collector.addGoMod(t.modDir, t.modToScanRel, parseGoModModulePath(content))
			continue
		}
		if err := collector.inspectGoFile(t.relPath, content); err != nil {
			return err
		}
	}
	return nil
}

func readNextBatchBlob(br *bufio.Reader, relPath string, expectedSize int64) ([]byte, error) {
	headerLine, err := br.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: read git blob header for %s: %w", relPath, err)
	}
	parts := strings.Fields(strings.TrimSuffix(headerLine, "\n"))
	if len(parts) != 3 || parts[1] != "blob" {
		return nil, fmt.Errorf("kit/eventcheck: unexpected git object header %q for %s", headerLine, relPath)
	}
	size, sizeErr := strconv.Atoi(parts[2])
	if sizeErr != nil || size < 0 || int64(size) > maxGoFileBytes || (expectedSize >= 0 && int64(size) != expectedSize) {
		return nil, fmt.Errorf("kit/eventcheck: invalid blob size %q for %s", parts[2], relPath)
	}
	content := make([]byte, size)
	if _, readErr := io.ReadFull(br, content); readErr != nil {
		return nil, fmt.Errorf("kit/eventcheck: read git blob %s: %w", relPath, readErr)
	}
	if trail, tErr := br.ReadByte(); tErr != nil || trail != '\n' {
		return nil, fmt.Errorf("kit/eventcheck: malformed git blob framing for %s", relPath)
	}
	return content, nil
}

func selectBlobsInEventDirs(allBlobs []parsedTreeBlob, eventDirs []string) ([]gitBlobEntry, error) {
	var entries []gitBlobEntry
	for _, d := range eventDirs {
		mod := moduleKeyFromEventDir(d)
		for _, b := range allBlobs {
			relToEvents, ok := matchRelUnderEventDir(b.relToRoot, d)
			if !ok || !isValidEventSubpath(relToEvents) {
				continue
			}
			if err := validateGitEventBlobSize(b.relToRoot, b.size); err != nil {
				return nil, err
			}
			entries = append(entries, gitBlobEntry{
				sha:         b.sha,
				module:      mod,
				eventsDir:   d,
				relToRoot:   b.relToRoot,
				relToEvents: relToEvents,
			})
		}
	}
	return entries, nil
}

func matchRelUnderEventDir(relToRoot, eventsDir string) (string, bool) {
	if eventsDir == "." || eventsDir == "" {
		return relToRoot, true
	}
	return strings.CutPrefix(relToRoot, eventsDir+"/")
}

func classifyGitEventDirs(allBlobs []parsedTreeBlob) (domainEventDirs, fallbackDirs []string) {
	seenDirs := make(map[string]bool)
	for _, b := range allBlobs {
		if !isEventGoFileName(path.Base(b.relToRoot)) {
			continue
		}
		dir := path.Dir(b.relToRoot)
		for dir != "." && dir != "" {
			if seenDirs[dir] {
				break
			}
			seenDirs[dir] = true
			switch {
			case isDomainEventsRelDir(dir):
				domainEventDirs = append(domainEventDirs, dir)
			case isPlainEventsRelDir(dir):
				fallbackDirs = append(fallbackDirs, dir)
			}
			dir = path.Dir(dir)
		}
	}
	return domainEventDirs, fallbackDirs
}

func collectExtensionTomlDirs(records [][]byte, prefix string) map[string]bool {
	dirs := make(map[string]bool)
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		_, rawPath, hasTab := bytes.Cut(rec, []byte{'\t'})
		if !hasTab {
			continue
		}
		rel := stripTreePrefix(string(rawPath), prefix)
		if rel == "extension.toml" {
			dirs["."] = true
		} else if trimmed, ok := strings.CutSuffix(rel, "/extension.toml"); ok {
			dirs[trimmed] = true
		}
	}
	return dirs
}

func isUnderZedGrammarsCache(relToRoot string, extDirs map[string]bool) bool {
	if len(extDirs) == 0 {
		return false
	}
	if extDirs["."] && strings.HasPrefix(relToRoot, "grammars/") {
		return true
	}
	for dir := range extDirs {
		if dir != "." && strings.HasPrefix(relToRoot, dir+"/grammars/") {
			return true
		}
	}
	return false
}

func stripTreePrefix(treePath, prefix string) string {
	if prefix == "" {
		return treePath
	}
	pfx := prefix + "/"
	if !strings.HasPrefix(treePath, pfx) {
		return ""
	}
	return strings.TrimPrefix(treePath, pfx)
}

func isIgnoredGitTreeSegment(seg string) bool {
	if seg == "" || strings.HasPrefix(seg, ".") {
		return true
	}
	switch seg {
	case "vendor", "node_modules", "dist", "target", "testdata":
		return true
	default:
		return false
	}
}

func isValidEventSubpath(relToEvents string) bool {
	parts := strings.Split(relToEvents, "/")
	if len(parts) == 0 {
		return false
	}
	for i := 0; i < len(parts)-1; i++ {
		if isIgnoredGitTreeSegment(parts[i]) {
			return false
		}
	}
	return isEventGoFileName(parts[len(parts)-1])
}

func readGitBlobsBatch(ctx context.Context, workDir string, blobs []gitBlobEntry) ([]virtualFile, error) {
	var stdinBuf bytes.Buffer
	for _, b := range blobs {
		stdinBuf.WriteString(b.sha)
		stdinBuf.WriteByte('\n')
	}

	out, err := runGit(ctx, workDir, stdinBuf.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: git cat-file --batch: %w", err)
	}

	r := bufio.NewReader(bytes.NewReader(out))
	vfiles := make([]virtualFile, 0, len(blobs))
	for _, b := range blobs {
		headerLine, lineErr := r.ReadString('\n')
		if lineErr != nil {
			return nil, fmt.Errorf("kit/eventcheck: read git blob header for %s: %w", b.relToRoot, lineErr)
		}
		header := strings.TrimSuffix(headerLine, "\n")
		parts := strings.Fields(header)
		if len(parts) != 3 || parts[1] != "blob" {
			return nil, fmt.Errorf("kit/eventcheck: unexpected git object header %q for %s", header, b.relToRoot)
		}
		size, sizeErr := strconv.Atoi(parts[2])
		if sizeErr != nil || size < 0 || size > maxGoFileBytes {
			return nil, fmt.Errorf("kit/eventcheck: invalid blob size %q for %s", parts[2], b.relToRoot)
		}
		content := make([]byte, size)
		if _, readErr := io.ReadFull(r, content); readErr != nil {
			return nil, fmt.Errorf("kit/eventcheck: read git blob %s: %w", b.relToRoot, readErr)
		}
		if trail, tErr := r.ReadByte(); tErr != nil || trail != '\n' {
			return nil, fmt.Errorf("kit/eventcheck: malformed git blob framing for %s", b.relToRoot)
		}
		vfiles = append(vfiles, virtualFile{
			Module:      b.module,
			RelToRoot:   b.relToRoot,
			RelToEvents: b.relToEvents,
			Content:     content,
		})
	}
	return vfiles, nil
}

func runGit(ctx context.Context, workDir string, stdinData []byte, args ...string) ([]byte, error) {
	fullArgs := make([]string, 0, len(args)+2)
	fullArgs = append(fullArgs, "-C", workDir)
	fullArgs = append(fullArgs, args...)
	// #nosec G204 -- invokes fixed "git" binary with validated args and no shell
	//nolint:gosec // G204: invokes fixed "git" binary with validated args and no shell
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	if stdinData != nil {
		cmd.Stdin = bytes.NewReader(stdinData)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s", err, msg)
	}
	return stdout.Bytes(), nil
}
