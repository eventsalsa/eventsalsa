package eventcheck

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxSpecFileBytes = 4 << 20 // 4 MiB

type specContext struct {
	name   string
	events []specEvent
}

type specEvent struct {
	context string
	name    string
	file    string
	fields  []specField
	version int
	line    int
}

type specField struct {
	name             string
	baseType         string
	file             string
	encryptLifecycle string
	encryptBy        string
	line             int
	optional         bool
	isSlice          bool
	encrypted        bool
}

func checkSpecParity(headDir, specsFlag string, headSnap *snapshot) ([]Violation, error) {
	specFiles, specRoot, err := discoverSpecFiles(headDir, specsFlag)
	if err != nil {
		return nil, err
	}
	if len(specFiles) == 0 {
		return nil, nil
	}

	contexts, err := parseSpecFiles(specRoot, specFiles)
	if err != nil {
		return nil, err
	}
	if len(contexts) == 0 {
		return nil, nil
	}

	return compareSpecsToGo(contexts, headSnap)
}

func discoverSpecFiles(headDir, specsFlag string) (files []string, baseRoot string, err error) {
	if trimmed := strings.TrimSpace(specsFlag); trimmed != "" {
		return discoverExplicitSpecs(headDir, trimmed)
	}
	files, err = discoverAutoSpecs(headDir)
	return files, headDir, err
}

func discoverExplicitSpecs(headDir, specsPath string) (files []string, baseRoot string, err error) {
	clean := filepath.Clean(specsPath)
	info, statErr := os.Stat(clean)
	if statErr != nil {
		return nil, "", fmt.Errorf("kit/eventcheck: stat specs %s: %w", clean, statErr)
	}
	relRoot := resolveSpecBaseRoot(headDir, clean, !info.IsDir())
	if !info.IsDir() {
		return []string{clean}, relRoot, nil
	}
	found, walkErr := walkChoreoDir(clean)
	if walkErr != nil {
		return nil, "", walkErr
	}
	if len(found) == 0 {
		return nil, "", fmt.Errorf("kit/eventcheck: no .choreo files found under %s", clean)
	}
	return found, relRoot, nil
}

func resolveSpecBaseRoot(headDir, cleanSpec string, isFile bool) string {
	absHead, headErr := filepath.Abs(headDir)
	absSpec, specErr := filepath.Abs(cleanSpec)
	if headErr == nil && specErr == nil {
		if rel, rErr := filepath.Rel(absHead, absSpec); rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return headDir
		}
	}
	if isFile {
		return filepath.Dir(cleanSpec)
	}
	return cleanSpec
}

func discoverAutoSpecs(headDir string) ([]string, error) {
	return walkChoreoDir(headDir)
}

func walkChoreoDir(dir string) ([]string, error) {
	var paths []string
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			if shouldSkipDiscoverDir(path, d.Name(), dir) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".choreo") {
			paths = append(paths, path)
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("kit/eventcheck: walk specs %s: %w", dir, walkErr)
	}
	sort.Strings(paths)
	return paths, nil
}

func parseSpecFiles(specRoot string, paths []string) (map[string]*specContext, error) {
	contexts := make(map[string]*specContext)
	for _, p := range paths {
		info, statErr := os.Stat(p)
		if statErr != nil {
			return nil, fmt.Errorf("kit/eventcheck: stat %s: %w", p, statErr)
		}
		if info.Size() > maxSpecFileBytes {
			return nil, fmt.Errorf("kit/eventcheck: %s exceeds maximum allowed size (%d bytes)", p, maxSpecFileBytes)
		}
		// #nosec G304 -- .choreo spec file path discovered from caller directory or -specs
		//nolint:gosec // G304: .choreo spec file path discovered from caller directory or -specs
		raw, readErr := os.ReadFile(filepath.Clean(p))
		if readErr != nil {
			return nil, fmt.Errorf("kit/eventcheck: read %s: %w", p, readErr)
		}

		rel := p
		if r, rErr := filepath.Rel(specRoot, p); rErr == nil && !strings.HasPrefix(r, "..") {
			rel = r
		}
		rel = filepath.ToSlash(rel)

		parsedCtxs, parseErr := parseChoreoSource(rel, raw)
		if parseErr != nil {
			return nil, parseErr
		}
		for _, ctx := range parsedCtxs {
			existing, ok := contexts[ctx.name]
			if !ok {
				existing = &specContext{name: ctx.name}
				contexts[ctx.name] = existing
			}
			existing.events = append(existing.events, ctx.events...)
		}
	}
	return contexts, nil
}

func compareSpecsToGo(contexts map[string]*specContext, headSnap *snapshot) ([]Violation, error) {
	goByMod := make(map[string]map[eventKey]*EventInfo)
	for i := range headSnap.events {
		ev := &headSnap.events[i]
		mod := ev.Module
		if goByMod[mod] == nil {
			goByMod[mod] = make(map[eventKey]*EventInfo)
		}
		goByMod[mod][ev.key()] = ev
	}

	singleModAlias := ""
	if len(headSnap.modules) == 1 && headSnap.modules[""] {
		singleModAlias = findSingleSpecContextWithEvents(contexts)
	}

	ctxNames := make([]string, 0, len(contexts))
	for name := range contexts {
		ctxNames = append(ctxNames, name)
	}
	sort.Strings(ctxNames)

	var violations []Violation
	for _, bc := range ctxNames {
		sc := contexts[bc]
		if len(sc.events) == 0 {
			continue
		}

		goMod, ok, err := resolveSpecGoModule(bc, singleModAlias, sc.events, headSnap)
		if err != nil {
			return nil, err
		}
		if !ok {
			first := sc.events[0]
			violations = append(violations, Violation{
				Code:    CodeSpecParityDrift,
				Rule:    "spec-parity",
				File:    first.file,
				Line:    first.line,
				Module:  bc,
				Event:   first.name,
				Version: first.version,
				Message: fmt.Sprintf("no matching Go events module found for .choreo context %q (%d declared event(s))", bc, len(sc.events)),
			})
			continue
		}

		goEvents := goByMod[goMod]
		targetLoc := resolveTargetLoc(headSnap, goMod)
		var emCfg *eventmapRootConfig
		if headSnap != nil && headSnap.eventmapConfigs != nil {
			emCfg = headSnap.eventmapConfigs[targetLoc]
		}
		violations = append(violations, compareContextSpecToGo(bc, targetLoc, sc.events, goEvents, emCfg)...)
	}
	return violations, nil
}

