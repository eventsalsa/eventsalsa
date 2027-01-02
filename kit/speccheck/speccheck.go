package speccheck

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxSpecBytes = 4 << 20 // 4 MiB

type specFile struct {
	rel  string // slash-separated relative to specsRoot
	ext  string // ".choreo" or ".md"
	disp string // slash-separated path relative to Check root (or clean abs)
}

type mdDoc struct {
	file specFile
	scan mdScanResult
}

// Check validates specs/ directories under opts.Dir (or opts.Specs) according to opts.Level.
func Check(opts Options) ([]Violation, error) {
	level, err := ParseLevel(string(opts.Level))
	if err != nil {
		return nil, err
	}

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		dir = "."
	}
	cleanDir := filepath.Clean(dir)

	roots, explicit, err := resolveSpecsRoots(cleanDir, strings.TrimSpace(opts.Specs))
	if err != nil {
		return nil, err
	}
	if len(roots) == 0 {
		return []Violation{}, nil
	}

	violations := []Violation{}
	for _, root := range roots {
		vs, rootErr := checkSpecsRoot(cleanDir, root, explicit, level)
		if rootErr != nil {
			return nil, rootErr
		}
		violations = append(violations, vs...)
	}

	sort.Slice(violations, func(i, j int) bool {
		if violations[i].File != violations[j].File {
			return violations[i].File < violations[j].File
		}
		if violations[i].Line != violations[j].Line {
			return violations[i].Line < violations[j].Line
		}
		if violations[i].Code != violations[j].Code {
			return violations[i].Code < violations[j].Code
		}
		return violations[i].Message < violations[j].Message
	})
	return violations, nil
}

func resolveSpecsRoots(baseDir, explicitSpecs string) (roots []string, explicit bool, err error) {
	if explicitSpecs != "" {
		target := explicitSpecs
		if !filepath.IsAbs(target) {
			target = filepath.Join(baseDir, explicitSpecs)
		}
		clean := filepath.Clean(target)
		info, statErr := os.Stat(clean)
		if statErr != nil {
			return nil, true, fmt.Errorf("kit/speccheck: stat specs %s: %w", clean, statErr)
		}
		if !info.IsDir() {
			return nil, true, fmt.Errorf("kit/speccheck: specs path %s is not a directory", clean)
		}
		return []string{clean}, true, nil
	}

	walkErr := filepath.WalkDir(baseDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if !d.IsDir() {
			return nil
		}
		if p != baseDir && shouldSkipWalkDir(p, d.Name()) {
			return filepath.SkipDir
		}
		if d.Name() == "specs" {
			roots = append(roots, p)
			return filepath.SkipDir
		}
		return nil
	})
	if walkErr != nil {
		return nil, false, fmt.Errorf("kit/speccheck: discover specs under %s: %w", baseDir, walkErr)
	}
	sort.Strings(roots)
	return roots, false, nil
}

func shouldSkipWalkDir(dirPath, name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "vendor", "node_modules", "dist", "target", "testdata":
		return true
	}
	if _, err := os.Stat(filepath.Join(dirPath, ".git")); err == nil {
		return true
	}
	return false
}

func checkSpecsRoot(baseDir, specsRoot string, explicit bool, level Level) ([]Violation, error) {
	rootFS, err := os.OpenRoot(specsRoot)
	if err != nil {
		return nil, fmt.Errorf("kit/speccheck: open specs root %s: %w", specsRoot, err)
	}
	defer func() {
		_ = rootFS.Close()
	}()

	files, err := collectSpecFiles(baseDir, specsRoot)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		if explicit {
			return nil, fmt.Errorf("kit/speccheck: no .choreo or .md files found under %s", displayPath(baseDir, specsRoot))
		}
		return nil, nil
	}

	var (
		choreoFiles []specFile
		mdFiles     []specFile
		fileSet     = make(map[string]bool, len(files))
	)
	for _, f := range files {
		fileSet[normalizeSpecExt(f.rel)] = true
		switch f.ext {
		case ".choreo":
			choreoFiles = append(choreoFiles, f)
		case ".md":
			mdFiles = append(mdFiles, f)
		}
	}

	var violations []Violation
	violations = append(violations, validatePathAllowlists(choreoFiles, mdFiles, level)...)

	mdDocs, mdViolations, err := validateMarkdownFiles(rootFS, mdFiles, level)
	if err != nil {
		return nil, err
	}
	violations = append(violations, mdViolations...)

	if level == LevelStrict {
		strictViolations, parseErr := validateStrictBundle(rootFS, baseDir, specsRoot, files, fileSet, choreoFiles, mdDocs)
		if parseErr != nil {
			return nil, parseErr
		}
		violations = append(violations, strictViolations...)
	}
	return violations, nil
}

