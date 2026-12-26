package eventcheck

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	maxGoModBytes            = 1 << 20 // 1 MiB
	storeImportPrefix        = "eventsalsa.dev/store"
	cqrsPersistenceImport    = "eventsalsa.dev/cqrs/persistence"
	cqrsPostgresImportPrefix = "eventsalsa.dev/cqrs/persistence/postgres"
)

type persistenceMode uint8

const (
	persistenceUnknown persistenceMode = iota
	persistenceEventSourced
	persistenceStateBased
)

type contextSignal struct {
	eventSourced  bool
	stateBased    bool
	hasParseError bool
}

type goModEntry struct {
	modulePrefix string
	targetBase   string
}

type generatedImportCandidate struct {
	relGoDir   string
	importPath string
}

type customFieldSpec struct {
	eventName string
	fieldName string
	version   int
}

type eventmapDirectiveCandidate struct {
	relGoFile    string
	eventDir     string
	customSpecs  []customFieldSpec
	line         int
	inputVersion int
	hasCustom    bool
}

type customCodecFieldSig struct {
	fieldDeclName  string
	parentDeclName string
	eventImport    string
	eventName      string
	valueType      string
	tagWireKey     string
	line           int
}

type eventmapGeneratedCandidate struct {
	relGoDir         string
	relGoFile        string
	imports          []string
	customFields     []customCodecFieldSig
	customCodecsLine int
	hasCustomCodecs  bool
}

type eventmapDirective struct {
	file         string
	customSpecs  []customFieldSpec
	line         int
	inputVersion int
	hasCustom    bool
}

type customCodecField struct {
	file           string
	fieldDeclName  string
	parentDeclName string
	eventRootDir   string
	eventName      string
	valueType      string
	tagWireKey     string
	eventVersion   int
	line           int
}

type eventmapGeneratedFile struct {
	versions         map[int]bool
	file             string
	customFields     []customCodecField
	customCodecsLine int
	hasCustomCodecs  bool
}

type eventmapRootConfig struct {
	directives     []eventmapDirective
	generatedFiles []eventmapGeneratedFile
}

type sniffCollector struct {
	dirSignals     map[string]contextSignal
	goMods         []goModEntry
	rawGenDirs     []string
	genImports     []generatedImportCandidate
	directives     []eventmapDirectiveCandidate
	generatedFiles []eventmapGeneratedCandidate
}

func (c *sniffCollector) markDirSignal(goDir string, eventSourced, stateBased, hasParseError bool) {
	if !eventSourced && !stateBased && !hasParseError {
		return
	}
	if c.dirSignals == nil {
		c.dirSignals = make(map[string]contextSignal)
	}
	sig := c.dirSignals[goDir]
	sig.eventSourced = sig.eventSourced || eventSourced
	sig.stateBased = sig.stateBased || stateBased
	sig.hasParseError = sig.hasParseError || hasParseError
	c.dirSignals[goDir] = sig
}

func (c *sniffCollector) inspectPersistenceSignals(slashedFile, goDir string, raw []byte) {
	if path.Base(slashedFile) == "event_mapping.gen.go" {
		c.markDirSignal(goDir, true, false, false)
	}
	if !bytes.Contains(raw, []byte("eventsalsa.dev/")) {
		return
	}
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, slashedFile, raw, parser.ImportsOnly)
	if err != nil {
		c.markDirSignal(goDir, false, false, true)
		return
	}
	var es, sb bool
	for _, imp := range af.Imports {
		impPath, uErr := strconv.Unquote(imp.Path.Value)
		if uErr != nil {
			continue
		}
		if isEventSourcedImport(impPath) {
			es = true
		} else if isStateBasedImport(impPath) {
			sb = true
		}
	}
	c.markDirSignal(goDir, es, sb, false)
}

func isEventSourcedImport(impPath string) bool {
	return impPath == storeImportPrefix ||
		strings.HasPrefix(impPath, storeImportPrefix+"/") ||
		impPath == cqrsPostgresImportPrefix ||
		strings.HasPrefix(impPath, cqrsPostgresImportPrefix+"/")
}

func isStateBasedImport(impPath string) bool {
	return impPath == cqrsPersistenceImport
}

