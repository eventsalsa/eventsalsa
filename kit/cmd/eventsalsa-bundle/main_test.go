package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit/bundle"
)

func writeBundleFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func makeTempRoots(t *testing.T) (stylesRoot, addonsRoot, styleDir string) {
	t.Helper()
	base := t.TempDir()
	stylesRoot = filepath.Join(base, "styles")
	addonsRoot = filepath.Join(base, "addons")

	styleDir = filepath.Join(stylesRoot, "timba")
	writeBundleFile(t, filepath.Join(styleDir, "bundle.json"), `{
  "schema_version": 1,
  "kind": "style",
  "name": "timba",
  "description": "Test style"
}
`)
	writeBundleFile(t, filepath.Join(styleDir, "version.txt"), "0.0.1\n")
	writeBundleFile(t, filepath.Join(styleDir, "rules", "eventsalsa.md"), "# Rules\n")
	writeBundleFile(t, filepath.Join(styleDir, "skills", "eventsalsa-alpha", "SKILL.md"), "---\nname: eventsalsa-alpha\ndescription: Alpha skill\n---\n\n# Alpha\n")

	addonDir := filepath.Join(addonsRoot, "fx")
	writeBundleFile(t, filepath.Join(addonDir, "bundle.json"), `{
  "schema_version": 1,
  "kind": "addon",
  "name": "fx",
  "description": "Test add-on"
}
`)
	writeBundleFile(t, filepath.Join(addonDir, "version.txt"), "0.0.1\n")
	writeBundleFile(t, filepath.Join(addonDir, "skills", "eventsalsa-fx", "SKILL.md"), "---\nname: eventsalsa-fx\ndescription: Fx skill\n---\n\n# Fx\n")

	return stylesRoot, addonsRoot, styleDir
}

func generateKeyPEMs(t *testing.T) (privPEM, pubPEM []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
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
	return privPEM, pubPEM
}

func TestRunValidate_HappyPath(t *testing.T) {
	stylesRoot, addonsRoot, _ := makeTempRoots(t)
	if err := runValidate([]string{"-styles", stylesRoot, "-addons", addonsRoot}); err != nil {
		t.Fatalf("runValidate failed: %v", err)
	}
}

func TestRunPackAndVerify_HappyPath(t *testing.T) {
	_, _, styleDir := makeTempRoots(t)
	privPEM, pubPEM := generateKeyPEMs(t)
	t.Setenv("ED25519_SIGNING_KEY", string(privPEM))

	outDir := filepath.Join(t.TempDir(), "dist")
	if err := runPack([]string{
		"-dir", styleDir,
		"-version", "0.0.1",
		"-key-id", "test-key",
		"-sign",
		"-out", outDir,
	}); err != nil {
		t.Fatalf("runPack -sign failed: %v", err)
	}

	pubPath := filepath.Join(t.TempDir(), "pub.pem")
	writeBundleFile(t, pubPath, string(pubPEM))
	if err := runVerify([]string{"-dir", outDir, "-pubkey", pubPath}); err != nil {
		t.Fatalf("runVerify failed: %v", err)
	}
}

func TestRunPack_FailurePaths(t *testing.T) {
	_, _, styleDir := makeTempRoots(t)

	t.Run("missing signing key", func(t *testing.T) {
		t.Setenv("ED25519_SIGNING_KEY", "")
		err := runPack([]string{
			"-dir", styleDir,
			"-version", "0.0.1",
			"-key-id", "test-key",
			"-sign",
			"-out", t.TempDir(),
		})
		if err == nil || !strings.Contains(err.Error(), "ED25519_SIGNING_KEY") {
			t.Fatalf("expected missing ED25519_SIGNING_KEY error, got %v", err)
		}
	})

	t.Run("invalid signing key PEM", func(t *testing.T) {
		t.Setenv("ED25519_SIGNING_KEY", "not-a-valid-pem")
		err := runPack([]string{
			"-dir", styleDir,
			"-version", "0.0.1",
			"-key-id", "test-key",
			"-sign",
			"-out", t.TempDir(),
		})
		if err == nil || !strings.Contains(err.Error(), "parse ED25519_SIGNING_KEY") {
			t.Fatalf("expected parse PEM error, got %v", err)
		}
	})

	t.Run("bad semver with leading v", func(t *testing.T) {
		err := runPack([]string{
			"-dir", styleDir,
			"-version", "v0.0.1",
			"-key-id", "test-key",
			"-out", t.TempDir(),
		})
		if err == nil || !strings.Contains(err.Error(), "invalid semver") {
			t.Fatalf("expected invalid semver error, got %v", err)
		}
	})
}

