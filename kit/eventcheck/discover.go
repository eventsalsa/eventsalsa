package eventcheck

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	maxGoFileBytes   = 4 << 20 // 4 MiB
	maxTypeDepth     = 16
	defaultEventVer  = 1
	tagOptionOmit    = "omitempty"
	tagOptionZero    = "omitzero"
	tagOptionString  = "string"
	emptyInterfaceGo = "interface{}"
)

var (
	versionDirRegexp   = regexp.MustCompile(`(?:^|/)v(\d+)(?:/|$)`)
	majorVerPathRegexp = regexp.MustCompile(`^v\d+$`)
)

type snapshot struct {
	modules         map[string]bool
	moduleDirs      map[string]string
	eventmapConfigs map[string]*eventmapRootConfig
	dirSignals      map[string]contextSignal
	singleModule    string
	events          []EventInfo
	singleEvents    bool
}

type virtualFile struct {
	Module      string
	RelToRoot   string
	RelToEvents string
	Content     []byte
}

type localTypeDef struct {
	expr       ast.Expr
	imports    map[string]string
	typeParams []string
}

type localStructDef struct {
	st         *ast.StructType
	imports    map[string]string
	name       string
	relFile    string
	typeParams []string
}

type parsedJSONTag struct {
	wireKey         string
	omitEmpty       bool
	omitZero        bool
	jsonString      bool
	hasExplicitName bool
	skip            bool
}

type fieldCandidate struct {
	info   FieldInfo
	depth  int
	tagged bool
	order  int
}

type parsedGoFile struct {
	astFile *ast.File
	imports map[string]string
	vf      virtualFile
}

func discoverDir(dir string, mode DiscoveryMode) (*snapshot, error) {
	return discoverDirWithSingleModule(dir, "", mode)
}

func discoverDirWithSingleModule(dir, overrideSingleMod string, mode DiscoveryMode) (*snapshot, error) {
	clean := filepath.Clean(dir)
	info, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: stat %s: %w", clean, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("kit/eventcheck: %s is not a directory", clean)
	}

	layout, err := detectLayoutAndEventDirsDetailed(clean, mode)
	if err != nil {
		return nil, err
	}
	inferredMod := layout.inferredModule
	if !layout.isServiceRoot && overrideSingleMod != "" && inferredMod == "" {
		inferredMod = overrideSingleMod
	}

	snap := &snapshot{
		modules:         make(map[string]bool),
		moduleDirs:      make(map[string]string),
		eventmapConfigs: layout.eventmapConfigs,
		dirSignals:      layout.dirSignals,
		singleEvents:    !layout.isServiceRoot,
		singleModule:    inferredMod,
	}

	var vfiles []virtualFile
	if layout.isServiceRoot {
		vfiles, err = collectDiscoveredEventDirs(clean, layout.eventRelDirs, snap)
	} else {
		snap.modules[inferredMod] = true
		snap.moduleDirs[inferredMod] = filepath.ToSlash(clean)
		vfiles, err = collectSingleEventsDirFiles(clean, clean, inferredMod, "")
	}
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

type dirScanResult struct {
	domainEventDirs []string
	fallbackDirs    []string
	collector       sniffCollector
	hasLocalGoMod   bool
	hasGoWork       bool
	hasChoreo       bool
}

type layoutScanResult struct {
	eventmapConfigs map[string]*eventmapRootConfig
	dirSignals      map[string]contextSignal
	inferredModule  string
	eventRelDirs    []string
	isServiceRoot   bool
}

func detectLayoutAndEventDirsDetailed(root string, mode DiscoveryMode) (layoutScanResult, error) {
	scan, err := scanRootDirectory(root, mode)
	if err != nil {
		return layoutScanResult{}, err
	}

	if pErr := collectParentGoMods(root, &scan.collector); pErr != nil {
		return layoutScanResult{}, pErr
	}

	sniffedDirs, eventmapConfigs, err := scan.collector.resolveDetailed()
	if err != nil {
		return layoutScanResult{}, err
	}
	if mode == DiscoveryEventmapGen {
		return layoutScanResult{
			isServiceRoot:   true,
			eventRelDirs:    sniffedDirs,
			eventmapConfigs: eventmapConfigs,
			dirSignals:      scan.collector.dirSignals,
		}, nil
	}

	if primaryDirs := mergeEventRootDirs(sniffedDirs, scan.domainEventDirs); len(primaryDirs) > 0 {
		return layoutScanResult{
			isServiceRoot:   true,
			eventRelDirs:    primaryDirs,
			eventmapConfigs: eventmapConfigs,
			dirSignals:      scan.collector.dirSignals,
		}, nil
	}

	if len(scan.fallbackDirs) > 0 {
		return layoutScanResult{
			isServiceRoot:   true,
			eventRelDirs:    normalizeEventRootDirs(scan.fallbackDirs),
			eventmapConfigs: eventmapConfigs,
			dirSignals:      scan.collector.dirSignals,
		}, nil
	}

	hasRepoMarkers := scan.hasLocalGoMod ||
		scan.hasGoWork ||
		scan.hasChoreo ||
		isDirPath(filepath.Join(root, "internal")) ||
		isDirPath(filepath.Join(root, "specs"))
	if hasRepoMarkers {
		return layoutScanResult{
			isServiceRoot:   true,
			eventmapConfigs: eventmapConfigs,
			dirSignals:      scan.collector.dirSignals,
		}, nil
	}

	return layoutScanResult{
		inferredModule: inferModuleFromSingleEventsPath(root),
	}, nil
}

