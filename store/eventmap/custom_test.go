package eventmap_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/store/eventmap"
)

func setupCustomTestModule(t *testing.T, moduleName string) (modRoot, outDir string) {
	t.Helper()

	modRoot = t.TempDir()
	outDir = filepath.Join(modRoot, "generated")

	repoStoreDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs store dir: %v", err)
	}

	goMod := "module " + moduleName + "\n\n" +
		"go 1.27.4\n\n" +
		"require eventsalsa.dev/store v0.0.0\n\n" +
		"replace eventsalsa.dev/store => " + repoStoreDir + "\n"
	writeFile(t, filepath.Join(modRoot, "go.mod"), goMod)
	if sumBytes, sumErr := os.ReadFile(filepath.Join(repoStoreDir, "go.sum")); sumErr == nil {
		writeFile(t, filepath.Join(modRoot, "go.sum"), string(sumBytes))
	}
	return modRoot, outDir
}

func TestGenerate_CustomContextPackageAlias(t *testing.T) {
	t.Parallel()

	const modName = "example.com/customctxtest"
	modRoot, outDir := setupCustomTestModule(t, modName)
	eventsDir := filepath.Join(modRoot, "events")
	writeFile(t, filepath.Join(eventsDir, "context", "events.go"), `package context

type Created struct {
	Email string `+"`json:\"email\"`"+`
}

type Plain struct {
	Note string `+"`json:\"note\"`"+`
}
`)

	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:     eventsDir,
		OutputDir:    outDir,
		OutputFile:   "event_mapping.gen.go",
		PackageName:  "generated",
		ModulePath:   modName + "/events",
		CustomFields: []eventmap.CustomFieldSpec{{Event: "Created", Field: "Email"}},
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	for _, name := range []string{"event_mapping.gen.go", "event_mapping.gen_test.go"} {
		data, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		code := string(data)
		if !strings.Contains(code, `context2 "`+modName+`/events/context"`) {
			t.Fatalf("%s missing aliased context2 import:\n%s", name, code)
		}
		for _, bad := range []string{"context.Created", "context.Plain"} {
			if strings.Contains(code, bad) {
				t.Fatalf("%s contains mismatched reference %q:\n%s", name, bad, code)
			}
		}
		if !strings.Contains(code, "context2.Created") || !strings.Contains(code, "context2.Plain") {
			t.Fatalf("%s missing context2 event references:\n%s", name, code)
		}
	}

	runGeneratedGoTest(t, modRoot)
}