func resolveTargetLoc(headSnap *snapshot, goMod string) string {
	if headSnap != nil && headSnap.moduleDirs != nil && headSnap.moduleDirs[goMod] != "" {
		return headSnap.moduleDirs[goMod]
	}
	if goMod != "" {
		return goMod
	}
	return "Go events package"
}

func resolveSpecGoModule(bc, singleModAlias string, specEvents []specEvent, headSnap *snapshot) (goMod string, ok bool, err error) {
	if headSnap.modules[bc] {
		return bc, true, nil
	}
	if singleModAlias == bc && headSnap.modules[""] {
		return "", true, nil
	}

	var suffixMatches []string
	var parentMatches []string
	suffix := "/" + bc
	for mod := range headSnap.modules {
		if mod == "" {
			continue
		}
		slashed := filepath.ToSlash(mod)
		if strings.HasSuffix(slashed, suffix) {
			suffixMatches = append(suffixMatches, mod)
			continue
		}
		if modParentSegment(slashed) == bc {
			parentMatches = append(parentMatches, mod)
		}
	}

	if len(suffixMatches) > 0 {
		mod, matchErr := pickBestMatchingModule(bc, suffixMatches, specEvents)
		if matchErr != nil {
			return "", false, matchErr
		}
		return mod, true, nil
	}
	if len(parentMatches) > 0 {
		mod, matchErr := pickBestMatchingModule(bc, parentMatches, specEvents)
		if matchErr != nil {
			return "", false, matchErr
		}
		return mod, true, nil
	}
	return "", false, nil
}

