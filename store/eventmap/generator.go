package eventmap

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	versionDirRegexp = regexp.MustCompile(`^v(\d+)$`)
	jsonTagRegexp    = regexp.MustCompile(`json:"([^"]+)"`)
)

// EventInfo represents a discovered domain event struct.
type EventInfo struct {
	Name        string
	PackageName string
	ImportAlias string
	ImportPath  string
	Fields      []FieldInfo
	embedded    []embeddedFieldInfo
	fileImports []fileImportInfo
	Version     int
}

// FieldInfo represents a struct field.
type FieldInfo struct {
	astType     ast.Expr
	Name        string
	Type        string
	JSONTag     string
	rawTag      string
	jsonWireKey string
	Optional    bool
	jsonIgnored bool
}

// Config configures the code generation.
type Config struct {
	InputDir     string            // Directory containing domain events
	OutputDir    string            // Directory where generated code will be written
	OutputFile   string            // Name of the generated file (default: event_mapping.gen.go)
	PackageName  string            // Package name for generated code
	ModulePath   string            // Go module path for generating import paths
	CustomFields []CustomFieldSpec // Optional fields encoded/decoded via FieldCodec
	Upcasts      []UpcastSpec      // Optional declarative vM -> vN upcast hooks
}

// DefaultConfig returns default configuration.
func DefaultConfig() Config {
	return Config{
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
	}
}

// Generator generates event mapping code.
type Generator struct {
	structsByPkg map[string]map[string]discoveredStruct
	events       []EventInfo
	config       Config
}

// NewGenerator creates a new generator with the given configuration.
func NewGenerator(config *Config) *Generator {
	return &Generator{
		config:       *config,
		events:       make([]EventInfo, 0),
		structsByPkg: make(map[string]map[string]discoveredStruct),
	}
}

// Discover walks the input directory and discovers all domain event structs.
func (g *Generator) Discover() error {
	if err := filepath.WalkDir(g.config.InputDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Skip non-Go files
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		return g.discoverFile(path)
	}); err != nil {
		return err
	}

	return g.validateUniqueEvents()
}

func (g *Generator) discoverFile(filePath string) error {
	version, err := g.extractVersion(filePath)
	if err != nil {
		return err
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("failed to parse %s: %w", filePath, err)
	}

	packageName := file.Name.Name
	importPath, err := g.buildImportPath(filePath)
	if err != nil {
		return err
	}
	fileImports, err := extractFileImports(file)
	if err != nil {
		return fmt.Errorf("failed to extract imports from %s: %w", filePath, err)
	}

	if g.structsByPkg == nil {
		g.structsByPkg = make(map[string]map[string]discoveredStruct)
	}
	if g.structsByPkg[importPath] == nil {
		g.structsByPkg[importPath] = make(map[string]discoveredStruct)
	}

	return g.discoverFileStructs(file, filePath, packageName, importPath, version, fileImports)
}

func (g *Generator) discoverFileStructs(
	file *ast.File,
	filePath string,
	packageName string,
	importPath string,
	version int,
	fileImports []fileImportInfo,
) error {
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}

		for _, spec := range genDecl.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}

			if typeSpec.TypeParams != nil && len(typeSpec.TypeParams.List) > 0 {
				continue
			}

			structType, ok := typeSpec.Type.(*ast.StructType)
			if !ok {
				continue
			}

			if err := g.recordDiscoveredStruct(typeSpec, structType, packageName, importPath, version, fileImports); err != nil {
				return fmt.Errorf("failed to inspect struct %s in %s: %w", typeSpec.Name.Name, filePath, err)
			}
		}
	}

	return nil
}

func (g *Generator) recordDiscoveredStruct(
	typeSpec *ast.TypeSpec,
	structType *ast.StructType,
	packageName string,
	importPath string,
	version int,
	fileImports []fileImportInfo,
) error {
	fields, err := g.extractFields(structType)
	if err != nil {
		return err
	}
	embedded := extractEmbeddedFields(structType)

	fieldSet := make(map[string]struct{}, len(fields))
	for i := range fields {
		fieldSet[fields[i].Name] = struct{}{}
	}
	g.structsByPkg[importPath][typeSpec.Name.Name] = discoveredStruct{
		name:        typeSpec.Name.Name,
		fields:      fieldSet,
		embedded:    embedded,
		fileImports: fileImports,
	}

	if !typeSpec.Name.IsExported() {
		return nil
	}

	g.events = append(g.events, EventInfo{
		Name:        typeSpec.Name.Name,
		PackageName: packageName,
		ImportPath:  importPath,
		Version:     version,
		Fields:      fields,
		embedded:    embedded,
		fileImports: fileImports,
	})
	return nil
}

// extractVersion extracts the version number from directory segments relative
// to InputDir, scanning from the deepest directory outward. It returns 1 when
// no version directory is present and rejects versions below 1.
func (g *Generator) extractVersion(filePath string) (int, error) {
	relPath := filePath
	if g.config.InputDir != "" {
		absInput, err := filepath.Abs(g.config.InputDir)
		if err != nil {
			return 0, fmt.Errorf("resolve input directory %q: %w", g.config.InputDir, err)
		}
		absPath, err := filepath.Abs(filePath)
		if err != nil {
			return 0, fmt.Errorf("resolve event path %q: %w", filePath, err)
		}
		relPath, err = filepath.Rel(absInput, absPath)
		if err != nil {
			return 0, fmt.Errorf("compute relative path for %q: %w", filePath, err)
		}
		if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
			return 0, fmt.Errorf("event path %q is outside input directory %q", filePath, g.config.InputDir)
		}
	}

	dir := filepath.ToSlash(filepath.Dir(relPath))
	if dir == "." || dir == "/" {
		return 1, nil
	}

	parts := strings.Split(dir, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		seg := parts[i]
		matches := versionDirRegexp.FindStringSubmatch(seg)
		if len(matches) != 2 {
			continue
		}
		version, err := strconv.Atoi(matches[1])
		if err != nil {
			return 0, fmt.Errorf("invalid version directory %q in %s: %w", seg, relPath, err)
		}
		if version < 1 {
			return 0, fmt.Errorf("invalid version directory %q in %s: version must be >= 1", seg, relPath)
		}
		return version, nil
	}

	return 1, nil
}

