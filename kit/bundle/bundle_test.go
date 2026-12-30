package bundle_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eventsalsa.dev/kit/bundle"
)

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func makeValidStyleDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writeFile(t, filepath.Join(dir, "bundle.json"), `{
  "schema_version": 1,
  "kind": "style",
  "name": "`+name+`",
  "description": "Test style bundle"
}
`)
	writeFile(t, filepath.Join(dir, "version.txt"), "0.0.1\n")
	writeFile(t, filepath.Join(dir, "CHANGELOG.md"), "# Changelog\n")
	writeFile(t, filepath.Join(dir, "rules", "eventsalsa.md"), "# Eventsalsa Rules\n")
	writeFile(t, filepath.Join(dir, "skills", "eventsalsa-alpha", "SKILL.md"), `---
name: eventsalsa-alpha
description: "Alpha skill: handles stuff cleanly."
---

# Alpha

See [ref](references/guide.md).
`)
	writeFile(t, filepath.Join(dir, "skills", "eventsalsa-alpha", "references", "guide.md"), "# Guide\n")
	return dir
}

func makeValidAddonDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writeFile(t, filepath.Join(dir, "bundle.json"), `{
  "schema_version": 1,
  "kind": "addon",
  "name": "`+name+`",
  "description": "Test addon bundle"
}
`)
	writeFile(t, filepath.Join(dir, "version.txt"), "0.1.0\n")
	writeFile(t, filepath.Join(dir, "skills", "eventsalsa-"+name, "SKILL.md"), `---
name: eventsalsa-`+name+`
description: Test addon skill
---

# Addon
`)
	return dir
}

func generateTestKeyPair(t *testing.T) (pub ed25519.PublicKey, priv ed25519.PrivateKey, pubPEM, privPEM []byte) {
	t.Helper()
	var err error
	pub, priv, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	privPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	pubPEM, err = bundle.MarshalPublicKeyPEM(pub)
	if err != nil {
		t.Fatalf("MarshalPublicKeyPEM: %v", err)
	}
	return pub, priv, pubPEM, privPEM
}

func buildTestTarGz(t *testing.T, entries []struct {
	name     string
	typeflag byte
	body     []byte
	linkname string
}) (archiveBytes []byte, sha256Hex string) {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o644,
			Typeflag: tf,
			Size:     int64(len(e.body)),
			Linkname: e.linkname,
		}
		if tf != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader %s: %v", e.name, err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("Write %s: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tw.Close: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("gzw.Close: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestDefaultKeySet(t *testing.T) {
	t.Parallel()

	ks := bundle.DefaultKeySet()
	if len(ks.Keys) != 1 {
		t.Fatalf("len(DefaultKeySet().Keys) = %d, want 1", len(ks.Keys))
	}
	pub, ok := ks.Keys["2026-01"]
	if !ok {
		t.Fatal(`DefaultKeySet() missing key ID "2026-01"`)
	}
	if len(pub) != ed25519.PublicKeySize {
		t.Fatalf("public key length = %d, want %d", len(pub), ed25519.PublicKeySize)
	}
	if ks.Revoked == nil {
		t.Fatal("DefaultKeySet().Revoked must be initialized non-nil map")
	}
	if len(ks.Revoked) != 0 {
		t.Fatalf("DefaultKeySet().Revoked = %v, want empty", ks.Revoked)
	}
}

