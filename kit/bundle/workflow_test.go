package bundle_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"eventsalsa.dev/kit/bundle"
)

func listTarEntries(t *testing.T, archiveBytes []byte) []string {
	t.Helper()
	gzr, err := gzip.NewReader(bytes.NewReader(archiveBytes))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = gzr.Close() }()
	tr := tar.NewReader(gzr)
	var names []string
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			t.Fatalf("tar Next: %v", nextErr)
		}
		names = append(names, hdr.Name)
	}
	return names
}

func makeWorkflowStyleDir(t *testing.T, name string) string {
	t.Helper()
	dir := makeValidStyleDir(t, name)
	for _, stage := range bundle.WorkflowStages() {
		writeFile(t, filepath.Join(dir, "workflow", string(stage)+".md"), "- Hook for "+string(stage)+".\n")
	}
	return dir
}

func TestWorkflow_HappyPaths(t *testing.T) {
	t.Parallel()

	t.Run("B-H1 style with all 5 allowlisted workflow files", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		styleDir := makeWorkflowStyleDir(t, "timba")
		destDir := filepath.Join(root, "timba")
		if err := os.Rename(styleDir, destDir); err != nil {
			t.Fatalf("move style dir: %v", err)
		}

		vb, err := bundle.ValidateDir(destDir)
		if err != nil {
			t.Fatalf("ValidateDir: %v", err)
		}
		want := []string{
			"workflow/configure.md",
			"workflow/gate1.md",
			"workflow/gate2.md",
			"workflow/gate3-audit.md",
			"workflow/gate3-probe.md",
		}
		if !slices.Equal(vb.Workflow, want) {
			t.Fatalf("ValidateDir workflow = %v, want %v", vb.Workflow, want)
		}

		vRoot, err := bundle.ValidateRoot(root, bundle.KindStyle)
		if err != nil {
			t.Fatalf("ValidateRoot: %v", err)
		}
		if len(vRoot) != 1 || !slices.Equal(vRoot[0].Workflow, want) {
			t.Fatalf("ValidateRoot workflow = %+v, want %v", vRoot, want)
		}

		m := bundle.NewManifest(vb, "0.0.1", "k1", "timba-0.0.1.tar.gz", strings.Repeat("a", 64), 100, time.Unix(0, 0).UTC())
		if !slices.Equal(m.Workflow, want) {
			t.Fatalf("Manifest.Workflow = %v, want %v", m.Workflow, want)
		}
	})

	t.Run("B-H2 addon with partial workflow subset", func(t *testing.T) {
		t.Parallel()
		dir := makeValidAddonDir(t, "fx")
		writeFile(t, filepath.Join(dir, "workflow", "gate3-audit.md"), "- Audit fx.\n")
		writeFile(t, filepath.Join(dir, "workflow", "configure.md"), "- Configure fx.\n")

		vb, err := bundle.ValidateDir(dir)
		if err != nil {
			t.Fatalf("ValidateDir: %v", err)
		}
		want := []string{"workflow/configure.md", "workflow/gate3-audit.md"}
		if !slices.Equal(vb.Workflow, want) {
			t.Fatalf("workflow = %v, want %v", vb.Workflow, want)
		}
	})

	t.Run("B-H3 bundles without workflow dir omit workflow key", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			dir  string
		}{
			{"style", makeValidStyleDir(t, "plain-style")},
			{"addon", makeValidAddonDir(t, "plain-addon")},
		} {
			vb, err := bundle.ValidateDir(tc.dir)
			if err != nil {
				t.Fatalf("%s ValidateDir: %v", tc.name, err)
			}
			if vb.Workflow != nil {
				t.Fatalf("%s expected nil Workflow, got %v", tc.name, vb.Workflow)
			}
			m := bundle.NewManifest(vb, "0.0.1", "k1", vb.Config.Name+"-0.0.1.tar.gz", strings.Repeat("a", 64), 50, time.Unix(0, 0).UTC())
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatalf("marshal manifest: %v", err)
			}
			if strings.Contains(string(raw), `"workflow"`) {
				t.Fatalf("%s manifest unexpectedly contains workflow key: %s", tc.name, raw)
			}
		}
	})

	t.Run("B-H4 deterministic PackDir includes workflow and excludes metadata", func(t *testing.T) {
		t.Parallel()
		dir := makeWorkflowStyleDir(t, "det")
		writeFile(t, filepath.Join(dir, "stray.txt"), "ignore me\n")

		out1 := filepath.Join(t.TempDir(), "a.tar.gz")
		out2 := filepath.Join(t.TempDir(), "b.tar.gz")
		sha1, sz1, err := bundle.PackDir(dir, out1)
		if err != nil {
			t.Fatalf("PackDir #1: %v", err)
		}
		sha2, sz2, err := bundle.PackDir(dir, out2)
		if err != nil {
			t.Fatalf("PackDir #2: %v", err)
		}
		if sha1 != sha2 || sz1 != sz2 {
			t.Fatalf("non-deterministic PackDir: (%s,%d) != (%s,%d)", sha1, sz1, sha2, sz2)
		}
		b1, err := os.ReadFile(out1)
		if err != nil {
			t.Fatalf("read out1: %v", err)
		}
		b2, err := os.ReadFile(out2)
		if err != nil {
			t.Fatalf("read out2: %v", err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatal("archive bytes differ across repeated PackDir runs")
		}

		entries := listTarEntries(t, b1)
		wantEntries := []string{
			"bundle.json",
			"rules/eventsalsa.md",
			"skills/eventsalsa-alpha/SKILL.md",
			"skills/eventsalsa-alpha/references/guide.md",
			"workflow/configure.md",
			"workflow/gate1.md",
			"workflow/gate2.md",
			"workflow/gate3-audit.md",
			"workflow/gate3-probe.md",
		}
		if !slices.Equal(entries, wantEntries) {
			t.Fatalf("tar entries = %v, want %v", entries, wantEntries)
		}
	})

	t.Run("B-H5 sign verify extract and revalidate round-trip", func(t *testing.T) {
		t.Parallel()
		pub, priv, _, _ := generateTestKeyPair(t)
		ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"k1": pub}}

		for _, dir := range []string{makeWorkflowStyleDir(t, "with-hooks"), makeValidAddonDir(t, "no-hooks")} {
			vb, err := bundle.ValidateDir(dir)
			if err != nil {
				t.Fatalf("ValidateDir %s: %v", dir, err)
			}
			archName := vb.Config.Name + "-0.0.1.tar.gz"
			archPath := filepath.Join(t.TempDir(), archName)
			sha, sizeBytes, err := bundle.PackDir(dir, archPath)
			if err != nil {
				t.Fatalf("PackDir: %v", err)
			}
			archBytes, err := os.ReadFile(archPath)
			if err != nil {
				t.Fatalf("read archive: %v", err)
			}
			m := bundle.NewManifest(vb, "0.0.1", "k1", archName, sha, sizeBytes, time.Now().UTC())
			manBytes, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				t.Fatalf("marshal manifest: %v", err)
			}
			sig := bundle.SignManifest(manBytes, priv)
			verified, err := bundle.VerifyManifest(manBytes, sig, ks)
			if err != nil {
				t.Fatalf("VerifyManifest: %v", err)
			}
			extractDir := filepath.Join(t.TempDir(), vb.Config.Name)
			if err := bundle.ExtractVerified(archBytes, verified.SHA256, extractDir); err != nil {
				t.Fatalf("ExtractVerified: %v", err)
			}
			reloaded, err := bundle.ValidateDir(extractDir)
			if err != nil {
				t.Fatalf("re-ValidateDir: %v", err)
			}
			if !slices.Equal(reloaded.Workflow, verified.Workflow) {
				t.Fatalf("reloaded workflow = %v, want %v", reloaded.Workflow, verified.Workflow)
			}
		}
	})
}

