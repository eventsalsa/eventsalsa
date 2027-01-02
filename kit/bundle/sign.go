package bundle

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"strings"
	"time"
)

// ParsePrivateKeyPEM parses a PKCS#8 Ed25519 PRIVATE KEY PEM block after trimming whitespace.
func ParsePrivateKeyPEM(pemBytes []byte) (ed25519.PrivateKey, error) {
	trimmed := bytes.TrimSpace(pemBytes)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty private key PEM")
	}
	block, rest := pem.Decode(trimmed)
	if block == nil {
		return nil, fmt.Errorf("failed to decode private key PEM")
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("unexpected trailing data after private key PEM block")
	}
	if block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("unexpected PEM block type %q, want PRIVATE KEY", block.Type)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse PKCS#8 private key: %w", err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is %T, want ed25519.PrivateKey", parsed)
	}
	return priv, nil
}

// ParsePublicKeyPEM parses an SPKI Ed25519 PUBLIC KEY PEM block after trimming whitespace.
func ParsePublicKeyPEM(pemBytes []byte) (ed25519.PublicKey, error) {
	trimmed := bytes.TrimSpace(pemBytes)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty public key PEM")
	}
	block, rest := pem.Decode(trimmed)
	if block == nil {
		return nil, fmt.Errorf("failed to decode public key PEM")
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("unexpected trailing data after public key PEM block")
	}
	if block.Type != "PUBLIC KEY" {
		return nil, fmt.Errorf("unexpected PEM block type %q, want PUBLIC KEY", block.Type)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse SPKI public key: %w", err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is %T, want ed25519.PublicKey", parsed)
	}
	return pub, nil
}

// MarshalPublicKeyPEM encodes an Ed25519 public key as an SPKI PUBLIC KEY PEM block.
func MarshalPublicKeyPEM(pub ed25519.PublicKey) ([]byte, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid ed25519 public key size %d", len(pub))
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("marshal SPKI public key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// SignManifest signs raw manifest bytes with Ed25519 and returns base64 + trailing newline.
func SignManifest(manifestBytes []byte, priv ed25519.PrivateKey) string {
	sig := ed25519.Sign(priv, manifestBytes)
	return base64.StdEncoding.EncodeToString(sig) + "\n"
}

// VerifyManifest validates manifest structure, key trust/revocation, and Ed25519 signature.
// It fails closed on any malformed field or verification error.
func VerifyManifest(manifestBytes []byte, sigText string, ks KeySet) (*Manifest, error) {
	var m Manifest
	if err := decodeStrictJSON(manifestBytes, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ManifestFile, err)
	}
	if err := validateManifestFields(&m); err != nil {
		return nil, err
	}
	if ks.Revoked[m.KeyID] {
		return nil, fmt.Errorf("manifest signing key %q is revoked", m.KeyID)
	}
	pub, ok := ks.Keys[m.KeyID]
	if !ok {
		return nil, fmt.Errorf("unknown manifest signing key %q", m.KeyID)
	}
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("trusted public key %q has invalid size %d", m.KeyID, len(pub))
	}
	sigClean := strings.TrimSpace(sigText)
	if sigClean == "" {
		return nil, fmt.Errorf("empty manifest signature")
	}
	sig, err := base64.StdEncoding.DecodeString(sigClean)
	if err != nil {
		return nil, fmt.Errorf("decode manifest signature base64: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("invalid manifest signature length %d, want %d", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, manifestBytes, sig) {
		return nil, fmt.Errorf("manifest signature verification failed for key %q", m.KeyID)
	}
	return &m, nil
}

func validateManifestFields(m *Manifest) error {
	if m.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("manifest schema_version = %d, want %d", m.SchemaVersion, CurrentSchemaVersion)
	}
	if m.Kind != KindStyle && m.Kind != KindAddon {
		return fmt.Errorf("manifest kind %q must be %q or %q", m.Kind, KindStyle, KindAddon)
	}
	if !kebabNamePattern.MatchString(m.Name) {
		return fmt.Errorf("manifest name %q must be lowercase kebab-case", m.Name)
	}
	if err := ValidateSemver(m.Version); err != nil {
		return fmt.Errorf("manifest version: %w", err)
	}
	if strings.TrimSpace(m.KeyID) == "" {
		return fmt.Errorf("manifest key_id must not be empty")
	}
	if _, err := time.Parse(time.RFC3339, m.IssuedAt); err != nil {
		return fmt.Errorf("manifest issued_at %q must be RFC3339: %w", m.IssuedAt, err)
	}
	wantArchive := fmt.Sprintf("%s-%s.tar.gz", m.Name, m.Version)
	if m.Archive != wantArchive {
		return fmt.Errorf("manifest archive %q does not match expected %q", m.Archive, wantArchive)
	}
	if !isLowerHex64(m.SHA256) {
		return fmt.Errorf("manifest sha256 %q must be 64 lowercase hex characters", m.SHA256)
	}
	if m.SizeBytes <= 0 {
		return fmt.Errorf("manifest size_bytes must be positive, got %d", m.SizeBytes)
	}
	if strings.TrimSpace(m.Description) == "" {
		return fmt.Errorf("manifest description must not be empty")
	}
	if err := validateManifestSkills(m.Skills); err != nil {
		return err
	}
	if err := validateManifestWorkflow(m.Workflow); err != nil {
		return err
	}
	return nil
}

func validateManifestSkills(skills []string) error {
	if len(skills) == 0 {
		return fmt.Errorf("manifest skills must not be empty")
	}
	seenSkills := make(map[string]bool, len(skills))
	for _, sk := range skills {
		if !kebabNamePattern.MatchString(sk) {
			return fmt.Errorf("manifest skill name %q must be lowercase kebab-case", sk)
		}
		if IsReservedSkillName(sk) {
			return fmt.Errorf("manifest skill %q is reserved for CLI-managed canonical workflow skills", sk)
		}
		if seenSkills[sk] {
			return fmt.Errorf("manifest skills contains duplicate %q", sk)
		}
		seenSkills[sk] = true
	}
	return nil
}

func validateManifestWorkflow(workflow []string) error {
	prev := ""
	for i, w := range workflow {
		if !IsAllowedWorkflowPath(w) {
			return fmt.Errorf("manifest workflow contains disallowed path %q", w)
		}
		if i > 0 {
			if w == prev {
				return fmt.Errorf("manifest workflow contains duplicate path %q", w)
			}
			if w < prev {
				return fmt.Errorf("manifest workflow paths must be sorted ascending (%q before %q)", prev, w)
			}
		}
		prev = w
	}
	return nil
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON data")
	}
	return nil
}