func classifyContextPersistence(targetLoc string, emCfg *eventmapRootConfig, dirSignals map[string]contextSignal) persistenceMode {
	if emCfg != nil && (len(emCfg.directives) > 0 || len(emCfg.generatedFiles) > 0) {
		return persistenceEventSourced
	}
	ctxRoot := contextRootFromEventDir(targetLoc)
	var es, sb, parseErr bool
	for dir, sig := range dirSignals {
		if !dirWithinContext(dir, ctxRoot) {
			continue
		}
		if sig.eventSourced {
			es = true
		}
		if sig.stateBased {
			sb = true
		}
		if sig.hasParseError {
			parseErr = true
		}
	}
	if es {
		return persistenceEventSourced
	}
	if parseErr {
		return persistenceUnknown
	}
	if sb {
		return persistenceStateBased
	}
	return persistenceUnknown
}

func dirWithinContext(goDir, ctxRoot string) bool {
	if ctxRoot == "." || ctxRoot == "" {
		return true
	}
	if goDir == "" || goDir == "." {
		return false
	}
	return goDir == ctxRoot || strings.HasPrefix(goDir, ctxRoot+"/")
}

func (c *sniffCollector) addGoMod(relGoModDir, modToScanRel, modulePath string) {
	if modulePath == "" {
		return
	}
	if modToScanRel == "" {
		c.goMods = append(c.goMods, goModEntry{
			modulePrefix: modulePath,
			targetBase:   strings.Trim(relGoModDir, "/"),
		})
		return
	}
	trimmedSub := strings.Trim(modToScanRel, "/")
	c.goMods = append(c.goMods, goModEntry{
		modulePrefix: modulePath + "/" + trimmedSub,
		targetBase:   "",
	})
}

func (c *sniffCollector) inspectGoFile(relGoFile string, raw []byte) error {
	slashedFile := filepath.ToSlash(relGoFile)
	goDir := path.Dir(slashedFile)
	if goDir == "." {
		goDir = ""
	}
	c.inspectPersistenceSignals(slashedFile, goDir, raw)

	if !bytes.Contains(raw, []byte("eventmap-gen")) {
		return nil
	}

	if hasEventmapGenDirective(raw) {
		c.markDirSignal(goDir, true, false, false)
	}

	if dirs, ok := parseGoGenerateEventmapDirectives(raw); ok {
		for i := range dirs {
			d := &dirs[i]
			resolved, valid := resolveRelInputDir(goDir, d.inputDir)
			if !valid || hasIgnoredRelDir(resolved) {
				continue
			}
			// Normalize .../vN directive inputs to their parent event root so directives
			// and generated codec imports share the same eventmapConfigs key while keeping
			// version scoping via inputVersion.
			rootDir, inputVer, _ := splitEventDirAndVersion(resolved)
			if hasIgnoredRelDir(rootDir) {
				continue
			}
			c.rawGenDirs = append(c.rawGenDirs, rootDir)
			c.directives = append(c.directives, eventmapDirectiveCandidate{
				relGoFile:    slashedFile,
				eventDir:     rootDir,
				customSpecs:  d.customSpecs,
				line:         d.line,
				inputVersion: inputVer,
				hasCustom:    d.hasCustom,
			})
		}
	}

	if hasEventmapGeneratedBanner(raw) {
		c.markDirSignal(goDir, true, false, false)
		genCand, ok, err := parseGeneratedEventmapFile(slashedFile, goDir, raw)
		if err != nil {
			return err
		}
		if ok {
			for _, impPath := range genCand.imports {
				c.genImports = append(c.genImports, generatedImportCandidate{
					relGoDir:   goDir,
					importPath: impPath,
				})
			}
			c.generatedFiles = append(c.generatedFiles, genCand)
		}
	}
	return nil
}

func (c *sniffCollector) resolve() ([]string, error) {
	dirs, _, err := c.resolveDetailed()
	return dirs, err
}

