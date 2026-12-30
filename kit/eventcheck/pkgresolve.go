package eventcheck

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	ignoreCustomMarshalerToken = "eventcheck:ignore=custom-marshaler"
	maxSchemaDepth             = 64
)

type marshalerMethodKind int

const (
	methodMarshalJSON marshalerMethodKind = iota
	methodUnmarshalJSON
	methodMarshalText
	methodUnmarshalText
)

type marshalerInfo struct {
	marshalJSONFile     string
	unmarshalJSONFile   string
	marshalTextFile     string
	unmarshalTextFile   string
	marshalJSONLine     int
	unmarshalJSONLine   int
	marshalTextLine     int
	unmarshalTextLine   int
	marshalJSON         bool
	unmarshalJSON       bool
	marshalText         bool
	unmarshalText       bool
	ignoreMarshalJSON   bool
	ignoreUnmarshalJSON bool
	ignoreMarshalText   bool
	ignoreUnmarshalText bool
	ignoreType          bool
}

func (m *marshalerInfo) hasMarshal() bool {
	return m.marshalJSON || m.marshalText
}

func (m *marshalerInfo) hasMethod(k marshalerMethodKind) bool {
	switch k {
	case methodMarshalJSON:
		return m.marshalJSON
	case methodUnmarshalJSON:
		return m.unmarshalJSON
	case methodMarshalText:
		return m.marshalText
	case methodUnmarshalText:
		return m.unmarshalText
	default:
		return false
	}
}

func (m *marshalerInfo) isIgnored(k marshalerMethodKind) bool {
	if m.ignoreType {
		return true
	}
	switch k {
	case methodMarshalJSON:
		return m.ignoreMarshalJSON
	case methodUnmarshalJSON:
		return m.ignoreUnmarshalJSON
	case methodMarshalText:
		return m.ignoreMarshalText
	case methodUnmarshalText:
		return m.ignoreUnmarshalText
	default:
		return false
	}
}

func (m *marshalerInfo) location(k marshalerMethodKind) (file string, line int) {
	switch k {
	case methodMarshalJSON:
		return m.marshalJSONFile, m.marshalJSONLine
	case methodUnmarshalJSON:
		return m.unmarshalJSONFile, m.unmarshalJSONLine
	case methodMarshalText:
		return m.marshalTextFile, m.marshalTextLine
	case methodUnmarshalText:
		return m.unmarshalTextFile, m.unmarshalTextLine
	default:
		return "", 0
	}
}

func (m *marshalerInfo) setMethod(k marshalerMethodKind, file string, line int, ignored bool) {
	switch k {
	case methodMarshalJSON:
		m.marshalJSON = true
		m.ignoreMarshalJSON = m.ignoreMarshalJSON || ignored
		m.marshalJSONFile = file
		m.marshalJSONLine = line
	case methodUnmarshalJSON:
		m.unmarshalJSON = true
		m.ignoreUnmarshalJSON = m.ignoreUnmarshalJSON || ignored
		m.unmarshalJSONFile = file
		m.unmarshalJSONLine = line
	case methodMarshalText:
		m.marshalText = true
		m.ignoreMarshalText = m.ignoreMarshalText || ignored
		m.marshalTextFile = file
		m.marshalTextLine = line
	case methodUnmarshalText:
		m.unmarshalText = true
		m.ignoreUnmarshalText = m.ignoreUnmarshalText || ignored
		m.unmarshalTextFile = file
		m.unmarshalTextLine = line
	}
}

func (k marshalerMethodKind) name() string {
	switch k {
	case methodMarshalJSON:
		return "MarshalJSON"
	case methodUnmarshalJSON:
		return "UnmarshalJSON"
	case methodMarshalText:
		return "MarshalText"
	case methodUnmarshalText:
		return "UnmarshalText"
	default:
		return "Marshal"
	}
}

func (k marshalerMethodKind) isMarshal() bool {
	return k == methodMarshalJSON || k == methodMarshalText
}

type resolvedTypeDef struct {
	expr                  ast.Expr
	file                  *resolvedFile
	declFile              string
	typeParams            []string
	declLine              int
	isAlias               bool
	ignoreCustomMarshaler bool
}

type resolvedStructDef struct {
	st                    *ast.StructType
	file                  *resolvedFile
	name                  string
	declFile              string
	typeParams            []string
	declLine              int
	isAlias               bool
	ignoreCustomMarshaler bool
}

type resolvedFile struct {
	astFile    *ast.File
	pkg        *resolvedPackage
	imports    map[string]string
	relToRoot  string
	dotImports []string
}

type resolvedPackage struct {
	types        map[string]resolvedTypeDef
	structs      map[string]resolvedStructDef
	marshalers   map[string]marshalerInfo
	fset         *token.FileSet
	dir          string
	importPath   string
	declaredName string
	modDir       string
	files        []*resolvedFile
}

func (p *resolvedPackage) typeKey(name string) string {
	if p == nil {
		return name
	}
	if p.importPath != "" {
		return p.importPath + "." + name
	}
	if p.dir != "" {
		return p.dir + "." + name
	}
	return name
}

type goReplace struct {
	oldPath string
	newDir  string // canonical backend path
}

type moduleMapping struct {
	modulePath string
	dir        string // canonical backend path ("" for git repo root)
}

type pkgBackend interface {
	readDirGoFiles(dir string) ([]backendGoFile, error)
	readDirDeclaredName(dir string) (name string, found bool, err error)
}

type backendGoFile struct {
	relToRoot string
	content   []byte
}