func modParentSegment(slashedMod string) string {
	parts := strings.Split(strings.Trim(slashedMod, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2]
}

func pickBestMatchingModule(bc string, matches []string, specEvents []specEvent) (string, error) {
	sort.Strings(matches)
	if len(matches) == 1 {
		return matches[0], nil
	}

	// Disambiguate monorepo contexts by longest shared path prefix with the declaring spec file.
	bestScore := 0
	var tied []string
	for _, mod := range matches {
		modDir := filepath.ToSlash(mod)
		modScore := 0
		for i := range specEvents {
			specDir := filepath.ToSlash(filepath.Dir(specEvents[i].file))
			if score := sharedPrefixSegCount(specDir, modDir); score > modScore {
				modScore = score
			}
		}
		if modScore > bestScore {
			bestScore = modScore
			tied = []string{mod}
		} else if modScore == bestScore && bestScore > 0 {
			tied = append(tied, mod)
		}
	}
	if bestScore == 0 {
		return "", fmt.Errorf(
			"kit/eventcheck: ambiguous Go events module for .choreo context %q: candidates %s share no path prefix with spec files",
			bc, strings.Join(matches, ", "),
		)
	}
	if len(tied) > 1 {
		return "", fmt.Errorf(
			"kit/eventcheck: ambiguous Go events module for .choreo context %q: candidates %s tie with %d shared path segment(s)",
			bc, strings.Join(tied, ", "), bestScore,
		)
	}
	return tied[0], nil
}

func sharedPrefixSegCount(a, b string) int {
	pa := strings.Split(strings.Trim(a, "/"), "/")
	pb := strings.Split(strings.Trim(b, "/"), "/")
	limit := min(len(pa), len(pb))
	count := 0
	for i := range limit {
		if pa[i] != pb[i] || pa[i] == "" {
			break
		}
		count++
	}
	return count
}

func findSingleSpecContextWithEvents(contexts map[string]*specContext) string {
	var matched string
	for name, sc := range contexts {
		if len(sc.events) == 0 {
			continue
		}
		if matched != "" {
			return ""
		}
		matched = name
	}
	return matched
}

func compareContextSpecToGo(bc, targetLoc string, specEvents []specEvent, goEvents map[eventKey]*EventInfo, emCfg *eventmapRootConfig) []Violation {
	type evVerKey struct {
		name    string
		version int
	}

	specByKey := make(map[evVerKey]specEvent, len(specEvents))
	goByKey := make(map[evVerKey]*EventInfo, len(goEvents))
	for _, ev := range goEvents {
		goByKey[evVerKey{name: ev.Name, version: ev.Version}] = ev
	}

	var violations []Violation
	for i := range specEvents {
		se := &specEvents[i]
		k := evVerKey{name: se.name, version: se.version}
		specByKey[k] = *se

		ge, exists := goByKey[k]
		if !exists {
			violations = append(violations, Violation{
				Code:    CodeSpecParityDrift,
				Rule:    "spec-parity",
				File:    se.file,
				Line:    se.line,
				Module:  bc,
				Event:   se.name,
				Version: se.version,
				Message: fmt.Sprintf("spec event %s.%s v%d is missing from %s", bc, se.name, se.version, targetLoc),
			})
			continue
		}
		if len(se.fields) > 0 {
			violations = append(violations, compareSpecFieldsToGo(bc, targetLoc, se, ge, emCfg)...)
		}
	}

	for _, ge := range goEvents {
		k := evVerKey{name: ge.Name, version: ge.Version}
		if _, exists := specByKey[k]; exists {
			continue
		}
		violations = append(violations, Violation{
			Code:    CodeSpecParityDrift,
			Rule:    "spec-parity",
			File:    ge.File,
			Line:    ge.Line,
			Module:  bc,
			Event:   ge.Name,
			Version: ge.Version,
			Message: fmt.Sprintf("Go event %s.%s v%d is not declared in .choreo context %q", bc, ge.Name, ge.Version, bc),
		})
	}

	return violations
}

func compareSpecFieldsToGo(bc, targetLoc string, se *specEvent, ge *EventInfo, emCfg *eventmapRootConfig) []Violation {
	goByWire := make(map[string]FieldInfo, len(ge.Fields))
	for _, gf := range ge.Fields {
		goByWire[gf.WireKey] = gf
	}
	specByName := make(map[string]specField, len(se.fields))
	for _, sf := range se.fields {
		specByName[sf.name] = sf
	}

	evLabel := formatEventName(bc, ge.Name, ge.Version)
	var violations []Violation

	for i := range se.fields {
		sf := &se.fields[i]
		gf, exists := goByWire[sf.name]
		if !exists {
			violations = append(violations, Violation{
				Code:    CodeSpecParityDrift,
				Rule:    "spec-parity",
				File:    ge.File,
				Line:    ge.Line,
				Module:  bc,
				Event:   ge.Name,
				Version: ge.Version,
				Field:   sf.name,
				Message: fmt.Sprintf("Go event %s is missing field %q declared in .choreo (%s:%d)", evLabel, sf.name, sf.file, sf.line),
			})
			continue
		}
		if ok, reason := isSpecFieldCompatible(sf, &gf); !ok {
			violations = append(violations, Violation{
				Code:    CodeSpecParityDrift,
				Rule:    "spec-parity",
				File:    gf.File,
				Line:    gf.Line,
				Module:  bc,
				Event:   ge.Name,
				Version: ge.Version,
				Field:   sf.name,
				Message: fmt.Sprintf("field %q on %s mismatches .choreo spec (%s:%d): %s", sf.name, evLabel, sf.file, sf.line, reason),
			})
		}
		if sf.encrypted && hasEventmapGenConfig(emCfg) {
			if v, missing := checkEncryptionFieldParity(bc, targetLoc, evLabel, sf, ge, &gf, emCfg); missing {
				violations = append(violations, v)
			}
		}
	}

	for i := range ge.Fields {
		gf := &ge.Fields[i]
		if _, exists := specByName[gf.WireKey]; exists {
			continue
		}
		violations = append(violations, Violation{
			Code:    CodeSpecParityDrift,
			Rule:    "spec-parity",
			File:    gf.File,
			Line:    gf.Line,
			Module:  bc,
			Event:   ge.Name,
			Version: ge.Version,
			Field:   gf.WireKey,
			Message: fmt.Sprintf("Go event %s has field %q not declared in .choreo spec (%s:%d)", evLabel, gf.WireKey, se.file, se.line),
		})
	}

	return violations
}

func hasEventmapGenConfig(emCfg *eventmapRootConfig) bool {
	return emCfg != nil && (len(emCfg.directives) > 0 || len(emCfg.generatedFiles) > 0)
}

func checkEncryptionFieldParity(
	bc, targetLoc, evLabel string,
	sf *specField,
	ge *EventInfo,
	gf *FieldInfo,
	emCfg *eventmapRootConfig,
) (Violation, bool) {
	applicableDirectives := filterDirectivesForVersion(emCfg.directives, ge.Version)
	applicableGenerated := filterGeneratedForVersion(emCfg.generatedFiles, ge.Version)
	hasDirectives := len(applicableDirectives) > 0
	hasGenerated := len(applicableGenerated) > 0
	if !hasDirectives && !hasGenerated {
		return Violation{
			Code:    CodeEncryptionParity,
			Rule:    "encryption-codec-parity",
			File:    sf.file,
			Line:    sf.line,
			Module:  bc,
			Event:   ge.Name,
			Version: ge.Version,
			Field:   sf.name,
			Message: fmt.Sprintf(
				"encrypted field %q on %s (@encrypt(%s), %s:%d) has no matching eventmap-gen -custom directive or generated CustomCodecs for v%d; configure eventmap-gen -custom for this version",
				sf.name, evLabel, sf.encryptLifecycle, sf.file, sf.line, ge.Version,
			),
		}, true
	}

	directiveOK := !hasDirectives || anyDirectiveCoversField(applicableDirectives, ge, gf)
	generatedOK := !hasGenerated || anyGeneratedCoversField(applicableGenerated, targetLoc, ge, gf)
	if directiveOK && generatedOK {
		return Violation{}, false
	}

	var file string
	var line int
	var msg string

	switch {
	case !directiveOK && hasGenerated && !generatedOK:
		file = applicableDirectives[0].file
		line = applicableDirectives[0].line
		msg = fmt.Sprintf(
			"encrypted field %q on %s (@encrypt(%s), %s:%d) is missing -custom in eventmap-gen directive and CustomCodecs field in %s",
			sf.name, evLabel, sf.encryptLifecycle, sf.file, sf.line, applicableGenerated[0].file,
		)
	case !directiveOK:
		file = applicableDirectives[0].file
		line = applicableDirectives[0].line
		if hasGenerated && generatedOK {
			msg = fmt.Sprintf(
				"encrypted field %q on %s (@encrypt(%s), %s:%d) is covered in CustomCodecs but missing from eventmap-gen -custom directive",
				sf.name, evLabel, sf.encryptLifecycle, sf.file, sf.line,
			)
		} else {
			msg = fmt.Sprintf(
				"encrypted field %q on %s (@encrypt(%s), %s:%d) is missing from eventmap-gen -custom directive",
				sf.name, evLabel, sf.encryptLifecycle, sf.file, sf.line,
			)
		}
	default:
		gen := applicableGenerated[0]
		file = gen.file
		line = gen.customCodecsLine
		if line == 0 {
			line = 1
		}
		msg = fmt.Sprintf(
			"encrypted field %q on %s (@encrypt(%s), %s:%d) is missing from CustomCodecs in %s; run go generate",
			sf.name, evLabel, sf.encryptLifecycle, sf.file, sf.line, gen.file,
		)
	}

	return Violation{
		Code:    CodeEncryptionParity,
		Rule:    "encryption-codec-parity",
		File:    file,
		Line:    line,
		Module:  bc,
		Event:   ge.Name,
		Version: ge.Version,
		Field:   sf.name,
		Message: msg,
	}, true
}

func filterDirectivesForVersion(directives []eventmapDirective, version int) []eventmapDirective {
	if len(directives) == 0 {
		return nil
	}
	var out []eventmapDirective
	for i := range directives {
		if directives[i].inputVersion == 0 || directives[i].inputVersion == version {
			out = append(out, directives[i])
		}
	}
	return out
}

func filterGeneratedForVersion(genFiles []eventmapGeneratedFile, version int) []eventmapGeneratedFile {
	if len(genFiles) == 0 {
		return nil
	}
	var out []eventmapGeneratedFile
	for i := range genFiles {
		if genFiles[i].versions[version] {
			out = append(out, genFiles[i])
		}
	}
	return out
}

func anyDirectiveCoversField(directives []eventmapDirective, ge *EventInfo, gf *FieldInfo) bool {
	for i := range directives {
		d := &directives[i]
		for j := range d.customSpecs {
			if matchesCustomSpec(&d.customSpecs[j], ge, gf) {
				return true
			}
		}
	}
	return false
}

func anyGeneratedCoversField(genFiles []eventmapGeneratedFile, targetLoc string, ge *EventInfo, gf *FieldInfo) bool {
	for i := range genFiles {
		g := &genFiles[i]
		if !g.hasCustomCodecs {
			continue
		}
		for j := range g.customFields {
			if matchesCustomCodecField(&g.customFields[j], targetLoc, ge, gf) {
				return true
			}
		}
	}
	return false
}

func isSpecFieldCompatible(sf *specField, gf *FieldInfo) (ok bool, reason string) {
	goOptional := gf.IsPointer || gf.OmitEmpty || gf.OmitZero
	if sf.optional && !goOptional {
		return false, fmt.Sprintf("spec marks field optional, but Go field %s (%s) is neither pointer nor omitempty/omitzero", gf.Name, gf.Type)
	}
	if !sf.optional && gf.IsPointer {
		return false, fmt.Sprintf("spec marks field non-optional, but Go field %s uses pointer type %s", gf.Name, gf.Type)
	}

	goBase := strings.TrimPrefix(gf.UnderlyingType, "*")
	if sf.isSlice {
		return isSpecSliceFieldCompatible(sf, gf, goBase)
	}
	if isSpecAnyType(sf.baseType) && isStructSchema(gf.Schema) {
		return true, ""
	}
	if !matchSpecScalarType(sf.baseType, goBase) {
		return false, fmt.Sprintf("spec expects %s, got Go type %s", sf.baseType, gf.Type)
	}
	return true, ""
}

func isSpecSliceFieldCompatible(sf *specField, gf *FieldInfo, goBase string) (ok bool, reason string) {
	if !strings.HasPrefix(goBase, "[]") || goBase == "[]uint8" {
		return false, fmt.Sprintf("spec expects slice of %s, got Go type %s", sf.baseType, gf.Type)
	}
	if isSpecAnyType(sf.baseType) && isStructSliceElemSchema(gf.Schema) {
		return true, ""
	}
	if !matchSpecScalarType(sf.baseType, strings.TrimPrefix(goBase, "[]")) {
		return false, fmt.Sprintf("spec expects []%s, got Go type %s", sf.baseType, gf.Type)
	}
	return true, ""
}

func unwrapPointerSchema(s *wireSchema) *wireSchema {
	for s != nil && s.kind == wirePointer {
		s = s.elem
	}
	return s
}

func isStructSchema(s *wireSchema) bool {
	u := unwrapPointerSchema(s)
	return u != nil && u.kind == wireStruct
}

func isStructSliceElemSchema(s *wireSchema) bool {
	u := unwrapPointerSchema(s)
	return u != nil && u.kind == wireSlice && !u.isByteSlice && isStructSchema(u.elem)
}

func isSpecAnyType(specType string) bool {
	st := strings.ToLower(strings.TrimSpace(specType))
	return st == "any" || st == "json"
}

var specScalarCompat = map[string]map[string]bool{
	"string":    {"string": true},
	"text":      {"string": true},
	"int":       {"int": true, "int32": true, "int64": true},
	"int32":     {"int32": true, "int": true, "int64": true},
	"int64":     {"int64": true},
	"uint":      {"uint": true, "uint32": true, "uint64": true},
	"uint32":    {"uint32": true, "uint": true, "uint64": true},
	"uint64":    {"uint64": true},
	"float64":   {"float64": true},
	"float":     {"float32": true, "float64": true},
	"float32":   {"float32": true, "float64": true},
	"bool":      {"bool": true},
	"boolean":   {"bool": true},
	"bytes":     {"[]uint8": true},
	"timestamp": {"time.Time": true, "google.golang.org/protobuf/types/known/timestamppb.Timestamp": true},
	"datetime":  {"time.Time": true, "google.golang.org/protobuf/types/known/timestamppb.Timestamp": true},
	"time":      {"time.Time": true, "google.golang.org/protobuf/types/known/timestamppb.Timestamp": true},
}

func matchSpecScalarType(specType, goType string) bool {
	st := strings.ToLower(strings.TrimSpace(specType))
	if allowed, ok := specScalarCompat[st]; ok {
		return allowed[goType]
	}
	switch st {
	case "uuid":
		return goType == "string" || isGoUUIDType(goType)
	case "any", "json":
		return goType == "any" || strings.HasPrefix(goType, "map[") || goType == "encoding/json.RawMessage"
	default:
		return strings.EqualFold(st, baseIdentName(goType))
	}
}

func isGoUUIDType(goType string) bool {
	if goType == "uuid.UUID" || strings.HasSuffix(goType, "/uuid.UUID") {
		return true
	}
	return strings.HasSuffix(goType, ".UUID")
}

func baseIdentName(goType string) string {
	if idx := strings.LastIndexByte(goType, '.'); idx >= 0 {
		return goType[idx+1:]
	}
	return goType
}

// --- Pure-stdlib .choreo lexer and event/fields parser ---

type choreoTokKind int

const (
	ctEOF choreoTokKind = iota
	ctIdent
	ctString
	ctInt
	ctAt
	ctLBrace
	ctRBrace
	ctLBracket
	ctRBracket
	ctLAngle
	ctRAngle
	ctLParen
	ctRParen
	ctComma
	ctQuestion
	ctColon
	ctSemi
	ctOther
)

type choreoToken struct {
	lexeme string
	kind   choreoTokKind
	line   int
}

var choreoPunctMap = map[byte]choreoTokKind{
	'{': ctLBrace,
	'}': ctRBrace,
	'[': ctLBracket,
	']': ctRBracket,
	'<': ctLAngle,
	'>': ctRAngle,
	'(': ctLParen,
	')': ctRParen,
	',': ctComma,
	'?': ctQuestion,
	':': ctColon,
	';': ctSemi,
	'@': ctAt,
}

func tokenizeChoreo(file string, src []byte) ([]choreoToken, error) {
	var tokens []choreoToken
	offset := 0
	line := 1

	for offset < len(src) {
		skipChoreoWSAndComments(src, &offset, &line)
		if offset >= len(src) {
			break
		}
		tok, err := scanNextChoreoToken(file, src, &offset, line)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
	}

	tokens = append(tokens, choreoToken{kind: ctEOF, line: line})
	return tokens, nil
}

func skipChoreoWSAndComments(src []byte, offset, line *int) {
	for *offset < len(src) {
		r, w := utf8.DecodeRune(src[*offset:])
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			*offset += w
			if r == '\n' {
				*line++
			}
			continue
		}
		if r == '/' && *offset+1 < len(src) && src[*offset+1] == '/' {
			for *offset < len(src) && src[*offset] != '\n' {
				*offset++
			}
			continue
		}
		if r == '/' && *offset+1 < len(src) && src[*offset+1] == '*' {
			skipBlockComment(src, offset, line)
			continue
		}
		break
	}
}

