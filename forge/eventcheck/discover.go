package eventcheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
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
	modules      map[string]bool
	singleModule string
	events       []EventInfo
	singleEvents bool
}

type virtualFile struct {
	Module      string
	RelToRoot   string
	RelToEvents string
	Content     []byte
}

type localTypeDef struct {
	expr    ast.Expr
	imports map[string]string
}

type parsedGoFile struct {
	astFile *ast.File
	imports map[string]string
	vf      virtualFile
}

func discoverDir(dir string) (*snapshot, error) {
	return discoverDirWithSingleModule(dir, "")
}

func discoverDirWithSingleModule(dir, overrideSingleMod string) (*snapshot, error) {
	clean := filepath.Clean(dir)
	info, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("forge/eventcheck: stat %s: %w", clean, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("forge/eventcheck: %s is not a directory", clean)
	}

	isSvcRoot, domainEventDirs, inferredMod, err := detectLayoutAndEventDirs(clean)
	if err != nil {
		return nil, err
	}
	if !isSvcRoot && overrideSingleMod != "" && inferredMod == "" {
		inferredMod = overrideSingleMod
	}

	snap := &snapshot{
		modules:      make(map[string]bool),
		singleEvents: !isSvcRoot,
		singleModule: inferredMod,
	}

	var vfiles []virtualFile
	if isSvcRoot {
		vfiles, err = collectDiscoveredEventDirs(clean, domainEventDirs, snap.modules)
	} else {
		snap.modules[inferredMod] = true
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

func detectLayoutAndEventDirs(root string) (isServiceRoot bool, domainEventDirs []string, inferredModule string, err error) {
	inferred := inferModuleFromEventsPath(root)
	// When root itself points directly at .../domain/events, treat it as a standalone events dir.
	abs, absErr := filepath.Abs(root)
	if absErr != nil {
		abs = filepath.Clean(root)
	}
	slashed := filepath.ToSlash(filepath.Clean(abs))
	if strings.HasSuffix(slashed, "/domain/events") || slashed == "domain/events" {
		return false, nil, inferred, nil
	}

	dirs, err := findDomainEventsDirs(root)
	if err != nil {
		return false, nil, "", err
	}
	if len(dirs) > 0 ||
		isDirPath(filepath.Join(root, "internal")) ||
		isFilePath(filepath.Join(root, "go.mod")) ||
		isDirPath(filepath.Join(root, "specs")) {
		return true, dirs, "", nil
	}
	return false, nil, inferred, nil
}

func findDomainEventsDirs(root string) ([]string, error) {
	var dirs []string
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if !d.IsDir() {
			return nil
		}
		if shouldSkipDiscoverDir(path, d.Name(), root) {
			return filepath.SkipDir
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		slashed := filepath.ToSlash(rel)
		if slashed == "domain/events" || strings.HasSuffix(slashed, "/domain/events") {
			dirs = append(dirs, path)
			return filepath.SkipDir
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("forge/eventcheck: walk %s: %w", root, walkErr)
	}
	sort.Strings(dirs)
	return dirs, nil
}

func shouldSkipDiscoverDir(path, name, root string) bool {
	if path == root {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "vendor", "node_modules", "dist", "target", "testdata":
		return true
	case "grammars":
		if isFilePath(filepath.Join(filepath.Dir(path), "extension.toml")) {
			return true
		}
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
		return true
	}
	return false
}

func inferModuleFromEventsPath(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = filepath.Clean(root)
	}
	slashed := filepath.ToSlash(filepath.Clean(abs))
	parts := strings.Split(slashed, "/")
	if len(parts) >= 3 &&
		parts[len(parts)-1] == "events" &&
		parts[len(parts)-2] == "domain" {
		modSeg := parts[len(parts)-3]
		if modSeg != "" && modSeg != "internal" {
			return modSeg
		}
	}
	return ""
}

func collectDiscoveredEventDirs(root string, eventDirs []string, modules map[string]bool) ([]virtualFile, error) {
	var files []virtualFile
	for _, eventsDir := range eventDirs {
		relDir, err := filepath.Rel(root, eventsDir)
		if err != nil {
			return nil, fmt.Errorf("forge/eventcheck: relative path for %s: %w", eventsDir, err)
		}
		slashed := filepath.ToSlash(relDir)
		prefix := ""
		if slashed != "domain/events" {
			prefix = strings.TrimSuffix(slashed, "/domain/events")
		}
		mod := moduleKeyFromPrefix(prefix)
		modules[mod] = true
		modFiles, walkErr := collectSingleEventsDirFiles(root, eventsDir, mod, slashed)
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
		return nil, fmt.Errorf("forge/eventcheck: open root %s: %w", eventsDir, err)
	}
	defer func() {
		_ = eventsRoot.Close()
	}()

	var files []virtualFile
	walkErr := filepath.WalkDir(eventsDir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			if path != eventsDir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !isEventGoFileName(d.Name()) {
			return nil
		}
		relEvents, evErr := filepath.Rel(eventsDir, path)
		if evErr != nil {
			return fmt.Errorf("forge/eventcheck: relative path for %s: %w", path, evErr)
		}
		relEventsSlash := filepath.ToSlash(relEvents)
		info, statErr := eventsRoot.Stat(relEventsSlash)
		if statErr != nil {
			return fmt.Errorf("forge/eventcheck: stat %s: %w", path, statErr)
		}
		if info.Size() > maxGoFileBytes {
			return fmt.Errorf("forge/eventcheck: %s exceeds maximum file size (%d bytes)", path, maxGoFileBytes)
		}
		raw, readErr := eventsRoot.ReadFile(relEventsSlash)
		if readErr != nil {
			return fmt.Errorf("forge/eventcheck: read %s: %w", path, readErr)
		}
		relRoot, relErr := filepath.Rel(root, path)
		if relErr != nil {
			relRoot = path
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
		return nil, fmt.Errorf("forge/eventcheck: walk %s: %w", eventsDir, walkErr)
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
			return nil, fmt.Errorf("forge/eventcheck: parse %s: %w", vf.RelToRoot, err)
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
		pkgTypes := collectPkgTypes(parsedFiles)
		for i := range parsedFiles {
			fileEvents := extractEventsFromFile(fset, &parsedFiles[i], pkgTypes)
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
		out[defaultPkgName(impPath)] = impPath
	}
	return out
}

func defaultPkgName(impPath string) string {
	segs := strings.Split(impPath, "/")
	last := segs[len(segs)-1]
	if len(segs) >= 2 && majorVerPathRegexp.MatchString(last) {
		return segs[len(segs)-2]
	}
	return last
}

func collectPkgTypes(files []parsedGoFile) map[string]localTypeDef {
	out := make(map[string]localTypeDef)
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
				if _, isStruct := ts.Type.(*ast.StructType); isStruct {
					continue
				}
				out[ts.Name.Name] = localTypeDef{
					expr:    ts.Type,
					imports: pf.imports,
				}
			}
		}
	}
	return out
}

func extractEventsFromFile(fset *token.FileSet, pf *parsedGoFile, pkgTypes map[string]localTypeDef) []EventInfo {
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
			fields := extractStructFields(fset, pf.vf.RelToRoot, st, pf.imports, pkgTypes)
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
	return out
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
	st *ast.StructType,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
) []FieldInfo {
	if st.Fields == nil {
		return nil
	}
	fields := make([]FieldInfo, 0, len(st.Fields.List))
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			continue
		}
		for _, name := range field.Names {
			if !name.IsExported() {
				continue
			}
			wireKey, omitEmpty, omitZero, jsonStr, skip := parseJSONTag(field.Tag, name.Name)
			if skip {
				continue
			}
			displayType := renderASTType(field.Type, imports, nil, false, 0)
			underlying := renderASTType(field.Type, imports, pkgTypes, true, 0)
			fields = append(fields, FieldInfo{
				Name:           name.Name,
				WireKey:        wireKey,
				Type:           displayType,
				UnderlyingType: underlying,
				File:           relFile,
				Line:           fset.Position(name.Pos()).Line,
				OmitEmpty:      omitEmpty,
				OmitZero:       omitZero,
				JSONString:     jsonStr,
				IsPointer:      strings.HasPrefix(underlying, "*"),
			})
		}
	}
	return fields
}

