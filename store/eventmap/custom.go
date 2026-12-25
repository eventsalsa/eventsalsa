package eventmap

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"path"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// CustomFieldSpec identifies a domain event field whose JSON serialization is
// handled by a custom FieldCodec instead of standard encoding/json.
// When Version is 0, it matches every discovered version of Event containing Field.
// When Version is greater than 0, it matches only that specific version.
type CustomFieldSpec struct {
	Event   string
	Field   string
	Version int
}

type fileImportInfo struct {
	alias string
	path  string
}

type embeddedFieldInfo struct {
	astType    ast.Expr
	goName     string
	pkgLocal   string
	typeName   string
	rawTag     string
	isExported bool
}

type discoveredStruct struct {
	fields      map[string]struct{}
	name        string
	embedded    []embeddedFieldInfo
	fileImports []fileImportInfo
}

type eventKey struct {
	name    string
	version int
}

type matchedCustomField struct {
	event     *EventInfo
	field     *FieldInfo
	fieldType string
	wireKey   string
	codecName string
}

type typeRenderKey struct {
	eventName string
	fieldName string
	version   int
}

type customPlan struct {
	byEvent        map[eventKey]map[string]matchedCustomField
	eventAliases   map[string]string
	allAliases     map[string]string
	renderedTypes  map[typeRenderKey]string
	embeddedTypes  map[typeRenderKey]string
	matched        []matchedCustomField
	eventPaths     []string
	genExtraPaths  []string
	testExtraPaths []string
}

var stdlibTopLevelPackages = map[string]struct{}{
	"archive":   {},
	"bufio":     {},
	"bytes":     {},
	"cmp":       {},
	"compress":  {},
	"container": {},
	"context":   {},
	"crypto":    {},
	"database":  {},
	"debug":     {},
	"embed":     {},
	"encoding":  {},
	"errors":    {},
	"expvar":    {},
	"flag":      {},
	"fmt":       {},
	"go":        {},
	"hash":      {},
	"html":      {},
	"image":     {},
	"index":     {},
	"io":        {},
	"iter":      {},
	"log":       {},
	"maps":      {},
	"math":      {},
	"mime":      {},
	"net":       {},
	"os":        {},
	"path":      {},
	"plugin":    {},
	"reflect":   {},
	"regexp":    {},
	"runtime":   {},
	"slices":    {},
	"sort":      {},
	"strconv":   {},
	"strings":   {},
	"structs":   {},
	"sync":      {},
	"syscall":   {},
	"testing":   {},
	"text":      {},
	"time":      {},
	"unicode":   {},
	"unique":    {},
	"unsafe":    {},
	"uuid":      {},
	"weak":      {},
}

var builtinTypeNames = map[string]struct{}{
	"any":        {},
	"bool":       {},
	"byte":       {},
	"comparable": {},
	"complex128": {},
	"complex64":  {},
	"error":      {},
	"float32":    {},
	"float64":    {},
	"int":        {},
	"int16":      {},
	"int32":      {},
	"int64":      {},
	"int8":       {},
	"rune":       {},
	"string":     {},
	"uint":       {},
	"uint16":     {},
	"uint32":     {},
	"uint64":     {},
	"uint8":      {},
	"uintptr":    {},
}

// ParseCustomFieldSpec parses a single custom field spec of the form
// "Event.Field" or "Event.vN.Field".
func ParseCustomFieldSpec(raw string) (CustomFieldSpec, error) {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		return CustomFieldSpec{}, fmt.Errorf("malformed custom field spec %q: empty spec", raw)
	}

	parts := strings.Split(spec, ".")
	switch len(parts) {
	case 2:
		eventName, fieldName := parts[0], parts[1]
		if !token.IsIdentifier(eventName) || !token.IsIdentifier(fieldName) {
			return CustomFieldSpec{}, fmt.Errorf("malformed custom field spec %q: invalid identifier", raw)
		}
		return CustomFieldSpec{
			Event:   eventName,
			Version: 0,
			Field:   fieldName,
		}, nil
	case 3:
		eventName, verStr, fieldName := parts[0], parts[1], parts[2]
		if !token.IsIdentifier(eventName) || !token.IsIdentifier(fieldName) {
			return CustomFieldSpec{}, fmt.Errorf("malformed custom field spec %q: invalid identifier", raw)
		}
		version, err := parseSpecVersion(verStr)
		if err != nil {
			return CustomFieldSpec{}, fmt.Errorf("malformed custom field spec %q: %w", raw, err)
		}
		return CustomFieldSpec{
			Event:   eventName,
			Version: version,
			Field:   fieldName,
		}, nil
	default:
		return CustomFieldSpec{}, fmt.Errorf(
			"malformed custom field spec %q: expected Event.Field or Event.vN.Field",
			raw,
		)
	}
}

// ParseCustomFieldSpecs parses a comma-separated list of custom field specs.
// An empty string returns nil without error.
func ParseCustomFieldSpecs(raw string) ([]CustomFieldSpec, error) {
	if raw == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	specs := make([]CustomFieldSpec, 0, len(parts))
	for _, part := range parts {
		spec, err := ParseCustomFieldSpec(part)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}

	return specs, nil
}

func parseSpecVersion(verStr string) (int, error) {
	if len(verStr) < 2 || verStr[0] != 'v' {
		return 0, fmt.Errorf("invalid version %q (expected v1, v2, ...)", verStr)
	}
	digits := verStr[1:]
	if digits[0] == '0' {
		return 0, fmt.Errorf("invalid version %q (version must be >= 1 without leading zeros)", verStr)
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, fmt.Errorf("invalid version %q (expected v1, v2, ...)", verStr)
		}
	}
	v, err := strconv.Atoi(digits)
	if err != nil || v < 1 {
		return 0, fmt.Errorf("invalid version %q (expected v1, v2, ...)", verStr)
	}
	return v, nil
}

func validateSpecShape(spec CustomFieldSpec) error {
	if !token.IsIdentifier(spec.Event) {
		return fmt.Errorf("malformed custom field spec: invalid event name %q", spec.Event)
	}
	if !token.IsIdentifier(spec.Field) {
		return fmt.Errorf("malformed custom field spec: invalid field name %q", spec.Field)
	}
	if spec.Version < 0 {
		return fmt.Errorf("malformed custom field spec %s.%s: negative version %d", spec.Event, spec.Field, spec.Version)
	}
	return nil
}

func (g *Generator) resolveCustomFields() (*customPlan, error) {
	if len(g.config.CustomFields) == 0 {
		return nil, nil
	}

	seenSpecs := make(map[CustomFieldSpec]struct{}, len(g.config.CustomFields))
	eventsByName := make(map[string][]EventInfo)
	for i := range g.events {
		ev := g.events[i]
		eventsByName[ev.Name] = append(eventsByName[ev.Name], ev)
	}

	matchedByKey := make(map[typeRenderKey]matchedCustomField)
	for _, spec := range g.config.CustomFields {
		if err := validateSpecShape(spec); err != nil {
			return nil, err
		}
		if _, dup := seenSpecs[spec]; dup {
			return nil, fmt.Errorf("duplicate custom field spec %s", formatSpec(spec))
		}
		seenSpecs[spec] = struct{}{}

		versions := eventsByName[spec.Event]
		if len(versions) == 0 {
			return nil, fmt.Errorf("unknown event %q in custom field spec %s", spec.Event, formatSpec(spec))
		}

		if err := g.matchSpecVersions(spec, versions, matchedByKey); err != nil {
			return nil, err
		}
	}

	matched := make([]matchedCustomField, 0, len(matchedByKey))
	for k := range matchedByKey {
		matched = append(matched, matchedByKey[k])
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].event.Name != matched[j].event.Name {
			return matched[i].event.Name < matched[j].event.Name
		}
		if matched[i].event.Version != matched[j].event.Version {
			return matched[i].event.Version < matched[j].event.Version
		}
		return matched[i].field.Name < matched[j].field.Name
	})

	return g.buildCustomPlan(matched)
}

func (g *Generator) matchSpecVersions(
	spec CustomFieldSpec,
	versions []EventInfo,
	matchedByKey map[typeRenderKey]matchedCustomField,
) error {
	if spec.Version > 0 {
		for i := range versions {
			if versions[i].Version == spec.Version {
				found, err := g.tryMatchEventField(&versions[i], spec.Field, matchedByKey)
				if err != nil {
					return err
				}
				if !found {
					return fmt.Errorf("unknown field %q on event %s v%d", spec.Field, spec.Event, spec.Version)
				}
				return nil
			}
		}
		return fmt.Errorf("unknown version v%d for event %q in custom field spec %s", spec.Version, spec.Event, formatSpec(spec))
	}

	matchCount := 0
	for i := range versions {
		found, err := g.tryMatchEventField(&versions[i], spec.Field, matchedByKey)
		if err != nil {
			return err
		}
		if found {
			matchCount++
		}
	}
	if matchCount == 0 {
		return fmt.Errorf("unknown field %q on event %s (matched zero versions)", spec.Field, spec.Event)
	}
	return nil
}