func TestWorkflow_ValidationAndPackFailures(t *testing.T) {
	t.Parallel()

	t.Run("B-F1 reserved canonical skill names rejected in style and addon", func(t *testing.T) {
		t.Parallel()
		for _, reserved := range bundle.ReservedSkillNames() {
			styleDir := makeValidStyleDir(t, "style-res")
			writeFile(t, filepath.Join(styleDir, "skills", reserved, "SKILL.md"), "---\nname: "+reserved+"\ndescription: bad\n---\n")
			if _, err := bundle.ValidateDir(styleDir); err == nil || !strings.Contains(err.Error(), reserved) || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("style expected reserved error for %s, got %v", reserved, err)
			}

			addonDir := makeValidAddonDir(t, "addon-res")
			writeFile(t, filepath.Join(addonDir, "skills", reserved, "SKILL.md"), "---\nname: "+reserved+"\ndescription: bad\n---\n")
			if _, err := bundle.ValidateDir(addonDir); err == nil || !strings.Contains(err.Error(), reserved) || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("addon expected reserved error for %s, got %v", reserved, err)
			}
		}
	})

	for _, tc := range []struct {
		name     string
		setup    func(t *testing.T, dir string)
		wantErr  string
		testPack bool
	}{
		{
			name:     "B-F2 disallowed markdown filename",
			setup:    func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "workflow", "gate4.md"), "bad\n") },
			wantErr:  "disallowed workflow file",
			testPack: true,
		},
		{
			name:     "B-F2 README markdown rejected",
			setup:    func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "workflow", "README.md"), "bad\n") },
			wantErr:  "disallowed workflow file",
			testPack: true,
		},
		{
			name: "B-F3 non-markdown file gate1.sh",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "workflow", "gate1.sh"), "#!/bin/sh\n")
			},
			wantErr:  "disallowed workflow file",
			testPack: true,
		},
		{
			name:     "B-F3 non-markdown file gate1.txt",
			setup:    func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "workflow", "gate1.txt"), "text\n") },
			wantErr:  "disallowed workflow file",
			testPack: true,
		},
		{
			name: "B-F4 nested directory under workflow",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "workflow", "sub", "gate1.md"), "nested\n")
			},
			wantErr:  "nested directory",
			testPack: true,
		},
		{
			name: "B-F5 empty workflow directory",
			setup: func(t *testing.T, dir string) {
				if err := os.MkdirAll(filepath.Join(dir, "workflow"), 0o750); err != nil {
					t.Fatalf("mkdir workflow: %v", err)
				}
			},
			wantErr: "must not be empty",
		},
		{
			name:     "B-F6 workflow is regular file",
			setup:    func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "workflow"), "not a dir\n") },
			wantErr:  "must be a directory",
			testPack: true,
		},
		{
			name:    "B-F7 empty workflow file",
			setup:   func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "workflow", "gate1.md"), "") },
			wantErr: "must not be empty",
		},
		{
			name:    "B-F7 whitespace-only workflow file",
			setup:   func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "workflow", "gate1.md"), "  \n\t\n") },
			wantErr: "must not be empty",
		},
		{
			name: "B-S1 invalid UTF-8 bytes",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "workflow", "gate1.md"), string([]byte{0xff, 0xfe}))
			},
			wantErr: "valid UTF-8",
		},
		{
			name: "B-S1 NUL byte in workflow file",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "workflow", "gate1.md"), "hello\x00world")
			},
			wantErr: "NUL",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := makeValidStyleDir(t, "bad-wf")
			tc.setup(t, dir)
			if _, err := bundle.ValidateDir(dir); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ValidateDir expected error containing %q, got %v", tc.wantErr, err)
			}
			if tc.testPack {
				if _, _, err := bundle.PackDir(dir, filepath.Join(t.TempDir(), "out.tar.gz")); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("PackDir expected error containing %q, got %v", tc.wantErr, err)
				}
			}
		})
	}

	t.Run("B-S2 symlinks rejected at workflow dir and inside workflow", func(t *testing.T) {
		t.Parallel()
		// Symlinked workflow dir
		outsideDir := t.TempDir()
		writeFile(t, filepath.Join(outsideDir, "gate1.md"), "external\n")
		d1 := makeValidStyleDir(t, "sym-dir")
		if err := os.Symlink(outsideDir, filepath.Join(d1, "workflow")); err != nil {
			t.Fatalf("symlink workflow dir: %v", err)
		}
		if _, err := bundle.ValidateDir(d1); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("ValidateDir expected symlink error for workflow dir, got %v", err)
		}
		if _, _, err := bundle.PackDir(d1, filepath.Join(t.TempDir(), "o1.tar.gz")); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("PackDir expected symlink error for workflow dir, got %v", err)
		}

		// Intra-bundle symlink inside workflow/
		d2 := makeValidStyleDir(t, "sym-intra")
		if err := os.MkdirAll(filepath.Join(d2, "workflow"), 0o750); err != nil {
			t.Fatalf("mkdir workflow: %v", err)
		}
		if err := os.Symlink("../rules/eventsalsa.md", filepath.Join(d2, "workflow", "gate1.md")); err != nil {
			t.Fatalf("symlink intra: %v", err)
		}
		if _, err := bundle.ValidateDir(d2); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("ValidateDir expected symlink error for intra-bundle file, got %v", err)
		}
		if _, _, err := bundle.PackDir(d2, filepath.Join(t.TempDir(), "o2.tar.gz")); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("PackDir expected symlink error for intra-bundle file, got %v", err)
		}

		// Escaping symlink inside workflow/
		outsideFile := filepath.Join(t.TempDir(), "secret.md")
		writeFile(t, outsideFile, "secret\n")
		d3 := makeValidStyleDir(t, "sym-out")
		if err := os.MkdirAll(filepath.Join(d3, "workflow"), 0o750); err != nil {
			t.Fatalf("mkdir workflow: %v", err)
		}
		if err := os.Symlink(outsideFile, filepath.Join(d3, "workflow", "gate1.md")); err != nil {
			t.Fatalf("symlink outside: %v", err)
		}
		if _, err := bundle.ValidateDir(d3); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("ValidateDir expected symlink error for escaping file, got %v", err)
		}
		if _, _, err := bundle.PackDir(d3, filepath.Join(t.TempDir(), "o3.tar.gz")); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("PackDir expected symlink error for escaping file, got %v", err)
		}
	})
}