func parseJSONTag(tagLit *ast.BasicLit, goFieldName string) (wireKey string, omitEmpty, omitZero, jsonString, skip bool) {
	if tagLit == nil {
		return goFieldName, false, false, false, false
	}
	unquoted, err := strconv.Unquote(tagLit.Value)
	if err != nil {
		unquoted = strings.Trim(tagLit.Value, "`")
	}
	rawJSON, ok := reflect.StructTag(unquoted).Lookup("json")
	if !ok {
		return goFieldName, false, false, false, false
	}
	if rawJSON == "-" {
		return "", false, false, false, true
	}
	parts := strings.Split(rawJSON, ",")
	wireKey = parts[0]
	if wireKey == "" {
		wireKey = goFieldName
	}
	for _, opt := range parts[1:] {
		switch opt {
		case tagOptionOmit:
			omitEmpty = true
		case tagOptionZero:
			omitZero = true
		case tagOptionString:
			jsonString = true
		}
	}
	return wireKey, omitEmpty, omitZero, jsonString, false
}

func renderASTType(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	resolveAliases bool,
	depth int,
) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return renderIdentType(t.Name, pkgTypes, resolveAliases, depth)
	case *ast.ParenExpr:
		return renderASTType(t.X, imports, pkgTypes, resolveAliases, depth)
	case *ast.StarExpr:
		return "*" + renderASTType(t.X, imports, pkgTypes, resolveAliases, depth)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + renderASTType(t.Elt, imports, pkgTypes, resolveAliases, depth)
		}
		return "[" + types.ExprString(t.Len) + "]" + renderASTType(t.Elt, imports, pkgTypes, resolveAliases, depth)
	case *ast.MapType:
		return "map[" + renderASTType(t.Key, imports, pkgTypes, resolveAliases, depth) + "]" +
			renderASTType(t.Value, imports, pkgTypes, resolveAliases, depth)
	case *ast.SelectorExpr:
		return renderSelectorType(t, imports, pkgTypes, resolveAliases, depth)
	case *ast.InterfaceType:
		if t.Methods == nil || len(t.Methods.List) == 0 {
			return "any"
		}
		return types.ExprString(t)
	case *ast.IndexExpr, *ast.IndexListExpr:
		return renderIndexedType(t, imports, pkgTypes, resolveAliases, depth)
	default:
		s := types.ExprString(expr)
		if s == emptyInterfaceGo {
			return "any"
		}
		return s
	}
}