func (g *Generator) tryMatchEventField(
	ev *EventInfo,
	fieldName string,
	matchedByKey map[typeRenderKey]matchedCustomField,
) (bool, error) {
	for i := range ev.Fields {
		f := ev.Fields[i]
		if f.Name != fieldName {
			continue
		}
		if isFieldJSONIgnored(&f) {
			return false, fmt.Errorf("cannot customize json:\"-\" field %s v%d.%s", ev.Name, ev.Version, fieldName)
		}

		key := typeRenderKey{eventName: ev.Name, version: ev.Version, fieldName: f.Name}
		if _, exists := matchedByKey[key]; exists {
			return false, fmt.Errorf("duplicate custom field match for %s v%d.%s", ev.Name, ev.Version, fieldName)
		}

		matchedByKey[key] = matchedCustomField{
			event:     ev,
			field:     &ev.Fields[i],
			wireKey:   resolveWireKey(&f),
			codecName: fmt.Sprintf("%sV%d%s", ev.Name, ev.Version, f.Name),
		}
		return true, nil
	}

	embOwner, inEmbedded, err := g.findEmbeddedFieldOwner(ev, fieldName)
	if err != nil {
		return false, err
	}
	if inEmbedded {
		return false, fmt.Errorf(
			"cannot customize field %q on event %s v%d: customized fields in embedded struct %q are not supported",
			fieldName, ev.Name, ev.Version, embOwner,
		)
	}

	return false, nil
}

func (g *Generator) findEmbeddedFieldOwner(ev *EventInfo, fieldName string) (owner string, found bool, err error) {
	visited := make(map[string]struct{})
	for i := range ev.embedded {
		emb := &ev.embedded[i]
		if emb.goName == fieldName {
			return emb.typeName, true, nil
		}
		found, err := g.embeddedStructHasField(ev.ImportPath, ev.fileImports, emb, fieldName, visited)
		if err != nil {
			return "", false, err
		}
		if found {
			return emb.typeName, true, nil
		}
	}
	return "", false, nil
}

func (g *Generator) embeddedStructHasField(
	currentPkgPath string,
	currentImports []fileImportInfo,
	emb *embeddedFieldInfo,
	targetField string,
	visited map[string]struct{},
) (bool, error) {
	targetPkgPath := currentPkgPath
	if emb.pkgLocal != "" {
		resolved, ok, err := matchImportSpec(emb.pkgLocal, currentImports)
		if err != nil {
			return false, fmt.Errorf("embedded struct %s.%s: %w", emb.pkgLocal, emb.typeName, err)
		}
		if !ok {
			return false, nil
		}
		targetPkgPath = resolved
	}

	visitKey := targetPkgPath + "." + emb.typeName
	if _, seen := visited[visitKey]; seen {
		return false, nil
	}
	visited[visitKey] = struct{}{}

	pkgStructs := g.structsByPkg[targetPkgPath]
	if pkgStructs == nil {
		return false, nil
	}
	st, ok := pkgStructs[emb.typeName]
	if !ok {
		return false, nil
	}
	if _, has := st.fields[targetField]; has {
		return true, nil
	}
	for i := range st.embedded {
		nested := &st.embedded[i]
		if nested.goName == targetField {
			return true, nil
		}
		found, err := g.embeddedStructHasField(targetPkgPath, st.fileImports, nested, targetField, visited)
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}

func (g *Generator) buildCustomPlan(matched []matchedCustomField) (*customPlan, error) {
	eventAliases, eventPaths, err := g.resolveImportAliasesWithReserved(true)
	if err != nil {
		return nil, err
	}
	allAliases, used := initBaseAliases(eventAliases)
	byEvent := groupMatchedByEvent(matched)

	genHints, testNeeded, err := g.collectCustomizedEventImports(byEvent)
	if err != nil {
		return nil, err
	}

	extraPaths, err := assignExtraAliases(genHints, allAliases, used)
	if err != nil {
		return nil, err
	}
	testExtraPaths := make([]string, 0, len(testNeeded))
	for _, impPath := range extraPaths {
		if _, ok := testNeeded[impPath]; ok {
			testExtraPaths = append(testExtraPaths, impPath)
		}
	}

	plan := &customPlan{
		byEvent:        byEvent,
		eventAliases:   eventAliases,
		allAliases:     allAliases,
		renderedTypes:  make(map[typeRenderKey]string),
		embeddedTypes:  make(map[typeRenderKey]string),
		matched:        matched,
		eventPaths:     eventPaths,
		genExtraPaths:  extraPaths,
		testExtraPaths: testExtraPaths,
	}

	if err := g.renderPlanTypes(plan); err != nil {
		return nil, err
	}

	return plan, nil
}

func initBaseAliases(eventAliases map[string]string) (allAliases map[string]string, used map[string]struct{}) {
	used = map[string]struct{}{
		"bytes":   {},
		"context": {},
		"json":    {},
		"fmt":     {},
		"reflect": {},
		"strings": {},
		"time":    {},
		"uuid":    {},
		"store":   {},
		"testing": {},
	}
	for _, alias := range eventAliases {
		used[alias] = struct{}{}
	}

	allAliases = map[string]string{
		"bytes":                "bytes",
		"context":              "context",
		"encoding/json":        "json",
		"fmt":                  "fmt",
		"reflect":              "reflect",
		"strings":              "strings",
		"time":                 "time",
		"uuid":                 "uuid",
		"eventsalsa.dev/store": "store",
	}
	for pathKey, alias := range eventAliases {
		allAliases[pathKey] = alias
	}
	return allAliases, used
}

func groupMatchedByEvent(matched []matchedCustomField) map[eventKey]map[string]matchedCustomField {
	byEvent := make(map[eventKey]map[string]matchedCustomField)
	for i := range matched {
		m := matched[i]
		ek := eventKey{name: m.event.Name, version: m.event.Version}
		if byEvent[ek] == nil {
			byEvent[ek] = make(map[string]matchedCustomField)
		}
		byEvent[ek][m.field.Name] = m
	}
	return byEvent
}

func (g *Generator) collectCustomizedEventImports(
	byEvent map[eventKey]map[string]matchedCustomField,
) (genHints map[string]string, testNeeded map[string]struct{}, err error) {
	genHints = make(map[string]string)
	testNeeded = make(map[string]struct{})
	for i := range g.events {
		ev := &g.events[i]
		customFields := byEvent[eventKey{name: ev.Name, version: ev.Version}]
		if len(customFields) == 0 {
			continue
		}
		for j := range ev.embedded {
			emb := &ev.embedded[j]
			if !emb.isExported {
				return nil, nil, fmt.Errorf(
					"event %s v%d embeds unexported struct %q, which cannot be referenced by generated wire DTO",
					ev.Name, ev.Version, emb.typeName,
				)
			}
			if err := collectExprImports(emb.astType, ev.fileImports, genHints, nil); err != nil {
				return nil, nil, fmt.Errorf("event %s v%d embedded field %s: %w", ev.Name, ev.Version, emb.goName, err)
			}
		}
		for j := range ev.Fields {
			f := &ev.Fields[j]
			var testSet map[string]struct{}
			if _, isCustom := customFields[f.Name]; isCustom {
				testSet = testNeeded
			}
			if err := collectExprImports(f.astType, ev.fileImports, genHints, testSet); err != nil {
				return nil, nil, fmt.Errorf("event %s v%d field %s: %w", ev.Name, ev.Version, f.Name, err)
			}
		}
	}
	return genHints, testNeeded, nil
}

func assignExtraAliases(
	genHints map[string]string,
	allAliases map[string]string,
	used map[string]struct{},
) ([]string, error) {
	extraPaths := make([]string, 0, len(genHints))
	for impPath := range genHints {
		if _, already := allAliases[impPath]; already {
			continue
		}
		extraPaths = append(extraPaths, impPath)
	}
	sort.Strings(extraPaths)

	for _, impPath := range extraPaths {
		base := genHints[impPath]
		if !token.IsIdentifier(base) || base == "_" {
			sanitized, err := sanitizePkgIdent(path.Base(impPath))
			if err != nil {
				return nil, fmt.Errorf("import %q: %w", impPath, err)
			}
			base = sanitized
		}
		cand := base
		for n := 2; ; n++ {
			if _, busy := used[cand]; !busy {
				break
			}
			cand = fmt.Sprintf("%s%d", base, n)
		}
		used[cand] = struct{}{}
		allAliases[impPath] = cand
	}
	return extraPaths, nil
}

func (g *Generator) renderPlanTypes(plan *customPlan) error {
	for i := range g.events {
		ev := &g.events[i]
		ek := eventKey{name: ev.Name, version: ev.Version}
		if len(plan.byEvent[ek]) == 0 {
			continue
		}
		evAlias, err := eventPkgAlias(ev, plan.eventAliases)
		if err != nil {
			return err
		}

		for _, emb := range ev.embedded {
			rendered, err := renderASTExpr(emb.astType, evAlias, ev.fileImports, plan.allAliases)
			if err != nil {
				return fmt.Errorf("event %s v%d embedded field %s: %w", ev.Name, ev.Version, emb.goName, err)
			}
			plan.embeddedTypes[typeRenderKey{eventName: ev.Name, version: ev.Version, fieldName: emb.goName}] = rendered
		}

		for j := range ev.Fields {
			f := &ev.Fields[j]
			var typeStr string
			if f.astType != nil {
				var err error
				typeStr, err = renderASTExpr(f.astType, evAlias, ev.fileImports, plan.allAliases)
				if err != nil {
					return fmt.Errorf("event %s v%d field %s: %w", ev.Name, ev.Version, f.Name, err)
				}
			} else {
				typeStr = f.Type
			}
			plan.renderedTypes[typeRenderKey{eventName: ev.Name, version: ev.Version, fieldName: f.Name}] = typeStr
		}
	}

	for i := range plan.matched {
		m := &plan.matched[i]
		key := typeRenderKey{eventName: m.event.Name, version: m.event.Version, fieldName: m.field.Name}
		m.fieldType = plan.renderedTypes[key]
		plan.byEvent[eventKey{name: m.event.Name, version: m.event.Version}][m.field.Name] = *m
	}

	return nil
}

func formatSpec(spec CustomFieldSpec) string {
	if spec.Version > 0 {
		return fmt.Sprintf("%s.v%d.%s", spec.Event, spec.Version, spec.Field)
	}
	return fmt.Sprintf("%s.%s", spec.Event, spec.Field)
}

func isFieldJSONIgnored(f *FieldInfo) bool {
	if f.rawTag != "" {
		return f.jsonIgnored
	}
	return f.JSONTag == "-"
}

func resolveWireKey(f *FieldInfo) string {
	if f.rawTag != "" {
		if f.jsonWireKey != "" {
			return f.jsonWireKey
		}
		return f.Name
	}
	if f.JSONTag != "" {
		return f.JSONTag
	}
	return f.Name
}

func formatCustomWireTag(wireKey string) string {
	if wireKey == "-" {
		return "`json:\"-,\"`"
	}
	tagBody := "json:" + strconv.Quote(wireKey)
	if !strings.ContainsRune(tagBody, '`') {
		return "`" + tagBody + "`"
	}
	return strconv.Quote(tagBody)
}

func formatNormalFieldTag(f *FieldInfo) string {
	if f.rawTag != "" {
		return f.rawTag
	}
	if f.JSONTag == "" {
		return ""
	}
	val := f.JSONTag
	if f.Optional {
		val += ",omitempty"
	}
	return fmt.Sprintf("`json:%q`", val)
}

func extractFileImports(file *ast.File) ([]fileImportInfo, error) {
	imports := make([]fileImportInfo, 0, len(file.Imports))
	for _, imp := range file.Imports {
		if imp == nil || imp.Path == nil {
			return nil, fmt.Errorf("import spec has nil path")
		}
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("invalid import path literal %q: %w", imp.Path.Value, err)
		}
		alias := ""
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if alias == "_" {
			continue
		}
		imports = append(imports, fileImportInfo{alias: alias, path: impPath})
	}
	return imports, nil
}