type pkgResolver struct {
	backend         pkgBackend
	moduleDirSet    map[string]bool
	modReplaces     map[string][]goReplace
	pkgCache        map[string]*resolvedPackage
	dirNameCache    map[string]string
	dirHasPkgCache  map[string]bool
	dirToImportPath map[string]string
	fset            *token.FileSet
	modules         []moduleMapping // sorted longest modulePath first
	workReplaces    []goReplace     // go.work replaces (highest precedence)
	allReplaces     []goReplace     // sorted longest oldPath first
}

func newPkgResolver(backend pkgBackend, fset *token.FileSet) *pkgResolver {
	if fset == nil {
		fset = token.NewFileSet()
	}
	return &pkgResolver{
		backend:         backend,
		moduleDirSet:    make(map[string]bool),
		modReplaces:     make(map[string][]goReplace),
		pkgCache:        make(map[string]*resolvedPackage),
		dirNameCache:    make(map[string]string),
		dirHasPkgCache:  make(map[string]bool),
		dirToImportPath: make(map[string]string),
		fset:            fset,
	}
}

func (r *pkgResolver) addModule(modPath, dir string) {
	if modPath == "" {
		return
	}
	cleanDir := canonicalBackendDir(dir)
	for _, existing := range r.modules {
		if existing.modulePath == modPath && existing.dir == cleanDir {
			return
		}
	}
	r.modules = append(r.modules, moduleMapping{modulePath: modPath, dir: cleanDir})
	r.moduleDirSet[cleanDir] = true
}

func (r *pkgResolver) addWorkReplace(oldPath, newDir string) {
	if oldPath == "" || newDir == "" {
		return
	}
	r.workReplaces = append(r.workReplaces, goReplace{oldPath: oldPath, newDir: canonicalBackendDir(newDir)})
}

func (r *pkgResolver) addModReplace(modDir, oldPath, newDir string) {
	if oldPath == "" || newDir == "" {
		return
	}
	cleanMod := canonicalBackendDir(modDir)
	rep := goReplace{oldPath: oldPath, newDir: canonicalBackendDir(newDir)}
	r.modReplaces[cleanMod] = append(r.modReplaces[cleanMod], rep)
	r.allReplaces = append(r.allReplaces, rep)
}

func (r *pkgResolver) finalize() {
	sort.Slice(r.modules, func(i, j int) bool {
		if len(r.modules[i].modulePath) != len(r.modules[j].modulePath) {
			return len(r.modules[i].modulePath) > len(r.modules[j].modulePath)
		}
		return r.modules[i].dir > r.modules[j].dir
	})
	sortReplaces(r.workReplaces)
	sortReplaces(r.allReplaces)
	for k := range r.modReplaces {
		sortReplaces(r.modReplaces[k])
	}
}

func sortReplaces(reps []goReplace) {
	sort.Slice(reps, func(i, j int) bool {
		if len(reps[i].oldPath) != len(reps[j].oldPath) {
			return len(reps[i].oldPath) > len(reps[j].oldPath)
		}
		return reps[i].newDir > reps[j].newDir
	})
}

func (r *pkgResolver) resolveImportDir(impPath, fromModDir string) (string, bool) {
	if impPath == "" {
		return "", false
	}
	if dir, ok := matchReplace(impPath, r.workReplaces); ok {
		return dir, true
	}
	if fromModDir != "" {
		if reps, exists := r.modReplaces[canonicalBackendDir(fromModDir)]; exists {
			if dir, ok := matchReplace(impPath, reps); ok {
				return dir, true
			}
		}
	}
	if reps, exists := r.modReplaces[""]; exists && fromModDir != "" {
		if dir, ok := matchReplace(impPath, reps); ok {
			return dir, true
		}
	}
	if dir, ok := matchReplace(impPath, r.allReplaces); ok {
		return dir, true
	}
	for _, m := range r.modules {
		candDir, ok := matchModuleDir(impPath, m)
		if !ok {
			continue
		}
		if r.crossesNestedModule(m.dir, candDir) {
			continue
		}
		return candDir, true
	}
	return "", false
}

func matchReplace(impPath string, reps []goReplace) (string, bool) {
	for _, rep := range reps {
		if impPath == rep.oldPath {
			return rep.newDir, true
		}
		if sub, ok := strings.CutPrefix(impPath, rep.oldPath+"/"); ok && sub != "" {
			return joinBackendDir(rep.newDir, sub), true
		}
	}
	return "", false
}

func matchModuleDir(impPath string, m moduleMapping) (string, bool) {
	if impPath == m.modulePath {
		return m.dir, true
	}
	sub, ok := strings.CutPrefix(impPath, m.modulePath+"/")
	if !ok || sub == "" {
		return "", false
	}
	return joinBackendDir(m.dir, sub), true
}

func (r *pkgResolver) crossesNestedModule(modDir, candDir string) bool {
	if candDir == modDir {
		return false
	}
	for other := range r.moduleDirSet {
		if other == modDir {
			continue
		}
		if isStrictDescendantDir(modDir, other) && (other == candDir || isStrictDescendantDir(other, candDir)) {
			return true
		}
	}
	return false
}

func isStrictDescendantDir(parent, child string) bool {
	if parent == "" {
		return child != "" && !strings.HasPrefix(child, "..")
	}
	return strings.HasPrefix(child, parent+"/")
}