func TestValidateDir_ValidStyleAndAddon(t *testing.T) {
	t.Parallel()

	styleDir := makeValidStyleDir(t, "timba")
	vb, err := bundle.ValidateDir(styleDir)
	if err != nil {
		t.Fatalf("ValidateDir style: %v", err)
	}
	if vb.Config.Kind != bundle.KindStyle || vb.Config.Name != "timba" || vb.Version != "0.0.1" {
		t.Fatalf("unexpected validated style: %+v", vb)
	}
	if len(vb.Rules) != 1 || vb.Rules[0] != "rules/eventsalsa.md" {
		t.Fatalf("unexpected style rules: %v", vb.Rules)
	}
	if len(vb.Skills) != 1 || vb.Skills[0] != "eventsalsa-alpha" {
		t.Fatalf("unexpected style skills: %v", vb.Skills)
	}

	addonDir := makeValidAddonDir(t, "fx")
	avb, err := bundle.ValidateDir(addonDir)
	if err != nil {
		t.Fatalf("ValidateDir addon: %v", err)
	}
	if avb.Config.Kind != bundle.KindAddon || len(avb.Rules) != 0 || len(avb.Skills) != 1 {
		t.Fatalf("unexpected validated addon: %+v", avb)
	}
}

func TestValidateDir_FrontmatterAndReferenceErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		mutate  func(t *testing.T, dir string)
		wantErr string
	}{
		{
			name: "missing frontmatter delimiter",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "# No frontmatter\n")
			},
			wantErr: "YAML frontmatter delimiter",
		},
		{
			name: "unclosed frontmatter",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: oops\n")
			},
			wantErr: "close YAML frontmatter",
		},
		{
			name: "unquoted colon trap",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: breaks: yaml parser\n---\n\n# Body\n")
			},
			wantErr: "unquoted colon",
		},
		{
			name: "mismatched skill name",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: wrong-name\ndescription: ok\n---\n\n# Body\n")
			},
			wantErr: "does not match skill directory",
		},
		{
			name: "missing description",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\n---\n\n# Body\n")
			},
			wantErr: "description must not be empty",
		},
		{
			name: "orphaned reference",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "references", "orphan.md"), "# Orphan\n")
			},
			wantErr: "unlinked reference",
		},
		{
			name: "broken reference link",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: ok\n---\n\nSee [x](references/missing.md).\n")
			},
			wantErr: "missing reference",
		},
		{
			name: "empty reference file",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: ok\n---\n\nSee [x](references/empty.md).\n")
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "references", "empty.md"), "   \n")
			},
			wantErr: "must not be empty",
		},
		{
			name: "symlink rejected",
			mutate: func(t *testing.T, dir string) {
				target := filepath.Join(t.TempDir(), "ext.md")
				writeFile(t, target, "# external\n")
				if err := os.Symlink(target, filepath.Join(dir, "skills", "eventsalsa-fx", "extra.md")); err != nil {
					t.Fatalf("symlink: %v", err)
				}
			},
			wantErr: "symlink rejected",
		},
		{
			name: "bad version leading v",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "version.txt"), "v1.0.0\n")
			},
			wantErr: "invalid semver",
		},
		{
			name: "bundle.json name mismatch",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "bundle.json"), `{"schema_version":1,"kind":"addon","name":"other","description":"mismatch"}`)
			},
			wantErr: "does not match directory name",
		},
		{
			name: "bundle.json unknown field",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "bundle.json"), `{"schema_version":1,"kind":"addon","name":"fx","description":"ok","extra":true}`)
			},
			wantErr: "unknown field",
		},
		{
			name: "duplicate YAML frontmatter key",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: first\ndescription: second\n---\n")
			},
			wantErr: "duplicates key",
		},
		{
			name: "unclosed double-quoted YAML value",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: \"unclosed value\n---\n")
			},
			wantErr: "unclosed double-quoted",
		},
		{
			name: "unescaped inner quote in double-quoted YAML value",
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: \"hello \"world\"\"\n---\n")
			},
			wantErr: "unescaped quote",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := makeValidAddonDir(t, "fx")
			tc.mutate(t, dir)
			_, err := bundle.ValidateDir(dir)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestValidateDir_StyleRequiresRulesEventsalsa(t *testing.T) {
	t.Parallel()

	dir := makeValidStyleDir(t, "timba")
	if err := os.Remove(filepath.Join(dir, "rules", "eventsalsa.md")); err != nil {
		t.Fatalf("remove rules: %v", err)
	}
	if _, err := bundle.ValidateDir(dir); err == nil || !strings.Contains(err.Error(), "rules/eventsalsa.md") {
		t.Fatalf("expected missing rules/eventsalsa.md error, got %v", err)
	}
}