func (g *Generator) validateUniqueEvents() error {
	seen := make(map[eventKey]EventInfo, len(g.events))
	for i := range g.events {
		ev := g.events[i]
		key := eventKey{name: ev.Name, version: ev.Version}
		if prev, exists := seen[key]; exists {
			return fmt.Errorf(
				"duplicate event %s v%d found in %s and %s",
				ev.Name, ev.Version, prev.ImportPath, ev.ImportPath,
			)
		}
		seen[key] = ev
	}
	return nil
}

// buildImportPath builds the import path for a given file path.
func (g *Generator) buildImportPath(filePath string) (string, error) {
	if g.config.InputDir == "" {
		return "", fmt.Errorf("input directory must not be empty")
	}

	absInput, err := filepath.Abs(g.config.InputDir)
	if err != nil {
		return "", fmt.Errorf("resolve input directory %q: %w", g.config.InputDir, err)
	}
	absDir, err := filepath.Abs(filepath.Dir(filePath))
	if err != nil {
		return "", fmt.Errorf("resolve event directory for %q: %w", filePath, err)
	}

	relPath, err := filepath.Rel(absInput, absDir)
	if err != nil {
		return "", fmt.Errorf("compute relative path from %q to %q: %w", absInput, absDir, err)
	}
	if relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("event path %q is outside input directory %q", filePath, g.config.InputDir)
	}

	if g.config.ModulePath != "" {
		return path.Join(g.config.ModulePath, filepath.ToSlash(relPath)), nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	cwdRel, err := filepath.Rel(cwd, absDir)
	if err != nil {
		return "", fmt.Errorf("compute relative path from working directory %q to %q: %w", cwd, absDir, err)
	}
	return filepath.ToSlash(cwdRel), nil
}

// extractFields extracts field information from a struct type.
func (g *Generator) extractFields(structType *ast.StructType) ([]FieldInfo, error) {
	fields := make([]FieldInfo, 0)

	for _, field := range structType.Fields.List {
		if len(field.Names) == 0 {
			continue // Skip embedded fields
		}

		for _, name := range field.Names {
			if !name.IsExported() {
				continue
			}

			typeStr, err := g.typeToString(field.Type)
			if err != nil {
				return nil, fmt.Errorf("field %s: %w", name.Name, err)
			}

			fieldInfo := FieldInfo{
				Name:    name.Name,
				Type:    typeStr,
				astType: field.Type,
			}

			// Extract JSON tag if present
			if field.Tag != nil {
				fieldInfo.rawTag = field.Tag.Value
				wireKey, ignored, hasJSON, tagErr := parseFieldJSONTag(field.Tag.Value)
				if tagErr != nil {
					return nil, fmt.Errorf("field %s: %w", name.Name, tagErr)
				}
				if hasJSON {
					fieldInfo.jsonWireKey = wireKey
					fieldInfo.jsonIgnored = ignored
				}

				tag := field.Tag.Value
				tag = strings.Trim(tag, "`")
				if strings.Contains(tag, "json:") {
					matches := jsonTagRegexp.FindStringSubmatch(tag)
					if len(matches) > 1 {
						fieldInfo.JSONTag = strings.Split(matches[1], ",")[0]
						fieldInfo.Optional = strings.Contains(matches[1], "omitempty")
					}
				}
			}

			fields = append(fields, fieldInfo)
		}
	}

	return fields, nil
}

func extractEmbeddedFields(structType *ast.StructType) []embeddedFieldInfo {
	var embedded []embeddedFieldInfo
	for _, field := range structType.Fields.List {
		if len(field.Names) != 0 {
			continue
		}
		if info, ok := extractEmbeddedField(field); ok {
			embedded = append(embedded, info)
		}
	}
	return embedded
}

// typeToString converts an AST type to a string representation.
func (g *Generator) typeToString(expr ast.Expr) (string, error) {
	if expr == nil {
		return "", fmt.Errorf("nil type expression")
	}
	var buf bytes.Buffer
	fset := token.NewFileSet()
	if err := printer.Fprint(&buf, fset, expr); err != nil {
		return "", fmt.Errorf("format type expression %T: %w", expr, err)
	}
	return buf.String(), nil
}

// Generate generates the mapping code and writes it to the output file.
func (g *Generator) Generate() error {
	if len(g.events) == 0 {
		return fmt.Errorf("no events discovered in %s", g.config.InputDir)
	}
	if err := g.validateUniqueEvents(); err != nil {
		return err
	}

	// Sort events by name and version for deterministic output
	sort.Slice(g.events, func(i, j int) bool {
		if g.events[i].Name != g.events[j].Name {
			return g.events[i].Name < g.events[j].Name
		}
		return g.events[i].Version < g.events[j].Version
	})

	plan, err := g.resolveCustomFields()
	if err != nil {
		return err
	}

	upPlan, err := g.resolveUpcasts()
	if err != nil {
		return err
	}

	// Ensure output directory exists
	if err = os.MkdirAll(g.config.OutputDir, 0o750); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	// Generate code
	var code, testCode string
	switch {
	case plan == nil && upPlan == nil:
		code = g.generateCode()
		testCode = g.generateTestCode()
	case plan == nil:
		code = g.generateCodeWithUpcasts(upPlan)
		testCode = g.generateTestCodeWithUpcasts(upPlan)
	default:
		code = g.generateCodeWithCustom(plan, upPlan)
		testCode = g.generateCustomTestCode(plan, upPlan)
	}

	// Format generated code using go/format
	formattedCode, err := format.Source([]byte(code))
	if err != nil {
		return fmt.Errorf("failed to format generated code: %w", err)
	}

	// Write to file
	outputPath := filepath.Join(g.config.OutputDir, g.config.OutputFile)
	if err = os.WriteFile(outputPath, formattedCode, 0o600); err != nil {
		return fmt.Errorf("failed to write output file: %w", err)
	}

	// Format generated test code using go/format
	formattedTestCode, err := format.Source([]byte(testCode))
	if err != nil {
		return fmt.Errorf("failed to format generated test code: %w", err)
	}

	testOutputPath := filepath.Join(g.config.OutputDir, g.getTestFileName())
	if err = os.WriteFile(testOutputPath, formattedTestCode, 0o600); err != nil {
		return fmt.Errorf("failed to write test file: %w", err)
	}

	return nil
}