func (r *pkgResolver) inferImportPath(dir string) (impPath, modDir string) {
	cleanDir := canonicalBackendDir(dir)
	if cached, ok := r.dirToImportPath[cleanDir]; ok {
		return cached, r.findOwningModDir(cleanDir)
	}
	bestModLen := -1
	bestImp := ""
	bestModDir := ""
	for _, m := range r.modules {
		if m.dir == cleanDir {
			if len(m.dir) >= bestModLen {
				bestModLen = len(m.dir)
				bestImp = m.modulePath
				bestModDir = m.dir
			}
			continue
		}
		if isStrictDescendantDir(m.dir, cleanDir) {
			sub := cleanDir
			if m.dir != "" {
				sub = strings.TrimPrefix(cleanDir, m.dir+"/")
			}
			if len(m.dir) >= bestModLen {
				bestModLen = len(m.dir)
				bestImp = m.modulePath + "/" + sub
				bestModDir = m.dir
			}
		}
	}
	if bestImp != "" {
		r.dirToImportPath[cleanDir] = bestImp
	}
	return bestImp, bestModDir
}

func (r *pkgResolver) findOwningModDir(cleanDir string) string {
	bestLen := -1
	best := ""
	for modDir := range r.moduleDirSet {
		if modDir == cleanDir || isStrictDescendantDir(modDir, cleanDir) {
			if len(modDir) >= bestLen {
				bestLen = len(modDir)
				best = modDir
			}
		}
	}
	return best
}

func (r *pkgResolver) declaredPkgName(impPath, fromModDir string) (name string, found bool, err error) {
	dir, ok := r.resolveImportDir(impPath, fromModDir)
	if !ok {
		return "", false, nil
	}
	return r.declaredPkgNameForDir(dir)
}

func (r *pkgResolver) declaredPkgNameForDir(dir string) (name string, found bool, err error) {
	cleanDir := canonicalBackendDir(dir)
	if exists, cached := r.dirHasPkgCache[cleanDir]; cached {
		return r.dirNameCache[cleanDir], exists, nil
	}
	if pkg, loaded := r.pkgCache[cleanDir]; loaded {
		r.dirHasPkgCache[cleanDir] = pkg != nil && pkg.declaredName != ""
		if pkg != nil {
			r.dirNameCache[cleanDir] = pkg.declaredName
			return pkg.declaredName, pkg.declaredName != "", nil
		}
		return "", false, nil
	}
	name, found, err = r.backend.readDirDeclaredName(cleanDir)
	if err != nil {
		return "", false, err
	}
	r.dirHasPkgCache[cleanDir] = found
	r.dirNameCache[cleanDir] = name
	return name, found, nil
}

func (r *pkgResolver) loadImportPackage(impPath, fromModDir string) (*resolvedPackage, error) {
	dir, ok := r.resolveImportDir(impPath, fromModDir)
	if !ok {
		return nil, nil
	}
	pkg, err := r.loadPackageDir(dir, impPath)
	if err != nil {
		return nil, err
	}
	return pkg, nil
}

func (r *pkgResolver) loadPackageDir(dir, impPath string) (*resolvedPackage, error) {
	cleanDir := canonicalBackendDir(dir)
	if cached, ok := r.pkgCache[cleanDir]; ok {
		if cached != nil && cached.importPath == "" && impPath != "" {
			cached.importPath = impPath
		}
		return cached, nil
	}

	rawFiles, err := r.backend.readDirGoFiles(cleanDir)
	if err != nil {
		return nil, err
	}
	if len(rawFiles) == 0 {
		r.pkgCache[cleanDir] = nil
		return nil, nil
	}

	inferredImp, modDir := r.inferImportPath(cleanDir)
	if impPath == "" {
		impPath = inferredImp
	}

	pkg, err := r.buildPackage(cleanDir, impPath, modDir, rawFiles)
	if err != nil {
		return nil, err
	}
	r.pkgCache[cleanDir] = pkg
	if pkg != nil && pkg.declaredName != "" {
		r.dirHasPkgCache[cleanDir] = true
		r.dirNameCache[cleanDir] = pkg.declaredName
	}
	return pkg, nil
}

func (r *pkgResolver) seedParsedPackage(dir, impPath, modDir string, files []*resolvedFile) *resolvedPackage {
	cleanDir := canonicalBackendDir(dir)
	pkg := &resolvedPackage{
		dir:        cleanDir,
		importPath: impPath,
		modDir:     modDir,
		types:      make(map[string]resolvedTypeDef),
		structs:    make(map[string]resolvedStructDef),
		marshalers: make(map[string]marshalerInfo),
		fset:       r.fset,
	}
	for _, rf := range files {
		if pkg.declaredName == "" && rf.astFile.Name != nil {
			pkg.declaredName = rf.astFile.Name.Name
		}
		rf.pkg = pkg
		pkg.files = append(pkg.files, rf)
	}
	populatePackageDefs(pkg)
	r.pkgCache[cleanDir] = pkg
	if pkg.declaredName != "" {
		r.dirHasPkgCache[cleanDir] = true
		r.dirNameCache[cleanDir] = pkg.declaredName
	}
	return pkg
}

func (r *pkgResolver) buildPackage(cleanDir, impPath, modDir string, rawFiles []backendGoFile) (*resolvedPackage, error) {
	sort.Slice(rawFiles, func(i, j int) bool {
		return rawFiles[i].relToRoot < rawFiles[j].relToRoot
	})

	var files []*resolvedFile
	for i := range rawFiles {
		rf := rawFiles[i]
		if hasBuildIgnoreDirective(rf.content) {
			continue
		}
		af, err := parser.ParseFile(r.fset, rf.relToRoot, rf.content, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("kit/eventcheck: parse %s: %w", rf.relToRoot, err)
		}
		if af.Name != nil && strings.HasSuffix(af.Name.Name, "_test") {
			continue
		}
		imports, dotImports, impErr := r.collectFileImportsResolved(af, modDir)
		if impErr != nil {
			return nil, impErr
		}
		files = append(files, &resolvedFile{
			astFile:    af,
			relToRoot:  rf.relToRoot,
			imports:    imports,
			dotImports: dotImports,
		})
	}
	if len(files) == 0 {
		return nil, nil
	}
	return r.seedParsedPackage(cleanDir, impPath, modDir, files), nil
}