func (c *sniffCollector) resolveDetailed() (eventDirs []string, configs map[string]*eventmapRootConfig, err error) {
	if len(c.rawGenDirs) == 0 && len(c.genImports) == 0 {
		return nil, nil, nil
	}

	sortedMods := make([]goModEntry, len(c.goMods))
	copy(sortedMods, c.goMods)
	sort.Slice(sortedMods, func(i, j int) bool {
		if len(sortedMods[i].modulePrefix) != len(sortedMods[j].modulePrefix) {
			return len(sortedMods[i].modulePrefix) > len(sortedMods[j].modulePrefix)
		}
		return sortedMods[i].targetBase > sortedMods[j].targetBase
	})

	dirs := make([]string, 0, len(c.rawGenDirs)+len(c.genImports))
	dirs = append(dirs, c.rawGenDirs...)
	for i := range c.genImports {
		if resolved, ok := resolveGeneratedImportDir(c.genImports[i], sortedMods); ok {
			dirs = append(dirs, resolved)
		}
	}

	normalized := normalizeEventRootDirs(dirs)
	configs, err = c.buildEventmapConfigs(sortedMods)
	if err != nil {
		return nil, nil, err
	}
	return normalized, configs, nil
}

func (c *sniffCollector) buildEventmapConfigs(sortedMods []goModEntry) (map[string]*eventmapRootConfig, error) {
	if len(c.directives) == 0 && len(c.generatedFiles) == 0 {
		return nil, nil
	}
	configs := make(map[string]*eventmapRootConfig)
	ensureCfg := func(eventDir string) *eventmapRootConfig {
		cfg, ok := configs[eventDir]
		if !ok {
			cfg = &eventmapRootConfig{}
			configs[eventDir] = cfg
		}
		return cfg
	}

	for i := range c.directives {
		d := &c.directives[i]
		cfg := ensureCfg(d.eventDir)
		cfg.directives = append(cfg.directives, eventmapDirective{
			file:         d.relGoFile,
			customSpecs:  d.customSpecs,
			line:         d.line,
			inputVersion: d.inputVersion,
			hasCustom:    d.hasCustom,
		})
	}

	for i := range c.generatedFiles {
		gf := &c.generatedFiles[i]
		targets := resolveGeneratedTargets(gf, sortedMods)
		if len(targets) == 0 {
			continue
		}
		dirs := make([]string, 0, len(targets))
		for dir := range targets {
			dirs = append(dirs, dir)
		}
		sort.Strings(dirs)
		resolvedFields, err := resolveGeneratedCustomFields(gf, sortedMods)
		if err != nil {
			return nil, err
		}
		for _, dir := range dirs {
			cfg := ensureCfg(dir)
			cfg.generatedFiles = append(cfg.generatedFiles, eventmapGeneratedFile{
				versions:         targets[dir],
				file:             gf.relGoFile,
				customFields:     resolvedFields,
				customCodecsLine: gf.customCodecsLine,
				hasCustomCodecs:  gf.hasCustomCodecs,
			})
		}
	}

	if len(configs) == 0 {
		return nil, nil
	}
	return configs, nil
}

func resolveGeneratedTargets(gf *eventmapGeneratedCandidate, sortedMods []goModEntry) map[string]map[int]bool {
	var targets map[string]map[int]bool
	for _, impPath := range gf.imports {
		dir, ver, ok := resolveGeneratedImportDirAndVersion(generatedImportCandidate{
			relGoDir:   gf.relGoDir,
			importPath: impPath,
		}, sortedMods)
		if !ok {
			continue
		}
		if targets == nil {
			targets = make(map[string]map[int]bool)
		}
		vers, exists := targets[dir]
		if !exists {
			vers = make(map[int]bool)
			targets[dir] = vers
		}
		vers[ver] = true
	}
	return targets
}