func TestValidateRoot_ChecksKind(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	addonDir := filepath.Join(root, "fx")
	writeFile(t, filepath.Join(addonDir, "bundle.json"), `{"schema_version":1,"kind":"addon","name":"fx","description":"fx"}`)
	writeFile(t, filepath.Join(addonDir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: fx\n---\n")

	bundles, err := bundle.ValidateRoot(root, bundle.KindAddon)
	if err != nil || len(bundles) != 1 {
		t.Fatalf("ValidateRoot(addon) = (%v, %v)", bundles, err)
	}
	if _, err := bundle.ValidateRoot(root, bundle.KindStyle); err == nil || !strings.Contains(err.Error(), "has kind") {
		t.Fatalf("expected kind mismatch error, got %v", err)
	}
}

func TestPackDir_DeterministicAndExcludesMetadata(t *testing.T) {
	t.Parallel()

	dirA := makeValidStyleDir(t, "timba")
	dirB := makeValidStyleDir(t, "timba")
	// Change mtime and CHANGELOG/version on dirB — archive bytes & SHA-256 must stay identical.
	writeFile(t, filepath.Join(dirB, "version.txt"), "9.9.9\n")
	writeFile(t, filepath.Join(dirB, "CHANGELOG.md"), "# Totally Different Changelog\n")
	oldTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dirB, "rules", "eventsalsa.md"), oldTime, oldTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	outA := filepath.Join(t.TempDir(), "a.tar.gz")
	outB := filepath.Join(t.TempDir(), "b.tar.gz")
	shaA, sizeA, err := bundle.PackDir(dirA, outA)
	if err != nil {
		t.Fatalf("PackDir A: %v", err)
	}
	shaB, sizeB, err := bundle.PackDir(dirB, outB)
	if err != nil {
		t.Fatalf("PackDir B: %v", err)
	}
	if shaA != shaB || sizeA != sizeB {
		t.Fatalf("expected deterministic archive: A=(%s,%d) B=(%s,%d)", shaA, sizeA, shaB, sizeB)
	}

	raw, err := os.ReadFile(outA)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "extracted")
	if err := bundle.ExtractVerified(raw, shaA, dest); err != nil {
		t.Fatalf("ExtractVerified: %v", err)
	}
	for _, mustExist := range []string{
		"bundle.json",
		filepath.Join("rules", "eventsalsa.md"),
		filepath.Join("skills", "eventsalsa-alpha", "SKILL.md"),
		filepath.Join("skills", "eventsalsa-alpha", "references", "guide.md"),
	} {
		if _, err := os.Stat(filepath.Join(dest, mustExist)); err != nil {
			t.Errorf("expected extracted %s: %v", mustExist, err)
		}
	}
	for _, mustExclude := range []string{"version.txt", "CHANGELOG.md"} {
		if _, err := os.Lstat(filepath.Join(dest, mustExclude)); !os.IsNotExist(err) {
			t.Errorf("expected %s excluded from archive, got err=%v", mustExclude, err)
		}
	}
}