func (r *pkgResolver) collectFileImportsResolved(af *ast.File, fromModDir string) (imports map[string]string, dotImports []string, err error) {
	imports = make(map[string]string, len(af.Imports))
	var verImports []string
	for _, imp := range af.Imports {
		impPath := strings.Trim(imp.Path.Value, `"`)
		if impPath == "" {
			continue
		}
		if imp.Name != nil {
			switch imp.Name.Name {
			case "_":
			case ".":
				dotImports = append(dotImports, impPath)
			default:
				imports[imp.Name.Name] = impPath
			}
			continue
		}
		if r != nil {
			declName, found, declErr := r.declaredPkgName(impPath, fromModDir)
			if declErr != nil {
				return nil, nil, declErr
			}
			if found && declName != "" {
				imports[declName] = impPath
				continue
			}
		}
		last := path.Base(impPath)
		if majorVerPathRegexp.MatchString(last) {
			verImports = append(verImports, impPath)
			continue
		}
		imports[last] = impPath
	}
	registerVersionImportFallbacks(imports, verImports)
	return imports, dotImports, nil
}

func populatePackageDefs(pkg *resolvedPackage) {
	for _, rf := range pkg.files {
		collectFileTypeDefs(pkg, rf)
		collectFileMarshalers(pkg, rf)
	}
}

func collectFileTypeDefs(pkg *resolvedPackage, rf *resolvedFile) {
	for _, decl := range rf.astFile.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}
		genIgnore := hasIgnoreCustomMarshaler(genDecl.Doc)
		for _, spec := range genDecl.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			typeIgnore := genIgnore || hasIgnoreCustomMarshaler(ts.Doc, ts.Comment)
			params := extractTypeParams(ts.TypeParams)
			line := pkg.fset.Position(ts.Name.Pos()).Line
			if typeIgnore {
				mi := pkg.marshalers[ts.Name.Name]
				mi.ignoreType = true
				pkg.marshalers[ts.Name.Name] = mi
			}
			if st, isStruct := ts.Type.(*ast.StructType); isStruct {
				pkg.structs[ts.Name.Name] = resolvedStructDef{
					name:                  ts.Name.Name,
					st:                    st,
					typeParams:            params,
					isAlias:               ts.Assign.IsValid(),
					ignoreCustomMarshaler: typeIgnore,
					file:                  rf,
					declFile:              rf.relToRoot,
					declLine:              line,
				}
				continue
			}
			pkg.types[ts.Name.Name] = resolvedTypeDef{
				expr:                  ts.Type,
				typeParams:            params,
				isAlias:               ts.Assign.IsValid(),
				ignoreCustomMarshaler: typeIgnore,
				file:                  rf,
				declFile:              rf.relToRoot,
				declLine:              line,
			}
		}
	}
}

func collectFileMarshalers(pkg *resolvedPackage, rf *resolvedFile) {
	for _, decl := range rf.astFile.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
			continue
		}
		kind, matched := matchMarshalerFunc(fn)
		if !matched {
			continue
		}
		recvName := receiverBaseTypeName(fn.Recv.List[0].Type)
		if recvName == "" {
			continue
		}
		ignored := hasIgnoreCustomMarshaler(fn.Doc)
		line := pkg.fset.Position(fn.Name.Pos()).Line
		mi := pkg.marshalers[recvName]
		mi.setMethod(kind, rf.relToRoot, line, ignored)
		pkg.marshalers[recvName] = mi
	}
}

func matchMarshalerFunc(fn *ast.FuncDecl) (marshalerMethodKind, bool) {
	switch fn.Name.Name {
	case "MarshalJSON":
		return methodMarshalJSON, isMarshalFuncSig(fn.Type)
	case "MarshalText":
		return methodMarshalText, isMarshalFuncSig(fn.Type)
	case "UnmarshalJSON":
		return methodUnmarshalJSON, isUnmarshalFuncSig(fn.Type)
	case "UnmarshalText":
		return methodUnmarshalText, isUnmarshalFuncSig(fn.Type)
	default:
		return 0, false
	}
}

func isMarshalFuncSig(ft *ast.FuncType) bool {
	if ft == nil || countFuncFields(ft.Params) != 0 || countFuncFields(ft.Results) != 2 {
		return false
	}
	res := flattenFuncFieldTypes(ft.Results)
	return isByteSliceExpr(res[0]) && isErrorIdent(res[1])
}

func isUnmarshalFuncSig(ft *ast.FuncType) bool {
	if ft == nil || countFuncFields(ft.Params) != 1 || countFuncFields(ft.Results) != 1 {
		return false
	}
	params := flattenFuncFieldTypes(ft.Params)
	res := flattenFuncFieldTypes(ft.Results)
	return isByteSliceExpr(params[0]) && isErrorIdent(res[0])
}

func countFuncFields(fl *ast.FieldList) int {
	if fl == nil {
		return 0
	}
	n := 0
	for _, f := range fl.List {
		if len(f.Names) == 0 {
			n++
			continue
		}
		n += len(f.Names)
	}
	return n
}

func flattenFuncFieldTypes(fl *ast.FieldList) []ast.Expr {
	if fl == nil {
		return nil
	}
	out := make([]ast.Expr, 0, len(fl.List))
	for _, f := range fl.List {
		if len(f.Names) == 0 {
			out = append(out, f.Type)
			continue
		}
		for range f.Names {
			out = append(out, f.Type)
		}
	}
	return out
}

func isByteSliceExpr(expr ast.Expr) bool {
	arr, ok := expr.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	id, ok := arr.Elt.(*ast.Ident)
	return ok && (id.Name == "byte" || id.Name == "uint8")
}