func scanRootDirectory(root string, mode DiscoveryMode) (*dirScanResult, error) {
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: open root %s: %w", root, err)
	}
	defer func() {
		_ = rootFS.Close()
	}()

	res := &dirScanResult{}
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return visitScanDir(p, d.Name(), root, mode, res)
		}
		return visitScanFile(p, d.Name(), root, rootFS, res)
	})
	if walkErr != nil {
		return nil, fmt.Errorf("kit/eventcheck: walk %s: %w", root, walkErr)
	}
	return res, nil
}

func visitScanDir(p, name, root string, mode DiscoveryMode, res *dirScanResult) error {
	if shouldSkipDiscoverDir(p, name, root) {
		return filepath.SkipDir
	}
	if mode == DiscoveryEventmapGen {
		return nil
	}
	rel, relErr := filepath.Rel(root, p)
	if relErr != nil || rel == "." {
		return nil
	}
	slashed := filepath.ToSlash(rel)
	switch {
	case isDomainEventsRelDir(slashed):
		res.domainEventDirs = append(res.domainEventDirs, slashed)
	case isPlainEventsRelDir(slashed):
		res.fallbackDirs = append(res.fallbackDirs, slashed)
	}
	return nil
}

func visitScanFile(p, name, root string, rootFS *os.Root, res *dirScanResult) error {
	rel, relErr := filepath.Rel(root, p)
	if relErr != nil {
		return nil
	}
	slashed := filepath.ToSlash(rel)
	switch {
	case name == "go.mod":
		res.hasLocalGoMod = true
		raw, ok, err := readRootFileCapped(rootFS, slashed, maxGoModBytes)
		if err != nil {
			return err
		}
		if ok {
			relDir := path.Dir(slashed)
			if relDir == "." {
				relDir = ""
			}
			res.collector.addGoMod(relDir, "", parseGoModModulePath(raw))
		}
	case name == "go.work":
		res.hasGoWork = true
	case strings.EqualFold(filepath.Ext(name), ".choreo"):
		res.hasChoreo = true
	case isEventGoFileName(name):
		raw, ok, err := readRootFileCapped(rootFS, slashed, maxGoFileBytes)
		if err != nil {
			return err
		}
		if ok {
			if err := res.collector.inspectGoFile(slashed, raw); err != nil {
				return err
			}
		}
	}
	return nil
}

func readRootFileCapped(rootFS *os.Root, relSlash string, maxBytes int64) (raw []byte, withinCap bool, err error) {
	info, statErr := rootFS.Stat(relSlash)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("kit/eventcheck: stat %s: %w", relSlash, statErr)
	}
	if info.Size() > maxBytes {
		return nil, false, fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", relSlash, maxBytes)
	}
	content, readErr := rootFS.ReadFile(relSlash)
	if readErr != nil {
		return nil, false, fmt.Errorf("kit/eventcheck: read %s: %w", relSlash, readErr)
	}
	return content, true, nil
}

func collectParentGoMods(root string, collector *sniffCollector) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = filepath.Clean(root)
	}
	cur := absRoot
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		goModPath := filepath.Join(parent, "go.mod")
		info, statErr := os.Stat(goModPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				cur = parent
				continue
			}
			return fmt.Errorf("kit/eventcheck: stat %s: %w", goModPath, statErr)
		}
		if info.IsDir() {
			cur = parent
			continue
		}
		parentFS, openErr := os.OpenRoot(parent)
		if openErr != nil {
			return fmt.Errorf("kit/eventcheck: open parent root %s: %w", parent, openErr)
		}
		raw, ok, readErr := readRootFileCapped(parentFS, "go.mod", maxGoModBytes)
		closeErr := parentFS.Close()
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return fmt.Errorf("kit/eventcheck: close parent root %s: %w", parent, closeErr)
		}
		if ok {
			relSub, relErr := filepath.Rel(parent, absRoot)
			if relErr == nil && relSub != "." && !strings.HasPrefix(relSub, "..") {
				collector.addGoMod("", filepath.ToSlash(relSub), parseGoModModulePath(raw))
			}
		}
		cur = parent
	}
	return nil
}