func resolveGeneratedCustomFields(gf *eventmapGeneratedCandidate, sortedMods []goModEntry) ([]customCodecField, error) {
	if len(gf.customFields) == 0 {
		return nil, nil
	}
	out := make([]customCodecField, 0, len(gf.customFields))
	for i := range gf.customFields {
		sig := &gf.customFields[i]
		rootDir := gf.relGoDir
		if rootDir == "" {
			rootDir = "."
		}
		ver := extractVersion(rootDir)
		if sig.eventImport != "" {
			resolvedDir, resolvedVer, ok := resolveGeneratedImportDirAndVersion(generatedImportCandidate{
				relGoDir:   gf.relGoDir,
				importPath: sig.eventImport,
			}, sortedMods)
			if !ok {
				return nil, fmt.Errorf("kit/eventcheck: %s:%d: unresolved event root directory for custom codec import %q", gf.relGoFile, sig.line, sig.eventImport)
			}
			rootDir = resolvedDir
			ver = resolvedVer
		}
		out = append(out, customCodecField{
			file:           gf.relGoFile,
			fieldDeclName:  sig.fieldDeclName,
			parentDeclName: sig.parentDeclName,
			eventRootDir:   rootDir,
			eventName:      sig.eventName,
			valueType:      sig.valueType,
			tagWireKey:     sig.tagWireKey,
			eventVersion:   ver,
			line:           sig.line,
		})
	}
	return out, nil
}

func resolveGeneratedImportDir(cand generatedImportCandidate, sortedMods []goModEntry) (string, bool) {
	dir, _, ok := resolveGeneratedImportDirAndVersion(cand, sortedMods)
	return dir, ok
}

func resolveGeneratedImportDirAndVersion(cand generatedImportCandidate, sortedMods []goModEntry) (dir string, version int, ok bool) {
	for _, m := range sortedMods {
		sub, cutOK := strings.CutPrefix(cand.importPath, m.modulePrefix+"/")
		if !cutOK || sub == "" {
			continue
		}
		pkgDir := sub
		if m.targetBase != "" {
			pkgDir = m.targetBase + "/" + sub
		}
		pkgDir = path.Clean(pkgDir)
		rootDir, parsedVer, hasVer := splitEventDirAndVersion(pkgDir)
		ver := defaultEventVer
		if hasVer {
			ver = parsedVer
			pkgDir = rootDir
		}
		relSelf := cand.relGoDir
		if relSelf == "" {
			relSelf = "."
		}
		if pkgDir == relSelf || hasIgnoredRelDir(pkgDir) {
			return "", 0, false
		}
		return pkgDir, ver, true
	}
	return "", 0, false
}

func splitEventDirAndVersion(dir string) (rootDir string, version int, hasVersion bool) {
	cleaned := path.Clean(filepath.ToSlash(dir))
	base := path.Base(cleaned)
	if majorVerPathRegexp.MatchString(base) {
		if parsedVer, err := strconv.Atoi(strings.TrimPrefix(base, "v")); err == nil && parsedVer >= defaultEventVer {
			return path.Dir(cleaned), parsedVer, true
		}
	}
	return cleaned, 0, false
}

func parseGoModModulePath(raw []byte) string {
	lines := strings.SplitSeq(string(raw), "\n")
	for rawLine := range lines {
		line := rawLine
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			mod := strings.TrimSpace(fields[1])
			if unq, err := strconv.Unquote(mod); err == nil {
				return unq
			}
			return mod
		}
	}
	return ""
}

type parsedEventmapDirective struct {
	inputDir    string
	customSpecs []customFieldSpec
	line        int
	hasCustom   bool
}

func hasEventmapGenDirective(raw []byte) bool {
	for rawLine := range bytes.SplitSeq(raw, []byte{'\n'}) {
		line := strings.TrimSuffix(string(rawLine), "\r")
		if !strings.HasPrefix(line, "//go:generate") || len(line) == len("//go:generate") {
			continue
		}
		next := line[len("//go:generate")]
		if next != ' ' && next != '\t' {
			continue
		}
		rest := strings.TrimSpace(line[len("//go:generate"):])
		for _, tok := range splitCommandArgs(rest) {
			if isEventmapGenToolToken(tok) {
				return true
			}
		}
	}
	return false
}

func parseGoGenerateEventmapDirectives(raw []byte) (dirs []parsedEventmapDirective, ok bool) {
	lineNum := 0
	lines := strings.SplitSeq(string(raw), "\n")
	for rawLine := range lines {
		lineNum++
		line := strings.TrimSuffix(rawLine, "\r")
		if !strings.HasPrefix(line, "//go:generate") || len(line) == len("//go:generate") {
			continue
		}
		next := line[len("//go:generate")]
		if next != ' ' && next != '\t' {
			continue
		}
		rest := strings.TrimSpace(line[len("//go:generate"):])
		args := splitCommandArgs(rest)
		if parsed, matched := extractEventmapDirective(args, lineNum); matched {
			ok = true
			dirs = append(dirs, parsed)
		}
	}
	return dirs, ok
}