func skipBlockComment(src []byte, offset, line *int) {
	*offset += 2
	for *offset < len(src) {
		if src[*offset] == '*' && *offset+1 < len(src) && src[*offset+1] == '/' {
			*offset += 2
			return
		}
		if src[*offset] == '\n' {
			*line++
		}
		*offset++
	}
}

func scanNextChoreoToken(file string, src []byte, offset *int, tokLine int) (choreoToken, error) {
	if tok, ok := scanPunctChoreo(src, offset, tokLine); ok {
		return tok, nil
	}
	r, w := utf8.DecodeRune(src[*offset:])
	if r == '"' {
		return scanStringChoreo(file, src, offset, tokLine)
	}
	if r >= '0' && r <= '9' {
		return scanIntChoreo(src, offset, tokLine), nil
	}
	if isChoreoIdentStart(r) {
		return scanIdentChoreo(src, offset, tokLine), nil
	}
	*offset += w
	return choreoToken{kind: ctOther, lexeme: string(r), line: tokLine}, nil
}

func scanPunctChoreo(src []byte, offset *int, tokLine int) (choreoToken, bool) {
	ch := src[*offset]
	if ch == '-' && *offset+1 < len(src) && src[*offset+1] == '>' {
		*offset += 2
		return choreoToken{kind: ctOther, lexeme: "->", line: tokLine}, true
	}
	kind, ok := choreoPunctMap[ch]
	if !ok {
		return choreoToken{}, false
	}
	*offset++
	return choreoToken{kind: kind, lexeme: string(ch), line: tokLine}, true
}

