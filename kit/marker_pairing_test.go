package kit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

			_, err := Install(InstallOptions{ProjectDir: dir})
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

func TestReadAddonsMarker_ScopedToActiveManagedBlock(t *testing.T) {
	t.Parallel()

	t.Run("ignores prose outside active managed block", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		agentsPath := filepath.Join(dir, "AGENTS.md")
		content := "# Project Profile\n\n" +
			"Example marker format: <!-- eventsalsa-kit-addons: fx,proto-buf -->\n\n" +
			beginMarker + "\nmanaged rules without addons\n" + endMarker + "\n\n" +
			"# Footer\nTrailing note: <!-- eventsalsa-kit-addons: github-ci -->\n"
		if err := os.WriteFile(agentsPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write AGENTS.md: %v", err)
		}

		got, err := readAddonsMarker(agentsPath)
		if err != nil {
			t.Fatalf("readAddonsMarker: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("readAddonsMarker = %v, want empty", got)
		}
		detected, err := DetectInstalledAddons(dir)
		if err != nil {
			t.Fatalf("DetectInstalledAddons: %v", err)
		}
		if len(detected) != 0 {
			t.Fatalf("DetectInstalledAddons = %v, want empty", detected)
		}
	})

	t.Run("ignores marker when file has no managed block", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		agentsPath := filepath.Join(dir, "AGENTS.md")
		content := "# Notes\nMentions <!-- eventsalsa-kit-addons: fx --> in prose.\n"
		if err := os.WriteFile(agentsPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write AGENTS.md: %v", err)
		}

		got, err := readAddonsMarker(agentsPath)
		if err != nil {
			t.Fatalf("readAddonsMarker: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("readAddonsMarker = %v, want empty", got)
		}
	})

	t.Run("errors when managed block is malformed", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		agentsPath := filepath.Join(dir, "AGENTS.md")
		content := beginMarker + "\n<!-- eventsalsa-kit-addons: fx -->\n"
		if err := os.WriteFile(agentsPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write AGENTS.md: %v", err)
		}

		if _, err := readAddonsMarker(agentsPath); err == nil {
			t.Fatal("expected error for malformed managed block")
		}
		if _, err := DetectInstalledAddons(dir); err == nil {
			t.Fatal("expected DetectInstalledAddons error for malformed managed block")
		}
	})

	t.Run("errors on multiline unclosed duplicate empty and unknown addons markers", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			block   string
			wantErr string
		}{
			{
				name:    "multiline",
				block:   "<!-- eventsalsa-kit-addons: fx\nother comment -->",
				wantErr: "multiline add-ons marker",
			},
			{
				name:    "unclosed",
				block:   "<!-- eventsalsa-kit-addons: fx",
				wantErr: "unclosed add-ons marker",
			},
			{
				name:    "duplicate",
				block:   "<!-- eventsalsa-kit-addons: fx -->\n<!-- eventsalsa-kit-addons: proto-buf -->",
				wantErr: "duplicate add-ons marker",
			},
			{
				name:    "empty token",
				block:   "<!-- eventsalsa-kit-addons: fx,,proto-buf -->",
				wantErr: "empty add-on name",
			},
			{
				name:    "unknown addon",
				block:   "<!-- eventsalsa-kit-addons: fx,typo-addon -->",
				wantErr: `unknown add-on "typo-addon"`,
			},
			{
				name:    "whitespace only",
				block:   "<!-- eventsalsa-kit-addons:   -->",
				wantErr: "empty add-on name",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				agentsPath := filepath.Join(dir, "AGENTS.md")
				content := beginMarker + "\n" + tc.block + "\n" + endMarker + "\n"
				if err := os.WriteFile(agentsPath, []byte(content), 0o600); err != nil {
					t.Fatalf("write AGENTS.md: %v", err)
				}
				_, err := readAddonsMarker(agentsPath)
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("readAddonsMarker err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("errors on real IO error reading rule file", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		agentsDir := filepath.Join(dir, "AGENTS.md")
		if err := os.Mkdir(agentsDir, 0o750); err != nil {
			t.Fatalf("mkdir AGENTS.md: %v", err)
		}
		if _, err := readAddonsMarker(agentsDir); err == nil {
			t.Fatal("expected IO error reading directory as rule file")
		}
	})

	t.Run("reads only active block marker on sync after addon removal", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		agentsPath := filepath.Join(dir, "AGENTS.md")
		prose := "# Project Notes\n\n" +
			"Example marker syntax: <!-- eventsalsa-kit-addons: fx -->\n\n"
		if err := os.WriteFile(agentsPath, []byte(prose), 0o600); err != nil {
			t.Fatalf("seed AGENTS.md: %v", err)
		}

		if _, err := Install(InstallOptions{
			ProjectDir: dir,
			Addons:     []Addon{AddonFx, AddonProtoBuf},
		}); err != nil {
			t.Fatalf("install with fx and proto-buf: %v", err)
		}
		if _, err := Install(InstallOptions{
			ProjectDir: dir,
			Addons:     []Addon{AddonProtoBuf},
		}); err != nil {
			t.Fatalf("remove fx: %v", err)
		}

		detected, err := DetectInstalledAddons(dir)
		if err != nil {
			t.Fatalf("DetectInstalledAddons after removing fx: %v", err)
		}
		if len(detected) != 1 || detected[0] != AddonProtoBuf {
			t.Fatalf("DetectInstalledAddons after removing fx = %v, want [proto-buf]", detected)
		}
		if _, err := Install(InstallOptions{
			ProjectDir: dir,
			Addons:     detected,
		}); err != nil {
			t.Fatalf("sync with detected addons: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".agents", "skills", "eventsalsa-fx", "SKILL.md")); !os.IsNotExist(err) {
			t.Fatalf("expected eventsalsa-fx skill absent after sync, err=%v", err)
		}
		raw, err := os.ReadFile(agentsPath)
		if err != nil {
			t.Fatalf("read AGENTS.md: %v", err)
		}
		if !strings.HasPrefix(string(raw), prose) {
			t.Fatalf("expected surrounding user prose intact:\n%s", string(raw))
		}
	})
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

	t.Run("cleanupLegacyFencedFile fails on malformed legacy .rules", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		rulesContent := "# Keep\n" + beginMarker + "\nunclosed\n"
		rulesPath := filepath.Join(dir, ".rules")
		if err := os.WriteFile(rulesPath, []byte(rulesContent), 0o600); err != nil {
			t.Fatalf("seed .rules: %v", err)
		}

		_, err := Install(InstallOptions{ProjectDir: dir})
		if err == nil {
			t.Fatal("expected Install to reject malformed .rules")
		}
		if !strings.Contains(err.Error(), "malformed managed block") {
			t.Fatalf("unexpected error: %v", err)
		}
		got, rErr := os.ReadFile(rulesPath)
		if rErr != nil {
			t.Fatalf("read .rules: %v", rErr)
		}
		if string(got) != rulesContent {
			t.Fatalf(".rules was mutated on error:\ngot:\n%s\nwant:\n%s", string(got), rulesContent)
		}
	})
}

func TestInstall_UpdatesValidBlockPreservingSurroundingProse(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	prefix := "# Leading Team Notes\n\nKeep top section.\n\n"
	suffix := "\n\n# Trailing Team Notes\n\nKeep bottom section.\n"
	initial := prefix + beginMarker + "\nold rules\n" + endMarker + suffix
	if err := os.WriteFile(agentsPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("seed AGENTS.md: %v", err)
	}

	if _, err := Install(InstallOptions{
		ProjectDir: dir,
		Addons:     []Addon{AddonProtoBuf},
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
	if !strings.Contains(text, "<!-- eventsalsa-kit-addons: proto-buf -->") {
		t.Fatalf("expected proto-buf addons marker inside block:\n%s", text)
	}
	if strings.Count(text, beginMarker) != 1 || strings.Count(text, endMarker) != 1 {
		t.Fatalf("expected exactly one marker pair:\n%s", text)
	}
}