func TestRunVerify_FailurePaths(t *testing.T) {
	_, _, styleDir := makeTempRoots(t)
	privPEM, pubPEM := generateKeyPEMs(t)
	_, wrongPubPEM := generateKeyPEMs(t)
	t.Setenv("ED25519_SIGNING_KEY", string(privPEM))

	tmp := t.TempDir()
	pubPath := filepath.Join(tmp, "pub.pem")
	wrongPubPath := filepath.Join(tmp, "wrong-pub.pem")
	writeBundleFile(t, pubPath, string(pubPEM))
	writeBundleFile(t, wrongPubPath, string(wrongPubPEM))

	seedSignedDist := func(t *testing.T) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "dist")
		if err := runPack([]string{
			"-dir", styleDir,
			"-version", "0.0.1",
			"-key-id", "test-key",
			"-sign",
			"-out", dir,
		}); err != nil {
			t.Fatalf("seed runPack: %v", err)
		}
		return dir
	}

	t.Run("wrong public key", func(t *testing.T) {
		distDir := seedSignedDist(t)
		err := runVerify([]string{"-dir", distDir, "-pubkey", wrongPubPath})
		if err == nil || !strings.Contains(err.Error(), "signature verification failed") {
			t.Fatalf("expected signature verification failure, got %v", err)
		}
	})

	t.Run("tampered archive byte", func(t *testing.T) {
		distDir := seedSignedDist(t)
		archivePath := filepath.Join(distDir, "timba-0.0.1.tar.gz")
		data, err := os.ReadFile(archivePath)
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		data[0] ^= 0xff
		if wErr := os.WriteFile(archivePath, data, 0o600); wErr != nil {
			t.Fatalf("write tampered archive: %v", wErr)
		}
		err = runVerify([]string{"-dir", distDir, "-pubkey", pubPath})
		if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
			t.Fatalf("expected sha256 mismatch, got %v", err)
		}
	})

	t.Run("archive size_bytes mismatch", func(t *testing.T) {
		distDir := seedSignedDist(t)
		archivePath := filepath.Join(distDir, "timba-0.0.1.tar.gz")
		data, err := os.ReadFile(archivePath)
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		data = append(data, 0x00)
		if wErr := os.WriteFile(archivePath, data, 0o600); wErr != nil {
			t.Fatalf("write resized archive: %v", wErr)
		}
		err = runVerify([]string{"-dir", distDir, "-pubkey", pubPath})
		if err == nil || !strings.Contains(err.Error(), "size mismatch") {
			t.Fatalf("expected archive size mismatch, got %v", err)
		}
	})

	t.Run("missing manifest.json.sig", func(t *testing.T) {
		distDir := seedSignedDist(t)
		if err := os.Remove(filepath.Join(distDir, bundle.ManifestSigFile)); err != nil {
			t.Fatalf("remove sig: %v", err)
		}
		err := runVerify([]string{"-dir", distDir, "-pubkey", pubPath})
		if err == nil || !strings.Contains(err.Error(), bundle.ManifestSigFile) {
			t.Fatalf("expected missing %s error, got %v", bundle.ManifestSigFile, err)
		}
	})
}

func TestRunPackAndVerify_WithWorkflowHooks(t *testing.T) {
	_, _, styleDir := makeTempRoots(t)
	writeBundleFile(t, filepath.Join(styleDir, "workflow", "configure.md"), "- Configure hook.\n")
	writeBundleFile(t, filepath.Join(styleDir, "workflow", "gate1.md"), "- Gate 1 hook.\n")

	privPEM, pubPEM := generateKeyPEMs(t)
	t.Setenv("ED25519_SIGNING_KEY", string(privPEM))

	outDir := filepath.Join(t.TempDir(), "dist")
	if err := runPack([]string{
		"-dir", styleDir,
		"-version", "0.0.1",
		"-key-id", "test-key",
		"-sign",
		"-out", outDir,
	}); err != nil {
		t.Fatalf("runPack with workflow hooks failed: %v", err)
	}
	manifestRaw, err := os.ReadFile(filepath.Join(outDir, bundle.ManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if !strings.Contains(string(manifestRaw), `"workflow/configure.md"`) || !strings.Contains(string(manifestRaw), `"workflow/gate1.md"`) {
		t.Fatalf("manifest missing workflow paths:\n%s", manifestRaw)
	}

	pubPath := filepath.Join(t.TempDir(), "pub.pem")
	writeBundleFile(t, pubPath, string(pubPEM))
	if err := runVerify([]string{"-dir", outDir, "-pubkey", pubPath}); err != nil {
		t.Fatalf("runVerify with workflow hooks failed: %v", err)
	}
}