func scanStringChoreo(file string, src []byte, offset *int, tokLine int) (choreoToken, error) {
	start := *offset
	*offset++
	for *offset < len(src) {
		ch := src[*offset]
		if ch == '\n' {
			return choreoToken{}, fmt.Errorf("kit/eventcheck: %s:%d: unterminated string literal", file, tokLine)
		}
		if ch == '\\' {
			*offset++
			if *offset < len(src) && src[*offset] != '\n' {
				*offset++
			}
			continue
		}
		if ch == '"' {
			*offset++
			return choreoToken{kind: ctString, lexeme: string(src[start:*offset]), line: tokLine}, nil
		}
		*offset++
	}
	return choreoToken{}, fmt.Errorf("kit/eventcheck: %s:%d: unterminated string literal", file, tokLine)
}

func scanIntChoreo(src []byte, offset *int, tokLine int) choreoToken {
	start := *offset
	for *offset < len(src) && src[*offset] >= '0' && src[*offset] <= '9' {
		*offset++
	}
	return choreoToken{kind: ctInt, lexeme: string(src[start:*offset]), line: tokLine}
}

func scanIdentChoreo(src []byte, offset *int, tokLine int) choreoToken {
	start := *offset
	for *offset < len(src) {
		r, w := utf8.DecodeRune(src[*offset:])
		if r == '-' && *offset+1 < len(src) && src[*offset+1] == '>' {
			break
		}
		if !isChoreoIdentStart(r) && (r < '0' || r > '9') && r != '-' {
			break
		}
		*offset += w
	}
	return choreoToken{kind: ctIdent, lexeme: string(src[start:*offset]), line: tokLine}
}

