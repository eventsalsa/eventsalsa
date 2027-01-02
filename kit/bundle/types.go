package bundle

import (
	"crypto/ed25519"
	"time"
)

// Kind identifies whether a bundle is a style or an add-on.
type Kind string

const (
	// KindStyle denotes a foundational eventsalsa style bundle under styles/.
	KindStyle Kind = "style"
	// KindAddon denotes an optional eventsalsa add-on bundle under addons/.
	KindAddon Kind = "addon"
)

// WorkflowStage identifies an allowlisted stage hook under workflow/<stage>.md.
type WorkflowStage string

const (
	// WorkflowConfigure contributes repository configuration hooks to eventsalsa-configure.
	WorkflowConfigure WorkflowStage = "configure"
	// WorkflowGate1 contributes Spec Freeze hooks to eventsalsa-sdd Gate 1.
	WorkflowGate1 WorkflowStage = "gate1"
	// WorkflowGate2 contributes implementation checkpoint hooks to eventsalsa-sdd Gate 2.
	WorkflowGate2 WorkflowStage = "gate2"
	// WorkflowGate3Probe contributes blind acceptance probe hooks to eventsalsa-oracle Session A.
	WorkflowGate3Probe WorkflowStage = "gate3-probe"
	// WorkflowGate3Audit contributes symbolic gate and audit hooks to eventsalsa-oracle Session B.
	WorkflowGate3Audit WorkflowStage = "gate3-audit"
)

const (
	// WorkflowDir is the optional bundle subdirectory holding stage hook Markdown files.
	WorkflowDir = "workflow"
)

var (
	reservedSkillNames = []string{
		"eventsalsa-configure",
		"eventsalsa-oracle",
		"eventsalsa-sdd",
	}

	workflowStages = []WorkflowStage{
		WorkflowConfigure,
		WorkflowGate1,
		WorkflowGate2,
		WorkflowGate3Probe,
		WorkflowGate3Audit,
	}

	workflowStageByPath = map[string]WorkflowStage{
		"workflow/configure.md":   WorkflowConfigure,
		"workflow/gate1.md":       WorkflowGate1,
		"workflow/gate2.md":       WorkflowGate2,
		"workflow/gate3-probe.md": WorkflowGate3Probe,
		"workflow/gate3-audit.md": WorkflowGate3Audit,
	}
)

// ReservedSkillNames returns a copy of skill names reserved for CLI-managed canonical workflow skills.
func ReservedSkillNames() []string {
	return append([]string(nil), reservedSkillNames...)
}

// IsReservedSkillName reports whether name is reserved for a CLI-managed canonical workflow skill.
func IsReservedSkillName(name string) bool {
	for _, reserved := range reservedSkillNames {
		if name == reserved {
			return true
		}
	}
	return false
}

// WorkflowStages returns a copy of every allowlisted workflow stage in canonical order.
func WorkflowStages() []WorkflowStage {
	return append([]WorkflowStage(nil), workflowStages...)
}

// IsValidWorkflowStage reports whether stage is one of the allowlisted workflow stages.
func IsValidWorkflowStage(stage WorkflowStage) bool {
	for _, allowed := range workflowStages {
		if stage == allowed {
			return true
		}
	}
	return false
}

// WorkflowStagePath returns the canonical POSIX bundle path for stage (workflow/<stage>.md).
func WorkflowStagePath(stage WorkflowStage) string {
	return WorkflowDir + "/" + string(stage) + ".md"
}

// WorkflowStageFromPath maps an allowlisted POSIX bundle path to its WorkflowStage.
func WorkflowStageFromPath(posixRel string) (WorkflowStage, bool) {
	stage, ok := workflowStageByPath[posixRel]
	return stage, ok
}

// IsAllowedWorkflowPath reports whether posixRel is one of the allowlisted workflow/*.md hook paths.
func IsAllowedWorkflowPath(posixRel string) bool {
	_, ok := workflowStageByPath[posixRel]
	return ok
}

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
	Workflow      []string `json:"workflow,omitempty"`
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
	Dir      string
	Config   BundleConfig
	Version  string
	Rules    []string
	Skills   []string
	Workflow []string
}

// NewManifest builds a Manifest for a validated bundle and packed archive metadata.
func NewManifest(vb *ValidatedBundle, version, keyID, archiveName, sha256Hex string, sizeBytes int64, issuedAt time.Time) Manifest {
	var rules []string
	if len(vb.Rules) > 0 {
		rules = append([]string(nil), vb.Rules...)
	}
	skills := append([]string(nil), vb.Skills...)
	var workflow []string
	if len(vb.Workflow) > 0 {
		workflow = append([]string(nil), vb.Workflow...)
	}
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
		Workflow:      workflow,
	}
}