// generateCode generates the complete mapping code.
func (g *Generator) generateCode() string {
	var sb strings.Builder

	// File header
	sb.WriteString(g.generateHeader())
	sb.WriteString("\n\n")

	// Imports
	sb.WriteString(g.generateImports())
	sb.WriteString("\n\n")

	// Option type for metadata injection
	sb.WriteString(g.generateOptionsType())
	sb.WriteString("\n\n")

	// EventTypeOf function
	sb.WriteString(g.generateEventTypeOf())
	sb.WriteString("\n\n")

	// MarshalEvent function
	sb.WriteString(g.generateMarshalEvent())
	sb.WriteString("\n\n")

	// ToESEvents function
	sb.WriteString(g.generateToESEvents())
	sb.WriteString("\n\n")

	// FromESEvents function
	sb.WriteString(g.generateFromESEvents())
	sb.WriteString("\n\n")

	// Type-safe helpers
	sb.WriteString(g.generateTypeHelpers())

	return sb.String()
}

func (g *Generator) generateCodeWithCustom(plan *customPlan, up *upcastPlan) string {
	var sb strings.Builder

	// File header
	sb.WriteString(g.generateHeader())
	sb.WriteString("\n\n")

	// Imports
	sb.WriteString(g.generateCustomImports(plan))
	sb.WriteString("\n\n")

	// Option type for metadata injection
	sb.WriteString(g.generateOptionsType())
	sb.WriteString("\n\n")

	// Custom codec types, wire structs, Codec methods, and hasCustomFields
	sb.WriteString(g.generateCustomCode(plan, up))
	sb.WriteString("\n\n")

	// EventTypeOf function
	sb.WriteString(g.generateEventTypeOfWithAliases(plan.eventAliases))
	sb.WriteString("\n\n")

	// MarshalEvent function (fail closed on custom events)
	sb.WriteString(g.generateMarshalEventWithCustom())
	sb.WriteString("\n\n")

	// ToESEvents function (fail closed on custom events)
	sb.WriteString(g.generateToESEventsWithPlan(true, plan.eventAliases))
	sb.WriteString("\n\n")

	// FromESEvents function (fail closed on custom/upcasted events)
	sb.WriteString(g.generateFromESEventsWithPlans(plan, up, plan.eventAliases))
	sb.WriteString("\n\n")

	// Type-safe helpers (fail closed on custom or upcasted events)
	sb.WriteString(g.generateTypeHelpersWithCustom(plan, up, plan.eventAliases))

	return sb.String()
}

// generateHeader generates the file header.
func (g *Generator) generateHeader() string {
	return fmt.Sprintf(`// Code generated by eventmap-gen. DO NOT EDIT.

package %s`, g.config.PackageName)
}

// resolveImportAliases returns deterministic unique import aliases per ImportPath and the sorted paths.
func (g *Generator) resolveImportAliases() (aliases map[string]string, sortedPaths []string) {
	return g.resolveImportAliasesWithReserved(false)
}

func (g *Generator) resolveImportAliasesWithReserved(reserveContext bool) (aliases map[string]string, sortedPaths []string) {
	baseNames := make(map[string]string)
	for i := range g.events {
		event := &g.events[i]
		if event.ImportPath != "" {
			if _, exists := baseNames[event.ImportPath]; !exists {
				baseNames[event.ImportPath] = event.PackageName
			}
		}
	}

	sortedPaths = make([]string, 0, len(baseNames))
	for path := range baseNames {
		sortedPaths = append(sortedPaths, path)
	}
	sort.Strings(sortedPaths)

	used := map[string]struct{}{
		"bytes":   {},
		"json":    {},
		"fmt":     {},
		"reflect": {},
		"strings": {},
		"time":    {},
		"uuid":    {},
		"store":   {},
		"testing": {},
	}
	if reserveContext {
		used["context"] = struct{}{}
	}
	aliases = make(map[string]string, len(sortedPaths))
	for _, path := range sortedPaths {
		base := baseNames[path]
		if base == "" {
			base = "pkg"
		}
		cand := base
		for n := 2; ; n++ {
			if _, busy := used[cand]; !busy {
				break
			}
			cand = fmt.Sprintf("%s%d", base, n)
		}
		used[cand] = struct{}{}
		aliases[path] = cand
	}

	return aliases, sortedPaths
}

func eventPkgAlias(e *EventInfo, aliases map[string]string) string {
	if e.ImportAlias != "" {
		return e.ImportAlias
	}
	if a, ok := aliases[e.ImportPath]; ok {
		return a
	}
	return e.PackageName
}

// generateImports generates the import statements.
func (g *Generator) generateImports() string {
	var sb strings.Builder

	sb.WriteString("import (\n")
	sb.WriteString("\t\"bytes\"\n")
	sb.WriteString("\t\"encoding/json\"\n")
	sb.WriteString("\t\"fmt\"\n")
	sb.WriteString("\t\"reflect\"\n")
	sb.WriteString("\t\"strings\"\n")
	sb.WriteString("\t\"time\"\n")
	sb.WriteString("\t\"uuid\"\n")
	sb.WriteString("\n")
	sb.WriteString("\t\"eventsalsa.dev/store\"\n")

	aliases, paths := g.resolveImportAliases()
	if len(paths) > 0 {
		sb.WriteString("\n")
		for _, path := range paths {
			fmt.Fprintf(&sb, "\t%s %q\n", aliases[path], path)
		}
	}

	sb.WriteString(")")

	return sb.String()
}

// generateOptionsType generates the Option type for dependency injection.
func (g *Generator) generateOptionsType() string {
	return `// Option is a functional option for configuring event metadata.
type Option func(*eventOptions)

type eventOptions struct {
	err         error
	causationID store.NullString
	traceID     store.NullString
	metadata    []byte
}

// WithCausationID sets the causation ID for the event.
func WithCausationID(id string) Option {
	return func(o *eventOptions) {
		if strings.TrimSpace(id) == "" {
			if o.err == nil {
				o.err = store.ErrEmptyCausationID
			}
			return
		}
		o.causationID = store.NullString{String: id, Valid: true}
	}
}

// WithTraceID sets the trace ID for the event.
func WithTraceID(id string) Option {
	return func(o *eventOptions) {
		if strings.TrimSpace(id) == "" {
			if o.err == nil {
				o.err = store.ErrEmptyTraceID
			}
			return
		}
		o.traceID = store.NullString{String: id, Valid: true}
	}
}

// WithMetadata sets custom metadata for the event.
func WithMetadata(metadata []byte) Option {
	cloned := bytes.Clone(metadata)
	return func(o *eventOptions) {
		o.metadata = cloned
	}
}`
}