func isChoreoIdentStart(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
}

type choreoParser struct {
	file   string
	tokens []choreoToken
	pos    int
}

func parseChoreoSource(file string, src []byte) ([]specContext, error) {
	tokens, err := tokenizeChoreo(file, src)
	if err != nil {
		return nil, err
	}
	p := &choreoParser{file: file, tokens: tokens}
	var contexts []specContext

	for !p.atEnd() {
		p.skipSemi()
		if p.atEnd() {
			break
		}
		ctx, hasCtx, err := p.parseTopLevelItem()
		if err != nil {
			return nil, err
		}
		if hasCtx {
			contexts = append(contexts, ctx)
		}
	}
	return contexts, nil
}

func (p *choreoParser) parseTopLevelItem() (specContext, bool, error) {
	tok := p.peek()
	if tok.kind != ctIdent {
		return specContext{}, false, fmt.Errorf("kit/eventcheck: %s:%d: unexpected token %q in .choreo spec", p.file, tok.line, tok.lexeme)
	}
	switch tok.lexeme {
	case "scenario":
		p.advance()
		if !p.atEnd() && p.peek().kind == ctString {
			p.advance()
		}
		if !p.atEnd() && p.peek().kind == ctLBrace {
			if skipErr := p.skipBraceBlock(); skipErr != nil {
				return specContext{}, false, skipErr
			}
		}
		return specContext{}, false, nil
	case "context":
		ctx, ctxErr := p.parseContext()
		if ctxErr != nil {
			return specContext{}, false, ctxErr
		}
		return ctx, true, nil
	case "actor", "external":
		return specContext{}, false, fmt.Errorf("kit/eventcheck: %s:%d: top-level %q is not valid in .choreo; declare it inside a context block", p.file, tok.line, tok.lexeme)
	default:
		return specContext{}, false, fmt.Errorf("kit/eventcheck: %s:%d: unexpected top-level keyword %q in .choreo spec (expected context or scenario)", p.file, tok.line, tok.lexeme)
	}
}

func (p *choreoParser) atEnd() bool {
	return p.pos >= len(p.tokens) || p.tokens[p.pos].kind == ctEOF
}

func (p *choreoParser) peek() choreoToken {
	if p.pos >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[p.pos]
}

func (p *choreoParser) advance() choreoToken {
	tok := p.peek()
	if !p.atEnd() {
		p.pos++
	}
	return tok
}

func (p *choreoParser) skipSemi() {
	for p.peek().kind == ctSemi {
		p.advance()
	}
}

func (p *choreoParser) skipBraceBlock() error {
	open := p.advance() // "{"
	depth := 1
	for !p.atEnd() {
		tok := p.advance()
		switch tok.kind {
		case ctLBrace:
			depth++
		case ctRBrace:
			depth--
			if depth == 0 {
				return nil
			}
		default:
			// Ignore tokens inside skipped block.
		}
	}
	return fmt.Errorf("kit/eventcheck: %s:%d: unterminated '{' block in .choreo spec", p.file, open.line)
}

func (p *choreoParser) parseContext() (specContext, error) {
	ctxTok := p.advance() // "context"
	nameTok := p.peek()
	if nameTok.kind != ctIdent {
		return specContext{}, fmt.Errorf("kit/eventcheck: %s:%d: expected context name, got %q", p.file, nameTok.line, nameTok.lexeme)
	}
	p.advance()
	if p.peek().kind != ctLBrace {
		return specContext{}, fmt.Errorf("kit/eventcheck: %s:%d: expected '{' after context %q", p.file, p.peek().line, nameTok.lexeme)
	}
	p.advance() // "{"

	ctx := specContext{name: nameTok.lexeme}
	for !p.atEnd() {
		p.skipSemi()
		tok := p.peek()
		if tok.kind == ctRBrace {
			p.advance()
			return ctx, nil
		}
		if tok.kind == ctIdent && tok.lexeme == "event" {
			ev, err := p.parseEvent(ctx.name)
			if err != nil {
				return specContext{}, err
			}
			ctx.events = append(ctx.events, ev)
			continue
		}
		if tok.kind == ctIdent {
			if err := p.skipContextMember(ctx.name); err != nil {
				return specContext{}, err
			}
			continue
		}
		return specContext{}, fmt.Errorf("kit/eventcheck: %s:%d: unexpected token %q inside context %q", p.file, tok.line, tok.lexeme, ctx.name)
	}
	return specContext{}, fmt.Errorf("kit/eventcheck: %s:%d: unterminated context %q", p.file, ctxTok.line, ctx.name)
}

func isChoreoContextMember(kw string) bool {
	switch kw {
	case "actor", "external", "aggregate", "projection", "contract", "event", "command", "on", "policy":
		return true
	default:
		return false
	}
}

func (p *choreoParser) skipContextMember(ctxName string) error {
	kwTok := p.peek()
	if !isChoreoContextMember(kwTok.lexeme) {
		return fmt.Errorf("kit/eventcheck: %s:%d: unknown context member %q in context %q", p.file, kwTok.line, kwTok.lexeme, ctxName)
	}
	p.advance() // member keyword
	if kwTok.lexeme == "contract" {
		if err := p.skipContractHeader(); err != nil {
			return err
		}
	} else {
		nameTok := p.peek()
		if nameTok.kind != ctIdent {
			return fmt.Errorf("kit/eventcheck: %s:%d: expected name after %q in context %q, got %q", p.file, nameTok.line, kwTok.lexeme, ctxName, nameTok.lexeme)
		}
		p.advance()
	}
	if p.peek().kind == ctLBrace {
		return p.skipBraceBlock()
	}
	return nil
}