func isErrorIdent(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "error"
}

func receiverBaseTypeName(expr ast.Expr) string {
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
		default:
			return ""
		}
	}
}

func hasIgnoreCustomMarshaler(groups ...*ast.CommentGroup) bool {
	for _, g := range groups {
		if g == nil {
			continue
		}
		for _, c := range g.List {
			if commentHasIgnoreCustomMarshaler(c.Text) {
				return true
			}
		}
	}
	return false
}

func commentHasIgnoreCustomMarshaler(raw string) bool {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "//") {
		text = strings.TrimSpace(strings.TrimPrefix(text, "//"))
	} else if strings.HasPrefix(text, "/*") && strings.HasSuffix(text, "*/") {
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/"))
	}
	if !strings.HasPrefix(text, ignoreCustomMarshalerToken) {
		return false
	}
	if len(text) == len(ignoreCustomMarshalerToken) {
		return true
	}
	next := text[len(ignoreCustomMarshalerToken)]
	return next == ' ' || next == '\t' || next == ':' || next == '-' || next == '(' || next == ';'
}

func hasBuildIgnoreDirective(src []byte) bool {
	lines := bytes.SplitSeq(src, []byte{'\n'})
	for rawLine := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(string(rawLine), "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "package ") || strings.HasPrefix(line, "package\t") {
			return false
		}
		if strings.HasPrefix(line, "//go:build") {
			expr := strings.TrimSpace(strings.TrimPrefix(line, "//go:build"))
			if expr == "ignore" {
				return true
			}
			continue
		}
		if strings.HasPrefix(line, "// +build") {
			fields := strings.Fields(strings.TrimPrefix(line, "// +build"))
			if len(fields) == 1 && fields[0] == "ignore" {
				return true
			}
		}
	}
	return false
}

// --- go.mod / go.work parsing ---

type rawGoReplace struct {
	oldPath   string
	newTarget string
	newVer    string
}

func parseGoModFull(raw []byte) (modulePath string, replaces []rawGoReplace) {
	inReplaceBlock := false
	for rawLine := range strings.SplitSeq(string(raw), "\n") {
		line := stripGoModComment(rawLine)
		if line == "" {
			continue
		}
		if inReplaceBlock {
			if line == ")" {
				inReplaceBlock = false
				continue
			}
			if rep, ok := parseReplaceSpec(line); ok {
				replaces = append(replaces, rep)
			}
			continue
		}
		if isBlockStart(line, "replace") {
			inReplaceBlock = true
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" && modulePath == "" {
			modulePath = unquoteGoModToken(fields[1])
			continue
		}
		if len(fields) >= 4 && fields[0] == "replace" {
			if rep, ok := parseReplaceSpec(strings.TrimPrefix(line, "replace")); ok {
				replaces = append(replaces, rep)
			}
		}
	}
	return modulePath, replaces
}

func parseGoWorkFull(raw []byte) (uses []string, replaces []rawGoReplace) {
	state := goWorkNone
	for rawLine := range strings.SplitSeq(string(raw), "\n") {
		line := stripGoModComment(rawLine)
		if line == "" {
			continue
		}
		if state != goWorkNone {
			if line == ")" {
				state = goWorkNone
				continue
			}
			appendGoWorkBlockLine(state, line, &uses, &replaces)
			continue
		}
		state = parseGoWorkTopLine(line, &uses, &replaces)
	}
	return uses, replaces
}

type goWorkBlockState int

const (
	goWorkNone goWorkBlockState = iota
	goWorkUse
	goWorkReplace
)

func appendGoWorkBlockLine(state goWorkBlockState, line string, uses *[]string, replaces *[]rawGoReplace) {
	switch state {
	case goWorkUse:
		fields := strings.Fields(line)
		if len(fields) >= 1 {
			*uses = append(*uses, unquoteGoModToken(fields[0]))
		}
	case goWorkReplace:
		if rep, ok := parseReplaceSpec(line); ok {
			*replaces = append(*replaces, rep)
		}
	case goWorkNone:
	}
}

func parseGoWorkTopLine(line string, uses *[]string, replaces *[]rawGoReplace) goWorkBlockState {
	if isBlockStart(line, "use") {
		return goWorkUse
	}
	if isBlockStart(line, "replace") {
		return goWorkReplace
	}
	fields := strings.Fields(line)
	if len(fields) >= 2 && fields[0] == "use" {
		*uses = append(*uses, unquoteGoModToken(fields[1]))
		return goWorkNone
	}
	if len(fields) >= 4 && fields[0] == "replace" {
		if rep, ok := parseReplaceSpec(strings.TrimPrefix(line, "replace")); ok {
			*replaces = append(*replaces, rep)
		}
	}
	return goWorkNone
}

func stripGoModComment(rawLine string) string {
	line := rawLine
	if idx := strings.Index(line, "//"); idx >= 0 {
		line = line[:idx]
	}
	return strings.TrimSpace(line)
}

func isBlockStart(line, keyword string) bool {
	if !strings.HasPrefix(line, keyword) {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, keyword))
	return rest == "("
}

func parseReplaceSpec(spec string) (rawGoReplace, bool) {
	left, right, ok := strings.Cut(spec, "=>")
	if !ok {
		return rawGoReplace{}, false
	}
	leftFields := strings.Fields(strings.TrimSpace(left))
	rightFields := strings.Fields(strings.TrimSpace(right))
	if len(leftFields) == 0 || len(rightFields) == 0 {
		return rawGoReplace{}, false
	}
	rep := rawGoReplace{
		oldPath:   unquoteGoModToken(leftFields[0]),
		newTarget: unquoteGoModToken(rightFields[0]),
	}
	if len(rightFields) >= 2 {
		rep.newVer = unquoteGoModToken(rightFields[1])
	}
	return rep, rep.oldPath != "" && rep.newTarget != ""
}