func firstDotImportPath(imports []fileImportInfo) string {
	for _, imp := range imports {
		if imp.alias == "." {
			return imp.path
		}
	}
	return ""
}

func matchImportSpec(selName string, imports []fileImportInfo) (impPath string, matched bool, err error) {
	// Pass 1: explicit alias
	if matches := filterImports(imports, func(imp fileImportInfo) bool {
		return imp.alias != "" && imp.alias != "." && imp.alias == selName
	}); len(matches) > 0 {
		return singleImportMatch(selName, "explicit alias", matches)
	}
	// Pass 2: exact base path segment
	if matches := filterImports(imports, func(imp fileImportInfo) bool {
		return imp.alias == "" && path.Base(imp.path) == selName
	}); len(matches) > 0 {
		return singleImportMatch(selName, "exact base path", matches)
	}
	return matchUnaliasedImportFallback(selName, imports)
}

func matchUnaliasedImportFallback(selName string, imports []fileImportInfo) (impPath string, matched bool, err error) {
	// Pass 3: major-versioned module path suffix (e.g. .../foo/v2)
	if matches := filterImports(imports, func(imp fileImportInfo) bool {
		if imp.alias != "" {
			return false
		}
		base := path.Base(imp.path)
		if !isVersionSegment(base) {
			return false
		}
		parent := path.Dir(imp.path)
		return parent != "." && path.Base(parent) == selName
	}); len(matches) > 0 {
		return singleImportMatch(selName, "versioned parent path", matches)
	}
	// Pass 4: dot-suffixed or hyphenated package path (e.g. gopkg.in/yaml.v3, go-money)
	if matches := filterImports(imports, func(imp fileImportInfo) bool {
		if imp.alias != "" {
			return false
		}
		base := path.Base(imp.path)
		if prefix, _, hasDot := strings.Cut(base, "."); hasDot && prefix == selName {
			return true
		}
		return strings.TrimPrefix(base, "go-") == selName || strings.ReplaceAll(base, "-", "") == selName
	}); len(matches) > 0 {
		return singleImportMatch(selName, "dot-suffixed or hyphenated path", matches)
	}
	return "", false, nil
}

func filterImports(imports []fileImportInfo, pred func(fileImportInfo) bool) []string {
	var matches []string
	for _, imp := range imports {
		if pred(imp) {
			matches = append(matches, imp.path)
		}
	}
	return matches
}

func singleImportMatch(selName, pass string, matches []string) (impPath string, matched bool, err error) {
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	sort.Strings(matches)
	return "", false, fmt.Errorf(
		"ambiguous package identifier %q (%s matched multiple imports: %s); add an explicit import alias",
		selName, pass, strings.Join(matches, ", "),
	)
}