func (p *choreoParser) skipContractHeader() error {
	tok := p.peek()
	switch tok.kind {
	case ctString:
		p.advance()
	case ctIdent:
		p.advance()
		for p.peek().kind == ctOther && p.peek().lexeme == "." {
			p.advance() // "."
			seg := p.peek()
			if seg.kind != ctIdent {
				return fmt.Errorf("kit/eventcheck: %s:%d: expected identifier segment after '.' in contract reference, got %q", p.file, seg.line, seg.lexeme)
			}
			p.advance()
		}
	default:
		return fmt.Errorf("kit/eventcheck: %s:%d: expected contract identifier, got %q", p.file, tok.line, tok.lexeme)
	}
	if p.peek().kind == ctIdent && p.peek().lexeme == "deprecated" {
		p.advance()
	}
	return nil
}

func (p *choreoParser) parseEvent(ctxName string) (specEvent, error) {
	evTok := p.advance() // "event"
	nameTok := p.peek()
	if nameTok.kind != ctIdent {
		return specEvent{}, fmt.Errorf("kit/eventcheck: %s:%d: expected event name, got %q", p.file, nameTok.line, nameTok.lexeme)
	}
	p.advance()

	ev := specEvent{
		context: ctxName,
		name:    nameTok.lexeme,
		version: defaultEventVer,
		file:    p.file,
		line:    nameTok.line,
	}

	p.parseEventHeaderMods(&ev)
	if p.peek().kind != ctLBrace {
		return ev, nil
	}
	if err := p.parseEventBody(&ev, evTok.line); err != nil {
		return specEvent{}, err
	}
	return ev, nil
}

func (p *choreoParser) parseEventBody(ev *specEvent, startLine int) error {
	p.advance() // "{"
	for !p.atEnd() {
		p.skipSemi()
		tok := p.peek()
		if tok.kind == ctRBrace {
			p.advance()
			return nil
		}
		if tok.kind != ctIdent {
			return fmt.Errorf("kit/eventcheck: %s:%d: unexpected token %q in event %q", p.file, tok.line, tok.lexeme, ev.name)
		}
		if err := p.parseEventProperty(ev, tok); err != nil {
			return err
		}
	}
	return fmt.Errorf("kit/eventcheck: %s:%d: unterminated event %q", p.file, startLine, ev.name)
}

func (p *choreoParser) parseEventProperty(ev *specEvent, propTok choreoToken) error {
	p.advance()
	switch propTok.lexeme {
	case "fields":
		fields, err := p.parseFieldsBlock()
		if err != nil {
			return err
		}
		ev.fields = append(ev.fields, fields...)
	case "aggregate":
		if p.peek().kind == ctIdent {
			p.advance()
		}
	case "frozen":
		// Already satisfied.
	case "upcasts":
		if p.peek().kind == ctIdent || p.peek().kind == ctInt {
			p.advance()
		}
	default:
		return fmt.Errorf("kit/eventcheck: %s:%d: unknown event property %q on event %q", p.file, propTok.line, propTok.lexeme, ev.name)
	}
	return nil
}

func (p *choreoParser) parseEventHeaderMods(ev *specEvent) {
	for p.peek().kind == ctIdent {
		lex := p.peek().lexeme
		if ver, ok := parseChoreoVersion(lex); ok {
			p.advance()
			ev.version = ver
			continue
		}
		if lex == "frozen" {
			p.advance()
			continue
		}
		if lex == "upcasts" {
			p.advance()
			if p.peek().kind == ctIdent || p.peek().kind == ctInt {
				p.advance()
			}
			continue
		}
		break
	}
}