func isLocalReplaceTarget(target, ver string) bool {
	if ver != "" || target == "" {
		return false
	}
	return strings.HasPrefix(target, "./") ||
		strings.HasPrefix(target, "../") ||
		strings.HasPrefix(target, "/") ||
		target == "." ||
		target == ".."
}

func unquoteGoModToken(tok string) string {
	tok = strings.TrimSpace(tok)
	if unq, err := strconv.Unquote(tok); err == nil {
		return unq
	}
	return tok
}

func canonicalBackendDir(dir string) string {
	cleaned := path.Clean(filepath.ToSlash(strings.TrimSpace(dir)))
	if cleaned == "." || cleaned == "" {
		return ""
	}
	return strings.TrimSuffix(cleaned, "/")
}

func joinBackendDir(base, sub string) string {
	if base == "" {
		return canonicalBackendDir(sub)
	}
	if sub == "" {
		return canonicalBackendDir(base)
	}
	return canonicalBackendDir(base + "/" + sub)
}

// --- Filesystem backend ---

type fsPkgBackend struct {
	displayRoot string
}

func buildFSResolver(root string, fset *token.FileSet) (*pkgResolver, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		absRoot = filepath.Clean(root)
	}
	absRoot = evalSymlinksOrAbs(absRoot)

	res := newPkgResolver(&fsPkgBackend{displayRoot: absRoot}, fset)

	visitedMods := make(map[string]bool)
	visitedWorks := make(map[string]bool)

	if err := walkFSModules(absRoot, res, visitedMods, visitedWorks); err != nil {
		return nil, err
	}
	if err := walkAncestorFSModules(absRoot, res, visitedMods, visitedWorks); err != nil {
		return nil, err
	}

	res.finalize()
	return res, nil
}

func walkFSModules(scanRoot string, res *pkgResolver, visitedMods, visitedWorks map[string]bool) error {
	rootFS, err := os.OpenRoot(scanRoot)
	if err != nil {
		return fmt.Errorf("kit/eventcheck: open root %s: %w", scanRoot, err)
	}
	defer func() {
		_ = rootFS.Close()
	}()

	return filepath.WalkDir(scanRoot, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if shouldSkipDiscoverDir(p, d.Name(), scanRoot) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(scanRoot, p)
		if relErr != nil {
			return nil
		}
		slashed := filepath.ToSlash(rel)
		switch d.Name() {
		case "go.mod":
			return loadFSGoMod(rootFS, slashed, filepath.Dir(p), res, visitedMods)
		case "go.work":
			return loadFSGoWork(rootFS, slashed, filepath.Dir(p), res, visitedMods, visitedWorks)
		}
		return nil
	})
}

func walkAncestorFSModules(startAbs string, res *pkgResolver, visitedMods, visitedWorks map[string]bool) error {
	cur := startAbs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		if err := tryLoadParentFSFile(parent, "go.mod", res, visitedMods, visitedWorks); err != nil {
			return err
		}
		if err := tryLoadParentFSFile(parent, "go.work", res, visitedMods, visitedWorks); err != nil {
			return err
		}
		cur = parent
	}
	return nil
}

func tryLoadParentFSFile(parent, name string, res *pkgResolver, visitedMods, visitedWorks map[string]bool) error {
	full := filepath.Join(parent, name)
	info, statErr := os.Stat(full)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("kit/eventcheck: stat %s: %w", full, statErr)
	}
	if info.IsDir() {
		return nil
	}
	parentFS, err := os.OpenRoot(parent)
	if err != nil {
		return fmt.Errorf("kit/eventcheck: open parent root %s: %w", parent, err)
	}
	defer func() {
		_ = parentFS.Close()
	}()
	if name == "go.mod" {
		return loadFSGoMod(parentFS, "go.mod", parent, res, visitedMods)
	}
	return loadFSGoWork(parentFS, "go.work", parent, res, visitedMods, visitedWorks)
}

func loadFSGoMod(rootFS *os.Root, relSlash, modAbsDir string, res *pkgResolver, visitedMods map[string]bool) error {
	cleanDir := canonicalBackendDir(evalSymlinksOrAbs(modAbsDir))
	if visitedMods[cleanDir] {
		return nil
	}
	raw, ok, err := readRootFileCapped(rootFS, relSlash, maxGoModBytes)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	visitedMods[cleanDir] = true
	modPath, replaces := parseGoModFull(raw)
	if modPath != "" {
		res.addModule(modPath, cleanDir)
	}
	for _, rep := range replaces {
		if !isLocalReplaceTarget(rep.newTarget, rep.newVer) {
			continue
		}
		targetAbs := resolveFSLocalTarget(modAbsDir, rep.newTarget)
		res.addModReplace(cleanDir, rep.oldPath, targetAbs)
		if err := tryLoadFSGoModDir(targetAbs, res, visitedMods); err != nil {
			return err
		}
	}
	return nil
}

func loadFSGoWork(rootFS *os.Root, relSlash, workAbsDir string, res *pkgResolver, visitedMods, visitedWorks map[string]bool) error {
	cleanDir := canonicalBackendDir(evalSymlinksOrAbs(workAbsDir))
	if visitedWorks[cleanDir] {
		return nil
	}
	raw, ok, err := readRootFileCapped(rootFS, relSlash, maxGoModBytes)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	visitedWorks[cleanDir] = true
	uses, replaces := parseGoWorkFull(raw)
	for _, useRel := range uses {
		useAbs := resolveFSLocalTarget(workAbsDir, useRel)
		if err := tryLoadFSGoModDir(useAbs, res, visitedMods); err != nil {
			return err
		}
	}
	for _, rep := range replaces {
		if !isLocalReplaceTarget(rep.newTarget, rep.newVer) {
			continue
		}
		targetAbs := resolveFSLocalTarget(workAbsDir, rep.newTarget)
		res.addWorkReplace(rep.oldPath, targetAbs)
		if err := tryLoadFSGoModDir(targetAbs, res, visitedMods); err != nil {
			return err
		}
	}
	return nil
}

