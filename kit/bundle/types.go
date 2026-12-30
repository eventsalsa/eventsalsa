package bundle

import (
	"crypto/ed25519"
	"time"
)

// Kind identifies whether a bundle is a style or an add-on.
type Kind string

const (
	// KindStyle denotes a foundational Eventsalsa style bundle under styles/.
	KindStyle Kind = "style"
	// KindAddon denotes an optional Eventsalsa add-on bundle under addons/.
	KindAddon Kind = "addon"
)

const (
	// CurrentSchemaVersion is the only supported bundle.json and manifest.json schema version.
	CurrentSchemaVersion = 1

	// MaxArchiveBytes bounds total decompressed bytes extracted from a bundle tarball.
	MaxArchiveBytes int64 = 16 << 20
	// MaxArchiveFiles bounds total tar entries extracted from a bundle tarball.
	MaxArchiveFiles = 512

	// BundleConfigFile is the required metadata file at the root of every bundle.
	BundleConfigFile = "bundle.json"
	// VersionFile is the optional release-please version file excluded from archives.
	VersionFile = "version.txt"
	// ManifestFile is the release manifest written alongside a packed archive.
	ManifestFile = "manifest.json"
	// ManifestSigFile is the detached Ed25519 signature written alongside manifest.json.
	ManifestSigFile = "manifest.json.sig"
)

// BundleConfig represents the contents of bundle.json inside a style or add-on directory.
type BundleConfig struct { //nolint:revive // matches bundle.json contract name specified in #821
	Kind          Kind   `json:"kind"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	SchemaVersion int    `json:"schema_version"`
}

// Manifest describes a packed, verifiable bundle release artifact (manifest.json).
// No expires_at field is used; revocation is handled via KeySet.Revoked.
type Manifest struct {
	Kind          Kind     `json:"kind"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	KeyID         string   `json:"key_id"`
	IssuedAt      string   `json:"issued_at"`
	Archive       string   `json:"archive"`
	SHA256        string   `json:"sha256"`
	Description   string   `json:"description"`
	Rules         []string `json:"rules,omitempty"`
	Skills        []string `json:"skills"`
	SchemaVersion int      `json:"schema_version"`
	SizeBytes     int64    `json:"size_bytes"`
}

// KeySet holds trusted Ed25519 public keys and revoked key IDs for manifest verification.
type KeySet struct {
	Keys    map[string]ed25519.PublicKey
	Revoked map[string]bool
}

// ValidatedBundle captures the verified metadata and content paths of a bundle directory.
type ValidatedBundle struct {
	Dir     string
	Config  BundleConfig
	Version string
	Rules   []string
	Skills  []string
}

// NewManifest builds a Manifest for a validated bundle and packed archive metadata.
func NewManifest(vb *ValidatedBundle, version, keyID, archiveName, sha256Hex string, sizeBytes int64, issuedAt time.Time) Manifest {
	var rules []string
	if len(vb.Rules) > 0 {
		rules = append([]string(nil), vb.Rules...)
	}
	skills := append([]string(nil), vb.Skills...)
	return Manifest{
		SchemaVersion: CurrentSchemaVersion,
		Kind:          vb.Config.Kind,
		Name:          vb.Config.Name,
		Version:       version,
		KeyID:         keyID,
		IssuedAt:      issuedAt.UTC().Format(time.RFC3339),
		Archive:       archiveName,
		SHA256:        sha256Hex,
		SizeBytes:     sizeBytes,
		Description:   vb.Config.Description,
		Rules:         rules,
		Skills:        skills,
	}
}