func splitCommandArgs(cmd string) []string {
	var args []string
	var cur strings.Builder
	var quote byte
	inTok := false

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			inTok = true
		case ' ', '\t':
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteByte(ch)
			inTok = true
		}
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args
}

func extractEventmapDirective(args []string, lineNum int) (parsedEventmapDirective, bool) {
	toolIdx := -1
	for i, tok := range args {
		if isEventmapGenToolToken(tok) {
			toolIdx = i
			break
		}
	}
	if toolIdx < 0 {
		return parsedEventmapDirective{}, false
	}

	chdir := extractGoChdirArg(args[:toolIdx])
	flagArgs := args[toolIdx+1:]
	inputVal := extractInputFlagValue(flagArgs)
	if inputVal == "" || strings.Contains(inputVal, "$") {
		return parsedEventmapDirective{}, false
	}
	resolvedInput := filepath.ToSlash(inputVal)
	if chdir != "" && !filepath.IsAbs(inputVal) {
		resolvedInput = filepath.ToSlash(filepath.Join(chdir, inputVal))
	}

	customVals, hasCustom := extractCustomFlagValues(flagArgs)
	var customSpecs []customFieldSpec
	for _, rawCustom := range customVals {
		for _, item := range strings.Split(rawCustom, ",") {
			if spec, valid := parseCustomFieldSpec(item); valid {
				customSpecs = append(customSpecs, spec)
			}
		}
	}

	return parsedEventmapDirective{
		inputDir:    resolvedInput,
		line:        lineNum,
		hasCustom:   hasCustom,
		customSpecs: customSpecs,
	}, true
}

func isEventmapGenToolToken(tok string) bool {
	return tok == "eventmap-gen" ||
		strings.HasSuffix(tok, "/eventmap-gen") ||
		strings.HasSuffix(tok, "\\eventmap-gen")
}

func extractGoChdirArg(prefixArgs []string) string {
	if len(prefixArgs) == 0 || prefixArgs[0] != "go" {
		return ""
	}
	for i := 1; i < len(prefixArgs); i++ {
		arg := prefixArgs[i]
		if arg == "-C" && i+1 < len(prefixArgs) {
			return prefixArgs[i+1]
		}
		if after, ok := strings.CutPrefix(arg, "-C="); ok {
			return after
		}
	}
	return ""
}

func extractInputFlagValue(flagArgs []string) string {
	for i := 0; i < len(flagArgs); i++ {
		arg := flagArgs[i]
		if (arg == "-input" || arg == "--input") && i+1 < len(flagArgs) {
			return flagArgs[i+1]
		}
		if after, ok := strings.CutPrefix(arg, "-input="); ok {
			return after
		}
		if after, ok := strings.CutPrefix(arg, "--input="); ok {
			return after
		}
	}
	return ""
}

func extractCustomFlagValues(flagArgs []string) ([]string, bool) {
	var lastVal string
	found := false
	for i := 0; i < len(flagArgs); i++ {
		arg := flagArgs[i]
		switch {
		case (arg == "-custom" || arg == "--custom") && i+1 < len(flagArgs):
			found = true
			lastVal = flagArgs[i+1]
			i++
		case strings.HasPrefix(arg, "-custom="):
			found = true
			lastVal = strings.TrimPrefix(arg, "-custom=")
		case strings.HasPrefix(arg, "--custom="):
			found = true
			lastVal = strings.TrimPrefix(arg, "--custom=")
		}
	}
	if !found {
		return nil, false
	}
	return []string{lastVal}, true
}

func parseCustomFieldSpec(raw string) (customFieldSpec, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return customFieldSpec{}, false
	}

	parts := strings.Split(trimmed, ".")
	switch len(parts) {
	case 2:
		ev := strings.TrimSpace(parts[0])
		field := strings.TrimSpace(parts[1])
		if ev == "" || field == "" {
			return customFieldSpec{}, false
		}
		return customFieldSpec{eventName: ev, fieldName: field}, true
	case 3:
		ev := strings.TrimSpace(parts[0])
		ver, ok := parseChoreoVersion(strings.TrimSpace(parts[1]))
		field := strings.TrimSpace(parts[2])
		if !ok || ev == "" || field == "" {
			return customFieldSpec{}, false
		}
		return customFieldSpec{version: ver, eventName: ev, fieldName: field}, true
	default:
		return customFieldSpec{}, false
	}
}