func collectSpecFiles(baseDir, specsRoot string) ([]specFile, error) {
	var files []specFile
	walkErr := filepath.WalkDir(specsRoot, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		name := d.Name()
		if p != specsRoot && (strings.HasPrefix(name, ".") || isPassThroughSpecDir(specsRoot, p, d)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".choreo" && ext != ".md" {
			return nil
		}
		rel, err := filepath.Rel(specsRoot, p)
		if err != nil {
			return err
		}
		files = append(files, specFile{
			rel:  filepath.ToSlash(rel),
			ext:  ext,
			disp: displayPath(baseDir, p),
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("kit/speccheck: walk %s: %w", specsRoot, walkErr)
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].rel < files[j].rel
	})
	return files, nil
}

// isPassThroughSpecDir reports whether p is a top-level underscore-prefixed
// non-BC spec namespace directly under specsRoot (for example specs/_<name>/).
// Bare "_" is excluded so it remains validated as an invalid path.
func isPassThroughSpecDir(specsRoot, p string, d fs.DirEntry) bool {
	name := d.Name()
	return d.IsDir() && filepath.Dir(p) == specsRoot && strings.HasPrefix(name, "_") && len(name) > 1
}

func displayPath(baseDir, target string) string {
	if rel, err := filepath.Rel(baseDir, target); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(target)
}

func validatePathAllowlists(choreoFiles, mdFiles []specFile, level Level) []Violation {
	var violations []Violation
	for _, f := range mdFiles {
		if !isAllowedMarkdownRel(f.rel) {
			violations = append(violations, Violation{
				Code:    CodeDisallowedPath,
				Rule:    "disallowed-spec-path",
				File:    f.disp,
				Message: fmt.Sprintf("Markdown spec %q is outside the specs/ allowlist (expected specs/infra.md, specs/<ctx>/domain.md, specs/<ctx>/infra.md, linked specs/<ctx>/<capability>.md, or specs/journeys/<journey>.md)", f.rel),
			})
		}
	}
	if level == LevelStrict {
		for _, f := range choreoFiles {
			if !isAllowedChoreoRel(f.rel) {
				violations = append(violations, Violation{
					Code:    CodeDisallowedPath,
					Rule:    "disallowed-spec-path",
					File:    f.disp,
					Message: fmt.Sprintf(".choreo spec %q is outside the strict specs/ layout (expected <ctx>/<ctx>.choreo, <ctx>/<capability>.choreo, <ctx>/scenarios/<flow>.choreo, or journeys/<journey>.choreo)", f.rel),
				})
			}
		}
	}
	return violations
}

func normalizeSpecExt(rel string) string {
	ext := filepath.Ext(rel)
	return rel[:len(rel)-len(ext)] + strings.ToLower(ext)
}

func isAllowedMarkdownRel(rel string) bool {
	parts := strings.Split(normalizeSpecExt(rel), "/")
	switch len(parts) {
	case 1:
		return parts[0] == "infra.md"
	case 2:
		return parts[0] != "scenarios" && !strings.HasPrefix(parts[0], "_") && strings.HasSuffix(parts[1], ".md")
	default:
		return false
	}
}

func isAllowedChoreoRel(rel string) bool {
	parts := strings.Split(normalizeSpecExt(rel), "/")
	switch len(parts) {
	case 2:
		return parts[0] != "scenarios" && !strings.HasPrefix(parts[0], "_") && strings.HasSuffix(parts[1], ".choreo")
	case 3:
		return parts[0] != "journeys" && parts[0] != "scenarios" &&
			!strings.HasPrefix(parts[0], "_") &&
			parts[1] == "scenarios" && strings.HasSuffix(parts[2], ".choreo")
	default:
		return false
	}
}

func validateMarkdownFiles(rootFS *os.Root, mdFiles []specFile, level Level) (map[string]mdDoc, []Violation, error) {
	docs := make(map[string]mdDoc, len(mdFiles))
	var violations []Violation

	for _, f := range mdFiles {
		raw, err := readSpecFile(rootFS, f)
		if err != nil {
			return nil, nil, err
		}
		scan := scanMarkdown(raw)
		docs[f.rel] = mdDoc{file: f, scan: scan}

		if level == LevelStrict {
			for _, line := range scan.openDecisionLines {
				violations = append(violations, Violation{
					Code:    CodeOpenDecisions,
					Rule:    "open-decisions-present",
					File:    f.disp,
					Line:    line,
					Message: "committed specs/*.md must not contain an Open Decisions section",
				})
			}
			for _, h := range scan.nonLivingHeadings {
				violations = append(violations, Violation{
					Code:    CodeNonLivingHeading,
					Rule:    "non-living-spec-heading",
					File:    f.disp,
					Line:    h.line,
					Message: fmt.Sprintf("committed specs/*.md must stay present-state-only (disallowed heading %q)", h.text),
				})
			}
		}
		for _, lnk := range scan.links {
			if lnk.invalidReason != "" {
				violations = append(violations, Violation{
					Code:    CodeBrokenOrOrphan,
					Rule:    "broken-or-orphan-markdown",
					File:    f.disp,
					Line:    lnk.line,
					Message: lnk.invalidReason,
				})
				continue
			}
			if _, diag := resolveRelativeLink(rootFS, f.rel, lnk.target); diag != "" {
				violations = append(violations, Violation{
					Code:    CodeBrokenOrOrphan,
					Rule:    "broken-or-orphan-markdown",
					File:    f.disp,
					Line:    lnk.line,
					Message: diag,
				})
			}
		}
	}
	return docs, violations, nil
}

func validateStrictBundle(
	rootFS *os.Root,
	baseDir, specsRoot string,
	files []specFile,
	fileSet map[string]bool,
	choreoFiles []specFile,
	mdDocs map[string]mdDoc,
) ([]Violation, error) {
	violations := validateMarkdownLinksClosure(rootFS, files, fileSet, mdDocs)

	declaredCtxs, declViolations, err := collectChoreoContextDecls(rootFS, choreoFiles)
	if err != nil {
		return nil, err
	}
	violations = append(violations, declViolations...)
	violations = append(violations, checkDeclaredContextCompleteness(declaredCtxs, fileSet)...)
	violations = append(violations, checkStaleContextDirs(baseDir, specsRoot, files, declaredCtxs)...)
	return violations, nil
}

func collectChoreoContextDecls(rootFS *os.Root, choreoFiles []specFile) (map[string]specFile, []Violation, error) {
	declaredCtxs := make(map[string]specFile)
	var violations []Violation

	for _, cf := range choreoFiles {
		raw, err := readSpecFile(rootFS, cf)
		if err != nil {
			return nil, nil, err
		}
		for _, d := range scanTopLevelDecls(raw) {
			if d.kind != "context" {
				continue
			}
			if _, seen := declaredCtxs[d.name]; !seen {
				declaredCtxs[d.name] = cf
			}
			if !isContextDeclAllowedInRel(cf.rel, d.name) {
				violations = append(violations, Violation{
					Code:    CodeContextMismatch,
					Rule:    "context-spec-mismatch",
					File:    cf.disp,
					Context: d.name,
					Line:    d.line,
					Message: fmt.Sprintf("context %q must be declared under specs/%s/ (not %s)", d.name, d.name, cf.rel),
				})
			}
		}
	}
	return declaredCtxs, violations, nil
}

func checkDeclaredContextCompleteness(declaredCtxs map[string]specFile, fileSet map[string]bool) []Violation {
	ctxNames := make([]string, 0, len(declaredCtxs))
	for name := range declaredCtxs {
		ctxNames = append(ctxNames, name)
	}
	sort.Strings(ctxNames)

	var violations []Violation
	for _, ctx := range ctxNames {
		declFile := declaredCtxs[ctx]
		choreoRel := ctx + "/" + ctx + ".choreo"
		if !fileSet[choreoRel] {
			violations = append(violations, Violation{
				Code:    CodeContextMismatch,
				Rule:    "context-spec-mismatch",
				File:    declFile.disp,
				Context: ctx,
				Message: fmt.Sprintf("declared context %q requires specs/%s", ctx, choreoRel),
			})
		}
		domainRel := ctx + "/domain.md"
		if !fileSet[domainRel] {
			violations = append(violations, Violation{
				Code:    CodeContextMismatch,
				Rule:    "context-spec-mismatch",
				File:    declFile.disp,
				Context: ctx,
				Message: fmt.Sprintf("declared context %q requires specs/%s", ctx, domainRel),
			})
		}
	}
	return violations
}

func checkStaleContextDirs(baseDir, specsRoot string, files []specFile, declaredCtxs map[string]specFile) []Violation {
	var violations []Violation
	for _, dir := range collectDiskContextDirs(files) {
		if _, ok := declaredCtxs[dir]; ok {
			continue
		}
		staleDir := filepath.Join(specsRoot, dir)
		violations = append(violations, Violation{
			Code:    CodeContextMismatch,
			Rule:    "context-spec-mismatch",
			File:    displayPath(baseDir, staleDir),
			Context: dir,
			Message: fmt.Sprintf("directory %s/ has no matching context %q declaration in .choreo", displayPath(baseDir, staleDir), dir),
		})
	}
	return violations
}

func validateMarkdownLinksClosure(
	rootFS *os.Root,
	files []specFile,
	fileSet map[string]bool,
	mdDocs map[string]mdDoc,
) []Violation {
	linkedFromDomain := collectDomainMarkdownLinks(rootFS, mdDocs)
	var violations []Violation

	for _, f := range files {
		if v, ok := checkMarkdownOrphan(f, fileSet, linkedFromDomain); ok {
			violations = append(violations, v)
		}
	}
	return violations
}

func collectDomainMarkdownLinks(rootFS *os.Root, mdDocs map[string]mdDoc) map[string]map[string]bool {
	linkedFromDomain := make(map[string]map[string]bool)
	for rel, doc := range mdDocs {
		parts := strings.Split(rel, "/")
		if len(parts) != 2 || parts[0] == "journeys" || normalizeSpecExt(parts[1]) != "domain.md" {
			continue
		}
		linked := make(map[string]bool)
		for _, lnk := range doc.scan.links {
			if lnk.invalidReason != "" {
				continue
			}
			targetRel, diag := resolveRelativeLink(rootFS, doc.file.rel, lnk.target)
			if diag != "" {
				continue
			}
			linked[targetRel] = true
		}
		linkedFromDomain[parts[0]] = linked
	}
	return linkedFromDomain
}

func checkMarkdownOrphan(f specFile, fileSet map[string]bool, linkedFromDomain map[string]map[string]bool) (Violation, bool) {
	if f.ext != ".md" {
		return Violation{}, false
	}
	parts := strings.Split(f.rel, "/")
	if len(parts) != 2 {
		return Violation{}, false
	}
	if parts[0] == "journeys" {
		choreoPair := "journeys/" + strings.TrimSuffix(normalizeSpecExt(parts[1]), ".md") + ".choreo"
		if !fileSet[choreoPair] {
			return Violation{
				Code:    CodeBrokenOrOrphan,
				Rule:    "broken-or-orphan-markdown",
				File:    f.disp,
				Message: fmt.Sprintf("journey note %q requires matching specs/%s", f.rel, choreoPair),
			}, true
		}
		return Violation{}, false
	}
	ctx, fileName := parts[0], parts[1]
	fileNameNorm := normalizeSpecExt(fileName)
	if ctx == "scenarios" || fileNameNorm == "domain.md" || fileNameNorm == "infra.md" {
		return Violation{}, false
	}
	domainRel := ctx + "/domain.md"
	if !fileSet[domainRel] || linkedFromDomain[ctx][f.rel] {
		return Violation{}, false
	}
	return Violation{
		Code:    CodeBrokenOrOrphan,
		Rule:    "broken-or-orphan-markdown",
		File:    f.disp,
		Context: ctx,
		Message: fmt.Sprintf("capability split %q must be linked from specs/%s", f.rel, domainRel),
	}, true
}

func collectDiskContextDirs(files []specFile) []string {
	seen := make(map[string]bool)
	for _, f := range files {
		parts := strings.Split(f.rel, "/")
		if len(parts) < 2 {
			continue
		}
		if parts[0] == "journeys" || parts[0] == "scenarios" {
			continue
		}
		seen[parts[0]] = true
	}
	dirs := make([]string, 0, len(seen))
	for d := range seen {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs
}

// readSpecFile opens and reads f strictly within rootFS, enforcing maxSpecBytes
// against both the opened file metadata and the actual bytes read.
func readSpecFile(rootFS *os.Root, f specFile) ([]byte, error) {
	file, err := rootFS.Open(filepath.FromSlash(f.rel))
	if err != nil {
		return nil, fmt.Errorf("kit/speccheck: open %s: %w", f.disp, err)
	}
	defer func() {
		_ = file.Close()
	}()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("kit/speccheck: stat %s: %w", f.disp, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("kit/speccheck: %s is a directory", f.disp)
	}
	if info.Size() > maxSpecBytes {
		return nil, fmt.Errorf("kit/speccheck: %s exceeds maximum allowed size (%d bytes)", f.disp, maxSpecBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxSpecBytes+1))
	if err != nil {
		return nil, fmt.Errorf("kit/speccheck: read %s: %w", f.disp, err)
	}
	if int64(len(raw)) > maxSpecBytes {
		return nil, fmt.Errorf("kit/speccheck: %s exceeds maximum allowed size (%d bytes)", f.disp, maxSpecBytes)
	}
	return raw, nil
}