func renderIdentType(name string, pkgTypes map[string]localTypeDef, resolveAliases bool, depth int) string {
	if resolveAliases && depth <= maxTypeDepth {
		if def, ok := pkgTypes[name]; ok {
			return renderASTType(def.expr, def.imports, pkgTypes, true, depth+1)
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
	resolveAliases bool,
	depth int,
) string {
	if id, ok := t.X.(*ast.Ident); ok {
		if impPath, found := imports[id.Name]; found {
			return impPath + "." + t.Sel.Name
		}
		return id.Name + "." + t.Sel.Name
	}
	return renderASTType(t.X, imports, pkgTypes, resolveAliases, depth) + "." + t.Sel.Name
}

func renderIndexedType(
	expr ast.Expr,
	imports map[string]string,
	pkgTypes map[string]localTypeDef,
	resolveAliases bool,
	depth int,
) string {
	switch t := expr.(type) {
	case *ast.IndexExpr:
		return renderASTType(t.X, imports, pkgTypes, resolveAliases, depth) + "[" +
			renderASTType(t.Index, imports, pkgTypes, resolveAliases, depth) + "]"
	case *ast.IndexListExpr:
		args := make([]string, len(t.Indices))
		for i, idx := range t.Indices {
			args[i] = renderASTType(idx, imports, pkgTypes, resolveAliases, depth)
		}
		return renderASTType(t.X, imports, pkgTypes, resolveAliases, depth) + "[" + strings.Join(args, ", ") + "]"
	default:
		return types.ExprString(expr)
	}
}

func isDirPath(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isFilePath(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
