package eventmap

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestGenerator_Discover(t *testing.T) {
	config := Config{
		InputDir:    "testdata/events",
		OutputDir:   "testdata/output",
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "eventsalsa.dev/store/eventmap/testdata/events",
	}

	gen := NewGenerator(&config)
	err := gen.Discover()
	if err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}

	// Verify events were discovered
	if len(gen.events) == 0 {
		t.Fatal("No events discovered")
	}

	// Check that we found multiple versions
	eventsByName := make(map[string][]EventInfo)
	for _, event := range gen.events {
		eventsByName[event.Name] = append(eventsByName[event.Name], event)
	}

	// Should have UserRegistered in v1 and v2
	if len(eventsByName["UserRegistered"]) < 2 {
		t.Errorf("Expected UserRegistered in multiple versions, got %d", len(eventsByName["UserRegistered"]))
	}

	// Should have UserEmailChanged in v1
	if len(eventsByName["UserEmailChanged"]) < 1 {
		t.Error("Expected UserEmailChanged to be discovered")
	}

	// Verify versions are correctly extracted
	for _, event := range gen.events {
		if event.Version < 1 {
			t.Errorf("Event %s has invalid version %d", event.Name, event.Version)
		}
	}
}

func TestGenerator_ExtractVersion(t *testing.T) {
	tests := []struct {
		name      string
		inputDir  string
		path      string
		expected  int
		wantError string
	}{
		{
			name:     "version 1 directory",
			inputDir: "/some/path",
			path:     "/some/path/v1/event.go",
			expected: 1,
		},
		{
			name:     "version 2 directory",
			inputDir: "/some/path",
			path:     "/some/path/v2/event.go",
			expected: 2,
		},
		{
			name:     "version 10 directory",
			inputDir: "/some/path",
			path:     "/some/path/v10/event.go",
			expected: 10,
		},
		{
			name:     "no version directory",
			inputDir: "/some/path",
			path:     "/some/path/event.go",
			expected: 1,
		},
		{
			name:     "nested version directory",
			inputDir: "/some/path",
			path:     "/some/path/domain/v3/events/event.go",
			expected: 3,
		},
		{
			name:     "relative top-level version directory",
			inputDir: ".",
			path:     "v2/event.go",
			expected: 2,
		},
		{
			name:     "filename containing v2 substring without version dir",
			inputDir: ".",
			path:     "events/v2_extra/event.go",
			expected: 1,
		},
		{
			name:      "rejects empty InputDir",
			inputDir:  "",
			path:      "/some/path/v1/event.go",
			wantError: "input directory must not be empty",
		},
		{
			name:      "rejects whitespace-only InputDir",
			inputDir:  "   \t  ",
			path:      "/some/path/v1/event.go",
			wantError: "input directory must not be empty",
		},
		{
			name:     "ignores version dir above InputDir",
			inputDir: "/tmp/v2/events",
			path:     "/tmp/v2/events/v1/u.go",
			expected: 1,
		},
		{
			name:     "defaults to 1 when only ancestor above InputDir is versioned",
			inputDir: "/tmp/v2/events",
			path:     "/tmp/v2/events/u.go",
			expected: 1,
		},
		{
			name:     "uses innermost version dir relative to InputDir",
			inputDir: "/tmp/events",
			path:     "/tmp/events/v1/sub/v2/u.go",
			expected: 2,
		},
		{
			name:      "rejects v0 directory",
			inputDir:  "/tmp/events",
			path:      "/tmp/events/v0/u.go",
			wantError: "version must be >= 1",
		},
		{
			name:      "rejects nested v0 directory",
			inputDir:  "/tmp/events",
			path:      "/tmp/events/v1/sub/v0/u.go",
			wantError: "version must be >= 1",
		},
		{
			name:      "rejects v00 directory",
			inputDir:  "/tmp/events",
			path:      "/tmp/events/v00/u.go",
			wantError: "version must be >= 1",
		},
		{
			name:      "rejects overflowing version directory",
			inputDir:  "/tmp/events",
			path:      "/tmp/events/v999999999999999999999999/u.go",
			wantError: "invalid version directory",
		},
		{
			name:      "rejects path outside InputDir",
			inputDir:  "/tmp/events",
			path:      "/other/v2/u.go",
			wantError: "outside input directory",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := NewGenerator(&Config{InputDir: tt.inputDir})
			version, err := gen.extractVersion(tt.path)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("extractVersion(%q) err = %v, want substring %q", tt.path, err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("extractVersion(%q) unexpected error: %v", tt.path, err)
			}
			if version != tt.expected {
				t.Errorf("extractVersion(%q) = %d, want %d", tt.path, version, tt.expected)
			}
		})
	}
}

func TestGenerator_DiscoverRelativeVersionAndRejectsV0(t *testing.T) {
	root := filepath.Join(t.TempDir(), "v2", "events")
	for _, rel := range []string{"v1", "v1/sub/v2"} {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
	}
	writeTestFile(t, filepath.Join(root, "root.go"), "package events\ntype RootCreated struct{}\n")
	writeTestFile(t, filepath.Join(root, "v1", "u.go"), "package v1\ntype UserCreated struct{}\n")
	writeTestFile(t, filepath.Join(root, "v1", "sub", "v2", "u.go"), "package v2\ntype UserCreated struct{}\n")

	gen := NewGenerator(&Config{
		InputDir:    root,
		OutputDir:   t.TempDir(),
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/events",
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}

	got := make(map[string][]int)
	for _, ev := range gen.events {
		got[ev.Name] = append(got[ev.Name], ev.Version)
	}
	for name := range got {
		slices.Sort(got[name])
	}
	if !reflect.DeepEqual(got["RootCreated"], []int{1}) {
		t.Errorf("RootCreated versions = %v, want [1]", got["RootCreated"])
	}
	if !reflect.DeepEqual(got["UserCreated"], []int{1, 2}) {
		t.Errorf("UserCreated versions = %v, want [1 2]", got["UserCreated"])
	}

	v0Root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(v0Root, "v0"), 0o750); err != nil {
		t.Fatalf("mkdir v0: %v", err)
	}
	writeTestFile(t, filepath.Join(v0Root, "v0", "u.go"), "package v0\ntype UserCreated struct{}\n")
	v0Gen := NewGenerator(&Config{InputDir: v0Root})
	err := v0Gen.Discover()
	if err == nil || !strings.Contains(err.Error(), "version must be >= 1") {
		t.Fatalf("Discover() on v0 err = %v, want version must be >= 1", err)
	}
}