// generateEventTypeOf generates the EventTypeOf function.
func (g *Generator) generateEventTypeOf() string {
	aliases, _ := g.resolveImportAliases()
	return g.generateEventTypeOfWithAliases(aliases)
}

func (g *Generator) generateEventTypeOfWithAliases(aliases map[string]string) string {
	var sb strings.Builder

	sb.WriteString(`// EventTypeOf returns the event type string for a given domain event.
// The event type is the struct name without version information.
func EventTypeOf(e any) (string, error) {
	switch e.(type) {
`)

	// Generate switch cases
	for i := range g.events {
		event := &g.events[i]
		alias := eventPkgAlias(event, aliases)
		fmt.Fprintf(&sb, "\tcase %s.%s, *%s.%s:\n",
			alias, event.Name, alias, event.Name)
		fmt.Fprintf(&sb, "\t\treturn %q, nil\n", event.Name)
	}

	sb.WriteString(`	default:
		return "", fmt.Errorf("%w: unknown event type %T", store.ErrUnknownEvent, e)
	}
}`)

	return sb.String()
}

// generateMarshalEvent generates the MarshalEvent function.
func (g *Generator) generateMarshalEvent() string {
	return g.generateMarshalEventWithPlan(false)
}

func (g *Generator) generateMarshalEventWithCustom() string {
	return g.generateMarshalEventWithPlan(true)
}

func (g *Generator) generateMarshalEventWithPlan(failOnCustom bool) string {
	customCheck := ""
	if failOnCustom {
		customCheck = `	if hasCustomFields(eventType, version) {
		return "", 0, nil, fmt.Errorf("event %s v%d has custom-encoded fields; use Codec.Encode instead of MarshalEvent", eventType, version)
	}
`
	}

	return fmt.Sprintf(`// MarshalEvent serializes a domain event into its event type, schema version, and JSON payload.
func MarshalEvent(e any) (eventType string, version int, payload []byte, err error) {
	if rv := reflect.ValueOf(e); !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return "", 0, nil, fmt.Errorf("%%w: cannot marshal nil event %%T", store.ErrUnknownEvent, e)
	}

	eventType, err = EventTypeOf(e)
	if err != nil {
		return "", 0, nil, err
	}

	version, err = getEventVersion(e)
	if err != nil {
		return "", 0, nil, err
	}
%s
	payload, err = json.Marshal(e)
	if err != nil {
		return "", 0, nil, fmt.Errorf("failed to marshal event %%s: %%w", eventType, err)
	}

	return eventType, version, payload, nil
}`, customCheck)
}

// generateToESEvents generates the ToESEvents function.
func (g *Generator) generateToESEvents() string {
	aliases, _ := g.resolveImportAliases()
	return g.generateToESEventsWithPlan(false, aliases)
}

func (g *Generator) generateToESEventsWithPlan(failOnCustom bool, aliases map[string]string) string {
	var sb strings.Builder

	var payloadAndVersionBlock string
	if failOnCustom {
		payloadAndVersionBlock = `		version, err := getEventVersion(e)
		if err != nil {
			return nil, err
		}
		if hasCustomFields(eventType, version) {
			return nil, fmt.Errorf("event %s v%d has custom-encoded fields; use Codec.Encode instead of ToESEvents", eventType, version)
		}

		payload, err := json.Marshal(e)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal event %s: %w", eventType, err)
		}

		metadata := []byte("{}")
		if len(options.metadata) > 0 {
			metadata = bytes.Clone(options.metadata)
		}`
	} else {
		payloadAndVersionBlock = `		version, err := getEventVersion(e)
		if err != nil {
			return nil, err
		}

		payload, err := json.Marshal(e)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal event %s: %w", eventType, err)
		}

		metadata := []byte("{}")
		if len(options.metadata) > 0 {
			metadata = bytes.Clone(options.metadata)
		}`
	}

	fmt.Fprintf(&sb, `// ToESEvents converts domain events to store.Event instances.
// Each domain event is marshaled to JSON and wrapped in a store.Event.
// The generic type T allows for type-safe event slices instead of []any.
func ToESEvents[T any](streamType string, streamID string, events []T, opts ...Option) ([]store.Event, error) {
	options := &eventOptions{}
	for _, opt := range opts {
		opt(options)
	}
	if options.err != nil {
		return nil, options.err
	}

	result := make([]store.Event, 0, len(events))

	for _, e := range events {
		if rv := reflect.ValueOf(e); !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
			return nil, fmt.Errorf("%%w: cannot marshal nil event %%T", store.ErrUnknownEvent, e)
		}

		eventType, err := EventTypeOf(e)
		if err != nil {
			return nil, err
		}

%s

		event := store.Event{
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
		}

		result = append(result, event)
	}

	return result, nil
}

// getEventVersion returns the version for a given domain event.
func getEventVersion(e any) (int, error) {
	switch e.(type) {
`, payloadAndVersionBlock)

	// Generate version lookup cases
	for i := range g.events {
		event := &g.events[i]
		alias := eventPkgAlias(event, aliases)
		fmt.Fprintf(&sb, "\tcase %s.%s, *%s.%s:\n",
			alias, event.Name, alias, event.Name)
		fmt.Fprintf(&sb, "\t\treturn %d, nil\n", event.Version)
	}

	sb.WriteString(`	default:
		return 0, fmt.Errorf("%w: unknown event type %T", store.ErrUnknownEvent, e)
	}
}`)

	return sb.String()
}

// generateFromESEvents generates the FromESEvents function with generics.
func (g *Generator) generateFromESEvents() string {
	aliases, _ := g.resolveImportAliases()
	return g.generateFromESEventsWithPlans(nil, nil, aliases)
}