func tryLoadFSGoModDir(absDir string, res *pkgResolver, visitedMods map[string]bool) error {
	info, err := os.Stat(filepath.Join(absDir, "go.mod"))
	if err != nil || info.IsDir() {
		return nil
	}
	modFS, err := os.OpenRoot(absDir)
	if err != nil {
		return nil
	}
	defer func() {
		_ = modFS.Close()
	}()
	return loadFSGoMod(modFS, "go.mod", absDir, res, visitedMods)
}

func resolveFSLocalTarget(baseAbs, target string) string {
	if filepath.IsAbs(target) {
		return evalSymlinksOrAbs(target)
	}
	return evalSymlinksOrAbs(filepath.Join(baseAbs, filepath.FromSlash(target)))
}

func (b *fsPkgBackend) readDirGoFiles(dir string) ([]backendGoFile, error) {
	absDir := filepath.FromSlash(dir)
	if dir == "" {
		absDir = string(filepath.Separator)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("kit/eventcheck: stat package dir %s: %w", absDir, err)
	}
	if !info.IsDir() {
		return nil, nil
	}
	dirFS, err := os.OpenRoot(absDir)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: open package dir %s: %w", absDir, err)
	}
	defer func() {
		_ = dirFS.Close()
	}()

	entries, err := os.ReadDir(absDir)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: readdir %s: %w", absDir, err)
	}

	var files []backendGoFile
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if !isEventGoFileName(entry.Name()) {
			continue
		}
		raw, ok, readErr := readRootFileCapped(dirFS, entry.Name(), maxGoFileBytes)
		if readErr != nil {
			return nil, readErr
		}
		if !ok {
			continue
		}
		rel := filepath.Join(absDir, entry.Name())
		if r, rErr := filepath.Rel(b.displayRoot, rel); rErr == nil && !strings.HasPrefix(r, "..") {
			rel = r
		}
		files = append(files, backendGoFile{
			relToRoot: filepath.ToSlash(rel),
			content:   raw,
		})
	}
	return files, nil
}

func (b *fsPkgBackend) readDirDeclaredName(dir string) (name string, found bool, err error) {
	absDir := filepath.FromSlash(dir)
	if dir == "" {
		absDir = string(filepath.Separator)
	}
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return "", false, nil
	}
	dirFS, err := os.OpenRoot(absDir)
	if err != nil {
		return "", false, nil
	}
	defer func() {
		_ = dirFS.Close()
	}()
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !isEventGoFileName(entry.Name()) {
			continue
		}
		raw, ok, readErr := readRootFileCapped(dirFS, entry.Name(), maxGoFileBytes)
		if readErr != nil || !ok || hasBuildIgnoreDirective(raw) {
			continue
		}
		fset := token.NewFileSet()
		af, pErr := parser.ParseFile(fset, entry.Name(), raw, parser.PackageClauseOnly)
		if pErr != nil || af.Name == nil {
			continue
		}
		if strings.HasSuffix(af.Name.Name, "_test") {
			continue
		}
		return af.Name.Name, true, nil
	}
	return "", false, nil
}

// --- Git tree backend ---

type gitTreeBlobMeta struct {
	sha     string
	relPath string
	size    int64
}

type gitPkgBackend struct {
	dirFiles map[string][]gitTreeBlobMeta
	workDir  string
	prefix   string
}

func buildGitResolver(ctx context.Context, workDir, treeOID, prefix string, fset *token.FileSet) (*pkgResolver, error) {
	out, err := runGit(ctx, workDir, nil, "ls-tree", "-l", "-r", "-z", treeOID)
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: ls-tree resolver %s: %w", treeOID, err)
	}

	backend := &gitPkgBackend{
		workDir:  workDir,
		prefix:   strings.Trim(prefix, "/"),
		dirFiles: make(map[string][]gitTreeBlobMeta),
	}

	var metaTargets []gitTreeBlobMeta
	for _, rec := range bytes.Split(out, []byte{0}) {
		b, ok := parseSingleTreeRecord(rec, "", nil)
		if !ok || b.size < 0 {
			continue
		}
		base := path.Base(b.relToRoot)
		dir := path.Dir(b.relToRoot)
		if dir == "." {
			dir = ""
		}
		if dir != "" && shouldIgnoreGitResolverDir(dir, backend.prefix) {
			continue
		}
		if base == "go.mod" || base == "go.work" {
			if b.size > maxGoModBytes {
				return nil, fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", b.relToRoot, maxGoModBytes)
			}
			metaTargets = append(metaTargets, gitTreeBlobMeta{sha: b.sha, relPath: b.relToRoot, size: b.size})
			continue
		}
		if isEventGoFileName(base) {
			backend.dirFiles[dir] = append(backend.dirFiles[dir], gitTreeBlobMeta{
				sha:     b.sha,
				relPath: b.relToRoot,
				size:    b.size,
			})
		}
	}

	res := newPkgResolver(backend, fset)
	if len(metaTargets) > 0 {
		contents, readErr := readGitTreeMetasBatch(ctx, workDir, metaTargets)
		if readErr != nil {
			return nil, readErr
		}
		populateGitResolverModules(res, metaTargets, contents)
	}
	res.finalize()
	return res, nil
}