func TestGenerator_RejectsDuplicateEventVersions(t *testing.T) {
	t.Run("v01 and v1", func(t *testing.T) {
		root := t.TempDir()
		for _, dir := range []string{"v01", "v1"} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
				t.Fatalf("mkdir %s: %v", dir, err)
			}
			writeTestFile(t, filepath.Join(root, dir, "u.go"), "package "+dir+"\ntype Created struct{}\n")
		}
		gen := NewGenerator(&Config{
			InputDir:    root,
			OutputDir:   t.TempDir(),
			OutputFile:  "event_mapping.gen.go",
			PackageName: "generated",
			ModulePath:  "example.com/events",
		})
		err := gen.Discover()
		if err == nil || !strings.Contains(err.Error(), "duplicate event Created v1") {
			t.Fatalf("Discover() err = %v, want duplicate event Created v1", err)
		}
	})

	t.Run("different subtrees same version", func(t *testing.T) {
		root := t.TempDir()
		for _, dir := range []string{"a/v1", "b/v1"} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
				t.Fatalf("mkdir %s: %v", dir, err)
			}
			writeTestFile(t, filepath.Join(root, dir, "u.go"), "package v1\ntype Created struct{}\n")
		}
		gen := NewGenerator(&Config{
			InputDir:    root,
			OutputDir:   t.TempDir(),
			OutputFile:  "event_mapping.gen.go",
			PackageName: "generated",
			ModulePath:  "example.com/events",
		})
		err := gen.Discover()
		if err == nil || !strings.Contains(err.Error(), "duplicate event Created v1") {
			t.Fatalf("Discover() err = %v, want duplicate event Created v1", err)
		}
	})

	t.Run("Generate validates duplicate events", func(t *testing.T) {
		gen := NewGenerator(&Config{
			OutputDir:   t.TempDir(),
			OutputFile:  "event_mapping.gen.go",
			PackageName: "generated",
		})
		gen.events = []EventInfo{
			{Name: "Created", PackageName: "v1", ImportPath: "example.com/a/v1", Version: 1},
			{Name: "Created", PackageName: "v1", ImportPath: "example.com/b/v1", Version: 1},
		}
		err := gen.Generate()
		if err == nil || !strings.Contains(err.Error(), "duplicate event Created v1") {
			t.Fatalf("Generate() err = %v, want duplicate event Created v1", err)
		}
	})
}

func TestGenerator_SkipsGenericStructs(t *testing.T) {
	root := t.TempDir()
	outDir := t.TempDir()
	writeTestFile(t, filepath.Join(root, "events.go"), `package events

type Envelope[T any] struct {
	Data T
}

type UserCreated struct {
	ID string
}
`)
	gen := NewGenerator(&Config{
		InputDir:    root,
		OutputDir:   outDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/events",
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}
	if len(gen.events) != 1 || gen.events[0].Name != "UserCreated" {
		t.Fatalf("discovered events = %+v, want only UserCreated", gen.events)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate() failed: %v", err)
	}
	code, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
	if err != nil {
		t.Fatalf("read generated file: %v", err)
	}
	if strings.Contains(string(code), "Envelope") {
		t.Errorf("generated code should omit generic struct Envelope:\n%s", string(code))
	}
	if !strings.Contains(string(code), "UserCreated") {
		t.Errorf("generated code missing UserCreated:\n%s", string(code))
	}

	onlyGeneric := t.TempDir()
	writeTestFile(t, filepath.Join(onlyGeneric, "envelope.go"), "package events\ntype Envelope[T any] struct{ Data T }\n")
	genOnly := NewGenerator(&Config{
		InputDir:    onlyGeneric,
		OutputDir:   t.TempDir(),
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "example.com/events",
	})
	if err := genOnly.Discover(); err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}
	if err := genOnly.Generate(); err == nil || !strings.Contains(err.Error(), "no events discovered") {
		t.Fatalf("Generate() err = %v, want no events discovered", err)
	}
}

func TestGenerator_Generate(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		InputDir:    "testdata/events",
		OutputDir:   tmpDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  "eventsalsa.dev/store/eventmap/testdata/events",
	}

	gen := NewGenerator(&config)

	// Discover events
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}

	// Generate code
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate() failed: %v", err)
	}

	// Verify file was created
	outputPath := filepath.Join(tmpDir, config.OutputFile)
	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read generated file: %v", err)
	}

	generatedCode := string(content)

	// Verify essential components are present
	requiredStrings := []string{
		"package generated",
		"func EventTypeOf(e any) (string, error)",
		"func MarshalEvent(e any) (eventType string, version int, payload []byte, err error)",
		"func ToESEvents[T any](streamType string, streamID string, events []T, opts ...Option)",
		"func FromESEvents[T any](events []store.PersistedEvent) ([]T, error)",
		"func FromESEventAs[T any](pe store.PersistedEvent) (T, error)",
		"UserRegistered",
		"UserEmailChanged",
		"WithCausationID",
		"WithTraceID",
	}

	for _, required := range requiredStrings {
		if !strings.Contains(generatedCode, required) {
			t.Errorf("Generated code missing required string: %s", required)
		}
	}

	for _, removed := range []string{"WithCorrelationID", "CorrelationID"} {
		if strings.Contains(generatedCode, removed) {
			t.Errorf("Generated code should not contain %s (removed)", removed)
		}
	}

	// Verify version-specific functions are generated
	versionFunctions := []string{
		"ToUserRegisteredV1",
		"FromUserRegisteredV1",
		"ToUserRegisteredV2",
		"FromUserRegisteredV2",
		"ToUserEmailChangedV1",
		"FromUserEmailChangedV1",
	}

	for _, fn := range versionFunctions {
		if !strings.Contains(generatedCode, fn) {
			t.Errorf("Generated code missing version-specific function: %s", fn)
		}
	}

	// Verify imports are present
	requiredImports := []string{
		`"encoding/json"`,
		`"uuid"`,
		`"eventsalsa.dev/store"`,
	}

	for _, imp := range requiredImports {
		if !strings.Contains(generatedCode, imp) {
			t.Errorf("Generated code missing import: %s", imp)
		}
	}
}

func TestGenerator_GenerateNoEvents(t *testing.T) {
	tmpDir := t.TempDir()

	config := Config{
		InputDir:    tmpDir, // Empty directory
		OutputDir:   tmpDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
	}

	gen := NewGenerator(&config)

	// Discover should succeed but find nothing
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}

	// Generate should fail with no events
	err := gen.Generate()
	if err == nil {
		t.Error("Generate() should fail when no events are discovered")
	}
	if !strings.Contains(err.Error(), "no events discovered") {
		t.Errorf("Expected 'no events discovered' error, got: %v", err)
	}
}