func (g *Generator) generateFromESEventsWithPlans(plan *customPlan, up *upcastPlan, aliases map[string]string) string {
	var sb strings.Builder

	sb.WriteString(`// FromESEvents converts persisted events back to domain events.
// The function uses generics to return a strongly-typed slice.
// T must be 'any' or a common interface implemented by all domain events.
func FromESEvents[T any](events []store.PersistedEvent) ([]T, error) {
	result := make([]T, 0, len(events))

	for i, pe := range events {
		domainEvent, err := FromESEvent(pe)
		if err != nil {
			return nil, fmt.Errorf("failed to convert event at index %d: %w", i, err)
		}

		// Type assertion
		typedEvent, ok := domainEvent.(T)
		if !ok {
			return nil, fmt.Errorf("event at index %d is not of expected type: got %T", i, domainEvent)
		}

		result = append(result, typedEvent)
	}

	return result, nil
}

// FromESEvent converts a single persisted event to a domain event.
// This is useful for event handlers and projections that need to convert individual events.
func FromESEvent(pe store.PersistedEvent) (any, error) {
	switch pe.EventType {
`)

	// Group events by type
	eventsByType := make(map[string][]EventInfo)
	for i := range g.events {
		event := &g.events[i]
		eventsByType[event.Name] = append(eventsByType[event.Name], *event)
	}

	// Sort event types for deterministic output
	eventTypes := make([]string, 0, len(eventsByType))
	for eventType := range eventsByType {
		eventTypes = append(eventTypes, eventType)
	}
	sort.Strings(eventTypes)

	// Generate switch cases for each event type
	for _, eventType := range eventTypes {
		versions := eventsByType[eventType]
		sort.Slice(versions, func(i, j int) bool {
			return versions[i].Version < versions[j].Version
		})

		fmt.Fprintf(&sb, "\tcase %q:\n", eventType)
		sb.WriteString("\t\tswitch pe.EventVersion {\n")

		for i := range versions {
			event := &versions[i]
			alias := eventPkgAlias(event, aliases)
			fmt.Fprintf(&sb, "\t\tcase %d:\n", event.Version)
			if isCustomizedEvent(plan, event.Name, event.Version) {
				fmt.Fprintf(&sb, "\t\t\treturn nil, fmt.Errorf(\"event %s v%d has custom-encoded fields; use Codec.Decode instead of FromESEvent\")\n",
					event.Name, event.Version)
				continue
			}
			if isUpcastSource(up, event.Name, event.Version) {
				fmt.Fprintf(&sb, "\t\t\treturn nil, fmt.Errorf(\"event %s v%d requires upcasting; use Decoder.Decode or Codec.Decode instead of FromESEvent\")\n",
					event.Name, event.Version)
				continue
			}
			fmt.Fprintf(&sb, "\t\t\tvar e %s.%s\n", alias, event.Name)
			sb.WriteString("\t\t\tif err := json.Unmarshal(pe.Payload, &e); err != nil {\n")
			fmt.Fprintf(&sb, "\t\t\t\treturn nil, fmt.Errorf(\"failed to unmarshal %s v%d: %%w\", err)\n",
				event.Name, event.Version)
			sb.WriteString("\t\t\t}\n")
			sb.WriteString("\t\t\treturn e, nil\n")
		}

		sb.WriteString("\t\tdefault:\n")
		fmt.Fprintf(&sb, "\t\t\treturn nil, fmt.Errorf(\"%%w: unknown version %%d for event type %s\", store.ErrUnknownEvent, pe.EventVersion)\n",
			eventType)
		sb.WriteString("\t\t}\n")
	}

	sb.WriteString(`	default:
		return nil, fmt.Errorf("%w: unknown event type %s", store.ErrUnknownEvent, pe.EventType)
	}
}

// FromESEventAs converts a persisted event into a domain event of type T.
// T must be 'any' or an interface/concrete type assignable from the decoded domain event.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func FromESEventAs[T any](pe store.PersistedEvent) (T, error) {
	var zero T
	domainEvent, err := FromESEvent(pe)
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
}`)

	return sb.String()
}

// generateTypeHelpers generates type-safe per-event helper functions.
func (g *Generator) generateTypeHelpers() string {
	aliases, _ := g.resolveImportAliases()
	return g.generateTypeHelpersWithCustom(nil, nil, aliases)
}