func TestSignAndVerifyManifest(t *testing.T) {
	t.Parallel()

	pub, priv, pubPEM, privPEM := generateTestKeyPair(t)
	_, otherPriv, _, _ := generateTestKeyPair(t)

	gotPriv, err := bundle.ParsePrivateKeyPEM(append([]byte("\n  "), append(privPEM, []byte("  \n")...)...))
	if err != nil || !bytes.Equal(gotPriv, priv) {
		t.Fatalf("ParsePrivateKeyPEM round-trip failed: %v", err)
	}
	gotPub, err := bundle.ParsePublicKeyPEM(append([]byte("\n"), append(pubPEM, []byte("\n")...)...))
	if err != nil || !bytes.Equal(gotPub, pub) {
		t.Fatalf("ParsePublicKeyPEM round-trip failed: %v", err)
	}

	dir := makeValidStyleDir(t, "timba")
	vb, err := bundle.ValidateDir(dir)
	if err != nil {
		t.Fatalf("ValidateDir: %v", err)
	}
	sha := strings.Repeat("a", 64)
	m := bundle.NewManifest(vb, "0.0.1", "2026-01", "timba-0.0.1.tar.gz", sha, 1234, time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC))
	manifestBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	sig := bundle.SignManifest(manifestBytes, gotPriv)

	ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{"2026-01": gotPub}}
	verified, err := bundle.VerifyManifest(manifestBytes, sig, ks)
	if err != nil {
		t.Fatalf("VerifyManifest valid: %v", err)
	}
	if verified.Name != "timba" || verified.KeyID != "2026-01" {
		t.Fatalf("unexpected verified manifest: %+v", verified)
	}

	// Tampered byte must fail.
	tampered := append([]byte(nil), manifestBytes...)
	tampered[len(tampered)-2] ^= 1
	if _, err := bundle.VerifyManifest(tampered, sig, ks); err == nil {
		t.Fatal("expected error for tampered manifest")
	}

	// Wrong key signature must fail.
	wrongSig := bundle.SignManifest(manifestBytes, otherPriv)
	if _, err := bundle.VerifyManifest(manifestBytes, wrongSig, ks); err == nil {
		t.Fatal("expected error for wrong signing key")
	}

	// Revoked key_id must fail.
	revokedKS := bundle.KeySet{
		Keys:    map[string]ed25519.PublicKey{"2026-01": gotPub},
		Revoked: map[string]bool{"2026-01": true},
	}
	if _, err := bundle.VerifyManifest(manifestBytes, sig, revokedKS); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("expected revoked key error, got %v", err)
	}

	// Unknown key_id must fail.
	if _, err := bundle.VerifyManifest(manifestBytes, sig, bundle.KeySet{Keys: map[string]ed25519.PublicKey{}}); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("expected unknown key error, got %v", err)
	}

	// Malformed base64 / wrong signature length must fail.
	if _, err := bundle.VerifyManifest(manifestBytes, "not-valid-base64!!!", ks); err == nil {
		t.Fatal("expected error for malformed base64")
	}
	shortSig := base64.StdEncoding.EncodeToString([]byte("short"))
	if _, err := bundle.VerifyManifest(manifestBytes, shortSig, ks); err == nil {
		t.Fatal("expected error for short signature")
	}

	// Strict JSON: unknown field and trailing JSON data must fail.
	unknownFieldJSON := []byte(strings.Replace(string(manifestBytes), `"key_id": "2026-01",`, `"key_id": "2026-01", "unexpected": 1,`, 1))
	if _, err := bundle.VerifyManifest(unknownFieldJSON, bundle.SignManifest(unknownFieldJSON, gotPriv), ks); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
	trailingJSON := append(append([]byte(nil), manifestBytes...), []byte("{}\n")...)
	if _, err := bundle.VerifyManifest(trailingJSON, bundle.SignManifest(trailingJSON, gotPriv), ks); err == nil || !strings.Contains(err.Error(), "trailing JSON") {
		t.Fatalf("expected trailing JSON error, got %v", err)
	}

	// Invalid issued_at must fail.
	badIssued := m
	badIssued.IssuedAt = "not-a-timestamp"
	badIssuedBytes, err := json.Marshal(badIssued)
	if err != nil {
		t.Fatalf("marshal badIssued: %v", err)
	}
	if _, err := bundle.VerifyManifest(badIssuedBytes, bundle.SignManifest(badIssuedBytes, gotPriv), ks); err == nil || !strings.Contains(err.Error(), "RFC3339") {
		t.Fatalf("expected RFC3339 issued_at error, got %v", err)
	}

	// Mismatched archive name must fail.
	badArchive := m
	badArchive.Archive = "other-0.0.1.tar.gz"
	badArchiveBytes, err := json.Marshal(badArchive)
	if err != nil {
		t.Fatalf("marshal badArchive: %v", err)
	}
	if _, err := bundle.VerifyManifest(badArchiveBytes, bundle.SignManifest(badArchiveBytes, gotPriv), ks); err == nil || !strings.Contains(err.Error(), "does not match expected") {
		t.Fatalf("expected archive name mismatch error, got %v", err)
	}

	// Non-Ed25519 (ECDSA P-256) PEM must be rejected for both private and public keys.
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey ECDSA: %v", err)
	}
	ecPrivDER, err := x509.MarshalPKCS8PrivateKey(ecPriv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey ECDSA: %v", err)
	}
	ecPrivPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPrivDER})
	if _, err := bundle.ParsePrivateKeyPEM(ecPrivPEM); err == nil || !strings.Contains(err.Error(), "want ed25519.PrivateKey") {
		t.Fatalf("expected non-ed25519 private key error, got %v", err)
	}
	ecPubDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey ECDSA: %v", err)
	}
	ecPubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecPubDER})
	if _, err := bundle.ParsePublicKeyPEM(ecPubPEM); err == nil || !strings.Contains(err.Error(), "want ed25519.PublicKey") {
		t.Fatalf("expected non-ed25519 public key error, got %v", err)
	}
}