func TestGenerator_DeterministicOutput(t *testing.T) {
	config := Config{
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
	}

	gen := NewGenerator(&config)
	gen.events = []EventInfo{
		{Name: "UserRegistered", PackageName: "v2", ImportPath: "example.com/events/user/v2", Version: 2},
		{Name: "OrderCreated", PackageName: "v1", ImportPath: "example.com/events/order/v1", Version: 1},
		{Name: "UserRegistered", PackageName: "v1", ImportPath: "example.com/events/user/v1", Version: 1},
		{Name: "AccountSuspended", PackageName: "v1", ImportPath: "example.com/events/account/v1", Version: 1},
		{Name: "OrderCancelled", PackageName: "v1", ImportPath: "example.com/events/order/v1", Version: 1},
		{Name: "PaymentReceived", PackageName: "v1", ImportPath: "example.com/events/payment/v1", Version: 1},
		{Name: "AccountSuspended", PackageName: "v2", ImportPath: "example.com/events/account/v2", Version: 2},
		{Name: "CustomerOnboarded", PackageName: "v1", ImportPath: "example.com/events/customer/v1", Version: 1},
	}

	// Sort events as Discover/Generate does
	sortEvents(gen.events)

	// Baseline generation
	baseline, err := gen.generateCode()
	if err != nil {
		t.Fatalf("generateCode() failed: %v", err)
	}

	// Verify switch case order in FromESEvent is strictly sorted alphabetically
	expectedOrder := []string{
		`case "AccountSuspended":`,
		`case "CustomerOnboarded":`,
		`case "OrderCancelled":`,
		`case "OrderCreated":`,
		`case "PaymentReceived":`,
		`case "UserRegistered":`,
	}

	fromESEventIdx := strings.Index(baseline, "func FromESEvent(pe store.PersistedEvent)")
	if fromESEventIdx == -1 {
		t.Fatal("FromESEvent not found in generated code")
	}
	fromESEventCode := baseline[fromESEventIdx:]

	lastPos := 0
	for _, caseStr := range expectedOrder {
		pos := strings.Index(fromESEventCode, caseStr)
		if pos == -1 {
			t.Fatalf("expected switch case %s in FromESEvent", caseStr)
		}
		if pos < lastPos {
			t.Fatalf("switch case %s out of order; pos %d < lastPos %d", caseStr, pos, lastPos)
		}
		lastPos = pos
	}

	// Run repeatedly to verify deterministic output across runs
	for i := 0; i < 50; i++ {
		code, err := gen.generateCode()
		if err != nil {
			t.Fatalf("run %d generateCode() failed: %v", i, err)
		}
		if code != baseline {
			t.Fatalf("run %d produced non-deterministic code output", i)
		}
	}
}

func sortEvents(events []EventInfo) {
	for i := 0; i < len(events); i++ {
		for j := i + 1; j < len(events); j++ {
			if events[i].Name > events[j].Name || (events[i].Name == events[j].Name && events[i].Version > events[j].Version) {
				events[i], events[j] = events[j], events[i]
			}
		}
	}
}

func TestGenerator_DuplicatePackageAliasesAndUnknownErrorWrapping(t *testing.T) {
	gen := NewGenerator(&Config{
		OutputFile:  "event_mapping.gen.go",
		PackageName: "persistence",
	})
	gen.events = []EventInfo{
		{Name: "Alpha", PackageName: "events", ImportPath: "example.com/domain/a/events", Version: 1},
		{Name: "Beta", PackageName: "events", ImportPath: "example.com/domain/b/events", Version: 1},
	}

	code, err := gen.generateCode()
	if err != nil {
		t.Fatalf("generateCode() failed: %v", err)
	}
	for _, want := range []string{
		`events "example.com/domain/a/events"`,
		`events2 "example.com/domain/b/events"`,
		`store.ErrUnknownEvent`,
		`reflect.ValueOf(e)`,
		`reflect.TypeFor[T]()`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code missing %q:\n%s", want, code)
		}
	}
}

func TestParseCustomFieldSpecs(t *testing.T) {
	t.Run("empty returns nil", func(t *testing.T) {
		specs, err := ParseCustomFieldSpecs("")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(specs) != 0 {
			t.Fatalf("got %v, want empty", specs)
		}
	})

	t.Run("valid specs", func(t *testing.T) {
		specs, err := ParseCustomFieldSpecs("UserRegistered.Email, OrderCreated.v2.Total , UserEmailChanged.v10.NewEmail")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []CustomFieldSpec{
			{Event: "UserRegistered", Version: 0, Field: "Email"},
			{Event: "OrderCreated", Version: 2, Field: "Total"},
			{Event: "UserEmailChanged", Version: 10, Field: "NewEmail"},
		}
		if !reflect.DeepEqual(specs, want) {
			t.Fatalf("got %+v, want %+v", specs, want)
		}
	})

	malformed := []string{
		",",
		"   ",
		"UserRegistered.Email,",
		",UserRegistered.Email",
		"UserRegistered.Email,,Other.Field",
		"UserRegistered",
		"UserRegistered.",
		".Email",
		"UserRegistered.v0.Email",
		"UserRegistered.v01.Email",
		"UserRegistered.v-1.Email",
		"UserRegistered.V1.Email",
		"UserRegistered.1.Email",
		"UserRegistered.v1beta.Email",
		"UserRegistered.v1.Email.Extra",
		"Bad-Event.Field",
		"Event.Bad-Field",
		"Event.type",
		"type.Field",
		"User Registered.Email",
	}
	for _, raw := range malformed {
		t.Run("malformed_"+raw, func(t *testing.T) {
			if _, err := ParseCustomFieldSpecs(raw); err == nil {
				t.Fatalf("expected error for malformed spec %q", raw)
			}
		})
	}
}

func TestGenerator_ZeroCustomFieldsByteIdentical(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := Config{
		InputDir:    "../examples/eventmap-codegen/domain/user/events",
		OutputDir:   tmpDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "persistence",
		ModulePath:  "eventsalsa.dev/store/examples/eventmap-codegen/domain/user/events",
	}
	gen := NewGenerator(&cfg)
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover() failed: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate() failed: %v", err)
	}

	for _, name := range []string{"event_mapping.gen.go", "event_mapping.gen_test.go"} {
		wantBytes, err := os.ReadFile(filepath.Join("..", "examples", "eventmap-codegen", "infrastructure", "persistence", name))
		if err != nil {
			t.Fatalf("read baseline %s: %v", name, err)
		}
		gotBytes, err := os.ReadFile(filepath.Join(tmpDir, name))
		if err != nil {
			t.Fatalf("read generated %s: %v", name, err)
		}
		if !bytes.Equal(gotBytes, wantBytes) {
			t.Fatalf("%s diverged from baseline when len(CustomFields) == 0", name)
		}
	}
}