func shouldSkipDiscoverDir(dirPath, name, root string) bool {
	if dirPath == root {
		return false
	}
	if isIgnoredGitTreeSegment(name) {
		return true
	}
	if name == "grammars" && isFilePath(filepath.Join(filepath.Dir(dirPath), "extension.toml")) {
		return true
	}
	if _, err := os.Stat(filepath.Join(dirPath, ".git")); err == nil {
		return true
	}
	return false
}

func inferModuleFromSingleEventsPath(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = filepath.Clean(root)
	}
	slashed := filepath.ToSlash(filepath.Clean(abs))
	var parentBase string
	switch {
	case strings.HasSuffix(slashed, "/domain/events"):
		parentBase = path.Base(strings.TrimSuffix(slashed, "/domain/events"))
	case strings.HasSuffix(slashed, "/events"):
		parentBase = path.Base(strings.TrimSuffix(slashed, "/events"))
	default:
		return ""
	}
	switch parentBase {
	case "", ".", "internal", "domain", "testdata":
		return ""
	default:
		return parentBase
	}
}

func collectDiscoveredEventDirs(root string, eventRelDirs []string, snap *snapshot) ([]virtualFile, error) {
	var files []virtualFile
	for _, relDir := range eventRelDirs {
		absDir := root
		if relDir != "." {
			absDir = filepath.Join(root, filepath.FromSlash(relDir))
		}
		mod := moduleKeyFromEventDir(relDir)
		snap.modules[mod] = true
		snap.moduleDirs[mod] = relDir
		info, statErr := os.Stat(absDir)
		if statErr != nil {
			return nil, fmt.Errorf("kit/eventcheck: stat event directory %s: %w", absDir, statErr)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("kit/eventcheck: event path %s is not a directory", absDir)
		}
		modFiles, walkErr := collectSingleEventsDirFiles(root, absDir, mod, relDir)
		if walkErr != nil {
			return nil, walkErr
		}
		files = append(files, modFiles...)
	}
	return files, nil
}

func moduleKeyFromPrefix(prefix string) string {
	trimmed := strings.Trim(filepath.ToSlash(prefix), "/")
	if trimmed == "" || trimmed == "internal" {
		return ""
	}
	if after, ok := strings.CutPrefix(trimmed, "internal/"); ok && after != "" && !strings.Contains(after, "/") {
		return after
	}
	return trimmed
}

