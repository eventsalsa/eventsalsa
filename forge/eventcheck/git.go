package eventcheck

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	dir          string
	gitWork      string
	ref          string
	tag          string
	subdir       string
	kind         baselineKind
	explicitRepo bool
}

type gitBlobEntry struct {
	sha         string
	module      string
	relToRoot   string
	relToEvents string
}

func loadBaseline(headDir, against string, headSnap *snapshot) (*snapshot, error) {
	target, err := resolveBaselineTarget(headDir, against)
	if err != nil {
		return nil, err
	}
	if target.kind == baselineFS {
		return discoverDirWithSingleModule(target.dir, headSnap.singleModule)
	}
	return loadGitBaseline(headDir, &target, headSnap)
}

func resolveBaselineTarget(headDir, against string) (baselineTarget, error) {
	trimmed := strings.TrimSpace(against)
	if strings.Contains(trimmed, "#") {
		return parseGitFragmentTarget(headDir, trimmed)
	}
	cleaned := filepath.Clean(trimmed)
	if isDirPath(cleaned) {
		if filepath.Base(cleaned) == ".git" {
			return baselineTarget{}, fmt.Errorf("forge/eventcheck: git baseline %q requires #branch=<name> or #ref=<ref>", against)
		}
		return baselineTarget{
			kind: baselineFS,
			dir:  cleaned,
		}, nil
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") {
		return baselineTarget{}, fmt.Errorf("forge/eventcheck: baseline directory %q does not exist", trimmed)
	}
	if err := validateGitRef(trimmed); err != nil {
		return baselineTarget{}, fmt.Errorf("forge/eventcheck: invalid baseline %q: %w", against, err)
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
			return baselineTarget{}, fmt.Errorf("forge/eventcheck: invalid git baseline parameter %q in %q", kv, spec)
		}
		if err := applyGitFragParam(&target, strings.TrimSpace(k), strings.TrimSpace(v), spec); err != nil {
			return baselineTarget{}, err
		}
	}

	if target.ref == "" && target.tag == "" {
		return baselineTarget{}, fmt.Errorf("forge/eventcheck: git baseline %q must specify branch, ref, or tag", spec)
	}

	repoClean := strings.TrimSpace(repoPart)
	target.gitWork = pickGitWorkDir(headDir, repoClean)
	target.explicitRepo = repoClean != "" && repoClean != ".git"
	return target, nil
}