func TestGenerator_CustomFieldsValidationErrors(t *testing.T) {
	tmpDir := t.TempDir()
	eventsDir := filepath.Join(tmpDir, "events")
	sharedDir := filepath.Join(eventsDir, "shared")
	v1Dir := filepath.Join(eventsDir, "v1")
	v2Dir := filepath.Join(eventsDir, "v2")
	for _, dir := range []string{sharedDir, v1Dir, v2Dir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	writeTestFile(t, filepath.Join(sharedDir, "shared.go"), `package shared

type Audit struct {
	Actor string `+"`json:\"actor\"`"+`
}
`)

	writeTestFile(t, filepath.Join(v1Dir, "events.go"), `package v1

import "example.com/events/shared"

type deepMeta struct {
	DeepSecret string `+"`json:\"deep_secret\"`"+`
}

type baseInfo struct {
	deepMeta
	PrivateNote string `+"`json:\"private_note\"`"+`
}

type PublicBase struct {
	TenantID string `+"`json:\"tenant_id\"`"+`
}

type UserRegistered struct {
	Email  string `+"`json:\"email\"`"+`
	Hidden string `+"`json:\"-\"`"+`
}

type ChildEvent struct {
	PublicBase
	shared.Audit
	Email string `+"`json:\"email\"`"+`
}

type EmbeddedUnexportedEvent struct {
	baseInfo
	Email string `+"`json:\"email\"`"+`
}

type unexportedFieldType string

type BadTypeEvent struct {
	Secret unexportedFieldType `+"`json:\"secret\"`"+`
}
`)

	writeTestFile(t, filepath.Join(v2Dir, "events.go"), `package v2

type UserRegistered struct {
	Email   string `+"`json:\"email\"`"+`
	Country string `+"`json:\"country\"`"+`
}
`)

	cases := []struct {
		name      string
		specs     []CustomFieldSpec
		wantError string
	}{
		{
			name:      "unknown event",
			specs:     []CustomFieldSpec{{Event: "MissingEvent", Field: "Email"}},
			wantError: "unknown event",
		},
		{
			name:      "unknown version",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: 9, Field: "Email"}},
			wantError: "unknown version",
		},
		{
			name:      "unknown field on pinned version",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: 1, Field: "Country"}},
			wantError: "unknown field",
		},
		{
			name:      "unknown field across all versions",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: 0, Field: "NoSuchField"}},
			wantError: "matched zero versions",
		},
		{
			name:      "json dash field",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: 1, Field: "Hidden"}},
			wantError: `json:"-"`,
		},
		{
			name:      "json dash field via versionless spec",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: 0, Field: "Hidden"}},
			wantError: `json:"-"`,
		},
		{
			name: "duplicate exact specs",
			specs: []CustomFieldSpec{
				{Event: "UserRegistered", Version: 1, Field: "Email"},
				{Event: "UserRegistered", Version: 1, Field: "Email"},
			},
			wantError: "duplicate custom field spec",
		},
		{
			name: "overlapping versionless and versioned specs",
			specs: []CustomFieldSpec{
				{Event: "UserRegistered", Version: 0, Field: "Email"},
				{Event: "UserRegistered", Version: 1, Field: "Email"},
			},
			wantError: "duplicate custom field match",
		},
		{
			name:      "malformed empty event",
			specs:     []CustomFieldSpec{{Event: "", Version: 0, Field: "Email"}},
			wantError: "malformed custom field spec",
		},
		{
			name:      "malformed negative version",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: -1, Field: "Email"}},
			wantError: "malformed custom field spec",
		},
		{
			name:      "malformed invalid field identifier",
			specs:     []CustomFieldSpec{{Event: "UserRegistered", Version: 1, Field: "1bad"}},
			wantError: "malformed custom field spec",
		},
		{
			name:      "embedded struct field itself",
			specs:     []CustomFieldSpec{{Event: "ChildEvent", Version: 1, Field: "PublicBase"}},
			wantError: "embedded struct",
		},
		{
			name:      "promoted field from exported embedded struct",
			specs:     []CustomFieldSpec{{Event: "ChildEvent", Version: 1, Field: "TenantID"}},
			wantError: "embedded struct",
		},
		{
			name:      "promoted field from unexported embedded struct",
			specs:     []CustomFieldSpec{{Event: "EmbeddedUnexportedEvent", Version: 1, Field: "PrivateNote"}},
			wantError: "embedded struct",
		},
		{
			name:      "promoted field from nested embedded struct",
			specs:     []CustomFieldSpec{{Event: "EmbeddedUnexportedEvent", Version: 1, Field: "DeepSecret"}},
			wantError: "embedded struct",
		},
		{
			name:      "promoted field from cross-package embedded struct",
			specs:     []CustomFieldSpec{{Event: "ChildEvent", Version: 1, Field: "Actor"}},
			wantError: "embedded struct",
		},
		{
			name:      "customized event embedding unexported struct",
			specs:     []CustomFieldSpec{{Event: "EmbeddedUnexportedEvent", Version: 1, Field: "Email"}},
			wantError: "unexported struct",
		},
		{
			name:      "customized field referencing unexported type",
			specs:     []CustomFieldSpec{{Event: "BadTypeEvent", Version: 1, Field: "Secret"}},
			wantError: "unexported type",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(tmpDir, "out_"+strings.ReplaceAll(tc.name, " ", "_"))
			gen := NewGenerator(&Config{
				InputDir:     eventsDir,
				OutputDir:    outDir,
				OutputFile:   "event_mapping.gen.go",
				PackageName:  "generated",
				ModulePath:   "example.com/events",
				CustomFields: tc.specs,
			})
			if err := gen.Discover(); err != nil {
				t.Fatalf("Discover() failed: %v", err)
			}
			err := gen.Generate()
			if err == nil {
				t.Fatalf("Generate() succeeded, expected error containing %q", tc.wantError)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("Generate() error = %q, want substring %q", err.Error(), tc.wantError)
			}
			if _, statErr := os.Stat(outDir); !os.IsNotExist(statErr) {
				t.Fatalf("output directory %s should not exist on validation failure", outDir)
			}
		})
	}
}