func shouldIgnoreGitResolverDir(dir, prefix string) bool {
	if prefix != "" && (dir == prefix || strings.HasPrefix(dir, prefix+"/")) {
		return false
	}
	return hasIgnoredRelDir(dir)
}

func populateGitResolverModules(res *pkgResolver, metas []gitTreeBlobMeta, contents [][]byte) {
	for i, m := range metas {
		base := path.Base(m.relPath)
		dir := path.Dir(m.relPath)
		if dir == "." {
			dir = ""
		}
		switch base {
		case "go.mod":
			modPath, replaces := parseGoModFull(contents[i])
			if modPath != "" {
				res.addModule(modPath, dir)
			}
			for _, rep := range replaces {
				if !isLocalReplaceTarget(rep.newTarget, rep.newVer) {
					continue
				}
				if targetDir, ok := resolveGitLocalTarget(dir, rep.newTarget); ok {
					res.addModReplace(dir, rep.oldPath, targetDir)
				}
			}
		case "go.work":
			_, replaces := parseGoWorkFull(contents[i])
			for _, rep := range replaces {
				if !isLocalReplaceTarget(rep.newTarget, rep.newVer) {
					continue
				}
				if targetDir, ok := resolveGitLocalTarget(dir, rep.newTarget); ok {
					res.addWorkReplace(rep.oldPath, targetDir)
				}
			}
		}
	}
}

func resolveGitLocalTarget(baseDir, target string) (string, bool) {
	if strings.HasPrefix(target, "/") {
		return "", false
	}
	joined := target
	if baseDir != "" {
		joined = baseDir + "/" + target
	}
	cleaned := path.Clean(filepath.ToSlash(joined))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	if cleaned == "." {
		return "", true
	}
	return cleaned, true
}

func (b *gitPkgBackend) readDirGoFiles(dir string) ([]backendGoFile, error) {
	cleanDir := canonicalBackendDir(dir)
	metas := b.dirFiles[cleanDir]
	if len(metas) == 0 {
		return nil, nil
	}
	for _, m := range metas {
		if m.size > maxGoFileBytes {
			return nil, fmt.Errorf("kit/eventcheck: %s exceeds maximum file size (%d bytes)", m.relPath, maxGoFileBytes)
		}
	}
	contents, err := readGitTreeMetasBatch(context.Background(), b.workDir, metas)
	if err != nil {
		return nil, err
	}
	files := make([]backendGoFile, len(metas))
	for i, m := range metas {
		rel := m.relPath
		if b.prefix != "" {
			if stripped, ok := strings.CutPrefix(m.relPath, b.prefix+"/"); ok {
				rel = stripped
			}
		}
		files[i] = backendGoFile{
			relToRoot: rel,
			content:   contents[i],
		}
	}
	return files, nil
}

func (b *gitPkgBackend) readDirDeclaredName(dir string) (name string, found bool, err error) {
	cleanDir := canonicalBackendDir(dir)
	metas := b.dirFiles[cleanDir]
	if len(metas) == 0 {
		return "", false, nil
	}
	sorted := make([]gitTreeBlobMeta, len(metas))
	copy(sorted, metas)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].relPath < sorted[j].relPath
	})
	for _, m := range sorted {
		if m.size > maxGoFileBytes {
			continue
		}
		contents, err := readGitTreeMetasBatch(context.Background(), b.workDir, []gitTreeBlobMeta{m})
		if err != nil || len(contents) != 1 || hasBuildIgnoreDirective(contents[0]) {
			continue
		}
		fset := token.NewFileSet()
		af, pErr := parser.ParseFile(fset, m.relPath, contents[0], parser.PackageClauseOnly)
		if pErr != nil || af.Name == nil {
			continue
		}
		if strings.HasSuffix(af.Name.Name, "_test") {
			continue
		}
		return af.Name.Name, true, nil
	}
	return "", false, nil
}

func readGitTreeMetasBatch(ctx context.Context, workDir string, metas []gitTreeBlobMeta) ([][]byte, error) {
	if len(metas) == 0 {
		return nil, nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// #nosec G204 -- invokes fixed "git" binary with constant args and validated workDir
	//nolint:gosec // G204: invokes fixed "git" binary with constant args and validated workDir
	cmd := exec.CommandContext(runCtx, "git", "-C", workDir, "cat-file", "--batch")
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("kit/eventcheck: git cat-file stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return nil, fmt.Errorf("kit/eventcheck: git cat-file stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("kit/eventcheck: start git cat-file: %w", err)
	}

	writeErrCh := make(chan error, 1)
	go func() {
		bw := bufio.NewWriter(stdinPipe)
		for _, m := range metas {
			if _, wErr := bw.WriteString(m.sha + "\n"); wErr != nil {
				_ = stdinPipe.Close()
				writeErrCh <- wErr
				return
			}
		}
		fErr := bw.Flush()
		cErr := stdinPipe.Close()
		if fErr != nil {
			writeErrCh <- fErr
			return
		}
		writeErrCh <- cErr
	}()

	results := make([][]byte, len(metas))
	br := bufio.NewReader(stdoutPipe)
	var readErr error
	for i, m := range metas {
		content, rErr := readNextBatchBlob(br, m.relPath, m.size)
		if rErr != nil {
			readErr = rErr
			break
		}
		results[i] = content
	}
	if readErr != nil {
		cancel()
		_ = stdoutPipe.Close()
		_ = stdinPipe.Close()
	}
	waitErr := cmd.Wait()
	writeErr := <-writeErrCh
	if fErr := formatSniffBatchError(ctx, readErr, writeErr, waitErr, stderr.String()); fErr != nil {
		return nil, fErr
	}
	return results, nil
}