func resolveRelInputDir(goDir, inputArg string) (string, bool) {
	slashed := filepath.ToSlash(inputArg)
	if slashed == "" || strings.HasPrefix(slashed, "/") {
		return "", false
	}
	joined := slashed
	if goDir != "" {
		joined = goDir + "/" + slashed
	}
	cleaned := path.Clean(joined)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

func hasEventmapGeneratedBanner(raw []byte) bool {
	for rawLine := range bytes.SplitSeq(raw, []byte{'\n'}) {
		if bytes.HasPrefix(rawLine, []byte("// Code generated by eventmap-gen")) {
			return true
		}
	}
	return false
}

func parseGeneratedEventmapFile(relGoFile, goDir string, raw []byte) (eventmapGeneratedCandidate, bool, error) {
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, relGoFile, raw, parser.ParseComments)
	if err != nil {
		return eventmapGeneratedCandidate{}, false, fmt.Errorf("kit/eventcheck: parse generated file %s: %w", relGoFile, err)
	}
	if !hasGeneratedBannerInComments(af) {
		return eventmapGeneratedCandidate{}, false, nil
	}

	imports := make([]string, 0, len(af.Imports))
	importMap := collectFileImports(af)
	unaliasedVerMap := collectUnaliasedVersionImports(af)
	for _, imp := range af.Imports {
		impPath, uErr := strconv.Unquote(imp.Path.Value)
		if uErr != nil || impPath == "" || impPath == "eventsalsa.dev/store" {
			continue
		}
		imports = append(imports, impPath)
	}

	cand := eventmapGeneratedCandidate{
		relGoDir:  goDir,
		relGoFile: relGoFile,
		imports:   imports,
	}
	customFields, customCodecsLine, hasCustomCodecs, err := extractCustomCodecsFromAST(fset, af, importMap, unaliasedVerMap)
	if err != nil {
		return eventmapGeneratedCandidate{}, false, fmt.Errorf("kit/eventcheck: %s: %w", relGoFile, err)
	}
	cand.customFields = customFields
	cand.customCodecsLine = customCodecsLine
	cand.hasCustomCodecs = hasCustomCodecs
	return cand, true, nil
}

func collectUnaliasedVersionImports(af *ast.File) map[string]string {
	out := make(map[string]string)
	for _, imp := range af.Imports {
		if imp.Name != nil {
			continue
		}
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil || impPath == "" {
			continue
		}
		last := path.Base(impPath)
		if majorVerPathRegexp.MatchString(last) {
			out[last] = impPath
		}
	}
	return out
}

func extractCustomCodecsFromAST(
	fset *token.FileSet,
	af *ast.File,
	importMap map[string]string,
	unaliasedVerMap map[string]string,
) (fields []customCodecFieldSig, structLine int, found bool, err error) {
	for _, decl := range af.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}
		for _, spec := range genDecl.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "CustomCodecs" {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			found = true
			structLine = fset.Position(ts.Name.Pos()).Line
			extracted, exErr := extractCustomStructFields(fset, st, "", importMap, unaliasedVerMap)
			if exErr != nil {
				return nil, 0, false, exErr
			}
			fields = append(fields, extracted...)
		}
	}
	return fields, structLine, found, nil
}