func collectSingleEventsDirFiles(root, eventsDir, mod, _ string) ([]virtualFile, error) {
	eventsRoot, err := os.OpenRoot(eventsDir)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: open root %s: %w", eventsDir, err)
	}
	defer func() {
		_ = eventsRoot.Close()
	}()

	var files []virtualFile
	walkErr := filepath.WalkDir(eventsDir, func(walkPath string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if shouldSkipDiscoverDir(walkPath, d.Name(), eventsDir) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isEventGoFileName(d.Name()) {
			return nil
		}
		relEvents, evErr := filepath.Rel(eventsDir, walkPath)
		if evErr != nil {
			return fmt.Errorf("kit/eventcheck: relative path for %s: %w", walkPath, evErr)
		}
		relEventsSlash := filepath.ToSlash(relEvents)
		info, statErr := eventsRoot.Stat(relEventsSlash)
		if statErr != nil {
			return fmt.Errorf("kit/eventcheck: stat %s: %w", walkPath, statErr)
		}
		if info.Size() > maxGoFileBytes {
			return fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", walkPath, maxGoFileBytes)
		}
		raw, readErr := eventsRoot.ReadFile(relEventsSlash)
		if readErr != nil {
			return fmt.Errorf("kit/eventcheck: read %s: %w", walkPath, readErr)
		}
		relRoot, relErr := filepath.Rel(root, walkPath)
		if relErr != nil {
			relRoot = walkPath
		}
		files = append(files, virtualFile{
			Module:      mod,
			RelToRoot:   filepath.ToSlash(relRoot),
			RelToEvents: relEventsSlash,
			Content:     raw,
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("kit/eventcheck: walk %s: %w", eventsDir, walkErr)
	}
	return files, nil
}

func isEventGoFileName(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}

func analyzeEventFiles(vfiles []virtualFile) ([]EventInfo, error) {
	if len(vfiles) == 0 {
		return nil, nil
	}

	sort.Slice(vfiles, func(i, j int) bool {
		if vfiles[i].Module != vfiles[j].Module {
			return vfiles[i].Module < vfiles[j].Module
		}
		return vfiles[i].RelToRoot < vfiles[j].RelToRoot
	})

	type pkgGroupKey struct {
		module string
		dir    string
	}

	fset := token.NewFileSet()
	groups := make(map[pkgGroupKey][]parsedGoFile)
	var groupOrder []pkgGroupKey

	for i := range vfiles {
		vf := vfiles[i]
		af, err := parser.ParseFile(fset, vf.RelToRoot, vf.Content, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("kit/eventcheck: parse %s: %w", vf.RelToRoot, err)
		}
		gk := pkgGroupKey{
			module: vf.Module,
			dir:    filepath.ToSlash(filepath.Dir(vf.RelToEvents)),
		}
		if _, exists := groups[gk]; !exists {
			groupOrder = append(groupOrder, gk)
		}
		groups[gk] = append(groups[gk], parsedGoFile{
			vf:      vf,
			astFile: af,
			imports: collectFileImports(af),
		})
	}

	var events []EventInfo
	for _, gk := range groupOrder {
		parsedFiles := groups[gk]
		pkgTypes, pkgStructs := collectPkgDefs(parsedFiles)
		for i := range parsedFiles {
			fileEvents, extractErr := extractEventsFromFile(fset, &parsedFiles[i], pkgTypes, pkgStructs)
			if extractErr != nil {
				return nil, extractErr
			}
			events = append(events, fileEvents...)
		}
	}

	sort.Slice(events, func(i, j int) bool {
		if events[i].Module != events[j].Module {
			return events[i].Module < events[j].Module
		}
		if events[i].Name != events[j].Name {
			return events[i].Name < events[j].Name
		}
		if events[i].Version != events[j].Version {
			return events[i].Version < events[j].Version
		}
		return events[i].File < events[j].File
	})

	return events, nil
}

func collectFileImports(af *ast.File) map[string]string {
	out := make(map[string]string, len(af.Imports))
	var verImports []string
	for _, imp := range af.Imports {
		impPath := strings.Trim(imp.Path.Value, `"`)
		if impPath == "" {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				continue
			}
			out[imp.Name.Name] = impPath
			continue
		}
		last := path.Base(impPath)
		if majorVerPathRegexp.MatchString(last) {
			verImports = append(verImports, impPath)
			continue
		}
		out[last] = impPath
	}

	registerVersionImportFallbacks(out, verImports)
	return out
}

func registerVersionImportFallbacks(out map[string]string, verImports []string) {
	// Register fallback names for unaliased .../vN imports (both vN and the
	// preceding segment) without overriding explicit aliases, direct package
	// names, or colliding fallbacks.
	ambiguous := make(map[string]bool)
	verFallbacks := make(map[string]string)
	addFallback := func(name, impPath string) {
		if name == "" || ambiguous[name] {
			return
		}
		if _, exists := out[name]; exists {
			return
		}
		if prev, exists := verFallbacks[name]; exists && prev != impPath {
			delete(verFallbacks, name)
			ambiguous[name] = true
			return
		}
		verFallbacks[name] = impPath
	}
	for _, impPath := range verImports {
		last := path.Base(impPath)
		addFallback(last, impPath)
		if parent := defaultPkgName(impPath); parent != last && !strings.Contains(parent, ".") {
			addFallback(parent, impPath)
		}
	}
	for name, impPath := range verFallbacks {
		out[name] = impPath
	}
}

func defaultPkgName(impPath string) string {
	segs := strings.Split(impPath, "/")
	last := segs[len(segs)-1]
	if len(segs) >= 2 && majorVerPathRegexp.MatchString(last) {
		return segs[len(segs)-2]
	}
	return last
}

func extractTypeParams(fl *ast.FieldList) []string {
	if fl == nil {
		return nil
	}
	var params []string
	for _, field := range fl.List {
		for _, name := range field.Names {
			params = append(params, name.Name)
		}
	}
	return params
}

func collectPkgDefs(files []parsedGoFile) (typesOut map[string]localTypeDef, structsOut map[string]localStructDef) {
	typesOut = make(map[string]localTypeDef)
	structsOut = make(map[string]localStructDef)
	for i := range files {
		pf := &files[i]
		for _, decl := range pf.astFile.Decls {
			genDecl, ok := decl.(*ast.GenDecl)
			if !ok || genDecl.Tok != token.TYPE {
				continue
			}
			for _, spec := range genDecl.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				params := extractTypeParams(ts.TypeParams)
				if st, isStruct := ts.Type.(*ast.StructType); isStruct {
					structsOut[ts.Name.Name] = localStructDef{
						name:       ts.Name.Name,
						st:         st,
						typeParams: params,
						imports:    pf.imports,
						relFile:    pf.vf.RelToRoot,
					}
					continue
				}
				typesOut[ts.Name.Name] = localTypeDef{
					expr:       ts.Type,
					typeParams: params,
					imports:    pf.imports,
				}
			}
		}
	}
	return typesOut, structsOut
}

