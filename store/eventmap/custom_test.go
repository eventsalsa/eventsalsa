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

func TestGenerate_MetadataNormalizationAndCloning(t *testing.T) {
	t.Parallel()

	t.Run("standard", func(t *testing.T) {
		t.Parallel()

		const modName = "example.com/stdmetadatatest"
		modRoot, outDir := setupCustomTestModule(t, modName)
		eventsDir := filepath.Join(modRoot, "events")
		writeFile(t, filepath.Join(eventsDir, "v1", "events.go"), `package v1

type ItemAdded struct {
	ID string `+"`json:\"id\"`"+`
}
`)

		gen := eventmap.NewGenerator(&eventmap.Config{
			InputDir:    eventsDir,
			OutputDir:   outDir,
			OutputFile:  "event_mapping.gen.go",
			PackageName: "generated",
			ModulePath:  modName + "/events",
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if err := gen.Generate(); err != nil {
			t.Fatalf("Generate: %v", err)
		}

		writeFile(t, filepath.Join(outDir, "metadata_test.go"), `package generated

import (
	"testing"

	v1 "`+modName+`/events/v1"
)

func TestMetadataNormalizationAndCloning(t *testing.T) {
	items := []v1.ItemAdded{{ID: "1"}, {ID: "2"}}

	for _, tc := range []struct {
		name string
		opts []Option
	}{
		{name: "omitted", opts: nil},
		{name: "nil", opts: []Option{WithMetadata(nil)}},
		{name: "empty", opts: []Option{WithMetadata([]byte{})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs, err := ToESEvents("Cart", "c-1", items, tc.opts...)
			if err != nil {
				t.Fatalf("ToESEvents: %v", err)
			}
			for i, ev := range evs {
				if string(ev.Metadata) != "{}" {
					t.Fatalf("evs[%d].Metadata = %q, want %q", i, string(ev.Metadata), "{}")
				}
			}
			evs[0].Metadata[0] = '['
			if string(evs[1].Metadata) != "{}" {
				t.Fatalf("mutating evs[0].Metadata changed evs[1].Metadata to %q", string(evs[1].Metadata))
			}

			single, err := ToItemAddedV1("Cart", "c-1", items[0], tc.opts...)
			if err != nil {
				t.Fatalf("ToItemAddedV1: %v", err)
			}
			if string(single.Metadata) != "{}" {
				t.Fatalf("ToItemAddedV1 Metadata = %q, want %q", string(single.Metadata), "{}")
			}
		})
	}

	orig := []byte(`+"`{\"key\":\"value\"}`"+`)
	opt := WithMetadata(orig)
	orig[8] = 'Z'

	evs, err := ToESEvents("Cart", "c-1", items, opt)
	if err != nil {
		t.Fatalf("ToESEvents with metadata: %v", err)
	}
	const want = `+"`{\"key\":\"value\"}`"+`
	if string(evs[0].Metadata) != want || string(evs[1].Metadata) != want {
		t.Fatalf("metadata mutated via orig: got %q and %q, want %q", evs[0].Metadata, evs[1].Metadata, want)
	}

	evs[0].Metadata[8] = 'X'
	if string(evs[1].Metadata) != want {
		t.Fatalf("mutating evs[0].Metadata affected evs[1].Metadata: got %q", evs[1].Metadata)
	}
	if string(orig) != `+"`{\"key\":\"Zalue\"}`"+` {
		t.Fatalf("orig unexpectedly changed to %q", string(orig))
	}

	singleOrig := []byte(`+"`{\"key\":\"value\"}`"+`)
	single, err := ToItemAddedV1("Cart", "c-1", items[0], WithMetadata(singleOrig))
	if err != nil {
		t.Fatalf("ToItemAddedV1 with metadata: %v", err)
	}
	single.Metadata[8] = 'Y'
	if string(singleOrig) != want {
		t.Fatalf("mutating ToItemAddedV1 metadata mutated orig: got %q", string(singleOrig))
	}
}
`)
		runGeneratedGoTest(t, modRoot)
	})

	t.Run("custom codec", func(t *testing.T) {
		t.Parallel()

		const modName = "example.com/custommetadatatest"
		modRoot, outDir := setupCustomTestModule(t, modName)
		eventsDir := filepath.Join(modRoot, "events")
		writeFile(t, filepath.Join(eventsDir, "v1", "events.go"), `package v1

type SecretNote struct {
	Body string `+"`json:\"body\"`"+`
}
`)

		gen := eventmap.NewGenerator(&eventmap.Config{
			InputDir:     eventsDir,
			OutputDir:    outDir,
			OutputFile:   "event_mapping.gen.go",
			PackageName:  "generated",
			ModulePath:   modName + "/events",
			CustomFields: []eventmap.CustomFieldSpec{{Event: "SecretNote", Field: "Body"}},
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if err := gen.Generate(); err != nil {
			t.Fatalf("Generate: %v", err)
		}

		writeFile(t, filepath.Join(outDir, "codec_metadata_test.go"), `package generated

import (
	"context"
	"encoding/json"
	"testing"

	"eventsalsa.dev/store"

	v1 "`+modName+`/events/v1"
)

func TestCodecEncodeMetadataNormalizationAndCloning(t *testing.T) {
	codec, err := NewCodec(CustomCodecs[struct{}]{
		SecretNoteV1Body: FieldCodec[struct{}, v1.SecretNote, string]{
			Encode: func(_ context.Context, _ struct{}, _, _ string, _ v1.SecretNote, val string) (json.RawMessage, error) {
				return json.Marshal(val)
			},
			Decode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
				var s string
				err := json.Unmarshal(raw, &s)
				return s, err
			},
		},
	})
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}

	ctx := context.Background()
	evEmpty, err := codec.Encode(ctx, struct{}{}, "Note", "n-1", v1.SecretNote{Body: "hi"}, WithMetadata([]byte{}))
	if err != nil {
		t.Fatalf("Encode empty metadata: %v", err)
	}
	if string(evEmpty.Metadata) != "{}" {
		t.Fatalf("empty metadata = %q, want %q", string(evEmpty.Metadata), "{}")
	}

	orig := []byte(`+"`{\"key\":\"value\"}`"+`)
	ev, err := codec.Encode(ctx, struct{}{}, "Note", "n-2", v1.SecretNote{Body: "hi"}, WithMetadata(orig))
	if err != nil {
		t.Fatalf("Encode metadata: %v", err)
	}
	ev.Metadata[8] = 'X'
	if string(orig) != `+"`{\"key\":\"value\"}`"+` {
		t.Fatalf("mutating encoded metadata affected orig: got %q", string(orig))
	}
}
`)
		runGeneratedGoTest(t, modRoot)
	})
}

func TestGenerate_AmbiguousImports(t *testing.T) {
	t.Parallel()

	t.Run("rejects ambiguous dot-suffixed imports on custom event field", func(t *testing.T) {
		t.Parallel()

		eventsDir := t.TempDir()
		writeFile(t, filepath.Join(eventsDir, "events.go"), `package events

import (
	"gopkg.in/yaml.v2"
	"gopkg.in/yaml.v3"
)

type Created struct {
	Email string `+"`json:\"email\"`"+`
	Node  yaml.Node `+"`json:\"node\"`"+`
}
`)
		gen := eventmap.NewGenerator(&eventmap.Config{
			InputDir:     eventsDir,
			OutputDir:    t.TempDir(),
			OutputFile:   "event_mapping.gen.go",
			PackageName:  "generated",
			ModulePath:   "example.com/ambig/events",
			CustomFields: []eventmap.CustomFieldSpec{{Event: "Created", Field: "Email"}},
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover: %v", err)
		}
		err := gen.Generate()
		if err == nil {
			t.Fatal("expected ambiguity error from Generate()")
		}
		for _, want := range []string{"ambiguous package identifier \"yaml\"", "gopkg.in/yaml.v2", "gopkg.in/yaml.v3"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("Generate() err = %q, want substring %q", err.Error(), want)
			}
		}
	})

	t.Run("rejects ambiguous imports when checking embedded struct owner", func(t *testing.T) {
		t.Parallel()

		eventsDir := t.TempDir()
		writeFile(t, filepath.Join(eventsDir, "events.go"), `package events

import (
	"example.com/a/shared/v2"
	"example.com/b/shared/v3"
)

type Created struct {
	shared.Base
	Email string `+"`json:\"email\"`"+`
}
`)
		gen := eventmap.NewGenerator(&eventmap.Config{
			InputDir:     eventsDir,
			OutputDir:    t.TempDir(),
			OutputFile:   "event_mapping.gen.go",
			PackageName:  "generated",
			ModulePath:   "example.com/ambigemb/events",
			CustomFields: []eventmap.CustomFieldSpec{{Event: "Created", Field: "Missing"}},
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover: %v", err)
		}
		err := gen.Generate()
		if err == nil {
			t.Fatal("expected ambiguity error from Generate()")
		}
		for _, want := range []string{"ambiguous package identifier \"shared\"", "example.com/a/shared/v2", "example.com/b/shared/v3"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("Generate() err = %q, want substring %q", err.Error(), want)
			}
		}
	})

	t.Run("succeeds when explicit alias disambiguates colliding imports", func(t *testing.T) {
		t.Parallel()

		eventsDir := t.TempDir()
		outDir := t.TempDir()
		writeFile(t, filepath.Join(eventsDir, "events.go"), `package events

import (
	"gopkg.in/yaml.v2"
	yaml "gopkg.in/yaml.v3"
)

type Created struct {
	Email string `+"`json:\"email\"`"+`
	Node  yaml.Node `+"`json:\"node\"`"+`
}
`)
		gen := eventmap.NewGenerator(&eventmap.Config{
			InputDir:     eventsDir,
			OutputDir:    outDir,
			OutputFile:   "event_mapping.gen.go",
			PackageName:  "generated",
			ModulePath:   "example.com/aliasok/events",
			CustomFields: []eventmap.CustomFieldSpec{{Event: "Created", Field: "Email"}},
		})
		if err := gen.Discover(); err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if err := gen.Generate(); err != nil {
			t.Fatalf("Generate() unexpected error: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen.go"))
		if err != nil {
			t.Fatalf("read generated file: %v", err)
		}
		code := string(data)
		if !strings.Contains(code, `yaml "gopkg.in/yaml.v3"`) {
			t.Fatalf("generated file missing disambiguated yaml.v3 import:\n%s", code)
		}
		if strings.Contains(code, `"gopkg.in/yaml.v2"`) {
			t.Fatalf("generated file unexpectedly imported yaml.v2:\n%s", code)
		}
	})
}

func TestGenerate_CustomTestCodecStrictAssertions(t *testing.T) {
	t.Parallel()

	const modName = "example.com/customstricttest"
	modRoot, outDir := setupCustomTestModule(t, modName)
	eventsDir := filepath.Join(modRoot, "events")
	writeFile(t, filepath.Join(eventsDir, "v1", "events.go"), `package v1

type SecretCreated struct {
	Email string `+"`json:\"email\"`"+`
}
`)
	writeFile(t, filepath.Join(eventsDir, "v2", "events.go"), `package v2

type SecretCreated struct {
	Email string `+"`json:\"email\"`"+`
	Note  string `+"`json:\"note\"`"+`
}
`)

	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:     eventsDir,
		OutputDir:    outDir,
		OutputFile:   "event_mapping.gen.go",
		PackageName:  "generated",
		ModulePath:   modName + "/events",
		CustomFields: []eventmap.CustomFieldSpec{{Event: "SecretCreated", Field: "Email"}},
		Upcasts:      []eventmap.UpcastSpec{{Event: "SecretCreated", FromVersion: 1, ToVersion: 2}},
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	testBytes, err := os.ReadFile(filepath.Join(outDir, "event_mapping.gen_test.go"))
	if err != nil {
		t.Fatalf("read generated test file: %v", err)
	}
	testCode := string(testBytes)
	if strings.Contains(testCode, "if len(raw) == 0") {
		t.Fatalf("generated test codec stub must not short-circuit empty raw JSON:\n%s", testCode)
	}
	if strings.Contains(testCode, "_ = decoded") {
		t.Fatalf("generated test must assert decoded value instead of discarding it:\n%s", testCode)
	}
	for _, want := range []string{
		`"reflect"`,
		"reflect.DeepEqual(decoded, want)",
		"reflect.DeepEqual(decoded, dEv)",
	} {
		if !strings.Contains(testCode, want) {
			t.Fatalf("generated test missing %q:\n%s", want, testCode)
		}
	}

	writeFile(t, filepath.Join(outDir, "extra_strict_test.go"), `package generated

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"eventsalsa.dev/store"
	v1 "`+modName+`/events/v1"
	v2 "`+modName+`/events/v2"
)

func TestStrictErrors(t *testing.T) {
	t.Run("getEventVersion returns ErrUnknownEvent", func(t *testing.T) {
		if _, err := getEventVersion(struct{}{}); !errors.Is(err, store.ErrUnknownEvent) {
			t.Fatalf("getEventVersion(unknown) err = %v, want ErrUnknownEvent", err)
		}
	})

	t.Run("empty wire JSON fails decode", func(t *testing.T) {
		custom := CustomCodecs[struct{}]{
			SecretCreatedV1Email: FieldCodec[struct{}, v1.SecretCreated, string]{
				Encode: func(_ context.Context, _ struct{}, _, _ string, _ v1.SecretCreated, val string) (json.RawMessage, error) {
					return json.Marshal(val)
				},
				Decode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
					var val string
					if err := json.Unmarshal(raw, &val); err != nil {
						return "", err
					}
					return val, nil
				},
			},
			SecretCreatedV2Email: FieldCodec[struct{}, v2.SecretCreated, string]{
				Encode: func(_ context.Context, _ struct{}, _, _ string, _ v2.SecretCreated, val string) (json.RawMessage, error) {
					return json.Marshal(val)
				},
				Decode: func(_ context.Context, _ struct{}, _ store.PersistedEvent, raw json.RawMessage) (string, error) {
					var val string
					if err := json.Unmarshal(raw, &val); err != nil {
						return "", err
					}
					return val, nil
				},
			},
		}
		up := Upcasters{
			SecretCreatedV1ToV2: func(e v1.SecretCreated) (v2.SecretCreated, error) {
				return v2.SecretCreated{Email: e.Email}, nil
			},
		}
		codec, err := NewCodec(custom, up)
		if err != nil {
			t.Fatalf("NewCodec: %v", err)
		}
		if _, err := codec.Decode(context.Background(), struct{}{}, store.PersistedEvent{
			EventType:    "SecretCreated",
			EventVersion: 2,
			Payload:      []byte("{}"),
		}); err == nil {
			t.Fatal("expected error decoding missing/empty custom field JSON")
		}

		if _, err := codec.Encode(context.Background(), struct{}{}, "S", "id-1", v2.SecretCreated{}, WithTraceID("   ")); !errors.Is(err, store.ErrEmptyTraceID) {
			t.Fatalf("Codec.Encode empty trace err = %v, want ErrEmptyTraceID", err)
		}
		if _, err := codec.Encode(context.Background(), struct{}{}, "S", "id-1", v2.SecretCreated{}, WithCausationID(""), WithTraceID("")); !errors.Is(err, store.ErrEmptyCausationID) {
			t.Fatalf("Codec.Encode first err = %v, want ErrEmptyCausationID", err)
		}
	})
}
`)

	runGeneratedGoTest(t, modRoot)
}

func TestGenerator_GetEventVersionAndOptionsErrors(t *testing.T) {
	t.Parallel()

	const modName = "example.com/genoptsstrict"
	modRoot, outDir := setupCustomTestModule(t, modName)
	eventsDir := filepath.Join(modRoot, "events")
	writeFile(t, filepath.Join(eventsDir, "events.go"), `package events

type OrderPlaced struct {
	OrderID string `+"`json:\"order_id\"`"+`
}
`)

	gen := eventmap.NewGenerator(&eventmap.Config{
		InputDir:    eventsDir,
		OutputDir:   outDir,
		OutputFile:  "event_mapping.gen.go",
		PackageName: "generated",
		ModulePath:  modName + "/events",
	})
	if err := gen.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if err := gen.Generate(); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	writeFile(t, filepath.Join(outDir, "extra_opts_test.go"), `package generated

import (
	"errors"
	"testing"

	"eventsalsa.dev/store"
	"`+modName+`/events"
)

func TestGetEventVersionAndOptionErrors(t *testing.T) {
	if _, err := getEventVersion(struct{}{}); !errors.Is(err, store.ErrUnknownEvent) {
		t.Fatalf("getEventVersion(unknown) err = %v, want ErrUnknownEvent", err)
	}
	v, err := getEventVersion(events.OrderPlaced{OrderID: "1"})
	if err != nil || v != 1 {
		t.Fatalf("getEventVersion(OrderPlaced) = (%d, %v), want (1, nil)", v, err)
	}

	if _, err := ToOrderPlacedV1("Order", "1", events.OrderPlaced{OrderID: "1"}, WithTraceID("")); !errors.Is(err, store.ErrEmptyTraceID) {
		t.Fatalf("ToOrderPlacedV1 empty trace err = %v, want ErrEmptyTraceID", err)
	}
	if _, err := ToOrderPlacedV1("Order", "1", events.OrderPlaced{OrderID: "1"}, WithCausationID(" \t ")); !errors.Is(err, store.ErrEmptyCausationID) {
		t.Fatalf("ToOrderPlacedV1 empty causation err = %v, want ErrEmptyCausationID", err)
	}
	if _, err := ToOrderPlacedV1("Order", "1", events.OrderPlaced{OrderID: "1"}, WithTraceID(""), WithCausationID("")); !errors.Is(err, store.ErrEmptyTraceID) {
		t.Fatalf("ToOrderPlacedV1 first err = %v, want ErrEmptyTraceID", err)
	}

	if _, err := ToESEvents("Order", "1", []events.OrderPlaced{{OrderID: "1"}}, WithCausationID("")); !errors.Is(err, store.ErrEmptyCausationID) {
		t.Fatalf("ToESEvents empty causation err = %v, want ErrEmptyCausationID", err)
	}
	if _, err := ToESEvents("Order", "1", []events.OrderPlaced{{OrderID: "1"}}, WithTraceID("   ")); !errors.Is(err, store.ErrEmptyTraceID) {
		t.Fatalf("ToESEvents empty trace err = %v, want ErrEmptyTraceID", err)
	}
	if _, err := ToESEvents("Order", "1", []events.OrderPlaced{{OrderID: "1"}}, WithCausationID(""), WithTraceID("")); !errors.Is(err, store.ErrEmptyCausationID) {
		t.Fatalf("ToESEvents first err = %v, want ErrEmptyCausationID", err)
	}
}
`)

	runGeneratedGoTest(t, modRoot)
}