func extractCustomStructFields(
	fset *token.FileSet,
	st *ast.StructType,
	parentDeclName string,
	importMap map[string]string,
	unaliasedVerMap map[string]string,
) ([]customCodecFieldSig, error) {
	if st == nil || st.Fields == nil {
		return nil, nil
	}
	var out []customCodecFieldSig
	for _, field := range st.Fields.List {
		if nested, isStruct := field.Type.(*ast.StructType); isStruct && parentDeclName == "" {
			for _, pName := range field.Names {
				nestedFields, err := extractCustomStructFields(fset, nested, pName.Name, importMap, unaliasedVerMap)
				if err != nil {
					return nil, err
				}
				out = append(out, nestedFields...)
			}
			continue
		}
		eventImport, eventName, valueType, ok, err := parseFieldCodecSignature(field.Type, importMap, unaliasedVerMap)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", fset.Position(field.Type.Pos()).Line, err)
		}
		if !ok {
			continue
		}
		for _, name := range field.Names {
			wireKey, _, _, _, skip := parseJSONTag(field.Tag, name.Name)
			tagKey := ""
			if !skip && field.Tag != nil && wireKey != name.Name {
				tagKey = wireKey
			}
			out = append(out, customCodecFieldSig{
				fieldDeclName:  name.Name,
				parentDeclName: parentDeclName,
				eventImport:    eventImport,
				eventName:      eventName,
				valueType:      valueType,
				tagWireKey:     tagKey,
				line:           fset.Position(name.Pos()).Line,
			})
		}
	}
	return out, nil
}

func parseFieldCodecSignature(
	expr ast.Expr,
	importMap map[string]string,
	unaliasedVerMap map[string]string,
) (eventImport, eventName, valueType string, ok bool, err error) {
	idx, isIdx := expr.(*ast.IndexListExpr)
	if !isIdx || len(idx.Indices) != 3 || !isFieldCodecExpr(idx.X) {
		return "", "", "", false, nil
	}
	eventImport, eventName, evOK, evErr := parseFieldCodecEventType(idx.Indices[1], importMap, unaliasedVerMap)
	if evErr != nil {
		return "", "", "", false, evErr
	}
	if !evOK {
		return "", "", "", false, nil
	}
	valueType = renderASTType(idx.Indices[2], importMap, nil, false, 0)
	return eventImport, eventName, valueType, true, nil
}

func isFieldCodecExpr(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name == "FieldCodec"
	case *ast.SelectorExpr:
		return t.Sel.Name == "FieldCodec"
	default:
		return false
	}
}

func parseFieldCodecEventType(
	expr ast.Expr,
	importMap map[string]string,
	unaliasedVerMap map[string]string,
) (eventImport, eventName string, ok bool, err error) {
	if star, isStar := expr.(*ast.StarExpr); isStar {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, isID := t.X.(*ast.Ident)
		if !isID {
			return "", "", false, nil
		}
		if imp, found := importMap[id.Name]; found {
			return imp, t.Sel.Name, true, nil
		}
		if imp, found := unaliasedVerMap[id.Name]; found {
			return imp, t.Sel.Name, true, nil
		}
		return "", "", false, fmt.Errorf("unresolved event package qualifier %q in FieldCodec event type %s.%s", id.Name, id.Name, t.Sel.Name)
	case *ast.Ident:
		if t.Name == "" {
			return "", "", false, nil
		}
		return "", t.Name, true, nil
	default:
		return "", "", false, nil
	}
}

func hasGeneratedBannerInComments(af *ast.File) bool {
	if af == nil {
		return false
	}
	for _, cg := range af.Comments {
		if strings.Contains(cg.Text(), "Code generated by eventmap-gen") {
			return true
		}
	}
	return false
}

func mergeEventRootDirs(groups ...[]string) []string {
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	if total == 0 {
		return nil
	}
	combined := make([]string, 0, total)
	for _, g := range groups {
		combined = append(combined, g...)
	}
	return normalizeEventRootDirs(combined)
}

func normalizeEventRootDirs(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(dirs))
	unique := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		cleaned := path.Clean(filepath.ToSlash(raw))
		if cleaned == "" {
			cleaned = "."
		}
		if cleaned == ".." || strings.HasPrefix(cleaned, "../") || hasIgnoredRelDir(cleaned) {
			continue
		}
		if !seen[cleaned] {
			seen[cleaned] = true
			unique = append(unique, cleaned)
		}
	}
	sort.Strings(unique)

	kept := make([]string, 0, len(unique))
	for _, cand := range unique {
		nested := false
		for _, parent := range kept {
			if parent == "." || strings.HasPrefix(cand, parent+"/") {
				nested = true
				break
			}
		}
		if !nested {
			kept = append(kept, cand)
		}
	}
	return kept
}