func isVersionSegment(seg string) bool {
	if len(seg) < 2 || seg[0] != 'v' {
		return false
	}
	for i := 1; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

func sanitizePkgIdent(name string) (string, error) {
	var sb strings.Builder
	for i := 0; i < len(name); i++ {
		ch := name[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || (sb.Len() > 0 && ch >= '0' && ch <= '9') {
			sb.WriteByte(ch)
		}
	}
	ident := sb.String()
	if ident == "" || ident == "_" || !token.IsIdentifier(ident) {
		return "", fmt.Errorf("cannot derive valid package identifier from %q", name)
	}
	return ident, nil
}

func collectExprImports(
	expr ast.Expr,
	fileImports []fileImportInfo,
	hints map[string]string,
	usedSet map[string]struct{},
) error {
	if expr == nil {
		return nil
	}
	var inspectErr error
	ast.Inspect(expr, func(n ast.Node) bool {
		if inspectErr != nil {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		xIdent, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		impPath, matched, err := matchImportSpec(xIdent.Name, fileImports)
		if err != nil {
			inspectErr = fmt.Errorf("in type %s.%s: %w", xIdent.Name, sel.Sel.Name, err)
			return false
		}
		if matched {
			if _, exists := hints[impPath]; !exists {
				hints[impPath] = xIdent.Name
			}
			if usedSet != nil {
				usedSet[impPath] = struct{}{}
			}
		}
		return true
	})
	return inspectErr
}

func renderASTExpr(
	expr ast.Expr,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	if expr == nil {
		return "", fmt.Errorf("nil type expression")
	}
	switch t := expr.(type) {
	case *ast.Ident:
		return renderIdentExpr(t, eventPkgAlias, fileImports)
	case *ast.SelectorExpr:
		return renderSelectorExpr(t, fileImports, allAliases)
	case *ast.StarExpr:
		return renderWrappedExpr("*", t.X, eventPkgAlias, fileImports, allAliases)
	case *ast.ParenExpr:
		return renderParenExpr(t.X, eventPkgAlias, fileImports, allAliases)
	case *ast.ArrayType:
		return renderArrayExpr(t, eventPkgAlias, fileImports, allAliases)
	case *ast.MapType:
		return renderMapExpr(t, eventPkgAlias, fileImports, allAliases)
	case *ast.IndexExpr:
		return renderIndexExpr(t.X, []ast.Expr{t.Index}, eventPkgAlias, fileImports, allAliases)
	case *ast.IndexListExpr:
		return renderIndexExpr(t.X, t.Indices, eventPkgAlias, fileImports, allAliases)
	case *ast.FuncType:
		return renderFuncType(t, eventPkgAlias, fileImports, allAliases)
	case *ast.InterfaceType:
		return renderInterfaceExpr(t, eventPkgAlias, fileImports, allAliases)
	case *ast.StructType:
		return renderInlineStruct(t, eventPkgAlias, fileImports, allAliases)
	case *ast.ChanType:
		return renderChanExpr(t, eventPkgAlias, fileImports, allAliases)
	default:
		return "", fmt.Errorf("unsupported type expression %s", formatASTFallback(t))
	}
}

func renderIdentExpr(t *ast.Ident, eventPkgAlias string, fileImports []fileImportInfo) (string, error) {
	if _, isBuiltin := builtinTypeNames[t.Name]; isBuiltin {
		return t.Name, nil
	}
	if !ast.IsExported(t.Name) {
		return "", fmt.Errorf("cannot reference unexported type %q from generated code", t.Name)
	}
	if dotPath := firstDotImportPath(fileImports); dotPath != "" {
		return "", fmt.Errorf("cannot safely qualify type %q in file with dot-import %q", t.Name, dotPath)
	}
	if eventPkgAlias == "" {
		return t.Name, nil
	}
	return eventPkgAlias + "." + t.Name, nil
}

func renderSelectorExpr(
	t *ast.SelectorExpr,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	xIdent, ok := t.X.(*ast.Ident)
	if !ok {
		return "", fmt.Errorf("unsupported selector expression %s", formatASTFallback(t))
	}
	if !ast.IsExported(t.Sel.Name) {
		return "", fmt.Errorf("cannot reference unexported selector %s.%s from generated code", xIdent.Name, t.Sel.Name)
	}
	impPath, matched, err := matchImportSpec(xIdent.Name, fileImports)
	if err != nil {
		return "", fmt.Errorf("in type %s.%s: %w", xIdent.Name, t.Sel.Name, err)
	}
	if !matched {
		return "", fmt.Errorf("unresolved package identifier %q in type %s.%s", xIdent.Name, xIdent.Name, t.Sel.Name)
	}
	alias, ok := allAliases[impPath]
	if !ok {
		return "", fmt.Errorf("missing import alias for package %q in type %s.%s", impPath, xIdent.Name, t.Sel.Name)
	}
	return alias + "." + t.Sel.Name, nil
}

func renderParenExpr(
	innerExpr ast.Expr,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	inner, err := renderASTExpr(innerExpr, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	return "(" + inner + ")", nil
}

func renderFuncType(
	t *ast.FuncType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	sig, err := renderFuncSignature(t, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	return "func" + sig, nil
}

func renderFuncSignature(
	t *ast.FuncType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	if t.TypeParams != nil && len(t.TypeParams.List) > 0 {
		return "", fmt.Errorf("unsupported generic function signature %s", formatASTFallback(t))
	}
	params, err := renderFieldList(t.Params, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteByte('(')
	sb.WriteString(params)
	sb.WriteByte(')')

	if t.Results != nil && len(t.Results.List) > 0 {
		sb.WriteByte(' ')
		if len(t.Results.List) == 1 && len(t.Results.List[0].Names) == 0 {
			res, resErr := renderFieldType(t.Results.List[0].Type, eventPkgAlias, fileImports, allAliases)
			if resErr != nil {
				return "", resErr
			}
			sb.WriteString(res)
		} else {
			results, resErr := renderFieldList(t.Results, eventPkgAlias, fileImports, allAliases)
			if resErr != nil {
				return "", resErr
			}
			sb.WriteByte('(')
			sb.WriteString(results)
			sb.WriteByte(')')
		}
	}
	return sb.String(), nil
}

func renderFieldList(
	fl *ast.FieldList,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	if fl == nil || len(fl.List) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(fl.List))
	for _, field := range fl.List {
		fieldType, err := renderFieldType(field.Type, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		if len(field.Names) == 0 {
			parts = append(parts, fieldType)
			continue
		}
		names := make([]string, len(field.Names))
		for i, n := range field.Names {
			names[i] = n.Name
		}
		parts = append(parts, strings.Join(names, ", ")+" "+fieldType)
	}
	return strings.Join(parts, ", "), nil
}

func renderFieldType(
	expr ast.Expr,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	if ell, ok := expr.(*ast.Ellipsis); ok {
		elt, err := renderASTExpr(ell.Elt, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		return "..." + elt, nil
	}
	return renderASTExpr(expr, eventPkgAlias, fileImports, allAliases)
}

func renderInterfaceExpr(
	t *ast.InterfaceType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	if t.Methods == nil || len(t.Methods.List) == 0 {
		return "any", nil
	}
	var sb strings.Builder
	sb.WriteString("interface {\n")
	for _, field := range t.Methods.List {
		if len(field.Names) == 0 {
			emb, err := renderASTExpr(field.Type, eventPkgAlias, fileImports, allAliases)
			if err != nil {
				return "", err
			}
			sb.WriteByte('\t')
			sb.WriteString(emb)
			sb.WriteByte('\n')
			continue
		}
		ft, ok := field.Type.(*ast.FuncType)
		if !ok {
			return "", fmt.Errorf("unsupported interface member %s", formatASTFallback(field.Type))
		}
		sig, err := renderFuncSignature(ft, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		for _, n := range field.Names {
			if !n.IsExported() {
				return "", fmt.Errorf("cannot reference interface with unexported method %q from generated code", n.Name)
			}
			sb.WriteByte('\t')
			sb.WriteString(n.Name)
			sb.WriteString(sig)
			sb.WriteByte('\n')
		}
	}
	sb.WriteByte('}')
	return sb.String(), nil
}

func renderWrappedExpr(
	prefix string,
	innerExpr ast.Expr,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	inner, err := renderASTExpr(innerExpr, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	return prefix + inner, nil
}

func renderArrayExpr(
	t *ast.ArrayType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	elt, err := renderASTExpr(t.Elt, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	if t.Len == nil {
		return "[]" + elt, nil
	}
	lenStr, err := renderArrayLenExpr(t.Len, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	return "[" + lenStr + "]" + elt, nil
}

func renderMapExpr(
	t *ast.MapType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	keyStr, err := renderASTExpr(t.Key, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	valStr, err := renderASTExpr(t.Value, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	return "map[" + keyStr + "]" + valStr, nil
}

func renderIndexExpr(
	baseExpr ast.Expr,
	indexExprs []ast.Expr,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	base, err := renderASTExpr(baseExpr, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	indices := make([]string, 0, len(indexExprs))
	for _, idxExpr := range indexExprs {
		idx, idxErr := renderASTExpr(idxExpr, eventPkgAlias, fileImports, allAliases)
		if idxErr != nil {
			return "", idxErr
		}
		indices = append(indices, idx)
	}
	return base + "[" + strings.Join(indices, ", ") + "]", nil
}

func renderChanExpr(
	t *ast.ChanType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	valStr, err := renderASTExpr(t.Value, eventPkgAlias, fileImports, allAliases)
	if err != nil {
		return "", err
	}
	switch t.Dir {
	case ast.SEND:
		return "chan<- " + valStr, nil
	case ast.RECV:
		return "<-chan " + valStr, nil
	default:
		return "chan " + valStr, nil
	}
}

func renderArrayLenExpr(
	expr ast.Expr,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	switch t := expr.(type) {
	case *ast.BasicLit:
		return t.Value, nil
	case *ast.Ident, *ast.SelectorExpr:
		return renderASTExpr(t, eventPkgAlias, fileImports, allAliases)
	case *ast.ParenExpr:
		inner, err := renderArrayLenExpr(t.X, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		return "(" + inner + ")", nil
	case *ast.UnaryExpr:
		operand, err := renderArrayLenExpr(t.X, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		return t.Op.String() + operand, nil
	case *ast.BinaryExpr:
		left, err := renderArrayLenExpr(t.X, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		right, err := renderArrayLenExpr(t.Y, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		return left + " " + t.Op.String() + " " + right, nil
	default:
		return "", fmt.Errorf("unsupported array length expression %s", formatASTFallback(expr))
	}
}

func renderInlineStruct(
	st *ast.StructType,
	eventPkgAlias string,
	fileImports []fileImportInfo,
	allAliases map[string]string,
) (string, error) {
	if st.Fields == nil || len(st.Fields.List) == 0 {
		return "struct{}", nil
	}
	var sb strings.Builder
	sb.WriteString("struct {\n")
	for _, field := range st.Fields.List {
		fieldType, err := renderASTExpr(field.Type, eventPkgAlias, fileImports, allAliases)
		if err != nil {
			return "", err
		}
		names := make([]string, 0, len(field.Names))
		for _, n := range field.Names {
			if !n.IsExported() {
				return "", fmt.Errorf("cannot reference inline struct with unexported field %q from generated code", n.Name)
			}
			names = append(names, n.Name)
		}
		sb.WriteString("\t")
		if len(names) > 0 {
			sb.WriteString(strings.Join(names, ", "))
			sb.WriteString(" ")
		}
		sb.WriteString(fieldType)
		if field.Tag != nil {
			sb.WriteString(" ")
			sb.WriteString(field.Tag.Value)
		}
		sb.WriteString("\n")
	}
	sb.WriteString("}")
	return sb.String(), nil
}

func formatASTFallback(expr ast.Expr) string {
	if expr == nil {
		return "<nil>"
	}
	var buf bytes.Buffer
	fset := token.NewFileSet()
	if err := printer.Fprint(&buf, fset, expr); err != nil {
		return fmt.Sprintf("<%T>", expr)
	}
	return buf.String()
}

func isStdlibImportPath(impPath string) bool {
	first, _, _ := strings.Cut(impPath, "/")
	if strings.Contains(first, ".") {
		return false
	}
	_, ok := stdlibTopLevelPackages[first]
	return ok
}

func extractEmbeddedField(field *ast.Field) (embeddedFieldInfo, bool) {
	rawTag := ""
	if field.Tag != nil {
		rawTag = field.Tag.Value
	}

	expr := field.Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch i := expr.(type) {
	case *ast.IndexExpr:
		expr = i.X
	case *ast.IndexListExpr:
		expr = i.X
	}

	switch t := expr.(type) {
	case *ast.Ident:
		return embeddedFieldInfo{
			astType:    field.Type,
			goName:     t.Name,
			typeName:   t.Name,
			rawTag:     rawTag,
			isExported: ast.IsExported(t.Name),
		}, true
	case *ast.SelectorExpr:
		if xIdent, ok := t.X.(*ast.Ident); ok {
			return embeddedFieldInfo{
				astType:    field.Type,
				goName:     t.Sel.Name,
				pkgLocal:   xIdent.Name,
				typeName:   t.Sel.Name,
				rawTag:     rawTag,
				isExported: ast.IsExported(t.Sel.Name),
			}, true
		}
	}
	return embeddedFieldInfo{}, false
}

type parsedJSONTag struct {
	name     string
	wireKey  string
	optional bool
	ignored  bool
	hasJSON  bool
}

func parseFieldJSONTag(tagLiteral string) (parsedJSONTag, error) {
	unquoted, err := strconv.Unquote(tagLiteral)
	if err != nil {
		return parsedJSONTag{}, fmt.Errorf("invalid struct tag literal %q: %w", tagLiteral, err)
	}
	jsonVal, hasJSON := reflect.StructTag(unquoted).Lookup("json")
	if !hasJSON {
		return parsedJSONTag{}, nil
	}
	if jsonVal == "-" {
		return parsedJSONTag{
			name:    "-",
			ignored: true,
			hasJSON: true,
		}, nil
	}
	key, opts, hasOpts := strings.Cut(jsonVal, ",")
	optional := hasOpts && slices.Contains(strings.Split(opts, ","), "omitempty")
	return parsedJSONTag{
		name:     key,
		wireKey:  key,
		optional: optional,
		hasJSON:  true,
	}, nil
}

func isCustomizedEvent(plan *customPlan, eventName string, version int) bool {
	if plan == nil {
		return false
	}
	return len(plan.byEvent[eventKey{name: eventName, version: version}]) > 0
}

func (g *Generator) generateCustomImports(plan *customPlan) string {
	var sb strings.Builder

	stdlibSet := map[string]string{
		"bytes":         "",
		"context":       "",
		"encoding/json": "",
		"fmt":           "",
		"reflect":       "",
		"strings":       "",
		"time":          "",
		"uuid":          "",
	}
	thirdParty := make([]string, 0)
	local := make([]string, 0)

	for _, impPath := range plan.genExtraPaths {
		if isStdlibImportPath(impPath) {
			alias := plan.allAliases[impPath]
			if alias == path.Base(impPath) {
				stdlibSet[impPath] = ""
			} else {
				stdlibSet[impPath] = alias
			}
			continue
		}
		if strings.HasPrefix(impPath, "eventsalsa.dev/") {
			local = append(local, impPath)
			continue
		}
		thirdParty = append(thirdParty, impPath)
	}

	stdlibPaths := make([]string, 0, len(stdlibSet))
	for p := range stdlibSet {
		stdlibPaths = append(stdlibPaths, p)
	}
	sort.Strings(stdlibPaths)
	sort.Strings(thirdParty)
	sort.Strings(local)

	sb.WriteString("import (\n")
	for _, p := range stdlibPaths {
		if alias := stdlibSet[p]; alias != "" {
			fmt.Fprintf(&sb, "\t%s %q\n", alias, p)
		} else {
			fmt.Fprintf(&sb, "\t%q\n", p)
		}
	}

	if len(thirdParty) > 0 {
		sb.WriteString("\n")
		for _, p := range thirdParty {
			fmt.Fprintf(&sb, "\t%s %q\n", plan.allAliases[p], p)
		}
	}

	sb.WriteString("\n\t\"eventsalsa.dev/store\"\n")
	for _, p := range local {
		fmt.Fprintf(&sb, "\t%s %q\n", plan.allAliases[p], p)
	}
	if len(plan.eventPaths) > 0 {
		sb.WriteString("\n")
		for _, p := range plan.eventPaths {
			fmt.Fprintf(&sb, "\t%s %q\n", plan.eventAliases[p], p)
		}
	}
	sb.WriteString(")")

	return sb.String()
}

func (g *Generator) generateCustomCode(plan *customPlan, up *upcastPlan) (string, error) {
	var sb strings.Builder

	sb.WriteString(`// FieldCodec encodes and decodes a single customized domain event field.
type FieldCodec[D any, E any, V any] struct {
	Encode func(ctx context.Context, dep D, streamType, streamID string, ev E, val V) (json.RawMessage, error)
	Decode func(ctx context.Context, dep D, pe store.PersistedEvent, raw json.RawMessage) (V, error)
}

// CustomCodecs holds field codecs for every customized event field.
type CustomCodecs[D any] struct {
`)

	for i := range plan.matched {
		m := plan.matched[i]
		evAlias, err := eventPkgAlias(m.event, plan.eventAliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\t%s FieldCodec[D, %s.%s, %s]\n",
			m.codecName, evAlias, m.event.Name, m.fieldType)
	}
	sb.WriteString("}\n\n")

	// Validate method on CustomCodecs
	sb.WriteString(`// Validate verifies that all required custom field Encode and Decode callbacks are non-nil.
//
//nolint:gocritic // hugeParam: matches value construction ergonomics
func (c CustomCodecs[D]) Validate() error {
`)
	for i := range plan.matched {
		m := plan.matched[i]
		fmt.Fprintf(&sb, "\tif c.%s.Encode == nil {\n", m.codecName)
		fmt.Fprintf(&sb, "\t\treturn fmt.Errorf(\"custom codec %s: Encode callback must not be nil\")\n", m.codecName)
		sb.WriteString("\t}\n")
		fmt.Fprintf(&sb, "\tif c.%s.Decode == nil {\n", m.codecName)
		fmt.Fprintf(&sb, "\t\treturn fmt.Errorf(\"custom codec %s: Decode callback must not be nil\")\n", m.codecName)
		sb.WriteString("\t}\n")
	}
	sb.WriteString("\treturn nil\n}\n\n")

	// Codec and NewCodec
	if up != nil {
		upcastersCode, err := up.generateUpcastersType(plan.eventAliases)
		if err != nil {
			return "", err
		}
		sb.WriteString(upcastersCode)
		sb.WriteString("\n\n")
		sb.WriteString(`// Codec encodes and decodes domain events with configured custom field codecs and upcasters.
type Codec[D any] struct {
	custom    CustomCodecs[D]
	upcasters Upcasters
}

// NewCodec validates custom and upcasters and returns a configured Codec.
//
//nolint:gocritic // hugeParam: matches value construction ergonomics
func NewCodec[D any](custom CustomCodecs[D], upcasters Upcasters) (*Codec[D], error) {
	if err := custom.Validate(); err != nil {
		return nil, err
	}
	if err := upcasters.Validate(); err != nil {
		return nil, err
	}
	return &Codec[D]{custom: custom, upcasters: upcasters}, nil
}

`)
	} else {
		sb.WriteString(`// Codec encodes and decodes domain events with configured custom field codecs.
type Codec[D any] struct {
	custom CustomCodecs[D]
}

// NewCodec validates custom and returns a configured Codec.
//
//nolint:gocritic // hugeParam: matches value construction ergonomics
func NewCodec[D any](custom CustomCodecs[D]) (*Codec[D], error) {
	if err := custom.Validate(); err != nil {
		return nil, err
	}
	return &Codec[D]{custom: custom}, nil
}

`)
	}

	// Wire structs and encode/decode helpers per customized event
	for i := range g.events {
		ev := &g.events[i]
		ek := eventKey{name: ev.Name, version: ev.Version}
		if len(plan.byEvent[ek]) == 0 {
			continue
		}
		wireCode, err := g.generateWireStructAndHelpers(ev, plan)
		if err != nil {
			return "", err
		}
		sb.WriteString(wireCode)
		sb.WriteString("\n\n")
	}

	// (*Codec[D]).Encode
	encodeCode, err := g.generateCodecEncode(plan)
	if err != nil {
		return "", err
	}
	sb.WriteString(encodeCode)
	sb.WriteString("\n\n")

	// (*Codec[D]).Decode
	decodeCode, err := g.generateCodecDecode(plan, up)
	if err != nil {
		return "", err
	}
	sb.WriteString(decodeCode)
	sb.WriteString("\n\n")

	// DecodeAs
	sb.WriteString(`// DecodeAs decodes a persisted event into a concrete or interface domain event type T.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func DecodeAs[T any, D any](ctx context.Context, c *Codec[D], dep D, pe store.PersistedEvent) (T, error) {
	var zero T
	if c == nil {
		return zero, fmt.Errorf("codec must not be nil")
	}

	domainEvent, err := c.Decode(ctx, dep, pe)
	if err != nil {
		return zero, err
	}

	typedEvent, ok := domainEvent.(T)
	if !ok {
		return zero, fmt.Errorf(
			"event %s v%d has type %T, want %s",
			pe.EventType, pe.EventVersion, domainEvent, reflect.TypeFor[T](),
		)
	}

	return typedEvent, nil
}

`)

	// hasCustomFields helper for fail-closed legacy functions
	sb.WriteString(g.generateHasCustomFields(plan))

	return sb.String(), nil
}

func (g *Generator) generateWireStructAndHelpers(ev *EventInfo, plan *customPlan) (string, error) {
	var sb strings.Builder
	ek := eventKey{name: ev.Name, version: ev.Version}
	customMap := plan.byEvent[ek]
	evAlias, err := eventPkgAlias(ev, plan.eventAliases)
	if err != nil {
		return "", err
	}
	wireName := fmt.Sprintf("wire%sV%d", ev.Name, ev.Version)

	fmt.Fprintf(&sb, "type %s struct {\n", wireName)
	for _, emb := range ev.embedded {
		embType := plan.embeddedTypes[typeRenderKey{eventName: ev.Name, version: ev.Version, fieldName: emb.goName}]
		if emb.rawTag != "" {
			fmt.Fprintf(&sb, "\t%s %s\n", embType, emb.rawTag)
		} else {
			fmt.Fprintf(&sb, "\t%s\n", embType)
		}
	}
	for i := range ev.Fields {
		f := &ev.Fields[i]
		if m, isCustom := customMap[f.Name]; isCustom {
			fmt.Fprintf(&sb, "\t%s json.RawMessage %s\n", f.Name, formatCustomWireTag(m.wireKey))
		} else {
			fType := plan.renderedTypes[typeRenderKey{eventName: ev.Name, version: ev.Version, fieldName: f.Name}]
			if tag := formatNormalFieldTag(f); tag != "" {
				fmt.Fprintf(&sb, "\t%s %s %s\n", f.Name, fType, tag)
			} else {
				fmt.Fprintf(&sb, "\t%s %s\n", f.Name, fType)
			}
		}
	}
	sb.WriteString("}\n\n")

	// encode helper
	fmt.Fprintf(&sb, "func (c *Codec[D]) encode%sV%d(ctx context.Context, dep D, streamType, streamID string, ev %s.%s) ([]byte, error) {\n",
		ev.Name, ev.Version, evAlias, ev.Name)
	fmt.Fprintf(&sb, "\tvar wire %s\n", wireName)
	for _, emb := range ev.embedded {
		fmt.Fprintf(&sb, "\twire.%s = ev.%s\n", emb.goName, emb.goName)
	}
	for i := range ev.Fields {
		f := &ev.Fields[i]
		if m, isCustom := customMap[f.Name]; isCustom {
			fmt.Fprintf(&sb, "\tif c.custom.%s.Encode == nil {\n", m.codecName)
			fmt.Fprintf(&sb, "\t\treturn nil, fmt.Errorf(\"custom codec %s: Encode callback must not be nil\")\n", m.codecName)
			sb.WriteString("\t}\n")
			fmt.Fprintf(&sb, "\traw%s, err := c.custom.%s.Encode(ctx, dep, streamType, streamID, ev, ev.%s)\n",
				f.Name, m.codecName, f.Name)
			sb.WriteString("\tif err != nil {\n")
			fmt.Fprintf(&sb, "\t\treturn nil, fmt.Errorf(\"encode custom field %s: %%w\", err)\n", f.Name)
			sb.WriteString("\t}\n")
			fmt.Fprintf(&sb, "\twire.%s = raw%s\n", f.Name, f.Name)
		} else {
			fmt.Fprintf(&sb, "\twire.%s = ev.%s\n", f.Name, f.Name)
		}
	}
	sb.WriteString("\treturn json.Marshal(wire)\n}\n\n")

	// decode helper
	fmt.Fprintf(&sb, "//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract\n")
	fmt.Fprintf(&sb, "func (c *Codec[D]) decode%sV%d(ctx context.Context, dep D, pe store.PersistedEvent) (%s.%s, error) {\n",
		ev.Name, ev.Version, evAlias, ev.Name)
	fmt.Fprintf(&sb, "\tvar wire %s\n", wireName)
	sb.WriteString("\tif err := json.Unmarshal(pe.Payload, &wire); err != nil {\n")
	fmt.Fprintf(&sb, "\t\treturn %s.%s{}, err\n", evAlias, ev.Name)
	sb.WriteString("\t}\n")
	fmt.Fprintf(&sb, "\tvar ev %s.%s\n", evAlias, ev.Name)
	for _, emb := range ev.embedded {
		fmt.Fprintf(&sb, "\tev.%s = wire.%s\n", emb.goName, emb.goName)
	}
	for i := range ev.Fields {
		f := &ev.Fields[i]
		if m, isCustom := customMap[f.Name]; isCustom {
			fmt.Fprintf(&sb, "\tif c.custom.%s.Decode == nil {\n", m.codecName)
			fmt.Fprintf(&sb, "\t\treturn %s.%s{}, fmt.Errorf(\"custom codec %s: Decode callback must not be nil\")\n",
				evAlias, ev.Name, m.codecName)
			sb.WriteString("\t}\n")
			fmt.Fprintf(&sb, "\tval%s, err := c.custom.%s.Decode(ctx, dep, pe, wire.%s)\n",
				f.Name, m.codecName, f.Name)
			sb.WriteString("\tif err != nil {\n")
			fmt.Fprintf(&sb, "\t\treturn %s.%s{}, fmt.Errorf(\"decode custom field %s: %%w\", err)\n",
				evAlias, ev.Name, f.Name)
			sb.WriteString("\t}\n")
			fmt.Fprintf(&sb, "\tev.%s = val%s\n", f.Name, f.Name)
		} else {
			fmt.Fprintf(&sb, "\tev.%s = wire.%s\n", f.Name, f.Name)
		}
	}
	sb.WriteString("\treturn ev, nil\n}")

	return sb.String(), nil
}

func (g *Generator) generateCodecEncode(plan *customPlan) (string, error) {
	var sb strings.Builder
	sb.WriteString(`// Encode converts a domain event into a store.Event using custom field codecs when configured.
func (c *Codec[D]) Encode(ctx context.Context, dep D, streamType, streamID string, event any, opts ...Option) (store.Event, error) {
	if c == nil {
		return store.Event{}, fmt.Errorf("codec must not be nil")
	}
	if rv := reflect.ValueOf(event); !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return store.Event{}, fmt.Errorf("%w: cannot marshal nil event %T", store.ErrUnknownEvent, event)
	}

	options := &eventOptions{}
	for _, opt := range opts {
		opt(options)
	}
	if options.err != nil {
		return store.Event{}, options.err
	}

	metadata := []byte("{}")
	if len(options.metadata) > 0 {
		metadata = bytes.Clone(options.metadata)
	}

	var (
		eventType string
		version   int
		payload   []byte
		err       error
	)

	switch ev := event.(type) {
`)

	for i := range g.events {
		ev := &g.events[i]
		alias, err := eventPkgAlias(ev, plan.eventAliases)
		if err != nil {
			return "", err
		}
		isCustom := isCustomizedEvent(plan, ev.Name, ev.Version)

		fmt.Fprintf(&sb, "\tcase %s.%s:\n", alias, ev.Name)
		fmt.Fprintf(&sb, "\t\teventType = %q\n", ev.Name)
		fmt.Fprintf(&sb, "\t\tversion = %d\n", ev.Version)
		if isCustom {
			fmt.Fprintf(&sb, "\t\tpayload, err = c.encode%sV%d(ctx, dep, streamType, streamID, ev)\n", ev.Name, ev.Version)
		} else {
			sb.WriteString("\t\tpayload, err = json.Marshal(ev)\n")
		}

		fmt.Fprintf(&sb, "\tcase *%s.%s:\n", alias, ev.Name)
		fmt.Fprintf(&sb, "\t\teventType = %q\n", ev.Name)
		fmt.Fprintf(&sb, "\t\tversion = %d\n", ev.Version)
		if isCustom {
			fmt.Fprintf(&sb, "\t\tpayload, err = c.encode%sV%d(ctx, dep, streamType, streamID, *ev)\n", ev.Name, ev.Version)
		} else {
			sb.WriteString("\t\tpayload, err = json.Marshal(ev)\n")
		}
	}

	sb.WriteString(`	default:
		return store.Event{}, fmt.Errorf("%w: unknown event type %T", store.ErrUnknownEvent, event)
	}
	if err != nil {
		return store.Event{}, fmt.Errorf("failed to encode event %s v%d: %w", eventType, version, err)
	}

	return store.Event{
		StreamType:   streamType,
		StreamID:     streamID,
		EventType:    eventType,
		EventVersion: version,
		EventID:      uuid.New(),
		Payload:      payload,
		Metadata:     metadata,
		CausationID:  options.causationID,
		TraceID:      options.traceID,
		CreatedAt:    time.Now(),
	}, nil
}`)

	return sb.String(), nil
}

func (g *Generator) generateCodecDecode(plan *customPlan, up *upcastPlan) (string, error) {
	var sb strings.Builder
	sb.WriteString(`// Decode converts a persisted event back into a domain event using custom field codecs when configured.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func (c *Codec[D]) Decode(ctx context.Context, dep D, pe store.PersistedEvent) (any, error) {
	if c == nil {
		return nil, fmt.Errorf("codec must not be nil")
	}

	switch pe.EventType {
`)

	eventsByType := groupSortedEvents(g.events)
	eventTypes := sortedEventTypeNames(eventsByType)

	for _, eventType := range eventTypes {
		versions := eventsByType[eventType]
		fmt.Fprintf(&sb, "\tcase %q:\n", eventType)
		sb.WriteString("\t\tswitch pe.EventVersion {\n")

		for i := range versions {
			ev := &versions[i]
			alias, err := eventPkgAlias(ev, plan.eventAliases)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&sb, "\t\tcase %d:\n", ev.Version)
			if isCustomizedEvent(plan, ev.Name, ev.Version) {
				fmt.Fprintf(&sb, "\t\t\te, err := c.decode%sV%d(ctx, dep, pe)\n", ev.Name, ev.Version)
				sb.WriteString("\t\t\tif err != nil {\n")
				fmt.Fprintf(&sb, "\t\t\t\treturn nil, fmt.Errorf(\"failed to decode %s v%d: %%w\", err)\n", ev.Name, ev.Version)
				sb.WriteString("\t\t\t}\n")
				writeUpcastChain(&sb, up, "c.upcasters", ev)
			} else {
				fmt.Fprintf(&sb, "\t\t\tvar e %s.%s\n", alias, ev.Name)
				sb.WriteString("\t\t\tif err := json.Unmarshal(pe.Payload, &e); err != nil {\n")
				fmt.Fprintf(&sb, "\t\t\t\treturn nil, fmt.Errorf(\"failed to unmarshal %s v%d: %%w\", err)\n", ev.Name, ev.Version)
				sb.WriteString("\t\t\t}\n")
				writeUpcastChain(&sb, up, "c.upcasters", ev)
			}
		}

		sb.WriteString("\t\tdefault:\n")
		fmt.Fprintf(&sb, "\t\t\treturn nil, fmt.Errorf(\"%%w: unknown version %%d for event type %s\", store.ErrUnknownEvent, pe.EventVersion)\n",
			eventType)
		sb.WriteString("\t\t}\n")
	}

	sb.WriteString(`	default:
		return nil, fmt.Errorf("%w: unknown event type %s", store.ErrUnknownEvent, pe.EventType)
	}
}`)

	return sb.String(), nil
}

func (g *Generator) generateHasCustomFields(plan *customPlan) string {
	var sb strings.Builder
	sb.WriteString(`func hasCustomFields(eventType string, version int) bool {
	switch eventType {
`)
	eventsByType := groupSortedEvents(g.events)
	for _, eventType := range sortedEventTypeNames(eventsByType) {
		var customVersions []int
		for i := range eventsByType[eventType] {
			ev := &eventsByType[eventType][i]
			if isCustomizedEvent(plan, ev.Name, ev.Version) {
				customVersions = append(customVersions, ev.Version)
			}
		}
		if len(customVersions) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "\tcase %q:\n", eventType)
		sb.WriteString("\t\tswitch version {\n")
		sb.WriteString("\t\tcase ")
		for idx, v := range customVersions {
			if idx > 0 {
				sb.WriteString(", ")
			}
			fmt.Fprintf(&sb, "%d", v)
		}
		sb.WriteString(":\n\t\t\treturn true\n")
		sb.WriteString("\t\tdefault:\n\t\t\treturn false\n\t\t}\n")
	}
	sb.WriteString(`	default:
		return false
	}
}`)
	return sb.String()
}

func groupSortedEvents(events []EventInfo) map[string][]EventInfo {
	eventsByType := make(map[string][]EventInfo)
	for i := range events {
		ev := events[i]
		eventsByType[ev.Name] = append(eventsByType[ev.Name], ev)
	}
	for k := range eventsByType {
		versions := eventsByType[k]
		sort.Slice(versions, func(i, j int) bool {
			return versions[i].Version < versions[j].Version
		})
	}
	return eventsByType
}

func sortedEventTypeNames(eventsByType map[string][]EventInfo) []string {
	names := make([]string, 0, len(eventsByType))
	for name := range eventsByType {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (g *Generator) generateCustomTestCode(plan *customPlan, up *upcastPlan) (string, error) {
	var sb strings.Builder

	fmt.Fprintf(&sb, `// Code generated by eventmap-gen. DO NOT EDIT.

package %s

`, g.config.PackageName)

	sb.WriteString(g.generateCustomTestImports(plan))
	sb.WriteString("\n\n")

	uncustomized, customized := splitCustomEvents(g.events, plan)

	var legacyReadable []EventInfo
	for i := range uncustomized {
		ev := uncustomized[i]
		if !isUpcastSource(up, ev.Name, ev.Version) {
			legacyReadable = append(legacyReadable, ev)
		}
	}

	sections := []func() (string, error){
		func() (string, error) { return g.generateTestEventTypeOfWithAliases(plan.eventAliases) },
	}
	if len(uncustomized) > 0 {
		first := &uncustomized[0]
		sections = append(sections,
			func() (string, error) { return generateTestMarshalEventFor(first, plan.eventAliases) },
			func() (string, error) { return generateTestToESEventsFor(first, plan.eventAliases) },
		)
	}
	if len(legacyReadable) > 0 {
		first := &legacyReadable[0]
		sections = append(sections,
			func() (string, error) { return generateTestFromESEventsFor(first, plan.eventAliases) },
			func() (string, error) { return generateTestFromESEventAsFor(first, plan.eventAliases) },
		)
	}
	if len(uncustomized) > 0 {
		first := &uncustomized[0]
		sections = append(sections,
			func() (string, error) { return generateTestOptionsFor(first, plan.eventAliases) },
		)
	}
	if len(legacyReadable) > 0 {
		first := &legacyReadable[0]
		sections = append(sections,
			func() (string, error) { return generateTestTypeHelpersFor(first, plan.eventAliases) },
		)
	}
	sections = append(sections,
		func() (string, error) { return g.generateTestLegacyFailClosed(customized, plan.eventAliases) },
		func() (string, error) { return g.generateTestCodec(plan, up, uncustomized, customized) },
		g.generateTestErrorCases,
	)

	if err := writeSections(&sb, sections...); err != nil {
		return "", err
	}

	return sb.String(), nil
}

func (g *Generator) generateCustomTestImports(plan *customPlan) string {
	var sb strings.Builder

	stdlibSet := map[string]string{
		"context":       "",
		"encoding/json": "",
		"reflect":       "",
		"testing":       "",
		"time":          "",
		"uuid":          "",
	}
	thirdParty := make([]string, 0)
	local := make([]string, 0)

	for _, impPath := range plan.testExtraPaths {
		if isStdlibImportPath(impPath) {
			alias := plan.allAliases[impPath]
			if alias == path.Base(impPath) {
				stdlibSet[impPath] = ""
			} else {
				stdlibSet[impPath] = alias
			}
			continue
		}
		if strings.HasPrefix(impPath, "eventsalsa.dev/") {
			local = append(local, impPath)
			continue
		}
		thirdParty = append(thirdParty, impPath)
	}

	stdlibPaths := make([]string, 0, len(stdlibSet))
	for p := range stdlibSet {
		stdlibPaths = append(stdlibPaths, p)
	}
	sort.Strings(stdlibPaths)
	sort.Strings(thirdParty)
	sort.Strings(local)

	sb.WriteString("import (\n")
	for _, p := range stdlibPaths {
		if alias := stdlibSet[p]; alias != "" {
			fmt.Fprintf(&sb, "\t%s %q\n", alias, p)
		} else {
			fmt.Fprintf(&sb, "\t%q\n", p)
		}
	}
	if len(thirdParty) > 0 {
		sb.WriteString("\n")
		for _, p := range thirdParty {
			fmt.Fprintf(&sb, "\t%s %q\n", plan.allAliases[p], p)
		}
	}
	sb.WriteString("\n\t\"eventsalsa.dev/store\"\n")
	for _, p := range local {
		fmt.Fprintf(&sb, "\t%s %q\n", plan.allAliases[p], p)
	}
	if len(plan.eventPaths) > 0 {
		sb.WriteString("\n")
		for _, p := range plan.eventPaths {
			fmt.Fprintf(&sb, "\t%s %q\n", plan.eventAliases[p], p)
		}
	}
	sb.WriteString(")")

	return sb.String()
}

func splitCustomEvents(events []EventInfo, plan *customPlan) (uncustomized, customized []EventInfo) {
	for i := range events {
		ev := events[i]
		if isCustomizedEvent(plan, ev.Name, ev.Version) {
			customized = append(customized, ev)
		} else {
			uncustomized = append(uncustomized, ev)
		}
	}
	return uncustomized, customized
}

func (g *Generator) generateTestLegacyFailClosed(customized []EventInfo, aliases map[string]string) (string, error) {
	var sb strings.Builder
	sb.WriteString(`// TestLegacyHelpersFailClosedOnCustomEvents verifies legacy helpers fail closed for customized events.
func TestLegacyHelpersFailClosedOnCustomEvents(t *testing.T) {
`)
	for i := range customized {
		ev := &customized[i]
		alias, err := eventPkgAlias(ev, aliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\tt.Run(%q, func(t *testing.T) {\n", fmt.Sprintf("%sV%d", ev.Name, ev.Version))
		fmt.Fprintf(&sb, "\t\tdEv := %s.%s{}\n", alias, ev.Name)
		sb.WriteString("\t\tif _, _, _, err := MarshalEvent(dEv); err == nil {\n")
		sb.WriteString("\t\t\tt.Error(\"MarshalEvent expected error for customized event\")\n")
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tif _, err := ToESEvents(\"TestStream\", \"id-1\", []%s.%s{dEv}); err == nil {\n", alias, ev.Name)
		sb.WriteString("\t\t\tt.Error(\"ToESEvents expected error for customized event\")\n")
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tif _, err := To%sV%d(\"TestStream\", \"id-1\", dEv); err == nil {\n", ev.Name, ev.Version)
		fmt.Fprintf(&sb, "\t\t\tt.Error(\"To%sV%d expected error for customized event\")\n", ev.Name, ev.Version)
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t\tpe := store.PersistedEvent{\n")
		sb.WriteString("\t\t\tCreatedAt:      time.Now(),\n")
		sb.WriteString("\t\t\tStreamType:     \"TestStream\",\n")
		fmt.Fprintf(&sb, "\t\t\tEventType:      %q,\n", ev.Name)
		sb.WriteString("\t\t\tStreamID:       uuid.New().String(),\n")
		sb.WriteString("\t\t\tPayload:        []byte(\"{}\"),\n")
		sb.WriteString("\t\t\tMetadata:       []byte(\"{}\"),\n")
		sb.WriteString("\t\t\tGlobalPosition: 1,\n")
		sb.WriteString("\t\t\tStreamVersion:  1,\n")
		fmt.Fprintf(&sb, "\t\t\tEventVersion:   %d,\n", ev.Version)
		sb.WriteString("\t\t\tEventID:        uuid.New(),\n")
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t\tif _, err := FromESEvent(pe); err == nil {\n")
		sb.WriteString("\t\t\tt.Error(\"FromESEvent expected error for customized event\")\n")
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t\tif _, err := FromESEvents[any]([]store.PersistedEvent{pe}); err == nil {\n")
		sb.WriteString("\t\t\tt.Error(\"FromESEvents expected error for customized event\")\n")
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tif _, err := FromESEventAs[%s.%s](pe); err == nil {\n", alias, ev.Name)
		sb.WriteString("\t\t\tt.Error(\"FromESEventAs expected error for customized event\")\n")
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tif _, err := From%sV%d(pe); err == nil {\n", ev.Name, ev.Version)
		fmt.Fprintf(&sb, "\t\t\tt.Error(\"From%sV%d expected error for customized event\")\n", ev.Name, ev.Version)
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t})\n")
	}
	sb.WriteString("}")
	return sb.String(), nil
}

func (g *Generator) generateTestCodec(plan *customPlan, up *upcastPlan, uncustomized, customized []EventInfo) (string, error) {
	var sb strings.Builder
	sb.WriteString("// TestCodec tests NewCodec validation and pass-through Encode/Decode/DecodeAs behavior.\n")
	sb.WriteString("func TestCodec(t *testing.T) {\n")
	if up != nil {
		sb.WriteString("\tif _, err := NewCodec(CustomCodecs[struct{}]{}, Upcasters{}); err == nil {\n")
		sb.WriteString("\t\tt.Fatal(\"NewCodec expected error when field codec or upcast callbacks are nil\")\n")
		sb.WriteString("\t}\n\n")
	} else {
		sb.WriteString("\tif _, err := NewCodec(CustomCodecs[struct{}]{}); err == nil {\n")
		sb.WriteString("\t\tt.Fatal(\"NewCodec expected error when field codec callbacks are nil\")\n")
		sb.WriteString("\t}\n\n")
	}
	sb.WriteString("\tcustom := CustomCodecs[struct{}]{\n")

	for i := range plan.matched {
		m := plan.matched[i]
		evAlias, err := eventPkgAlias(m.event, plan.eventAliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\t\t%s: FieldCodec[struct{}, %s.%s, %s]{\n",
			m.codecName, evAlias, m.event.Name, m.fieldType)
		fmt.Fprintf(&sb, "\t\t\tEncode: func(_ context.Context, _ struct{}, _, _ string, _ %s.%s, val %s) (json.RawMessage, error) {\n",
			evAlias, m.event.Name, m.fieldType)
		sb.WriteString("\t\t\t\treturn json.Marshal(val)\n")
		sb.WriteString("\t\t\t},\n")
		fmt.Fprintf(&sb, "\t\t\tDecode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (%s, error) {\n",
			m.fieldType)
		fmt.Fprintf(&sb, "\t\t\t\tvar val %s\n", m.fieldType)
		sb.WriteString("\t\t\t\tif err := json.Unmarshal(raw, &val); err != nil {\n")
		sb.WriteString("\t\t\t\t\treturn val, err\n")
		sb.WriteString("\t\t\t\t}\n")
		sb.WriteString("\t\t\t\treturn val, nil\n")
		sb.WriteString("\t\t\t},\n")
		sb.WriteString("\t\t},\n")
	}

	sb.WriteString("\t}\n\n")
	if up != nil {
		sb.WriteString("\tupcasters := Upcasters{\n")
		for _, step := range up.steps {
			fromAlias, err := eventPkgAlias(step.fromEvent, plan.eventAliases)
			if err != nil {
				return "", err
			}
			toAlias, err := eventPkgAlias(step.toEvent, plan.eventAliases)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&sb, "\t\t%s: func(_ %s.%s) (%s.%s, error) { return %s.%s{}, nil },\n",
				step.fieldName, fromAlias, step.fromEvent.Name, toAlias, step.toEvent.Name, toAlias, step.toEvent.Name)
		}
		sb.WriteString("\t}\n\n")
		sb.WriteString("\tcodec, err := NewCodec(custom, upcasters)\n")
	} else {
		sb.WriteString("\tcodec, err := NewCodec(custom)\n")
	}
	sb.WriteString(`	if err != nil {
		t.Fatalf("NewCodec() failed: %v", err)
	}

	ctx := context.Background()
	streamType := "TestStream"
`)

	allTestEvents := make([]EventInfo, 0, len(customized)+len(uncustomized))
	allTestEvents = append(allTestEvents, customized...)
	allTestEvents = append(allTestEvents, uncustomized...)

	for i := range allTestEvents {
		ev := &allTestEvents[i]
		alias, err := eventPkgAlias(ev, plan.eventAliases)
		if err != nil {
			return "", err
		}
		term := ev
		if up != nil {
			term = up.terminalEvent(ev)
		}
		termAlias, err := eventPkgAlias(term, plan.eventAliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\tt.Run(%q, func(t *testing.T) {\n", fmt.Sprintf("%sV%d", ev.Name, ev.Version))
		fmt.Fprintf(&sb, "\t\tdEv := %s.%s{}\n", alias, ev.Name)
		sb.WriteString("\t\tesEv, encErr := codec.Encode(ctx, struct{}{}, streamType, uuid.New().String(), dEv, WithCausationID(\"c-1\"), WithTraceID(\"t-1\"))\n")
		sb.WriteString("\t\tif encErr != nil {\n")
		sb.WriteString("\t\t\tt.Fatalf(\"codec.Encode() failed: %v\", encErr)\n")
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t\tpe := store.PersistedEvent{\n")
		sb.WriteString("\t\t\tCreatedAt:      esEv.CreatedAt,\n")
		sb.WriteString("\t\t\tStreamType:     esEv.StreamType,\n")
		sb.WriteString("\t\t\tEventType:      esEv.EventType,\n")
		sb.WriteString("\t\t\tStreamID:       esEv.StreamID,\n")
		sb.WriteString("\t\t\tCausationID:    esEv.CausationID,\n")
		sb.WriteString("\t\t\tMetadata:       esEv.Metadata,\n")
		sb.WriteString("\t\t\tPayload:        esEv.Payload,\n")
		sb.WriteString("\t\t\tTraceID:        esEv.TraceID,\n")
		sb.WriteString("\t\t\tGlobalPosition: 1,\n")
		sb.WriteString("\t\t\tStreamVersion:  1,\n")
		sb.WriteString("\t\t\tEventVersion:   esEv.EventVersion,\n")
		sb.WriteString("\t\t\tEventID:        esEv.EventID,\n")
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tdecoded, decErr := DecodeAs[%s.%s](ctx, codec, struct{}{}, pe)\n", termAlias, term.Name)
		sb.WriteString("\t\tif decErr != nil {\n")
		sb.WriteString("\t\t\tt.Fatalf(\"DecodeAs() failed: %v\", decErr)\n")
		sb.WriteString("\t\t}\n")
		if up != nil && term != ev {
			fmt.Fprintf(&sb, "\t\twant := %s.%s{}\n", termAlias, term.Name)
			sb.WriteString("\t\tif !reflect.DeepEqual(decoded, want) {\n")
			sb.WriteString("\t\t\tt.Fatalf(\"DecodeAs() = %#v, want %#v\", decoded, want)\n")
			sb.WriteString("\t\t}\n")
		} else {
			sb.WriteString("\t\tif !reflect.DeepEqual(decoded, dEv) {\n")
			sb.WriteString("\t\t\tt.Fatalf(\"DecodeAs() = %#v, want %#v\", decoded, dEv)\n")
			sb.WriteString("\t\t}\n")
		}
		sb.WriteString("\t})\n")
	}

	sb.WriteString("}")
	return sb.String(), nil
}