func TestWorkflow_ManifestAndEdgeCases(t *testing.T) {
	t.Parallel()

	pub, priv, _, _ := generateTestKeyPair(t)
	ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"k1": pub}}

	baseManifest := func() bundle.Manifest {
		return bundle.Manifest{
			SchemaVersion: bundle.CurrentSchemaVersion,
			Kind:          bundle.KindStyle,
			Name:          "timba",
			Version:       "0.0.1",
			KeyID:         "k1",
			IssuedAt:      time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC).Format(time.RFC3339),
			Archive:       "timba-0.0.1.tar.gz",
			SHA256:        strings.Repeat("a", 64),
			SizeBytes:     128,
			Description:   "Test style",
			Rules:         []string{"rules/eventsalsa.md"},
			Skills:        []string{"eventsalsa-alpha"},
			Workflow:      []string{"workflow/configure.md", "workflow/gate1.md"},
		}
	}

	signVerify := func(t *testing.T, m bundle.Manifest) (*bundle.Manifest, error) {
		t.Helper()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return bundle.VerifyManifest(raw, bundle.SignManifest(raw, priv), ks)
	}

	t.Run("B-F8 malformed manifest workflow and reserved skill rejected", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			mutate  func(m *bundle.Manifest)
			wantErr string
		}{
			{"disallowed workflow path", func(m *bundle.Manifest) { m.Workflow = []string{"workflow/evil.md"} }, "disallowed path"},
			{"duplicate workflow path", func(m *bundle.Manifest) { m.Workflow = []string{"workflow/gate1.md", "workflow/gate1.md"} }, "duplicate path"},
			{"unsorted workflow paths", func(m *bundle.Manifest) { m.Workflow = []string{"workflow/gate2.md", "workflow/gate1.md"} }, "sorted ascending"},
			{"reserved skill in manifest", func(m *bundle.Manifest) { m.Skills = []string{"eventsalsa-sdd"} }, "reserved"},
		} {
			m := baseManifest()
			tc.mutate(&m)
			if _, err := signVerify(t, m); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("%s: expected error containing %q, got %v", tc.name, tc.wantErr, err)
			}
		}
	})

	t.Run("B-E1 CRLF workflow markdown validates cleanly", func(t *testing.T) {
		t.Parallel()
		dir := makeValidStyleDir(t, "crlf")
		writeFile(t, filepath.Join(dir, "workflow", "gate1.md"), "- line one\r\n- line two\r\n")
		vb, err := bundle.ValidateDir(dir)
		if err != nil {
			t.Fatalf("ValidateDir CRLF: %v", err)
		}
		if !slices.Equal(vb.Workflow, []string{"workflow/gate1.md"}) {
			t.Fatalf("workflow = %v", vb.Workflow)
		}
	})

	t.Run("B-E2 legacy signed manifest omitting workflow still verifies", func(t *testing.T) {
		t.Parallel()
		legacyJSON := []byte(`{"schema_version":1,"kind":"style","name":"timba","version":"0.0.1","key_id":"k1","issued_at":"2026-12-30T15:00:00Z","archive":"timba-0.0.1.tar.gz","sha256":"` + strings.Repeat("a", 64) + `","size_bytes":128,"description":"Legacy","rules":["rules/eventsalsa.md"],"skills":["eventsalsa-alpha"]}`)
		sig := bundle.SignManifest(legacyJSON, priv)
		m, err := bundle.VerifyManifest(legacyJSON, sig, ks)
		if err != nil {
			t.Fatalf("legacy manifest VerifyManifest failed: %v", err)
		}
		if m.Workflow != nil {
			t.Fatalf("expected nil Workflow on legacy manifest, got %v", m.Workflow)
		}
	})

	t.Run("B-E3 unknown JSON field rejected in bundle.json and manifest.json", func(t *testing.T) {
		t.Parallel()
		dir := makeValidStyleDir(t, "unk")
		writeFile(t, filepath.Join(dir, "bundle.json"), `{"schema_version":1,"kind":"style","name":"unk","description":"d","extra":true}`)
		if _, err := bundle.ValidateDir(dir); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("expected unknown field error on bundle.json, got %v", err)
		}
		raw := []byte(`{"schema_version":1,"kind":"style","name":"timba","version":"0.0.1","key_id":"k1","issued_at":"2026-12-30T15:00:00Z","archive":"timba-0.0.1.tar.gz","sha256":"` + strings.Repeat("a", 64) + `","size_bytes":128,"description":"d","skills":["eventsalsa-alpha"],"extra":true}`)
		if _, err := bundle.VerifyManifest(raw, bundle.SignManifest(raw, priv), ks); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("expected unknown field error on manifest.json, got %v", err)
		}
	})

	t.Run("B-S3 tampered workflow content or manifest rejected", func(t *testing.T) {
		t.Parallel()
		m := baseManifest()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		sig := bundle.SignManifest(raw, priv)
		tampered := bytes.Replace(raw, []byte("gate1.md"), []byte("gate2.md"), 1)
		if _, err := bundle.VerifyManifest(tampered, sig, ks); err == nil || !strings.Contains(err.Error(), "signature verification failed") {
			t.Fatalf("expected signature verification failure, got %v", err)
		}
		if err := bundle.ExtractVerified([]byte("tampered"), m.SHA256, t.TempDir()); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("expected sha256 mismatch before decompression, got %v", err)
		}
	})

	t.Run("B-S7 revoked or unknown key rejected on workflow bundle", func(t *testing.T) {
		t.Parallel()
		m := baseManifest()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		sig := bundle.SignManifest(raw, priv)
		revokedKS := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"k1": pub}, Revoked: map[string]bool{"k1": true}}
		if _, err := bundle.VerifyManifest(raw, sig, revokedKS); err == nil || !strings.Contains(err.Error(), "revoked") {
			t.Fatalf("expected revoked key error, got %v", err)
		}
		unknownKS := bundle.KeySet{Keys: map[string]ed25519.PublicKey{}}
		if _, err := bundle.VerifyManifest(raw, sig, unknownKS); err == nil || !strings.Contains(err.Error(), "unknown") {
			t.Fatalf("expected unknown key error, got %v", err)
		}
	})
}