func TestExtractVerified_SecurityChecks(t *testing.T) {
	t.Parallel()

	t.Run("sha256 mismatch rejected before decompress", func(t *testing.T) {
		t.Parallel()
		err := bundle.ExtractVerified([]byte("not even gzip"), strings.Repeat("0", 64), t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("expected sha256 mismatch, got %v", err)
		}
	})

	cases := []struct {
		name    string
		entries []struct {
			name     string
			typeflag byte
			body     []byte
			linkname string
		}
		wantErr string
	}{
		{
			name: "path traversal",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "../escape.txt", body: []byte("boom")}},
			wantErr: "path traversal",
		},
		{
			name: "absolute path",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "/etc/passwd", body: []byte("boom")}},
			wantErr: "absolute",
		},
		{
			name: "backslash path",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: `skills\evil.md`, body: []byte("boom")}},
			wantErr: "backslash",
		},
		{
			name: "symlink entry",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}},
			wantErr: "unsupported tar entry type",
		},
		{
			name: "hardlink entry",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "hardlink", typeflag: tar.TypeLink, linkname: "bundle.json"}},
			wantErr: "unsupported tar entry type",
		},
		{
			name: "oversized bomb",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "big.bin", body: make([]byte, bundle.MaxArchiveBytes+1024)}},
			wantErr: "max decompressed size",
		},
		{
			name: "nested path traversal",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "skills/../../escape.txt", body: []byte("boom")}},
			wantErr: "path traversal",
		},
		{
			name: "fifo special entry",
			entries: []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			}{{name: "pipe", typeflag: tar.TypeFifo}},
			wantErr: "unsupported tar entry type",
		},
		{
			name: "cumulative multi-file size bomb",
			entries: func() []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			} {
				chunk := make([]byte, bundle.MaxArchiveBytes/4+1024)
				return []struct {
					name     string
					typeflag byte
					body     []byte
					linkname string
				}{
					{name: "part1.bin", body: chunk},
					{name: "part2.bin", body: chunk},
					{name: "part3.bin", body: chunk},
					{name: "part4.bin", body: chunk},
				}
			}(),
			wantErr: "max decompressed size",
		},
		{
			name: "file count bomb",
			entries: func() []struct {
				name     string
				typeflag byte
				body     []byte
				linkname string
			} {
				out := make([]struct {
					name     string
					typeflag byte
					body     []byte
					linkname string
				}, bundle.MaxArchiveFiles+1)
				for i := range out {
					out[i] = struct {
						name     string
						typeflag byte
						body     []byte
						linkname string
					}{name: fmt.Sprintf("f-%04d.md", i), body: []byte("x")}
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
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
