package main

import (
	"crypto/ed25519"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"eventsalsa.dev/kit/bundle"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "validate":
		err = runValidate(os.Args[2:])
	case "pack":
		err = runPack(os.Args[2:])
	case "verify":
		err = runVerify(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "eventsalsa-bundle: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: eventsalsa-bundle <validate|pack|verify> [flags]")
}

func runValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	stylesDir := fs.String("styles", "", "path to styles/ root directory")
	addonsDir := fs.String("addons", "", "path to addons/ root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *stylesDir == "" && *addonsDir == "" {
		return fmt.Errorf("at least one of -styles or -addons is required")
	}
	if *stylesDir != "" {
		styles, err := bundle.ValidateRoot(*stylesDir, bundle.KindStyle)
		if err != nil {
			return fmt.Errorf("validate styles: %w", err)
		}
		fmt.Printf("validated %d style bundle(s)\n", len(styles))
	}
	if *addonsDir != "" {
		addons, err := bundle.ValidateRoot(*addonsDir, bundle.KindAddon)
		if err != nil {
			return fmt.Errorf("validate addons: %w", err)
		}
		fmt.Printf("validated %d add-on bundle(s)\n", len(addons))
	}
	return nil
}

func runPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	dir := fs.String("dir", "", "path to bundle directory")
	version := fs.String("version", "", "bundle semver (X.Y.Z, no leading v)")
	keyID := fs.String("key-id", "", "signing key identifier")
	outDir := fs.String("out", "", "output directory for archive and manifest")
	sign := fs.Bool("sign", false, "sign manifest.json using ED25519_SIGNING_KEY env var and self-verify")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *version == "" || *keyID == "" || *outDir == "" {
		return fmt.Errorf("pack requires -dir, -version, -key-id, and -out")
	}
	cleanVer := strings.TrimSpace(*version)
	if err := bundle.ValidateSemver(cleanVer); err != nil {
		return err
	}
	vb, err := bundle.ValidateDir(*dir)
	if err != nil {
		return fmt.Errorf("validate bundle: %w", err)
	}
	if mkErr := os.MkdirAll(*outDir, 0o750); mkErr != nil {
		return fmt.Errorf("create output dir %q: %w", *outDir, mkErr)
	}

	archiveName := fmt.Sprintf("%s-%s.tar.gz", vb.Config.Name, cleanVer)
	archivePath := filepath.Join(*outDir, archiveName)
	shaHex, sizeBytes, err := bundle.PackDir(vb.Dir, archivePath)
	if err != nil {
		return fmt.Errorf("pack bundle: %w", err)
	}

	manifest := bundle.NewManifest(vb, cleanVer, strings.TrimSpace(*keyID), archiveName, shaHex, sizeBytes, time.Now().UTC())
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	manifestPath := filepath.Join(*outDir, bundle.ManifestFile)
	if err := os.WriteFile(manifestPath, manifestBytes, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", bundle.ManifestFile, err)
	}

	if *sign {
		if err := signAndSelfVerify(*outDir, manifestBytes, manifest.KeyID); err != nil {
			return err
		}
	}

	fmt.Printf("packed %s (%s, %d bytes, sha256=%s)\n", archivePath, vb.Config.Kind, sizeBytes, shaHex)
	return nil
}

func signAndSelfVerify(outDir string, manifestBytes []byte, keyID string) error {
	rawPEM := os.Getenv("ED25519_SIGNING_KEY")
	if strings.TrimSpace(rawPEM) == "" {
		return fmt.Errorf("-sign requires ED25519_SIGNING_KEY environment variable")
	}
	priv, err := bundle.ParsePrivateKeyPEM([]byte(rawPEM))
	if err != nil {
		return fmt.Errorf("parse ED25519_SIGNING_KEY: %w", err)
	}
	sigText := bundle.SignManifest(manifestBytes, priv)
	sigPath := filepath.Join(outDir, bundle.ManifestSigFile)
	if err := os.WriteFile(sigPath, []byte(sigText), 0o600); err != nil { //nolint:gosec // outDir is a validated CLI output flag
		return fmt.Errorf("write %s: %w", bundle.ManifestSigFile, err)
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return fmt.Errorf("unexpected public key type from ed25519 private key")
	}
	if err := verifyDistDir(outDir, keyID, pub); err != nil {
		return fmt.Errorf("self-verify failed: %w", err)
	}
	return nil
}

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	distDir := fs.String("dir", "", "directory containing manifest.json, manifest.json.sig, and archive")
	pubkeyPath := fs.String("pubkey", "", "path to SPKI Ed25519 public key PEM file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *distDir == "" || *pubkeyPath == "" {
		return fmt.Errorf("verify requires -dir and -pubkey")
	}
	pubPEM, err := os.ReadFile(*pubkeyPath) //nolint:gosec // CLI accepts caller-supplied public key path
	if err != nil {
		return fmt.Errorf("read public key %q: %w", *pubkeyPath, err)
	}
	pub, err := bundle.ParsePublicKeyPEM(pubPEM)
	if err != nil {
		return fmt.Errorf("parse public key %q: %w", *pubkeyPath, err)
	}
	if err := verifyDistDir(*distDir, "", pub); err != nil {
		return err
	}
	fmt.Printf("verified %s\n", *distDir)
	return nil
}

func verifyDistDir(distDir, wantKeyID string, pub ed25519.PublicKey) error {
	manifestPath := filepath.Join(distDir, bundle.ManifestFile)
	manifestBytes, err := os.ReadFile(manifestPath) //nolint:gosec // CLI verifies caller-supplied dist directory
	if err != nil {
		return fmt.Errorf("read %s: %w", bundle.ManifestFile, err)
	}
	sigPath := filepath.Join(distDir, bundle.ManifestSigFile)
	sigBytes, err := os.ReadFile(sigPath) //nolint:gosec // CLI verifies caller-supplied dist directory
	if err != nil {
		return fmt.Errorf("read %s: %w", bundle.ManifestSigFile, err)
	}

	var peek struct {
		KeyID string `json:"key_id"`
	}
	if uErr := json.Unmarshal(manifestBytes, &peek); uErr != nil {
		return fmt.Errorf("parse %s key_id: %w", bundle.ManifestFile, uErr)
	}
	keyID := peek.KeyID
	if wantKeyID != "" {
		keyID = wantKeyID
	}

	ks := bundle.KeySet{Keys: map[string]ed25519.PublicKey{keyID: pub}}
	m, err := bundle.VerifyManifest(manifestBytes, string(sigBytes), ks)
	if err != nil {
		return err
	}

	archivePath := filepath.Join(distDir, m.Archive)
	tarGzBytes, err := os.ReadFile(archivePath) //nolint:gosec // m.Archive is validated strictly as <name>-<version>.tar.gz
	if err != nil {
		return fmt.Errorf("read archive %q: %w", m.Archive, err)
	}
	if int64(len(tarGzBytes)) != m.SizeBytes {
		return fmt.Errorf("archive size mismatch: got %d, want %d", len(tarGzBytes), m.SizeBytes)
	}

	tmpDir, err := os.MkdirTemp("", "eventsalsa-bundle-verify-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if err := bundle.ExtractVerified(tarGzBytes, m.SHA256, tmpDir); err != nil {
		return fmt.Errorf("extract verified archive: %w", err)
	}
	return nil
}