func extractEventsFromFile(
	fset *token.FileSet,
	pf *parsedGoFile,
	pkgTypes map[string]localTypeDef,
	pkgStructs map[string]localStructDef,
) ([]EventInfo, error) {
	ver := extractVersion(pf.vf.RelToEvents)
	pkgName := ""
	if pf.astFile.Name != nil {
		pkgName = pf.astFile.Name.Name
	}

	var out []EventInfo
	for _, decl := range pf.astFile.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}
		for _, spec := range genDecl.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || !ts.Name.IsExported() {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			fields, err := extractStructFields(
				fset, pf.vf.RelToRoot, ts.Name.Name, extractTypeParams(ts.TypeParams),
				st, pf.imports, pkgTypes, pkgStructs,
			)
			if err != nil {
				return nil, err
			}
			out = append(out, EventInfo{
				Module:      pf.vf.Module,
				Name:        ts.Name.Name,
				PackageName: pkgName,
				Version:     ver,
				File:        pf.vf.RelToRoot,
				Line:        fset.Position(ts.Name.Pos()).Line,
				Fields:      fields,
			})
		}
	}
	return out, nil
}

func extractVersion(relToEvents string) int {
	normalized := filepath.ToSlash(relToEvents)
	matches := versionDirRegexp.FindStringSubmatch(normalized)
	if len(matches) > 1 {
		v, err := strconv.Atoi(matches[1])
		if err == nil && v >= defaultEventVer {
			return v
		}
	}
	return defaultEventVer
}

func extractStructFields(
	fset *token.FileSet,
	relFile string,
	rootName string,
	rootTypeParams []string,
	st *ast.StructType,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	pkgStructs map[string]localStructDef,
) ([]FieldInfo, error) {
	if st == nil || st.Fields == nil {
		return nil, nil
	}
	onPath := make(map[string]bool)
	if rootName != "" {
		onPath[structInstanceKey(rootName, rootTypeParams, nil)] = true
	}
	candidates := make([]fieldCandidate, 0, len(st.Fields.List))
	nextOrder := 0
	if err := collectStructCandidates(
		fset, relFile, st, imports, pkgTypes, pkgStructs,
		nil, nil, 0, onPath, &nextOrder, &candidates,
	); err != nil {
		return nil, err
	}
	return selectDominantFields(candidates), nil
}

func collectStructCandidates(
	fset *token.FileSet,
	relFile string,
	st *ast.StructType,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	pkgStructs map[string]localStructDef,
	displayEnv map[string]string,
	underlyingEnv map[string]string,
	depth int,
	onPath map[string]bool,
	nextOrder *int,
	out *[]fieldCandidate,
) error {
	if st == nil || st.Fields == nil {
		return nil
	}
	if depth > maxTypeDepth {
		return fmt.Errorf("kit/eventcheck: %s: embedded struct nesting exceeds maximum depth (%d)", relFile, maxTypeDepth)
	}
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			if err := collectEmbeddedFieldCandidate(
				fset, relFile, field, imports, pkgTypes, pkgStructs,
				displayEnv, underlyingEnv, depth, onPath, nextOrder, out,
			); err != nil {
				return err
			}
			continue
		}
		for _, name := range field.Names {
			if !name.IsExported() {
				continue
			}
			tag := parseJSONTagDetailed(field.Tag, name.Name)
			if tag.skip {
				continue
			}
			displayType := renderASTTypeWithEnv(field.Type, imports, nil, displayEnv, false, 0)
			underlying := renderASTTypeWithEnv(field.Type, imports, pkgTypes, underlyingEnv, true, 0)
			*out = append(*out, fieldCandidate{
				info: FieldInfo{
					Name:           name.Name,
					WireKey:        tag.wireKey,
					Type:           displayType,
					UnderlyingType: underlying,
					File:           relFile,
					Line:           fset.Position(name.Pos()).Line,
					OmitEmpty:      tag.omitEmpty,
					OmitZero:       tag.omitZero,
					JSONString:     tag.jsonString,
					IsPointer:      strings.HasPrefix(underlying, "*"),
				},
				depth:  depth,
				tagged: tag.hasExplicitName,
				order:  *nextOrder,
			})
			*nextOrder++
		}
	}
	return nil
}