func TestGenerate_CustomASTFallbackTypesAndDotImports(t *testing.T) {
	t.Parallel()

	t.Run("qualifies func interface and array length expressions", func(t *testing.T) {
		t.Parallel()

		const modName = "example.com/customasttest"
		modRoot, outDir := setupCustomTestModule(t, modName)
		eventsDir := filepath.Join(modRoot, "events")
		writeFile(t, filepath.Join(modRoot, "other", "types.go"), `package other

type T struct {
	V int
}

type Iface interface {
	Tag() string
}
`)
		writeFile(t, filepath.Join(eventsDir, "context", "events.go"), `package context

import "`+modName+`/other"

type LocalType string

const LocalSize = 2

type CallbackEvent struct {
	Email string `+"`json:\"email\"`"+`
	Fn    func(LocalType) other.T `+"`json:\"-\"`"+`
	VarFn func(x LocalType, ys ...other.T) (out LocalType, err error) `+"`json:\"-\"`"+`
	Iface interface {
		Handle(LocalType) other.T
		other.Iface
	} `+"`json:\"-\"`"+`
	Fixed [LocalSize + 1]other.T `+"`json:\"-\"`"+`
}
`)

		gen := eventmap.NewGenerator(&eventmap.Config{
			InputDir:     eventsDir,
			OutputDir:    outDir,
			OutputFile:   "event_mapping.gen.go",
			PackageName:  "generated",
			ModulePath:   modName + "/events",
			CustomFields: []eventmap.CustomFieldSpec{{Event: "CallbackEvent", Field: "Email"}},
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if err := gen.Generate(); err != nil {
			t.Fatalf("Generate: %v", err)
		}

		data, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if err != nil {
			t.Fatalf("read generated file: %v", err)
		}
		code := string(data)
		for _, want := range []string{
			"func(context2.LocalType) other.T",
			"func(x context2.LocalType, ys ...other.T) (out context2.LocalType, err error)",
			"Handle(context2.LocalType) other.T",
			"other.Iface",
			"[context2.LocalSize + 1]other.T",
		} {
			if !strings.Contains(code, want) {
				t.Fatalf("generated code missing %q:\n%s", want, code)
			}
		}

		runGeneratedGoTest(t, modRoot)
	})

	t.Run("rejects dot import and unqualifiable signatures", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			src     string
			wantErr string
		}{
			{
				name: "dot import on customized event",
				src: `package events

import . "example.com/customerr/other"

type Created struct {
	Email string ` + "`json:\"email\"`" + `
	Other OtherType ` + "`json:\"other\"`" + `
}
`,
				wantErr: "dot-import",
			},
			{
				name: "func referencing unexported local type",
				src: `package events

type secret string

type Created struct {
	Email string ` + "`json:\"email\"`" + `
	Fn    func(secret) error ` + "`json:\"-\"`" + `
}
`,
				wantErr: "unexported type",
			},
			{
				name: "interface with unexported method",
				src: `package events

type Created struct {
	Email string ` + "`json:\"email\"`" + `
	Iface interface {
		hidden()
	} ` + "`json:\"-\"`" + `
}
`,
				wantErr: "unexported method",
			},
			{
				name: "interface with unsupported member",
				src: `package events

type Created struct {
	Email string ` + "`json:\"email\"`" + `
	Iface interface {
		~string
	} ` + "`json:\"-\"`" + `
}
`,
				wantErr: "unsupported type expression",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				eventsDir := t.TempDir()
				writeFile(t, filepath.Join(eventsDir, "events.go"), tc.src)
				gen := eventmap.NewGenerator(&eventmap.Config{
					InputDir:     eventsDir,
					OutputDir:    t.TempDir(),
					OutputFile:   "event_mapping.gen.go",
					PackageName:  "generated",
					ModulePath:   "example.com/customerr/events",
					CustomFields: []eventmap.CustomFieldSpec{{Event: "Created", Field: "Email"}},
				})
				if err := gen.Discover(); err != nil {
					t.Fatalf("Discover: %v", err)
				}
				err := gen.Generate()
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Generate() err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})
}

func TestGenerate_CustomShadowedDirectField(t *testing.T) {
	t.Parallel()

	const modName = "example.com/customshadowtest"
	modRoot, outDir := setupCustomTestModule(t, modName)
	eventsDir := filepath.Join(modRoot, "events")
	writeFile(t, filepath.Join(eventsDir, "events.go"), `package events

type Base struct {
	Email string `+"`json:\"email\"`"+`
	Note  string `+"`json:\"note\"`"+`
}

type Child struct {
	Base
	Email string `+"`json:\"email\"`"+`
}
`)

	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:     eventsDir,
		OutputDir:    outDir,
		OutputFile:   "event_mapping.gen.go",
		PackageName:  "generated",
		ModulePath:   modName + "/events",
		CustomFields: []eventmap.CustomFieldSpec{{Event: "Child", Field: "Email"}},
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	writeFile(t, filepath.Join(outDir, "shadow_behavior_test.go"), `package generated

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"uuid"

	"eventsalsa.dev/store"

	events "`+modName+`/events"
)

func TestShadowedDirectFieldRoundTrip(t *testing.T) {
	codec, err := NewCodec(CustomCodecs[struct{}]{
		ChildV1Email: FieldCodec[struct{}, events.Child, string]{
			Encode: func(_ context.Context, _ struct{}, _, _ string, _ events.Child, val string) (json.RawMessage, error) {
				return json.Marshal("ENC:" + val)
			},
			Decode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
				var s string
				if err := json.Unmarshal(raw, &s); err != nil {
					return "", err
				}
				return strings.TrimPrefix(s, "ENC:"), nil
			},
		},
	})
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}

	ctx := context.Background()
	in := events.Child{
		Base:  events.Base{Email: "base@example.com", Note: "kept"},
		Email: "direct@example.com",
	}
	ev, err := codec.Encode(ctx, struct{}{}, "User", "u-1", in)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(string(ev.Payload), "ENC:direct@example.com") {
		t.Fatalf("expected direct Email to be custom-encoded, got payload %s", string(ev.Payload))
	}

	pe := store.PersistedEvent{
		StreamType: ev.StreamType, StreamID: ev.StreamID, EventType: ev.EventType,
		EventVersion: ev.EventVersion, EventID: uuid.New(), Payload: ev.Payload, Metadata: ev.Metadata,
	}
	got, err := DecodeAs[events.Child](ctx, codec, struct{}{}, pe)
	if err != nil {
		t.Fatalf("DecodeAs: %v", err)
	}
	if got.Email != "direct@example.com" || got.Note != "kept" {
		t.Fatalf("unexpected decoded event: %+v", got)
	}
}
`)

	runGeneratedGoTest(t, modRoot)

	// Unshadowed promoted field must still be rejected.
	embGen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:     eventsDir,
		OutputDir:    t.TempDir(),
		OutputFile:   "event_mapping.gen.go",
		PackageName:  "generated",
		ModulePath:   modName + "/events",
		CustomFields: []eventmap.CustomFieldSpec{{Event: "Child", Field: "Note"}},
	})
	if err := embGen.Discover(); err != nil {
		t.Fatalf("Discover embGen: %v", err)
	}
	err := embGen.Generate()
	if err == nil || !strings.Contains(err.Error(), "embedded struct") {
		t.Fatalf("Generate() for unshadowed embedded field err = %v, want embedded struct", err)
	}
}