func (g *Generator) generateTypeHelpersWithCustom(plan *customPlan, up *upcastPlan, aliases map[string]string) string {
	var sb strings.Builder

	for i := range g.events {
		event := &g.events[i]
		alias := eventPkgAlias(event, aliases)
		if isCustomizedEvent(plan, event.Name, event.Version) {
			fmt.Fprintf(&sb, `// To%sV%d returns an error because %s v%d contains custom-encoded fields.
func To%sV%d(streamType string, streamID string, e %s.%s, opts ...Option) (store.Event, error) {
	return store.Event{}, fmt.Errorf("event %s v%d has custom-encoded fields; use Codec.Encode instead of To%sV%d")
}

// From%sV%d returns an error because %s v%d contains custom-encoded fields.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func From%sV%d(pe store.PersistedEvent) (%s.%s, error) {
	return %s.%s{}, fmt.Errorf("event %s v%d has custom-encoded fields; use Codec.Decode instead of From%sV%d")
}

`,
				event.Name, event.Version, event.Name, event.Version,
				event.Name, event.Version, alias, event.Name,
				event.Name, event.Version, event.Name, event.Version,
				event.Name, event.Version, event.Name, event.Version,
				event.Name, event.Version, alias, event.Name,
				alias, event.Name, event.Name, event.Version, event.Name, event.Version)
			continue
		}

		// ToXXXVN function
		fmt.Fprintf(&sb, `// To%sV%d converts a domain event to a store.Event.
func To%sV%d(streamType string, streamID string, e %s.%s, opts ...Option) (store.Event, error) {
	options := &eventOptions{}
	for _, opt := range opts {
		opt(options)
	}
	if options.err != nil {
		return store.Event{}, options.err
	}

	payload, err := json.Marshal(e)
	if err != nil {
		return store.Event{}, fmt.Errorf("failed to marshal %s: %%w", err)
	}

	metadata := []byte("{}")
	if len(options.metadata) > 0 {
		metadata = bytes.Clone(options.metadata)
	}

	return store.Event{
		StreamType:   streamType,
		StreamID:     streamID,
		EventType:    %q,
		EventVersion: %d,
		EventID:      uuid.New(),
		Payload:      payload,
		Metadata:     metadata,
		CausationID:  options.causationID,
		TraceID:      options.traceID,
		CreatedAt:    time.Now(),
	}, nil
}

`,
			event.Name, event.Version,
			event.Name, event.Version, alias, event.Name,
			event.Name,
			event.Name, event.Version)

		// FromXXXVN function
		if isUpcastSource(up, event.Name, event.Version) {
			fmt.Fprintf(&sb, `// From%sV%d returns an error because %s v%d requires upcasting.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func From%sV%d(pe store.PersistedEvent) (%s.%s, error) {
	return %s.%s{}, fmt.Errorf("event %s v%d requires upcasting; use Decoder.Decode or Codec.Decode instead of From%sV%d")
}

`,
				event.Name, event.Version, event.Name, event.Version,
				event.Name, event.Version, alias, event.Name,
				alias, event.Name, event.Name, event.Version, event.Name, event.Version)
			continue
		}
		fmt.Fprintf(&sb, `// From%sV%d converts a persisted event to a domain event.
// Returns an error if the event type or version doesn't match.
func From%sV%d(pe store.PersistedEvent) (%s.%s, error) {
	if pe.EventType != %q {
		return %s.%s{}, fmt.Errorf("expected event type %s, got %%s", pe.EventType)
	}
	if pe.EventVersion != %d {
		return %s.%s{}, fmt.Errorf("expected event version %d, got %%d", pe.EventVersion)
	}

	var e %s.%s
	if err := json.Unmarshal(pe.Payload, &e); err != nil {
		return %s.%s{}, fmt.Errorf("failed to unmarshal %s v%d: %%w", err)
	}

	return e, nil
}

`,
			event.Name, event.Version,
			event.Name, event.Version, alias, event.Name,
			event.Name,
			alias, event.Name, event.Name,
			event.Version,
			alias, event.Name, event.Version,
			alias, event.Name,
			alias, event.Name, event.Name, event.Version)
	}

	return sb.String()
}

// getTestFileName returns the test file name based on the output file name.
func (g *Generator) getTestFileName() string {
	// Replace .gen.go with .gen_test.go or .go with _test.go
	if strings.HasSuffix(g.config.OutputFile, ".gen.go") {
		return strings.TrimSuffix(g.config.OutputFile, ".gen.go") + ".gen_test.go"
	}
	if strings.HasSuffix(g.config.OutputFile, ".go") {
		return strings.TrimSuffix(g.config.OutputFile, ".go") + "_test.go"
	}
	return g.config.OutputFile + "_test.go"
}

// generateTestCode generates comprehensive unit tests for the generated code.
func (g *Generator) generateTestCode() string {
	var sb strings.Builder

	// File header
	fmt.Fprintf(&sb, `// Code generated by eventmap-gen. DO NOT EDIT.

package %s

import (
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"
`, g.config.PackageName)

	aliases, paths := g.resolveImportAliases()
	if len(paths) > 0 {
		sb.WriteString("\n")
		for _, path := range paths {
			fmt.Fprintf(&sb, "\t%s %q\n", aliases[path], path)
		}
	}

	sb.WriteString(")\n\n")

	// Test EventTypeOf
	sb.WriteString(g.generateTestEventTypeOf())
	sb.WriteString("\n\n")

	// Test MarshalEvent
	sb.WriteString(g.generateTestMarshalEvent())
	sb.WriteString("\n\n")

	// Test ToESEvents with generics
	sb.WriteString(g.generateTestToESEvents())
	sb.WriteString("\n\n")

	// Test FromESEvents
	sb.WriteString(g.generateTestFromESEvents())
	sb.WriteString("\n\n")

	// Test FromESEventAs
	sb.WriteString(g.generateTestFromESEventAs())
	sb.WriteString("\n\n")

	// Test options
	sb.WriteString(g.generateTestOptions())
	sb.WriteString("\n\n")

	// Test type-specific helpers
	sb.WriteString(g.generateTestTypeHelpers())
	sb.WriteString("\n\n")

	// Test error cases
	sb.WriteString(g.generateTestErrorCases())

	return sb.String()
}

// generateTestEventTypeOf generates tests for EventTypeOf function.
func (g *Generator) generateTestEventTypeOf() string {
	aliases, _ := g.resolveImportAliases()
	return g.generateTestEventTypeOfWithAliases(aliases)
}

func (g *Generator) generateTestEventTypeOfWithAliases(aliases map[string]string) string {
	var sb strings.Builder

	sb.WriteString(`// TestEventTypeOf tests the EventTypeOf function.
func TestEventTypeOf(t *testing.T) {
	tests := []struct {
		name      string
		event     any
		wantType  string
		wantError bool
	}{
`)

	// Generate test cases for each event
	for i := range g.events {
		event := &g.events[i]
		alias := eventPkgAlias(event, aliases)
		sb.WriteString("\t\t{\n")
		fmt.Fprintf(&sb, "\t\t\tname:      %q,\n", event.Name+"V"+fmt.Sprint(event.Version))
		fmt.Fprintf(&sb, "\t\t\tevent:     %s.%s{},\n", alias, event.Name)
		fmt.Fprintf(&sb, "\t\t\twantType:  %q,\n", event.Name)
		sb.WriteString("\t\t\twantError: false,\n")
		sb.WriteString("\t\t},\n")

		// Test pointer variant
		sb.WriteString("\t\t{\n")
		fmt.Fprintf(&sb, "\t\t\tname:      %q,\n", event.Name+"V"+fmt.Sprint(event.Version)+"Pointer")
		fmt.Fprintf(&sb, "\t\t\tevent:     &%s.%s{},\n", alias, event.Name)
		fmt.Fprintf(&sb, "\t\t\twantType:  %q,\n", event.Name)
		sb.WriteString("\t\t\twantError: false,\n")
		sb.WriteString("\t\t},\n")
	}

	// Test unknown type
	sb.WriteString(`		{
			name:      "UnknownType",
			event:     struct{}{},
			wantType:  "",
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, err := EventTypeOf(tt.event)
			if (err != nil) != tt.wantError {
				t.Errorf("EventTypeOf() error = %v, wantError %v", err, tt.wantError)
				return
			}
			if gotType != tt.wantType {
				t.Errorf("EventTypeOf() = %v, want %v", gotType, tt.wantType)
			}
		})
	}
}`)

	return sb.String()
}