func TestWorkflow_ExtractVerifiedSecurity(t *testing.T) {
	t.Parallel()

	type tarItem = struct {
		name     string
		typeflag byte
		body     []byte
		linkname string
	}

	cases := []struct {
		name    string
		entries []tarItem
		wantErr string
	}{
		{"B-S4 workflow double dot escape", []tarItem{{name: "workflow/../../etc/passwd", body: []byte("x")}}, "path traversal"},
		{"B-S4 workflow sibling escape", []tarItem{{name: "workflow/../evil.md", body: []byte("x")}}, "path traversal"},
		{"B-S4 absolute workflow path", []tarItem{{name: "/workflow/gate1.md", body: []byte("x")}}, "absolute"},
		{"B-S4 backslash workflow path", []tarItem{{name: `workflow\gate1.md`, body: []byte("x")}}, "backslash"},
		{"B-S5 workflow symlink", []tarItem{{name: "workflow/gate1.md", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}}, "unsupported tar entry type"},
		{"B-S5 workflow hardlink", []tarItem{{name: "workflow/gate1.md", typeflag: tar.TypeLink, linkname: "bundle.json"}}, "unsupported tar entry type"},
		{"B-S5 workflow fifo", []tarItem{{name: "workflow/gate1.md", typeflag: tar.TypeFifo}}, "unsupported tar entry type"},
		{"B-S5 workflow char device", []tarItem{{name: "workflow/gate1.md", typeflag: tar.TypeChar}}, "unsupported tar entry type"},
		{"B-S6 workflow size bomb", []tarItem{{name: "workflow/gate1.md", body: make([]byte, bundle.MaxArchiveBytes+512)}}, "max decompressed size"},
		{
			name: "B-S6 workflow entry count bomb",
			entries: func() []tarItem {
				out := make([]tarItem, bundle.MaxArchiveFiles+1)
				for i := range out {
					out[i] = tarItem{name: fmt.Sprintf("workflow/f-%04d.md", i), body: []byte("x")}
				}
				return out
			}(),
			wantErr: "max entry count",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, sha := buildTestTarGz(t, tc.entries)
			err := bundle.ExtractVerified(raw, sha, t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("%s: expected error containing %q, got %v", tc.name, tc.wantErr, err)
			}
		})
	}
}
