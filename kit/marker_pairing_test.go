package kit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit/bundle"
)

func testStyleBundle() Bundle {
	return Bundle{
		Kind:        bundle.KindStyle,
		Name:        "timba",
		Version:     "0.0.1",
		Description: "Test style",
		Source:      SourceRegistry,
		SHA256:      strings.Repeat("a", 64),
		Rules:       "# Test Eventsalsa Rules\n\nFollow the spec.",
		Skills: []Skill{
			{
				Name:        "eventsalsa-alpha",
				Description: "Alpha skill",
				Content:     "---\nname: eventsalsa-alpha\ndescription: Alpha skill\n---\n\n# Alpha\n",
			},
		},
	}
}

func TestInstall_RejectsMalformedMarkers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name: "stray beginMarker above real block",
			content: "# Header\n\n" +
				beginMarker + "\n\n" +
				"# Critical User Notes\nKeep these notes intact.\n\n" +
				beginMarker + "\nold managed rules\n" + endMarker + "\n",
			wantErr: "found 2 begin and 1 end",
		},
		{
			name: "stray endMarker before beginMarker",
			content: "# Header\n\n" +
				endMarker + "\n\n" +
				beginMarker + "\nold managed rules\n" + endMarker + "\n",
			wantErr: "found 1 begin and 2 end",
		},
		{
			name: "reversed endMarker before beginMarker",
			content: "# Header\n\n" +
				endMarker + "\n\n" +
				"# Notes\n\n" +
				beginMarker + "\nold managed rules\n",
			wantErr: "appears before",
		},
		{
			name: "unclosed beginMarker",
			content: "# Header\n\n" +
				beginMarker + "\nold managed rules\n",
			wantErr: "without " + endMarker,
		},
		{
			name: "stray endMarker only",
			content: "# Header\n\n" +
				endMarker + "\n",
			wantErr: "without " + beginMarker,
		},
		{
			name: "multiple valid marker pairs",
			content: beginMarker + "\nfirst block\n" + endMarker + "\n\n" +
				"# Between Blocks\n\n" +
				beginMarker + "\nsecond block\n" + endMarker + "\n",
			wantErr: "found 2 begin and 2 end",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			agentsPath := filepath.Join(dir, "AGENTS.md")
			if err := os.WriteFile(agentsPath, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("seed AGENTS.md: %v", err)
			}

			_, err := Install(InstallOptions{ProjectDir: dir, Style: testStyleBundle()})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}

			got, rErr := os.ReadFile(agentsPath)
			if rErr != nil {
				t.Fatalf("read AGENTS.md: %v", rErr)
			}
			if string(got) != tc.content {
				t.Fatalf("AGENTS.md was mutated on error:\ngot:\n%s\nwant:\n%s", string(got), tc.content)
			}
		})
	}
}

func TestStripKitFencedBlock_ValidAndMalformed(t *testing.T) {
	t.Parallel()

	t.Run("strips valid block and preserves surrounding prose", func(t *testing.T) {
		t.Parallel()

		raw := "# Top Note\n\n" +
			beginMarker + "\nmanaged body\n" + endMarker + "\n\n" +
			"# Bottom Note\n"
		got, hadBlock, err := stripKitFencedBlock(raw)
		if err != nil {
			t.Fatalf("stripKitFencedBlock error: %v", err)
		}
		if !hadBlock {
			t.Fatal("expected hadBlock=true")
		}
		if !strings.Contains(got, "# Top Note") || !strings.Contains(got, "# Bottom Note") {
			t.Fatalf("expected surrounding prose preserved, got:\n%s", got)
		}
		if strings.Contains(got, beginMarker) || strings.Contains(got, endMarker) || strings.Contains(got, "managed body") {
			t.Fatalf("expected managed block stripped, got:\n%s", got)
		}
	})

	t.Run("returns no block when markers absent", func(t *testing.T) {
		t.Parallel()

		raw := "# Plain File\n"
		got, hadBlock, err := stripKitFencedBlock(raw)
		if err != nil || hadBlock || got != raw {
			t.Fatalf("stripKitFencedBlock = (%q, %v, %v), want (%q, false, nil)", got, hadBlock, err, raw)
		}
	})

	t.Run("rejects malformed markers consistently", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			raw  string
		}{
			{name: "stray begin above valid block", raw: beginMarker + "\nnotes\n" + beginMarker + "\nbody\n" + endMarker},
			{name: "stray end before valid block", raw: endMarker + "\n" + beginMarker + "\nbody\n" + endMarker},
			{name: "reversed markers", raw: endMarker + "\nnotes\n" + beginMarker},
			{name: "unclosed begin", raw: beginMarker + "\nbody"},
			{name: "stray end", raw: "notes\n" + endMarker},
			{name: "multiple pairs", raw: beginMarker + "\na\n" + endMarker + "\n" + beginMarker + "\nb\n" + endMarker},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				got, hadBlock, err := stripKitFencedBlock(tc.raw)
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
				if hadBlock || got != tc.raw {
					t.Fatalf("stripKitFencedBlock(%s) = (%q, %v), want unchanged input and hadBlock=false", tc.name, got, hadBlock)
				}
				if isOnlyKitFencedContent(tc.raw) {
					t.Fatalf("isOnlyKitFencedContent(%s) = true, want false", tc.name)
				}
			})
		}
	})
}

func TestInstall_UpdatesValidBlockPreservingSurroundingProseNoAddonMarker(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	prefix := "# Leading Team Notes\n\nKeep top section.\n\n"
	suffix := "\n\n# Trailing Team Notes\n\nKeep bottom section.\n"
	initial := prefix + beginMarker + "\nold rules\n" + endMarker + suffix
	if err := os.WriteFile(agentsPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("seed AGENTS.md: %v", err)
	}

	addon := Bundle{
		Kind:        bundle.KindAddon,
		Name:        "fx",
		Version:     "0.0.1",
		Description: "Uber fx",
		Source:      SourceRegistry,
		SHA256:      strings.Repeat("b", 64),
		Skills: []Skill{
			{
				Name:        "eventsalsa-fx",
				Description: "Uber fx skill",
				Summary:     "Uber fx summary",
				Content:     "---\nname: eventsalsa-fx\ndescription: Uber fx skill\n---\n\n# Fx\n",
			},
		},
	}

	if _, err := Install(InstallOptions{
		ProjectDir: dir,
		Style:      testStyleBundle(),
		Addons:     []Bundle{addon},
	}); err != nil {
		t.Fatalf("Install update: %v", err)
	}

	got, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	text := string(got)
	if !strings.HasPrefix(text, prefix+beginMarker+"\n") {
		t.Fatalf("leading prose altered:\n%s", text)
	}
	if !strings.HasSuffix(text, "\n"+endMarker+suffix) {
		t.Fatalf("trailing prose altered:\n%s", text)
	}
	if strings.Contains(text, "old rules") {
		t.Fatalf("expected old managed body replaced:\n%s", text)
	}
	if strings.Contains(text, "eventsalsa-kit-addons") {
		t.Fatalf("AGENTS.md must not contain legacy eventsalsa-kit-addons marker:\n%s", text)
	}
	if !strings.Contains(text, "eventsalsa-fx") || !strings.Contains(text, "Uber fx summary") {
		t.Fatalf("expected active add-on skill listed in AGENTS.md:\n%s", text)
	}
	if strings.Count(text, beginMarker) != 1 || strings.Count(text, endMarker) != 1 {
		t.Fatalf("expected exactly one marker pair:\n%s", text)
	}
}