func collectEmbeddedFieldCandidate(
	fset *token.FileSet,
	relFile string,
	field *ast.Field,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	pkgStructs map[string]localStructDef,
	displayEnv map[string]string,
	underlyingEnv map[string]string,
	depth int,
	onPath map[string]bool,
	nextOrder *int,
	out *[]fieldCandidate,
) error {
	tag := parseJSONTagDetailed(field.Tag, "")
	if tag.skip {
		return nil
	}
	resolved, isLocalStruct, err := resolveLocalStruct(
		field.Type, imports, pkgTypes, pkgStructs, displayEnv, underlyingEnv, depth,
	)
	if err != nil {
		return fmt.Errorf("kit/eventcheck: %s:%d: %w", relFile, fset.Position(field.Type.Pos()).Line, err)
	}
	if !tag.hasExplicitName && isLocalStruct {
		if onPath[resolved.instKey] {
			return nil
		}
		onPath[resolved.instKey] = true
		recErr := collectStructCandidates(
			fset, resolved.def.relFile, resolved.def.st, resolved.def.imports, pkgTypes, pkgStructs,
			resolved.displayEnv, resolved.underlyingEnv, depth+1, onPath, nextOrder, out,
		)
		delete(onPath, resolved.instKey)
		return recErr
	}
	typeName := embeddedTypeName(field.Type)
	if typeName == "" {
		return nil
	}
	if !ast.IsExported(typeName) && !isLocalStruct {
		return nil
	}
	wireKey := tag.wireKey
	if !tag.hasExplicitName {
		wireKey = typeName
	}
	displayType := renderASTTypeWithEnv(field.Type, imports, nil, displayEnv, false, 0)
	underlying := renderASTTypeWithEnv(field.Type, imports, pkgTypes, underlyingEnv, true, 0)
	*out = append(*out, fieldCandidate{
		info: FieldInfo{
			Name:           typeName,
			WireKey:        wireKey,
			Type:           displayType,
			UnderlyingType: underlying,
			File:           relFile,
			Line:           fset.Position(field.Type.Pos()).Line,
			OmitEmpty:      tag.omitEmpty,
			OmitZero:       tag.omitZero,
			JSONString:     tag.jsonString,
			IsPointer:      strings.HasPrefix(underlying, "*"),
		},
		depth:  depth,
		tagged: tag.hasExplicitName,
		order:  *nextOrder,
	})
	*nextOrder++
	return nil
}

func selectDominantFields(candidates []fieldCandidate) []FieldInfo {
	groups := make(map[string][]fieldCandidate, len(candidates))
	for _, c := range candidates {
		groups[c.info.WireKey] = append(groups[c.info.WireKey], c)
	}
	var winners []fieldCandidate
	for _, group := range groups {
		minDepth := group[0].depth
		for i := 1; i < len(group); i++ {
			if group[i].depth < minDepth {
				minDepth = group[i].depth
			}
		}
		var shallow []fieldCandidate
		hasTagged := false
		for _, c := range group {
			if c.depth != minDepth {
				continue
			}
			if c.tagged {
				hasTagged = true
			}
			shallow = append(shallow, c)
		}
		if hasTagged {
			var taggedOnly []fieldCandidate
			for _, c := range shallow {
				if c.tagged {
					taggedOnly = append(taggedOnly, c)
				}
			}
			shallow = taggedOnly
		}
		if len(shallow) == 1 {
			winners = append(winners, shallow[0])
		}
	}
	sort.Slice(winners, func(i, j int) bool {
		return winners[i].order < winners[j].order
	})
	out := make([]FieldInfo, len(winners))
	for i := range winners {
		out[i] = winners[i].info
	}
	return out
}

func unwrapStructExpr(expr ast.Expr) ast.Expr {
	for {
		if p, isParen := expr.(*ast.ParenExpr); isParen {
			expr = p.X
			continue
		}
		if s, isStar := expr.(*ast.StarExpr); isStar {
			expr = s.X
			continue
		}
		return expr
	}
}

type resolvedLocalStruct struct {
	displayEnv    map[string]string
	underlyingEnv map[string]string
	instKey       string
	def           localStructDef
}