func hasIgnoredRelDir(rel string) bool {
	if rel == "." {
		return false
	}
	for seg := range strings.SplitSeq(strings.Trim(filepath.ToSlash(rel), "/"), "/") {
		if seg == "" || seg == "." {
			continue
		}
		if isIgnoredGitTreeSegment(seg) {
			return true
		}
	}
	return false
}

func containsPathSegment(rel, want string) bool {
	for seg := range strings.SplitSeq(strings.Trim(filepath.ToSlash(rel), "/"), "/") {
		if seg == want {
			return true
		}
	}
	return false
}

func isAllowedEventsRelDir(trimmed string) bool {
	return trimmed != "" && trimmed != "." && !hasIgnoredRelDir(trimmed) && !containsPathSegment(trimmed, "public")
}

func isDomainEventsRelDir(rel string) bool {
	trimmed := strings.Trim(filepath.ToSlash(rel), "/")
	if !isAllowedEventsRelDir(trimmed) {
		return false
	}
	return trimmed == "domain/events" || strings.HasSuffix(trimmed, "/domain/events")
}

func isPlainEventsRelDir(rel string) bool {
	trimmed := strings.Trim(filepath.ToSlash(rel), "/")
	if !isAllowedEventsRelDir(trimmed) || isDomainEventsRelDir(trimmed) {
		return false
	}
	return trimmed == "events" || strings.HasSuffix(trimmed, "/events")
}

func contextRootFromEventDir(relEventsDir string) string {
	trimmed := strings.Trim(filepath.ToSlash(relEventsDir), "/")
	if trimmed == "" || trimmed == "." {
		return "."
	}
	switch {
	case trimmed == "domain/events" || trimmed == "events":
		return "."
	case strings.HasSuffix(trimmed, "/domain/events"):
		return strings.TrimSuffix(trimmed, "/domain/events")
	case strings.HasSuffix(trimmed, "/events"):
		return strings.TrimSuffix(trimmed, "/events")
	default:
		return trimmed
	}
}

func moduleKeyFromEventDir(relEventsDir string) string {
	ctxRoot := contextRootFromEventDir(relEventsDir)
	if ctxRoot == "." {
		return ""
	}
	return moduleKeyFromPrefix(ctxRoot)
}

func matchesCustomSpec(spec *customFieldSpec, ge *EventInfo, gf *FieldInfo) bool {
	if spec.version != 0 && spec.version != ge.Version {
		return false
	}
	if spec.eventName != ge.Name && (spec.version != 0 || spec.eventName != fmt.Sprintf("%sV%d", ge.Name, ge.Version)) {
		return false
	}
	return spec.fieldName == gf.WireKey || spec.fieldName == gf.Name
}

func matchesCustomCodecField(cf *customCodecField, targetDir string, ge *EventInfo, gf *FieldInfo) bool {
	if cf.eventName != ge.Name || cf.eventVersion != ge.Version {
		return false
	}
	if cf.eventRootDir != "" && targetDir != "" && cf.eventRootDir != targetDir {
		return false
	}
	if cf.tagWireKey != "" && cf.tagWireKey == gf.WireKey {
		return true
	}
	candidate := extractCodecTargetField(cf.fieldDeclName, cf.parentDeclName, ge.Name, ge.Version)
	if candidate == "" {
		return false
	}
	return candidate == gf.Name || candidate == gf.WireKey
}

func extractCodecTargetField(fieldDeclName, parentDeclName, eventName string, version int) string {
	if parentDeclName != "" {
		if parentDeclName == eventName ||
			parentDeclName == fmt.Sprintf("%sV%d", eventName, version) ||
			strings.EqualFold(parentDeclName, fmt.Sprintf("%s_v%d", eventName, version)) {
			return fieldDeclName
		}
		return ""
	}
	prefixes := []string{
		fmt.Sprintf("%sV%d_", eventName, version),
		fmt.Sprintf("%sV%d", eventName, version),
		fmt.Sprintf("%s_V%d_", eventName, version),
		fmt.Sprintf("%s_v%d_", eventName, version),
		eventName + "_",
		eventName,
	}
	for _, pfx := range prefixes {
		if after, ok := strings.CutPrefix(fieldDeclName, pfx); ok && after != "" {
			return after
		}
	}
	return fieldDeclName
}