func TestGenerator_CustomFieldsDeterminismWireTagsAndImports(t *testing.T) {
	tmpDir := t.TempDir()
	eventsDir := filepath.Join(tmpDir, "events")
	v1Dir := filepath.Join(eventsDir, "v1")
	v2Dir := filepath.Join(eventsDir, "v2")
	for _, dir := range []string{v1Dir, v2Dir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	writeTestFile(t, filepath.Join(v1Dir, "events.go"), `package v1

import (
	"net/netip"
	"time"

	dec "github.com/shopspring/decimal"
	"github.com/google/uuid"
	"example.com/normalonly"
	"example.com/unusedpkg"
)

type Status string

type PublicBase struct {
	Tenant string `+"`json:\"tenant\"`"+`
}

type PaymentCaptured struct {
	PublicBase
	ID          uuid.UUID         `+"`json:\"id\"`"+`
	Amount      dec.Decimal       `+"`json:\"amount,omitempty\"`"+`
	OmitDefault string            `+"`json:\",omitempty\"`"+`
	NoTag       string
	DashKey     string            `+"`json:\"-,\"`"+`
	Ignored     string            `+"`json:\"-\"`"+`
	ClientIP    netip.Addr        `+"`json:\"client_ip\"`"+`
	NormalExtra normalonly.Marker `+"`json:\"normal_extra,omitempty\" db:\"normal_extra\"`"+`
	Status      Status            `+"`json:\"status\"`"+`
	CreatedAt   time.Time         `+"`json:\"created_at\"`"+`
}

type UncustomizedEvent struct {
	Unused unusedpkg.Thing `+"`json:\"unused\"`"+`
	Note   string          `+"`json:\"note\"`"+`
}
`)

	writeTestFile(t, filepath.Join(v2Dir, "events.go"), `package v2

import dec "github.com/shopspring/decimal"

type PaymentCaptured struct {
	Amount dec.Decimal `+"`json:\"amount\"`"+`
	Memo   string      `+"`json:\"memo\"`"+`
}
`)

	specsA := []CustomFieldSpec{
		{Event: "PaymentCaptured", Version: 0, Field: "Amount"},
		{Event: "PaymentCaptured", Version: 1, Field: "OmitDefault"},
		{Event: "PaymentCaptured", Version: 1, Field: "NoTag"},
		{Event: "PaymentCaptured", Version: 1, Field: "DashKey"},
		{Event: "PaymentCaptured", Version: 1, Field: "ID"},
		{Event: "PaymentCaptured", Version: 1, Field: "Status"},
	}
	specsB := []CustomFieldSpec{
		{Event: "PaymentCaptured", Version: 1, Field: "Status"},
		{Event: "PaymentCaptured", Version: 1, Field: "ID"},
		{Event: "PaymentCaptured", Version: 1, Field: "DashKey"},
		{Event: "PaymentCaptured", Version: 1, Field: "NoTag"},
		{Event: "PaymentCaptured", Version: 1, Field: "OmitDefault"},
		{Event: "PaymentCaptured", Version: 0, Field: "Amount"},
	}

	outA := filepath.Join(tmpDir, "outA")
	outB := filepath.Join(tmpDir, "outB")

	for _, pair := range []struct {
		out   string
		specs []CustomFieldSpec
	}{
		{outA, specsA},
		{outB, specsB},
	} {
		gen := NewGenerator(&Config{
			InputDir:     eventsDir,
			OutputDir:    pair.out,
			OutputFile:   "event_mapping.gen.go",
			PackageName:  "generated",
			ModulePath:   "example.com/app/events",
			CustomFields: pair.specs,
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover() failed: %v", err)
		}
		if err := gen.Generate(); err != nil {
			t.Fatalf("Generate() failed: %v", err)
		}
	}

	genCodeA, err := os.ReadFile(filepath.Join(outA, "event_mapping.gen.go"))
	if err != nil {
		t.Fatalf("read outA gen: %v", err)
	}
	genCodeB, err := os.ReadFile(filepath.Join(outB, "event_mapping.gen.go"))
	if err != nil {
		t.Fatalf("read outB gen: %v", err)
	}
	if !bytes.Equal(genCodeA, genCodeB) {
		t.Fatal("generated code is not deterministic across differently ordered CustomFields")
	}

	testCodeA, err := os.ReadFile(filepath.Join(outA, "event_mapping.gen_test.go"))
	if err != nil {
		t.Fatalf("read outA test: %v", err)
	}
	testCodeB, err := os.ReadFile(filepath.Join(outB, "event_mapping.gen_test.go"))
	if err != nil {
		t.Fatalf("read outB test: %v", err)
	}
	if !bytes.Equal(testCodeA, testCodeB) {
		t.Fatal("generated test code is not deterministic across differently ordered CustomFields")
	}

	code := string(genCodeA)
	for _, want := range []string{
		`"context"`,
		`"net/netip"`,
		`dec "github.com/shopspring/decimal"`,
		`uuid2 "github.com/google/uuid"`,
		`normalonly "example.com/normalonly"`,
		`type FieldCodec[D any, E any, V any] struct`,
		`type CustomCodecs[D any] struct`,
		`PaymentCapturedV1Amount`,
		`FieldCodec[D, v1.PaymentCaptured, dec.Decimal]`,
		`PaymentCapturedV1ID`,
		`FieldCodec[D, v1.PaymentCaptured, uuid2.UUID]`,
		`PaymentCapturedV1Status`,
		`FieldCodec[D, v1.PaymentCaptured, v1.Status]`,
		`PaymentCapturedV2Amount`,
		`FieldCodec[D, v2.PaymentCaptured, dec.Decimal]`,
		`func (c CustomCodecs[D]) Validate() error`,
		`type Codec[D any] struct`,
		`func NewCodec[D any](custom CustomCodecs[D]) (*Codec[D], error)`,
		`func (c *Codec[D]) Encode(ctx context.Context, dep D, streamType, streamID string, event any, opts ...Option) (store.Event, error)`,
		`func (c *Codec[D]) Decode(ctx context.Context, dep D, pe store.PersistedEvent) (any, error)`,
		`func DecodeAs[T any, D any](ctx context.Context, c *Codec[D], dep D, pe store.PersistedEvent) (T, error)`,
		`type wirePaymentCapturedV1 struct`,
		`v1.PublicBase`,
		"Amount      json.RawMessage   `json:\"amount\"`",
		"OmitDefault json.RawMessage   `json:\"OmitDefault\"`",
		"NoTag       json.RawMessage   `json:\"NoTag\"`",
		"DashKey     json.RawMessage   `json:\"-,\"`",
		"Ignored     string            `json:\"-\"`",
		"NormalExtra normalonly.Marker `json:\"normal_extra,omitempty\" db:\"normal_extra\"`",
		`type wirePaymentCapturedV2 struct`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code missing %q\n--- CODE ---\n%s", want, code)
		}
	}

	if strings.Contains(code, "example.com/unusedpkg") {
		t.Errorf("generated code should not import unusedpkg from uncustomized event:\n%s", code)
	}

	// Verify sorted order of fields in CustomCodecs[D]
	idxV1Amount := strings.Index(code, "PaymentCapturedV1Amount")
	idxV1Dash := strings.Index(code, "PaymentCapturedV1DashKey")
	idxV1ID := strings.Index(code, "PaymentCapturedV1ID")
	idxV1NoTag := strings.Index(code, "PaymentCapturedV1NoTag")
	idxV1Omit := strings.Index(code, "PaymentCapturedV1OmitDefault")
	idxV1Status := strings.Index(code, "PaymentCapturedV1Status")
	idxV2Amount := strings.Index(code, "PaymentCapturedV2Amount")
	order := []int{idxV1Amount, idxV1Dash, idxV1ID, idxV1NoTag, idxV1Omit, idxV1Status, idxV2Amount}
	for i := 1; i < len(order); i++ {
		if order[i] <= order[i-1] {
			t.Fatalf("CustomCodecs fields not sorted: positions %v", order)
		}
	}

	// Generated test file must import custom field deps (dec, uuid2) but NOT normalonly or netip or unusedpkg
	testCode := string(testCodeA)
	for _, want := range []string{
		`dec "github.com/shopspring/decimal"`,
		`uuid2 "github.com/google/uuid"`,
		`func TestCodec(t *testing.T)`,
		`func TestLegacyHelpersFailClosedOnCustomEvents(t *testing.T)`,
	} {
		if !strings.Contains(testCode, want) {
			t.Errorf("generated test missing %q", want)
		}
	}
	for _, unwanted := range []string{"example.com/normalonly", "net/netip", "example.com/unusedpkg"} {
		if strings.Contains(testCode, unwanted) {
			t.Errorf("generated test should not import %q", unwanted)
		}
	}
}

func TestBuildImportPath(t *testing.T) {
	t.Run("joins ModulePath with slash relative path", func(t *testing.T) {
		inputDir := t.TempDir()
		gen := NewGenerator(&Config{
			InputDir:   inputDir,
			ModulePath: "example.com/app/events",
		})

		gotRoot, err := gen.buildImportPath(filepath.Join(inputDir, "created.go"))
		if err != nil {
			t.Fatalf("buildImportPath(root) error: %v", err)
		}
		if gotRoot != "example.com/app/events" {
			t.Fatalf("got %q, want %q", gotRoot, "example.com/app/events")
		}

		gotSub, err := gen.buildImportPath(filepath.Join(inputDir, "v1", "nested", "created.go"))
		if err != nil {
			t.Fatalf("buildImportPath(subdir) error: %v", err)
		}
		if gotSub != "example.com/app/events/v1/nested" {
			t.Fatalf("got %q, want %q", gotSub, "example.com/app/events/v1/nested")
		}
	})

	t.Run("returns slash path relative to cwd when ModulePath is empty", func(t *testing.T) {
		inputDir := t.TempDir()
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatalf("os.Getwd: %v", err)
		}
		subDir := filepath.Join(inputDir, "v2")
		gen := NewGenerator(&Config{
			InputDir: inputDir,
		})

		got, err := gen.buildImportPath(filepath.Join(subDir, "created.go"))
		if err != nil {
			t.Fatalf("buildImportPath() error: %v", err)
		}
		wantRel, err := filepath.Rel(cwd, subDir)
		if err != nil {
			t.Fatalf("filepath.Rel: %v", err)
		}
		want := filepath.ToSlash(wantRel)
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("rejects empty InputDir", func(t *testing.T) {
		gen := NewGenerator(&Config{ModulePath: "example.com/events"})
		if _, err := gen.buildImportPath("/tmp/events/a.go"); err == nil || !strings.Contains(err.Error(), "input directory must not be empty") {
			t.Fatalf("buildImportPath() err = %v, want empty input directory error", err)
		}
	})

	t.Run("rejects file escaping InputDir", func(t *testing.T) {
		inputDir := t.TempDir()
		otherDir := t.TempDir()
		gen := NewGenerator(&Config{
			InputDir:   inputDir,
			ModulePath: "example.com/events",
		})
		if _, err := gen.buildImportPath(filepath.Join(otherDir, "escape.go")); err == nil || !strings.Contains(err.Error(), "outside input directory") {
			t.Fatalf("buildImportPath() err = %v, want outside input directory error", err)
		}
	})

	t.Run("propagates error through discoverFile", func(t *testing.T) {
		inputDir := t.TempDir()
		otherDir := t.TempDir()
		filePath := filepath.Join(otherDir, "escape.go")
		writeTestFile(t, filePath, "package events\ntype Escaped struct{}\n")
		gen := NewGenerator(&Config{
			InputDir:   inputDir,
			ModulePath: "example.com/events",
		})
		if err := gen.discoverFile(filePath); err == nil || !strings.Contains(err.Error(), "outside input directory") {
			t.Fatalf("discoverFile() err = %v, want outside input directory error", err)
		}
	})
}

func TestTypeToString(t *testing.T) {
	gen := NewGenerator(&Config{})

	t.Run("rejects nil expression", func(t *testing.T) {
		if _, err := gen.typeToString(nil); err == nil || !strings.Contains(err.Error(), "nil type expression") {
			t.Fatalf("typeToString(nil) err = %v, want nil type expression", err)
		}
	})

	t.Run("renders fixed arrays and complex AST types accurately", func(t *testing.T) {
		cases := []struct {
			expr string
			want string
		}{
			{"[4]byte", "[4]byte"},
			{"[N + 1]other.T", "[N + 1]other.T"},
			{"func(a int, b ...string) (error)", "func(a int, b ...string) error"},
			{"chan<- int", "chan<- int"},
			{"struct{ X int }", "struct{ X int }"},
			{"interface{ Run() error }", "interface{ Run() error }"},
			{"Box[string, int]", "Box[string, int]"},
		}
		for _, tc := range cases {
			expr, err := parser.ParseExpr(tc.expr)
			if err != nil {
				t.Fatalf("ParseExpr(%q): %v", tc.expr, err)
			}
			got, err := gen.typeToString(expr)
			if err != nil {
				t.Fatalf("typeToString(%q) unexpected error: %v", tc.expr, err)
			}
			if got != tc.want {
				t.Errorf("typeToString(%q) = %q, want %q", tc.expr, got, tc.want)
			}
		}
	})

	t.Run("propagates nil expression error through extractFields and recordDiscoveredStruct", func(t *testing.T) {
		st := &ast.StructType{
			Fields: &ast.FieldList{
				List: []*ast.Field{
					{
						Names: []*ast.Ident{ast.NewIdent("Broken")},
						Type:  nil,
					},
				},
			},
		}
		if _, err := gen.extractFields(st); err == nil || !strings.Contains(err.Error(), "nil type expression") {
			t.Fatalf("extractFields() err = %v, want nil type expression", err)
		}
		gen.structsByPkg["example.com/events"] = make(map[string]discoveredStruct)
		spec := &ast.TypeSpec{Name: ast.NewIdent("Ev"), Type: st}
		if err := gen.recordDiscoveredStruct(spec, st, "events", "example.com/events", 1, nil); err == nil || !strings.Contains(err.Error(), "nil type expression") {
			t.Fatalf("recordDiscoveredStruct() err = %v, want nil type expression", err)
		}
	})
}

func TestRenderSelectorExpr_MissingAlias(t *testing.T) {
	sel := &ast.SelectorExpr{
		X:   ast.NewIdent("other"),
		Sel: ast.NewIdent("Value"),
	}
	imports := []fileImportInfo{{path: "example.com/other"}}
	if _, err := renderSelectorExpr(sel, imports, map[string]string{}); err == nil || !strings.Contains(err.Error(), "missing import alias") {
		t.Fatalf("renderSelectorExpr() err = %v, want missing import alias", err)
	}
}

func TestExtractFileImports_Errors(t *testing.T) {
	cases := []struct {
		name    string
		imports []*ast.ImportSpec
		wantErr string
	}{
		{
			name:    "nil import spec",
			imports: []*ast.ImportSpec{nil},
			wantErr: "nil path",
		},
		{
			name:    "nil import path",
			imports: []*ast.ImportSpec{{Path: nil}},
			wantErr: "nil path",
		},
		{
			name:    "malformed quoted import path",
			imports: []*ast.ImportSpec{{Path: &ast.BasicLit{Kind: token.STRING, Value: `"unterminated`}}},
			wantErr: "invalid import path literal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &ast.File{
				Name:    ast.NewIdent("events"),
				Imports: tc.imports,
			}
			if _, err := extractFileImports(f); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("extractFileImports() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseFieldJSONTag_Errors(t *testing.T) {
	if _, err := parseFieldJSONTag("`unterminated"); err == nil || !strings.Contains(err.Error(), "invalid struct tag literal") {
		t.Fatalf("parseFieldJSONTag() err = %v, want invalid struct tag literal", err)
	}

	gen := NewGenerator(&Config{})
	st := &ast.StructType{
		Fields: &ast.FieldList{
			List: []*ast.Field{
				{
					Names: []*ast.Ident{ast.NewIdent("BadTag")},
					Type:  ast.NewIdent("string"),
					Tag:   &ast.BasicLit{Kind: token.STRING, Value: "`unterminated"},
				},
			},
		},
	}
	if _, err := gen.extractFields(st); err == nil || !strings.Contains(err.Error(), "invalid struct tag literal") {
		t.Fatalf("extractFields() err = %v, want invalid struct tag literal", err)
	}
}

func TestExtractFields_UnifiedJSONTagParsing(t *testing.T) {
	const src = `package events
type Sample struct {
	Normal        string ` + "`json:\"normal\"`" + `
	WithOmit      string ` + "`json:\"with_omit,omitempty\"`" + `
	OmitMultiOpt  string ` + "`json:\"multi,string,omitempty\"`" + `
	OmitSubstring string ` + "`json:\"my_omitempty\"`" + `
	OmitAsKey     string ` + "`json:\"omitempty\"`" + `
	OmitOptPrefix string ` + "`json:\"foo,omitemptyx\"`" + `
	DashIgnored   string ` + "`json:\"-\"`" + `
	DashKey       string ` + "`json:\"-,\"`" + `
	OmitDefault   string ` + "`json:\",omitempty\"`" + `
	EmptyJSON     string ` + "`json:\"\"`" + `
	OtherTagOnly  string ` + "`db:\"json:\\\"fake\\\"\"`" + `
	NoTag         string
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample.go", src, 0)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	genDecl, ok := file.Decls[0].(*ast.GenDecl)
	if !ok {
		t.Fatalf("expected *ast.GenDecl, got %T", file.Decls[0])
	}
	typeSpec, ok := genDecl.Specs[0].(*ast.TypeSpec)
	if !ok {
		t.Fatalf("expected *ast.TypeSpec, got %T", genDecl.Specs[0])
	}
	structType, ok := typeSpec.Type.(*ast.StructType)
	if !ok {
		t.Fatalf("expected *ast.StructType, got %T", typeSpec.Type)
	}

	gen := NewGenerator(&Config{})
	fields, err := gen.extractFields(structType)
	if err != nil {
		t.Fatalf("extractFields: %v", err)
	}

	byName := make(map[string]FieldInfo, len(fields))
	for _, f := range fields {
		byName[f.Name] = f
	}

	cases := []struct {
		name     string
		jsonTag  string
		wireKey  string
		optional bool
		ignored  bool
	}{
		{name: "Normal", jsonTag: "normal", wireKey: "normal"},
		{name: "WithOmit", jsonTag: "with_omit", wireKey: "with_omit", optional: true},
		{name: "OmitMultiOpt", jsonTag: "multi", wireKey: "multi", optional: true},
		{name: "OmitSubstring", jsonTag: "my_omitempty", wireKey: "my_omitempty", optional: false},
		{name: "OmitAsKey", jsonTag: "omitempty", wireKey: "omitempty", optional: false},
		{name: "OmitOptPrefix", jsonTag: "foo", wireKey: "foo", optional: false},
		{name: "DashIgnored", jsonTag: "-", wireKey: "", optional: false, ignored: true},
		{name: "DashKey", jsonTag: "-", wireKey: "-", optional: false, ignored: false},
		{name: "OmitDefault", jsonTag: "", wireKey: "", optional: true, ignored: false},
		{name: "EmptyJSON", jsonTag: "", wireKey: "", optional: false, ignored: false},
		{name: "OtherTagOnly", jsonTag: "", wireKey: "", optional: false, ignored: false},
		{name: "NoTag", jsonTag: "", wireKey: "", optional: false, ignored: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, exists := byName[tc.name]
			if !exists {
				t.Fatalf("missing field %s", tc.name)
			}
			if f.JSONTag != tc.jsonTag {
				t.Errorf("JSONTag = %q, want %q", f.JSONTag, tc.jsonTag)
			}
			if f.jsonWireKey != tc.wireKey {
				t.Errorf("jsonWireKey = %q, want %q", f.jsonWireKey, tc.wireKey)
			}
			if f.Optional != tc.optional {
				t.Errorf("Optional = %v, want %v", f.Optional, tc.optional)
			}
			if f.jsonIgnored != tc.ignored {
				t.Errorf("jsonIgnored = %v, want %v", f.jsonIgnored, tc.ignored)
			}
		})
	}
}

func TestRenderASTExpr_NilExpressions(t *testing.T) {
	cases := []struct {
		name string
		expr ast.Expr
	}{
		{name: "direct nil", expr: nil},
		{name: "nested star nil", expr: &ast.StarExpr{X: nil}},
		{name: "nested array elt nil", expr: &ast.ArrayType{Elt: nil}},
		{name: "nested map value nil", expr: &ast.MapType{Key: ast.NewIdent("string"), Value: nil}},
		{name: "nested paren nil", expr: &ast.ParenExpr{X: nil}},
		{name: "nested chan nil", expr: &ast.ChanType{Dir: ast.SEND, Value: nil}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := renderASTExpr(tc.expr, "events", nil, nil); err == nil || !strings.Contains(err.Error(), "nil type expression") {
				t.Fatalf("renderASTExpr(%s) err = %v, want nil type expression", tc.name, err)
			}
		})
	}
}

func TestFormatASTFallback(t *testing.T) {
	if got := formatASTFallback(nil); got != "<nil>" {
		t.Fatalf("formatASTFallback(nil) = %q, want %q", got, "<nil>")
	}
	if got := formatASTFallback(ast.NewIdent("MyType")); got != "MyType" {
		t.Fatalf("formatASTFallback(MyType) = %q, want %q", got, "MyType")
	}
	if got := formatASTFallback(&ast.StarExpr{X: ast.NewIdent("Foo")}); got != "*Foo" {
		t.Fatalf("formatASTFallback(*Foo) = %q, want %q", got, "*Foo")
	}
}

func TestImportAliasAndSanitizationValidation(t *testing.T) {
	t.Run("resolveImportAliases rejects invalid events", func(t *testing.T) {
		cases := []struct {
			name    string
			events  []EventInfo
			wantErr string
		}{
			{
				name:    "empty import path",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "events", ImportPath: ""}},
				wantErr: "import path must not be empty",
			},
			{
				name:    "whitespace import path",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "events", ImportPath: "   "}},
				wantErr: "import path must not be empty",
			},
			{
				name:    "empty package name",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "", ImportPath: "example.com/a"}},
				wantErr: "invalid package name",
			},
			{
				name:    "blank identifier package name",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "_", ImportPath: "example.com/a"}},
				wantErr: "invalid package name",
			},
			{
				name:    "keyword package name",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "type", ImportPath: "example.com/a"}},
				wantErr: "invalid package name",
			},
			{
				name:    "invalid import alias",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "events", ImportPath: "example.com/a", ImportAlias: "1bad"}},
				wantErr: "invalid import alias",
			},
			{
				name:    "blank import alias",
				events:  []EventInfo{{Name: "E", Version: 1, PackageName: "events", ImportPath: "example.com/a", ImportAlias: "_"}},
				wantErr: "invalid import alias",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gen := NewGenerator(&Config{PackageName: "generated"})
				gen.events = tc.events
				if _, _, err := gen.resolveImportAliasesWithReserved(false); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("resolveImportAliasesWithReserved() err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("eventPkgAlias fails on missing path or invalid alias", func(t *testing.T) {
		evMissing := &EventInfo{Name: "E", Version: 1, PackageName: "fallback", ImportPath: "example.com/missing"}
		if _, err := eventPkgAlias(evMissing, map[string]string{}); err == nil || !strings.Contains(err.Error(), "missing import alias") {
			t.Fatalf("eventPkgAlias(missing) err = %v, want missing import alias", err)
		}
		evBadAlias := &EventInfo{Name: "E", Version: 1, PackageName: "pkg", ImportPath: "example.com/a", ImportAlias: "_"}
		if _, err := eventPkgAlias(evBadAlias, map[string]string{"example.com/a": "pkg"}); err == nil || !strings.Contains(err.Error(), "invalid import alias") {
			t.Fatalf("eventPkgAlias(bad alias) err = %v, want invalid import alias", err)
		}
		evGoodAlias := &EventInfo{Name: "E", Version: 1, PackageName: "pkg", ImportPath: "example.com/a", ImportAlias: "custom"}
		got, err := eventPkgAlias(evGoodAlias, map[string]string{"example.com/a": "pkg"})
		if err != nil || got != "custom" {
			t.Fatalf("eventPkgAlias(good alias) = (%q, %v), want (\"custom\", nil)", got, err)
		}
	})

	t.Run("sanitizePkgIdent", func(t *testing.T) {
		valid := []struct {
			in   string
			want string
		}{
			{"v1", "v1"},
			{"123foo", "foo"},
			{"2024_pkg", "_pkg"},
			{"go-money", "gomoney"},
			{"12_3", "_3"},
		}
		for _, tc := range valid {
			got, err := sanitizePkgIdent(tc.in)
			if err != nil {
				t.Fatalf("sanitizePkgIdent(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("sanitizePkgIdent(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}

		for _, bad := range []string{"", "123", "---", "_", "type"} {
			if _, err := sanitizePkgIdent(bad); err == nil {
				t.Errorf("sanitizePkgIdent(%q) expected error, got nil", bad)
			}
		}
	})

	t.Run("assignExtraAliases propagates sanitize error", func(t *testing.T) {
		_, err := assignExtraAliases(
			map[string]string{"example.com/123": "_"},
			map[string]string{},
			map[string]struct{}{},
		)
		if err == nil || !strings.Contains(err.Error(), "cannot derive valid package identifier") {
			t.Fatalf("assignExtraAliases() err = %v, want sanitize error", err)
		}
	})
}

func TestGenerateTestErrorCases_EmptyEventsReturnsError(t *testing.T) {
	gen := NewGenerator(&Config{PackageName: "generated"})
	if _, err := gen.generateTestErrorCases(); err == nil || !strings.Contains(err.Error(), "no events discovered") {
		t.Fatalf("generateTestErrorCases() err = %v, want no events discovered", err)
	}
}

func TestGenerator_EmptyEventsNoUnusedImportsTemplate(t *testing.T) {
	gen := NewGenerator(&Config{
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
	})
	code, err := gen.generateCode()
	if err != nil {
		t.Fatalf("generateCode() failed: %v", err)
	}
	for _, want := range []string{
		"func getEventVersion(e any) (int, error)",
		"return 0, fmt.Errorf(\"%w: unknown event type %T\", store.ErrUnknownEvent, e)",
		"\"strings\"",
		"store.ErrEmptyCausationID",
		"store.ErrEmptyTraceID",
		"if options.err != nil",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code missing %q:\n%s", want, code)
		}
	}
	// Verify every imported package is referenced in the generated body (zero unused imports).
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "event_mapping.gen.go", code, parser.AllErrors)
	if err != nil {
		t.Fatalf("ParseFile empty events generated code: %v", err)
	}
	bodyIdx := strings.Index(code, "// Option is a functional option")
	if bodyIdx == -1 {
		t.Fatal("missing body marker in generated code")
	}
	body := code[bodyIdx:]
	for _, imp := range parsed.Imports {
		pkgPath := strings.Trim(imp.Path.Value, `"`)
		pkgName := filepath.Base(pkgPath)
		if imp.Name != nil {
			pkgName = imp.Name.Name
		} else if pkgPath == "encoding/json" {
			pkgName = "json"
		}
		if !strings.Contains(body, pkgName+".") {
			t.Errorf("unused import %q (%s) in empty-events generated code", pkgPath, pkgName)
		}
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