func resolveLocalStruct(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	pkgStructs map[string]localStructDef,
	displayEnv map[string]string,
	underlyingEnv map[string]string,
	depth int,
) (resolvedLocalStruct, bool, error) {
	if depth > maxTypeDepth {
		return resolvedLocalStruct{}, false, fmt.Errorf("embedded struct type resolution exceeds maximum depth (%d)", maxTypeDepth)
	}
	switch t := unwrapStructExpr(expr).(type) {
	case *ast.Ident:
		if sd, found := pkgStructs[t.Name]; found && len(sd.typeParams) == 0 {
			return resolvedLocalStruct{
				def:     sd,
				instKey: structInstanceKey(sd.name, nil, nil),
			}, true, nil
		}
		if td, found := pkgTypes[t.Name]; found && len(td.typeParams) == 0 {
			return resolveLocalStruct(td.expr, td.imports, pkgTypes, pkgStructs, nil, nil, depth+1)
		}
	case *ast.IndexExpr, *ast.IndexListExpr:
		return resolveIndexedLocalStruct(t, imports, pkgTypes, pkgStructs, displayEnv, underlyingEnv, depth)
	}
	return resolvedLocalStruct{}, false, nil
}

func resolveIndexedLocalStruct(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	pkgStructs map[string]localStructDef,
	displayEnv map[string]string,
	underlyingEnv map[string]string,
	depth int,
) (resolvedLocalStruct, bool, error) {
	base, argExprs := splitIndexedExpr(expr)
	id, isID := base.(*ast.Ident)
	if !isID {
		return resolvedLocalStruct{}, false, nil
	}
	if sd, found := pkgStructs[id.Name]; found && len(sd.typeParams) > 0 && len(sd.typeParams) == len(argExprs) {
		dEnv := bindTypeArgs(sd.typeParams, argExprs, imports, nil, displayEnv, false, depth)
		uEnv := bindTypeArgs(sd.typeParams, argExprs, imports, pkgTypes, underlyingEnv, true, depth)
		return resolvedLocalStruct{
			def:           sd,
			displayEnv:    dEnv,
			underlyingEnv: uEnv,
			instKey:       structInstanceKey(sd.name, sd.typeParams, uEnv),
		}, true, nil
	}
	if td, found := pkgTypes[id.Name]; found && len(td.typeParams) > 0 && len(td.typeParams) == len(argExprs) {
		dEnv := bindTypeArgs(td.typeParams, argExprs, imports, nil, displayEnv, false, depth)
		uEnv := bindTypeArgs(td.typeParams, argExprs, imports, pkgTypes, underlyingEnv, true, depth)
		return resolveLocalStruct(td.expr, td.imports, pkgTypes, pkgStructs, dEnv, uEnv, depth+1)
	}
	return resolvedLocalStruct{}, false, nil
}

func structInstanceKey(name string, typeParams []string, env map[string]string) string {
	if len(typeParams) == 0 {
		return name
	}
	args := make([]string, len(typeParams))
	for i, p := range typeParams {
		if sub, ok := env[p]; ok {
			args[i] = sub
		} else {
			args[i] = p
		}
	}
	return name + "[" + strings.Join(args, ", ") + "]"
}

func embeddedTypeName(expr ast.Expr) string {
	for {
		switch t := expr.(type) {
		case *ast.ParenExpr:
			expr = t.X
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.Ident:
			return t.Name
		case *ast.SelectorExpr:
			return t.Sel.Name
		default:
			return ""
		}
	}
}

func parseJSONTag(tagLit *ast.BasicLit, goFieldName string) (wireKey string, omitEmpty, omitZero, jsonString, skip bool) {
	tag := parseJSONTagDetailed(tagLit, goFieldName)
	return tag.wireKey, tag.omitEmpty, tag.omitZero, tag.jsonString, tag.skip
}

func parseJSONTagDetailed(tagLit *ast.BasicLit, goFieldName string) parsedJSONTag {
	if tagLit == nil {
		return parsedJSONTag{wireKey: goFieldName}
	}
	unquoted, err := strconv.Unquote(tagLit.Value)
	if err != nil {
		unquoted = strings.Trim(tagLit.Value, "`")
	}
	rawJSON, ok := reflect.StructTag(unquoted).Lookup("json")
	if !ok {
		return parsedJSONTag{wireKey: goFieldName}
	}
	if rawJSON == "-" {
		return parsedJSONTag{skip: true}
	}
	parts := strings.Split(rawJSON, ",")
	tag := parsedJSONTag{
		wireKey:         parts[0],
		hasExplicitName: parts[0] != "",
	}
	if tag.wireKey == "" {
		tag.wireKey = goFieldName
	}
	for _, opt := range parts[1:] {
		switch opt {
		case tagOptionOmit:
			tag.omitEmpty = true
		case tagOptionZero:
			tag.omitZero = true
		case tagOptionString:
			tag.jsonString = true
		}
	}
	return tag
}

func renderASTType(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	resolveAliases bool,
	depth int,
) string {
	return renderASTTypeWithEnv(expr, imports, pkgTypes, nil, resolveAliases, depth)
}