// generateTestMarshalEvent generates tests for MarshalEvent function.
func (g *Generator) generateTestMarshalEvent() string {
	if len(g.events) == 0 {
		return ""
	}
	aliases, _ := g.resolveImportAliases()
	return generateTestMarshalEventFor(&g.events[0], aliases)
}

func generateTestMarshalEventFor(event *EventInfo, aliases map[string]string) string {
	alias := eventPkgAlias(event, aliases)

	var sb strings.Builder

	fmt.Fprintf(&sb, `// TestMarshalEvent tests the MarshalEvent function.
func TestMarshalEvent(t *testing.T) {
	eventType, version, payload, err := MarshalEvent(%s.%s{})
	if err != nil {
		t.Fatalf("MarshalEvent() failed: %%v", err)
	}
	if eventType != %q {
		t.Errorf("EventType = %%s, want %%s", eventType, %q)
	}
	if version != %d {
		t.Errorf("EventVersion = %%d, want %%d", version, %d)
	}
	if len(payload) == 0 {
		t.Error("Payload should not be empty")
	}

	if _, _, _, err := MarshalEvent(struct{}{}); err == nil {
		t.Error("Expected error for unknown event type")
	}
}`, alias, event.Name, event.Name, event.Name, event.Version, event.Version)

	return sb.String()
}

// generateTestFromESEventAs generates tests for FromESEventAs function.
func (g *Generator) generateTestFromESEventAs() string {
	if len(g.events) == 0 {
		return ""
	}
	aliases, _ := g.resolveImportAliases()
	return generateTestFromESEventAsFor(&g.events[0], aliases)
}

func generateTestFromESEventAsFor(event *EventInfo, aliases map[string]string) string {
	alias := eventPkgAlias(event, aliases)

	var sb strings.Builder

	fmt.Fprintf(&sb, `// TestFromESEventAs tests the generic FromESEventAs helper function.
func TestFromESEventAs(t *testing.T) {
	pe := store.PersistedEvent{
		CreatedAt:      time.Now(),
		StreamType:     "TestStream",
		EventType:      %q,
		StreamID:       uuid.New().String(),
		Payload:        []byte("{}"),
		Metadata:       []byte("{}"),
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   %d,
		EventID:        uuid.New(),
	}

	typed, err := FromESEventAs[%s.%s](pe)
	if err != nil {
		t.Fatalf("FromESEventAs concrete type failed: %%v", err)
	}
	_ = typed

	anyEvent, err := FromESEventAs[any](pe)
	if err != nil {
		t.Fatalf("FromESEventAs[any] failed: %%v", err)
	}
	if _, ok := anyEvent.(%s.%s); !ok {
		t.Errorf("Expected %%T, got %%T", %s.%s{}, anyEvent)
	}

	type wrongEvent struct{}
	if _, err := FromESEventAs[wrongEvent](pe); err == nil {
		t.Error("Expected error when target type mismatches decoded event")
	}
}`, event.Name, event.Version, alias, event.Name, alias, event.Name, alias, event.Name)

	return sb.String()
}

// generateTestToESEvents generates tests for ToESEvents function.
func (g *Generator) generateTestToESEvents() string {
	if len(g.events) == 0 {
		return ""
	}
	aliases, _ := g.resolveImportAliases()
	return generateTestToESEventsFor(&g.events[0], aliases)
}

func generateTestToESEventsFor(event *EventInfo, aliases map[string]string) string {
	alias := eventPkgAlias(event, aliases)

	var sb strings.Builder

	fmt.Fprintf(&sb, `// TestToESEvents tests the ToESEvents function with generics.
func TestToESEvents(t *testing.T) {
	streamType := "TestStream"
	streamID := uuid.New().String()

	// Create a domain event
	domainEvent := %s.%s{}

	// Test with slice of specific type (not []any)
	events := []%s.%s{domainEvent}
	
	esEvents, err := ToESEvents(streamType, streamID, events)
	if err != nil {
		t.Fatalf("ToESEvents() failed: %%v", err)
	}

	if len(esEvents) != 1 {
		t.Fatalf("Expected 1 event, got %%d", len(esEvents))
	}

	esEvent := esEvents[0]

	// Verify event properties
	if esEvent.StreamType != streamType {
		t.Errorf("StreamType = %%s, want %%s", esEvent.StreamType, streamType)
	}
	if esEvent.StreamID != streamID {
		t.Errorf("StreamID = %%s, want %%s", esEvent.StreamID, streamID)
	}
	if esEvent.EventType != %q {
		t.Errorf("EventType = %%s, want %%s", esEvent.EventType, %q)
	}
	if esEvent.EventVersion != %d {
		t.Errorf("EventVersion = %%d, want %%d", esEvent.EventVersion, %d)
	}
	if esEvent.EventID == uuid.Nil() {
		t.Error("EventID should not be nil")
	}
	if esEvent.CreatedAt.IsZero() {
		t.Error("CreatedAt should not be zero")
	}
}`, alias, event.Name, alias, event.Name,
		event.Name, event.Name, event.Version, event.Version)

	return sb.String()
}

// generateTestFromESEvents generates tests for FromESEvents function.
func (g *Generator) generateTestFromESEvents() string {
	if len(g.events) == 0 {
		return ""
	}
	aliases, _ := g.resolveImportAliases()
	return generateTestFromESEventsFor(&g.events[0], aliases)
}

func generateTestFromESEventsFor(event *EventInfo, aliases map[string]string) string {
	alias := eventPkgAlias(event, aliases)

	var sb strings.Builder

	fmt.Fprintf(&sb, `// TestFromESEvents tests the FromESEvents function.
func TestFromESEvents(t *testing.T) {
	// Create a persisted event
	persistedEvent := store.PersistedEvent{
		CreatedAt:      time.Now(),
		StreamType:     "TestStream",
		EventType:      %q,
		StreamID:       uuid.New().String(),
		Payload:        []byte("{}"),
		Metadata:       []byte("{}"),
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   %d,
		EventID:        uuid.New(),
	}

	// Convert to domain events
	domainEvents, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
	if err != nil {
		t.Fatalf("FromESEvents() failed: %%v", err)
	}

	if len(domainEvents) != 1 {
		t.Fatalf("Expected 1 domain event, got %%d", len(domainEvents))
	}

	// Verify type
	_, ok := domainEvents[0].(%s.%s)
	if !ok {
		t.Errorf("Expected %%T, got %%T", %s.%s{}, domainEvents[0])
	}
}`, event.Name, event.Version, alias, event.Name, alias, event.Name)

	return sb.String()
}