func applyGitFragParam(target *baselineTarget, key, val, spec string) error {
	switch key {
	case "branch", "ref":
		if err := validateGitRef(val); err != nil {
			return fmt.Errorf("forge/eventcheck: invalid git %s %q: %w", key, val, err)
		}
		target.ref = val
	case "tag":
		if err := validateGitRef(val); err != nil {
			return fmt.Errorf("forge/eventcheck: invalid git tag %q: %w", val, err)
		}
		target.tag = val
	case "subdir":
		cleanedSub := filepath.ToSlash(filepath.Clean(val))
		if cleanedSub == "." {
			cleanedSub = ""
		}
		if strings.HasPrefix(cleanedSub, "/") || strings.HasPrefix(cleanedSub, "..") {
			return fmt.Errorf("forge/eventcheck: invalid git subdir %q", val)
		}
		target.subdir = cleanedSub
	default:
		return fmt.Errorf("forge/eventcheck: unsupported git baseline parameter %q in %q", key, spec)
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

func loadGitBaseline(headDir string, target *baselineTarget, headSnap *snapshot) (*snapshot, error) {
	ctx := context.Background()

	workDir, topLevel, err := resolveGitTopLevel(ctx, target.gitWork, headDir, target.explicitRepo)
	if err != nil {
		return nil, err
	}

	treeOID, err := resolveGitTreeOID(ctx, workDir, target)
	if err != nil {
		return nil, err
	}

	prefix := target.subdir
	if prefix == "" && topLevel != "" {
		prefix = computeRepoRelPrefix(topLevel, headDir)
	}

	blobs, err := listGitEventBlobs(ctx, workDir, treeOID, prefix, headSnap)
	if err != nil {
		return nil, err
	}

	snap := &snapshot{
		modules:      make(map[string]bool),
		singleEvents: headSnap.singleEvents,
		singleModule: headSnap.singleModule,
	}
	for _, b := range blobs {
		snap.modules[b.module] = true
	}
	if len(blobs) == 0 {
		return snap, nil
	}

	vfiles, err := readGitBlobsBatch(ctx, workDir, blobs)
	if err != nil {
		return nil, err
	}
	events, err := analyzeEventFiles(vfiles)
	if err != nil {
		return nil, err
	}
	snap.events = events
	return snap, nil
}

func resolveGitTopLevel(ctx context.Context, gitWork, fallbackHead string, explicitRepo bool) (workDir, topLevel string, err error) {
	candidates := []string{gitWork}
	if !explicitRepo {
		if gitWork != fallbackHead && fallbackHead != "" {
			candidates = append(candidates, fallbackHead)
		}
		if gitWork != "." {
			candidates = append(candidates, ".")
		}
	}

	var lastErr error
	for _, cand := range candidates {
		if !isDirPath(cand) {
			continue
		}
		out, runErr := runGit(ctx, cand, nil, "rev-parse", "--show-toplevel")
		if runErr == nil {
			top := strings.TrimSpace(string(out))
			return top, top, nil
		}
		// Handle bare repositories where --show-toplevel is unsupported.
		bareOut, bareErr := runGit(ctx, cand, nil, "rev-parse", "--is-bare-repository")
		if bareErr == nil && strings.TrimSpace(string(bareOut)) == "true" {
			return cand, "", nil
		}
		lastErr = runErr
	}
	if lastErr != nil {
		return "", "", fmt.Errorf("forge/eventcheck: locate git repository for %q: %w", gitWork, lastErr)
	}
	return "", "", fmt.Errorf("forge/eventcheck: %q is not inside a git repository", gitWork)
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
	return "", fmt.Errorf("forge/eventcheck: resolve git baseline %q: %w", name, lastErr)
}

func computeRepoRelPrefix(topLevel, headDir string) string {
	topReal := evalSymlinksOrAbs(topLevel)
	headReal := evalSymlinksOrAbs(headDir)
	rel, err := filepath.Rel(topReal, headReal)
	if err != nil {
		return ""
	}
	if rel == "." {
		return ""
	}
	slashed := filepath.ToSlash(rel)
	if slashed == ".." || strings.HasPrefix(slashed, "../") {
		return ""
	}
	return strings.Trim(slashed, "/")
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

func listGitEventBlobs(
	ctx context.Context,
	workDir, treeOID, prefix string,
	headSnap *snapshot,
) ([]gitBlobEntry, error) {
	args := []string{"ls-tree", "-r", "-z", treeOID}
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	out, err := runGit(ctx, workDir, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("forge/eventcheck: ls-tree %s: %w", treeOID, err)
	}
	if len(out) == 0 {
		return nil, nil
	}

	records := bytes.Split(out, []byte{0})
	extDirs := collectExtensionTomlDirs(records, prefix)

	var entries []gitBlobEntry
	for _, rec := range records {
		entry, ok := classifyGitTreeRecord(rec, prefix, extDirs, headSnap)
		if ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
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

func classifyGitTreeRecord(
	rec []byte,
	prefix string,
	extDirs map[string]bool,
	headSnap *snapshot,
) (entry gitBlobEntry, ok bool) {
	if len(rec) == 0 {
		return gitBlobEntry{}, false
	}
	meta, rawPath, hasTab := bytes.Cut(rec, []byte{'\t'})
	if !hasTab {
		return gitBlobEntry{}, false
	}
	fields := strings.Fields(string(meta))
	if len(fields) < 3 || fields[1] != "blob" {
		return gitBlobEntry{}, false
	}
	relToRoot := stripTreePrefix(string(rawPath), prefix)
	if relToRoot == "" || isUnderZedGrammarsCache(relToRoot, extDirs) {
		return gitBlobEntry{}, false
	}
	sha := fields[2]
	if headSnap.singleEvents {
		if !isValidEventSubpath(relToRoot) {
			return gitBlobEntry{}, false
		}
		return gitBlobEntry{
			sha:         sha,
			module:      headSnap.singleModule,
			relToRoot:   relToRoot,
			relToEvents: relToRoot,
		}, true
	}
	if mod, relToEvents, matched := matchRepoDomainEventsPath(relToRoot); matched {
		return gitBlobEntry{
			sha:         sha,
			module:      mod,
			relToRoot:   relToRoot,
			relToEvents: relToEvents,
		}, true
	}
	return gitBlobEntry{}, false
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

func matchRepoDomainEventsPath(rel string) (mod, relToEvents string, ok bool) {
	parts := strings.Split(rel, "/")
	for i := 0; i+2 < len(parts); i++ {
		if isIgnoredGitTreeSegment(parts[i]) {
			return "", "", false
		}
		if parts[i] == "domain" && parts[i+1] == "events" {
			relToEvents = strings.Join(parts[i+2:], "/")
			if !isValidEventSubpath(relToEvents) {
				return "", "", false
			}
			mod = moduleKeyFromPrefix(strings.Join(parts[:i], "/"))
			return mod, relToEvents, true
		}
	}
	return "", "", false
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
		if strings.HasPrefix(parts[i], ".") || parts[i] == "testdata" {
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
		return nil, fmt.Errorf("forge/eventcheck: git cat-file --batch: %w", err)
	}

	r := bufio.NewReader(bytes.NewReader(out))
	vfiles := make([]virtualFile, 0, len(blobs))
	for _, b := range blobs {
		headerLine, lineErr := r.ReadString('\n')
		if lineErr != nil {
			return nil, fmt.Errorf("forge/eventcheck: read git blob header for %s: %w", b.relToRoot, lineErr)
		}
		header := strings.TrimSuffix(headerLine, "\n")
		parts := strings.Fields(header)
		if len(parts) != 3 || parts[1] != "blob" {
			return nil, fmt.Errorf("forge/eventcheck: unexpected git object header %q for %s", header, b.relToRoot)
		}
		size, sizeErr := strconv.Atoi(parts[2])
		if sizeErr != nil || size < 0 || size > maxGoFileBytes {
			return nil, fmt.Errorf("forge/eventcheck: invalid blob size %q for %s", parts[2], b.relToRoot)
		}
		content := make([]byte, size)
		if _, readErr := io.ReadFull(r, content); readErr != nil {
			return nil, fmt.Errorf("forge/eventcheck: read git blob %s: %w", b.relToRoot, readErr)
		}
		if trail, tErr := r.ReadByte(); tErr != nil || trail != '\n' {
			return nil, fmt.Errorf("forge/eventcheck: malformed git blob framing for %s", b.relToRoot)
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