func renderASTTypeWithEnv(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	typeEnv map[string]string,
	resolveAliases bool,
	depth int,
) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return renderIdentType(t.Name, pkgTypes, typeEnv, resolveAliases, depth)
	case *ast.ParenExpr:
		return renderASTTypeWithEnv(t.X, imports, pkgTypes, typeEnv, resolveAliases, depth)
	case *ast.StarExpr:
		return "*" + renderASTTypeWithEnv(t.X, imports, pkgTypes, typeEnv, resolveAliases, depth)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + renderASTTypeWithEnv(t.Elt, imports, pkgTypes, typeEnv, resolveAliases, depth)
		}
		return "[" + types.ExprString(t.Len) + "]" + renderASTTypeWithEnv(t.Elt, imports, pkgTypes, typeEnv, resolveAliases, depth)
	case *ast.MapType:
		return "map[" + renderASTTypeWithEnv(t.Key, imports, pkgTypes, typeEnv, resolveAliases, depth) + "]" +
			renderASTTypeWithEnv(t.Value, imports, pkgTypes, typeEnv, resolveAliases, depth)
	case *ast.SelectorExpr:
		return renderSelectorType(t, imports, pkgTypes, typeEnv, resolveAliases, depth)
	case *ast.InterfaceType:
		if t.Methods == nil || len(t.Methods.List) == 0 {
			return "any"
		}
		return types.ExprString(t)
	case *ast.IndexExpr, *ast.IndexListExpr:
		return renderIndexedType(t, imports, pkgTypes, typeEnv, resolveAliases, depth)
	default:
		s := types.ExprString(expr)
		if s == emptyInterfaceGo {
			return "any"
		}
		return s
	}
}

func renderIdentType(
	name string,
	pkgTypes map[string]localTypeDef,
	typeEnv map[string]string,
	resolveAliases bool,
	depth int,
) string {
	if typeEnv != nil {
		if sub, ok := typeEnv[name]; ok {
			return sub
		}
	}
	if resolveAliases && depth <= maxTypeDepth {
		if def, ok := pkgTypes[name]; ok {
			if len(def.typeParams) > 0 {
				return name
			}
			return renderASTTypeWithEnv(def.expr, def.imports, pkgTypes, nil, true, depth+1)
		}
		switch name {
		case "byte":
			return "uint8"
		case "rune":
			return "int32"
		}
	}
	return name
}

func renderSelectorType(
	t *ast.SelectorExpr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	typeEnv map[string]string,
	resolveAliases bool,
	depth int,
) string {
	if id, ok := t.X.(*ast.Ident); ok {
		if impPath, found := imports[id.Name]; found {
			return impPath + "." + t.Sel.Name
		}
		return id.Name + "." + t.Sel.Name
	}
	return renderASTTypeWithEnv(t.X, imports, pkgTypes, typeEnv, resolveAliases, depth) + "." + t.Sel.Name
}

func splitIndexedExpr(expr ast.Expr) (base ast.Expr, args []ast.Expr) {
	switch t := expr.(type) {
	case *ast.IndexExpr:
		return t.X, []ast.Expr{t.Index}
	case *ast.IndexListExpr:
		return t.X, t.Indices
	default:
		return expr, nil
	}
}

func bindTypeArgs(
	params []string,
	argExprs []ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	typeEnv map[string]string,
	resolveAliases bool,
	depth int,
) map[string]string {
	env := make(map[string]string, len(params))
	for i, param := range params {
		env[param] = renderASTTypeWithEnv(argExprs[i], imports, pkgTypes, typeEnv, resolveAliases, depth)
	}
	return env
}

func renderIndexedType(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	typeEnv map[string]string,
	resolveAliases bool,
	depth int,
) string {
	base, argExprs := splitIndexedExpr(expr)
	if argExprs == nil {
		return types.ExprString(expr)
	}
	if resolveAliases && depth <= maxTypeDepth {
		if id, ok := base.(*ast.Ident); ok {
			if def, found := pkgTypes[id.Name]; found && len(def.typeParams) > 0 && len(def.typeParams) == len(argExprs) {
				childEnv := bindTypeArgs(def.typeParams, argExprs, imports, pkgTypes, typeEnv, true, depth)
				return renderASTTypeWithEnv(def.expr, def.imports, pkgTypes, childEnv, true, depth+1)
			}
		}
	}
	args := make([]string, len(argExprs))
	for i, idx := range argExprs {
		args[i] = renderASTTypeWithEnv(idx, imports, pkgTypes, typeEnv, resolveAliases, depth)
	}
	return renderASTTypeWithEnv(base, imports, pkgTypes, typeEnv, resolveAliases, depth) + "[" + strings.Join(args, ", ") + "]"
}

func isDirPath(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isFilePath(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