// generateTestOptions generates tests for the Options pattern.
func (g *Generator) generateTestOptions() string {
	if len(g.events) == 0 {
		return ""
	}
	aliases, _ := g.resolveImportAliases()
	return generateTestOptionsFor(&g.events[0], aliases)
}

func generateTestOptionsFor(event *EventInfo, aliases map[string]string) string {
	alias := eventPkgAlias(event, aliases)

	var sb strings.Builder

	fmt.Fprintf(&sb, `// TestOptions tests the Options pattern.
func TestOptions(t *testing.T) {
	streamType := "TestStream"
	streamID := uuid.New().String()

	domainEvent := %s.%s{}
	
	// Use options
	esEvents, err := ToESEvents(
		streamType,
		streamID,
		[]%s.%s{domainEvent},
		WithCausationID("causation-123"),
		WithTraceID("trace-789"),
		WithMetadata([]byte("{\"key\":\"value\"}")),
	)
	if err != nil {
		t.Fatalf("ToESEvents() failed: %%v", err)
	}

	if len(esEvents) != 1 {
		t.Fatalf("Expected 1 event, got %%d", len(esEvents))
	}

	esEvent := esEvents[0]

	// Verify options were applied
	if !esEvent.CausationID.Valid || esEvent.CausationID.String != "causation-123" {
		t.Errorf("CausationID not set correctly: got %%v", esEvent.CausationID)
	}
	if !esEvent.TraceID.Valid || esEvent.TraceID.String != "trace-789" {
		t.Errorf("TraceID not set correctly: got %%v", esEvent.TraceID)
	}
	if string(esEvent.Metadata) != "{\"key\":\"value\"}" {
		t.Errorf("Metadata not set correctly: got %%s", string(esEvent.Metadata))
	}
}`, alias, event.Name, alias, event.Name)

	return sb.String()
}

// generateTestTypeHelpers generates tests for type-specific helper functions.
func (g *Generator) generateTestTypeHelpers() string {
	if len(g.events) == 0 {
		return ""
	}
	aliases, _ := g.resolveImportAliases()
	return generateTestTypeHelpersFor(&g.events[0], aliases)
}

func generateTestTypeHelpersFor(event *EventInfo, aliases map[string]string) string {
	alias := eventPkgAlias(event, aliases)

	var sb strings.Builder

	fmt.Fprintf(&sb, `// TestTypeHelpers tests type-specific helper functions.
func TestTypeHelpers(t *testing.T) {
	streamType := "TestStream"
	streamID := uuid.New().String()

	domainEvent := %s.%s{}

	// Test To helper
	esEvent, err := To%sV%d(streamType, streamID, domainEvent)
	if err != nil {
		t.Fatalf("To%sV%d() failed: %%v", err)
	}

	if esEvent.EventType != %q {
		t.Errorf("EventType = %%s, want %%s", esEvent.EventType, %q)
	}
	if esEvent.EventVersion != %d {
		t.Errorf("EventVersion = %%d, want %%d", esEvent.EventVersion, %d)
	}

	// Convert to persisted event
	persistedEvent := store.PersistedEvent{
		CreatedAt:      esEvent.CreatedAt,
		StreamType:     esEvent.StreamType,
		EventType:      esEvent.EventType,
		StreamID:       esEvent.StreamID,
		Payload:        esEvent.Payload,
		Metadata:       esEvent.Metadata,
		CausationID:    esEvent.CausationID,
		TraceID:        esEvent.TraceID,
		GlobalPosition: 1,
		StreamVersion:  1,
		EventVersion:   esEvent.EventVersion,
		EventID:        esEvent.EventID,
	}

	// Test From helper
	restored, err := From%sV%d(persistedEvent)
	if err != nil {
		t.Fatalf("From%sV%d() failed: %%v", err)
	}

	// Verify type
	_ = restored // Type assertion happens in function call
}`, alias, event.Name,
		event.Name, event.Version, event.Name, event.Version,
		event.Name, event.Name,
		event.Version, event.Version,
		event.Name, event.Version, event.Name, event.Version)

	return sb.String()
}

// generateTestErrorCases generates tests for error handling.
func (g *Generator) generateTestErrorCases() string {
	var sb strings.Builder

	sb.WriteString(`// TestErrorCases tests error handling.
func TestErrorCases(t *testing.T) {
	t.Run("UnknownEventType", func(t *testing.T) {
		persistedEvent := store.PersistedEvent{
			CreatedAt:      time.Now(),
			StreamType:     "TestStream",
			EventType:      "UnknownEvent",
			StreamID:       uuid.New().String(),
			Payload:        []byte("{}"),
			Metadata:       []byte("{}"),
			GlobalPosition: 1,
			StreamVersion:  1,
			EventVersion:   1,
			EventID:        uuid.New(),
		}

		_, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
		if err == nil {
			t.Error("Expected error for unknown event type")
		}
	})

	t.Run("InvalidJSON", func(t *testing.T) {`)

	if len(g.events) > 0 {
		event := g.events[0]
		fmt.Fprintf(&sb, `
		persistedEvent := store.PersistedEvent{
			CreatedAt:      time.Now(),
			StreamType:     "TestStream",
			EventType:      %q,
			StreamID:       uuid.New().String(),
			Payload:        []byte("invalid json"),
			Metadata:       []byte("{}"),
			GlobalPosition: 1,
			StreamVersion:  1,
			EventVersion:   %d,
			EventID:        uuid.New(),
		}

		_, err := FromESEvents[any]([]store.PersistedEvent{persistedEvent})
		if err == nil {
			t.Error("Expected error for invalid JSON")
		}`, event.Name, event.Version)
	}

	sb.WriteString(`
	})
}`)

	return sb.String()
}