func parseChoreoVersion(lex string) (int, bool) {
	if len(lex) < 2 || lex[0] != 'v' {
		return 0, false
	}
	n, err := strconv.Atoi(lex[1:])
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func (p *choreoParser) parseFieldsBlock() ([]specField, error) {
	if p.peek().kind != ctLBrace {
		return nil, fmt.Errorf("kit/eventcheck: %s:%d: expected '{' after fields", p.file, p.peek().line)
	}
	openTok := p.advance()
	var fields []specField

	for !p.atEnd() {
		p.skipSemi()
		if p.peek().kind == ctRBrace {
			p.advance()
			return fields, nil
		}
		nameTok := p.peek()
		if nameTok.kind != ctIdent {
			return nil, fmt.Errorf("kit/eventcheck: %s:%d: expected field name, got %q", p.file, nameTok.line, nameTok.lexeme)
		}
		p.advance()
		if p.peek().kind != ctColon {
			return nil, fmt.Errorf("kit/eventcheck: %s:%d: expected ':' after field %q", p.file, p.peek().line, nameTok.lexeme)
		}
		p.advance()

		baseType, isSlice, isOpt, err := p.parseFieldType()
		if err != nil {
			return nil, err
		}
		sf := specField{
			name:     nameTok.lexeme,
			baseType: baseType,
			file:     p.file,
			line:     nameTok.line,
			isSlice:  isSlice,
			optional: isOpt,
		}
		if err := p.parseFieldAttrs(&sf); err != nil {
			return nil, err
		}
		fields = append(fields, sf)
	}
	return nil, fmt.Errorf("kit/eventcheck: %s:%d: unterminated fields block", p.file, openTok.line)
}

func (p *choreoParser) parseFieldAttrs(sf *specField) error {
	for p.peek().kind == ctAt {
		p.advance()
		attrTok := p.peek()
		if attrTok.kind != ctIdent {
			return fmt.Errorf("kit/eventcheck: %s:%d: expected attribute after '@'", p.file, attrTok.line)
		}
		p.advance()
		switch attrTok.lexeme {
		case "pii":
			return fmt.Errorf("kit/eventcheck: %s:%d: @pii was removed from .choreo; use @encrypt(erasable | rotatable [, by: <field>])", p.file, attrTok.line)
		case "blind_index":
			return fmt.Errorf("kit/eventcheck: %s:%d: @blind_index was removed from .choreo; use @encrypt(erasable | rotatable [, by: <field>]) and declare blind indexes in infra.md", p.file, attrTok.line)
		case "optional", "nullable":
			sf.optional = true
		case "encrypt":
			if sf.encrypted {
				return fmt.Errorf("kit/eventcheck: %s:%d: duplicate @encrypt attribute on field %q", p.file, attrTok.line, sf.name)
			}
			lifecycle, byField, encErr := p.parseEncryptAttr()
			if encErr != nil {
				return encErr
			}
			sf.encrypted = true
			sf.encryptLifecycle = lifecycle
			sf.encryptBy = byField
		default:
			return fmt.Errorf("kit/eventcheck: %s:%d: unknown field attribute @%s on field %q", p.file, attrTok.line, attrTok.lexeme, sf.name)
		}
	}
	return nil
}

func (p *choreoParser) parseEncryptAttr() (lifecycle, byField string, err error) {
	if p.peek().kind != ctLParen {
		return "", "", fmt.Errorf("kit/eventcheck: %s:%d: expected '(' after @encrypt", p.file, p.peek().line)
	}
	openTok := p.advance() // "("

	lifeTok := p.peek()
	if lifeTok.kind != ctIdent || (lifeTok.lexeme != "erasable" && lifeTok.lexeme != "rotatable") {
		return "", "", fmt.Errorf("kit/eventcheck: %s:%d: @encrypt lifecycle must be erasable or rotatable, got %q", p.file, lifeTok.line, lifeTok.lexeme)
	}
	p.advance()
	lifecycle = lifeTok.lexeme

	if p.peek().kind == ctComma {
		p.advance() // ","
		byKey := p.peek()
		if byKey.kind != ctIdent || byKey.lexeme != "by" {
			return "", "", fmt.Errorf("kit/eventcheck: %s:%d: expected 'by: <field>' after ',' in @encrypt, got %q", p.file, byKey.line, byKey.lexeme)
		}
		p.advance()
		if p.peek().kind != ctColon {
			return "", "", fmt.Errorf("kit/eventcheck: %s:%d: expected ':' after 'by' in @encrypt", p.file, p.peek().line)
		}
		p.advance()
		fieldTok := p.peek()
		if fieldTok.kind != ctIdent {
			return "", "", fmt.Errorf("kit/eventcheck: %s:%d: expected field name after 'by:' in @encrypt, got %q", p.file, fieldTok.line, fieldTok.lexeme)
		}
		p.advance()
		byField = fieldTok.lexeme
	}

	if p.peek().kind != ctRParen {
		return "", "", fmt.Errorf("kit/eventcheck: %s:%d: expected ')' closing @encrypt", p.file, openTok.line)
	}
	p.advance() // ")"
	return lifecycle, byField, nil
}

func (p *choreoParser) parseFieldType() (baseType string, isSlice, isOptional bool, err error) {
	for {
		tok := p.peek()
		switch {
		case tok.kind == ctLBracket:
			if bErr := p.consumeSliceBrackets(); bErr != nil {
				return "", false, false, bErr
			}
			isSlice = true
		case tok.kind == ctIdent && tok.lexeme == "optional":
			p.advance()
			isOptional = true
			if p.peek().kind == ctLAngle {
				return p.parseGenericWrapperType(isSlice, isOptional, "optional")
			}
		case tok.kind == ctIdent && (tok.lexeme == "list" || tok.lexeme == "array") && p.hasNextKind(ctLAngle):
			p.advance()
			return p.parseGenericWrapperType(true, isOptional, tok.lexeme)
		default:
			base, sufSlice, sufOpt, bErr := p.parseBaseFieldType()
			return base, isSlice || sufSlice, isOptional || sufOpt, bErr
		}
	}
}

func (p *choreoParser) consumeSliceBrackets() error {
	p.advance() // "["
	if p.peek().kind != ctRBracket {
		return fmt.Errorf("kit/eventcheck: %s:%d: expected ']' in slice type", p.file, p.peek().line)
	}
	p.advance() // "]"
	return nil
}

func (p *choreoParser) parseGenericWrapperType(
	outerSlice, outerOpt bool,
	wrapper string,
) (baseType string, isSlice, isOptional bool, err error) {
	p.advance() // "<"
	inner, innerSlice, innerOpt, err := p.parseFieldType()
	if err != nil {
		return "", false, false, err
	}
	if p.peek().kind != ctRAngle {
		return "", false, false, fmt.Errorf("kit/eventcheck: %s:%d: expected '>' after %s type", p.file, p.peek().line, wrapper)
	}
	p.advance() // ">"
	return inner, outerSlice || innerSlice, outerOpt || innerOpt, nil
}

func (p *choreoParser) parseBaseFieldType() (baseType string, isSlice, isOptional bool, err error) {
	tok := p.peek()
	if tok.kind != ctIdent {
		return "", false, false, fmt.Errorf("kit/eventcheck: %s:%d: expected field type, got %q", p.file, tok.line, tok.lexeme)
	}
	p.advance()
	base := tok.lexeme
	if p.peek().kind == ctLBracket {
		if bErr := p.consumeSliceBrackets(); bErr != nil {
			return "", false, false, bErr
		}
		isSlice = true
	}
	if p.peek().kind == ctQuestion {
		p.advance()
		isOptional = true
	}
	return base, isSlice, isOptional, nil
}

func (p *choreoParser) hasNextKind(kind choreoTokKind) bool {
	if p.pos+1 >= len(p.tokens) {
		return false
	}
	return p.tokens[p.pos+1].kind == kind
}
