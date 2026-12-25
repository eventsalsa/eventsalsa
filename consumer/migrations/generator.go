package migrations

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxPGIdentifierBytes = 63
	identHashBytes       = 4
)

// Config configures consumer migration generation.
type Config struct {
	// OutputFolder is the directory where the migration file will be written.
	OutputFolder string

	// OutputFilename is the name of the migration file.
	OutputFilename string

	// InstancesTable is the name of the consumer instance registration table.
	InstancesTable string

	// AssignmentsTable is the name of the handler assignment table.
	AssignmentsTable string

	// CheckpointsTable is the name of the handler checkpoint table.
	CheckpointsTable string

	// LeaderLeasesTable is the name of the leader election lease table.
	LeaderLeasesTable string
}

// DefaultConfig returns the default configuration.
func DefaultConfig() Config {
	timestamp := time.Now().Format("20060102150405")

	return Config{
		OutputFolder:      "migrations",
		OutputFilename:    fmt.Sprintf("%s_init_consumer_infrastructure.sql", timestamp),
		InstancesTable:    "consumer_instances",
		AssignmentsTable:  "consumer_assignments",
		CheckpointsTable:  "consumer_checkpoints",
		LeaderLeasesTable: "consumer_leader_leases",
	}
}

// GeneratePostgres generates a PostgreSQL migration file.
// Invalid config or table identifiers return an error before any directory or
// file is created.
func GeneratePostgres(config *Config) error {
	sql, err := generatePostgresSQL(config)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(config.OutputFolder, 0o750); err != nil {
		return fmt.Errorf("failed to create output folder: %w", err)
	}

	outputPath := filepath.Join(config.OutputFolder, config.OutputFilename)
	if err := os.WriteFile(outputPath, []byte(sql), 0o600); err != nil {
		return fmt.Errorf("failed to write migration file: %w", err)
	}

	return nil
}

func validateConfig(config *Config) error {
	if config == nil {
		return errors.New("migration config cannot be nil")
	}
	if strings.TrimSpace(config.OutputFolder) == "" {
		return errors.New("output folder cannot be empty")
	}
	if err := validateOutputFilename(config.OutputFilename); err != nil {
		return err
	}
	if strings.TrimSpace(config.InstancesTable) == "" {
		return errors.New("instances table cannot be empty")
	}
	if strings.TrimSpace(config.AssignmentsTable) == "" {
		return errors.New("assignments table cannot be empty")
	}
	if strings.TrimSpace(config.CheckpointsTable) == "" {
		return errors.New("checkpoints table cannot be empty")
	}
	if strings.TrimSpace(config.LeaderLeasesTable) == "" {
		return errors.New("leader leases table cannot be empty")
	}
	return nil
}

func validateOutputFilename(filename string) error {
	if strings.TrimSpace(filename) == "" {
		return errors.New("output filename cannot be empty")
	}
	if filename == "." || filename == ".." ||
		strings.HasSuffix(filename, "/") ||
		strings.HasSuffix(filename, "\\") ||
		strings.HasSuffix(filename, string(filepath.Separator)) {
		return fmt.Errorf("invalid output filename %q: must be a file name", filename)
	}
	base := filepath.Base(filename)
	if base == "." || base == ".." {
		return fmt.Errorf("invalid output filename %q: must be a file name", filename)
	}
	return nil
}

func generatePostgresSQL(config *Config) (string, error) {
	if err := validateConfig(config); err != nil {
		return "", err
	}

	instancesIdent, err := parseTableIdentifier(config.InstancesTable)
	if err != nil {
		return "", err
	}
	assignmentsIdent, err := parseTableIdentifier(config.AssignmentsTable)
	if err != nil {
		return "", err
	}
	checkpointsIdent, err := parseTableIdentifier(config.CheckpointsTable)
	if err != nil {
		return "", err
	}
	leaderLeasesIdent, err := parseTableIdentifier(config.LeaderLeasesTable)
	if err != nil {
		return "", err
	}

	instancesIdx, err := indexName(instancesIdent, "_heartbeat")
	if err != nil {
		return "", err
	}
	assignmentsIdx, err := indexName(assignmentsIdent, "_instance")
	if err != nil {
		return "", err
	}

	instancesTable := instancesIdent.qualified()
	assignmentsTable := assignmentsIdent.qualified()
	checkpointsTable := checkpointsIdent.qualified()
	leaderLeasesTable := leaderLeasesIdent.qualified()

	schemaDDL := schemaStatements(
		instancesIdent,
		assignmentsIdent,
		checkpointsIdent,
		leaderLeasesIdent,
	)

	return fmt.Sprintf(`-- Consumer Infrastructure Migration
-- Generated: %s
--
-- These tables coordinate distributed consumer execution:
-- - %s tracks consumer instances and heartbeats
-- - %s maps handlers to consumer instances
-- - %s stores each handler's last processed event cursor (last_transaction_id, last_position)
-- - %s manages active leader leases
%s
CREATE TABLE IF NOT EXISTS %s (
    instance_id UUID PRIMARY KEY,
    heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS %s
    ON %s (heartbeat_at);

CREATE TABLE IF NOT EXISTS %s (
    handler_name TEXT PRIMARY KEY,
    instance_id UUID REFERENCES %s(instance_id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS %s
    ON %s (instance_id);

CREATE TABLE IF NOT EXISTS %s (
    handler_name TEXT PRIMARY KEY,
    last_transaction_id xid8 NOT NULL DEFAULT '0',
    last_position BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS %s (
    lease_key TEXT PRIMARY KEY,
    leader_id UUID REFERENCES %s(instance_id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`,
		time.Now().Format(time.RFC3339),
		instancesTable,
		assignmentsTable,
		checkpointsTable,
		leaderLeasesTable,
		schemaDDL,
		instancesTable,
		instancesIdx, instancesTable,
		assignmentsTable,
		instancesTable,
		assignmentsIdx, assignmentsTable,
		checkpointsTable,
		leaderLeasesTable,
		instancesTable,
	), nil
}

type tableIdentifier struct {
	schema    string
	table     string
	tableName string
}

func (t tableIdentifier) qualified() string {
	if t.schema == "" {
		return t.table
	}
	return t.schema + "." + t.table
}

func parseTableIdentifier(raw string) (tableIdentifier, error) {
	parts, err := splitQualifiedIdentifier(raw)
	if err != nil {
		return tableIdentifier{}, err
	}
	if len(parts) > 2 {
		return tableIdentifier{}, fmt.Errorf("invalid table identifier %q: expected [schema.]table", raw)
	}

	if len(parts) == 1 {
		tableName, uErr := unquotePGIdentifier(parts[0])
		if uErr != nil {
			return tableIdentifier{}, fmt.Errorf("invalid table identifier %q: %w", raw, uErr)
		}
		return tableIdentifier{
			table:     parts[0],
			tableName: tableName,
		}, nil
	}

	if _, sErr := unquotePGIdentifier(parts[0]); sErr != nil {
		return tableIdentifier{}, fmt.Errorf("invalid schema identifier in %q: %w", raw, sErr)
	}
	tableName, tErr := unquotePGIdentifier(parts[1])
	if tErr != nil {
		return tableIdentifier{}, fmt.Errorf("invalid table identifier in %q: %w", raw, tErr)
	}

	return tableIdentifier{
		schema:    parts[0],
		table:     parts[1],
		tableName: tableName,
	}, nil
}

func splitQualifiedIdentifier(raw string) ([]string, error) {
	var parts []string
	var cur strings.Builder
	inQuotes := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inQuotes {
			cur.WriteByte(ch)
			if ch == '"' {
				if i+1 < len(raw) && raw[i+1] == '"' {
					cur.WriteByte(raw[i+1])
					i++
				} else {
					inQuotes = false
				}
			}
			continue
		}

		switch ch {
		case '"':
			inQuotes = true
			cur.WriteByte(ch)
		case '.':
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}

	if inQuotes {
		return nil, fmt.Errorf("invalid table identifier %q: unterminated double quote", raw)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts, nil
}

func unquotePGIdentifier(ident string) (string, error) {
	if ident == "" {
		return "", fmt.Errorf("empty identifier")
	}
	if ident[0] != '"' {
		if strings.ContainsRune(ident, '"') {
			return "", fmt.Errorf("unexpected quote in unquoted identifier %q", ident)
		}
		return foldASCII(ident), nil
	}
	if len(ident) < 2 || ident[len(ident)-1] != '"' {
		return "", fmt.Errorf("unterminated quoted identifier %q", ident)
	}

	var sb strings.Builder
	for i := 1; i < len(ident)-1; i++ {
		if ident[i] == '"' {
			if i+1 >= len(ident)-1 || ident[i+1] != '"' {
				return "", fmt.Errorf("unescaped quote in identifier %q", ident)
			}
			sb.WriteByte('"')
			i++
			continue
		}
		sb.WriteByte(ident[i])
	}
	if sb.Len() == 0 {
		return "", fmt.Errorf("empty quoted identifier")
	}
	return sb.String(), nil
}

func foldASCII(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		sb.WriteByte(b)
	}
	return sb.String()
}

func fitPGIdentifier(prefix, base, suffix string) (string, error) {
	full := prefix + base + suffix
	if len(full) <= maxPGIdentifierBytes {
		return full, nil
	}

	sum := sha256.Sum256([]byte(full))
	hash := hex.EncodeToString(sum[:identHashBytes])
	maxBase := maxPGIdentifierBytes - len(prefix) - 1 - len(hash) - len(suffix)
	if maxBase < 0 {
		return "", fmt.Errorf("identifier prefix %q and suffix %q leave no room for hash within %d bytes", prefix, suffix, maxPGIdentifierBytes)
	}
	return prefix + truncateUTF8(base, maxBase) + "_" + hash + suffix, nil
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for n < len(s) {
		_, size := utf8.DecodeRuneInString(s[n:])
		if n+size > maxBytes {
			break
		}
		n += size
	}
	return s[:n]
}

func schemaStatements(tables ...tableIdentifier) string {
	seen := make(map[string]struct{})
	var statements []string

	for _, tbl := range tables {
		if tbl.schema == "" {
			continue
		}
		if _, ok := seen[tbl.schema]; ok {
			continue
		}

		seen[tbl.schema] = struct{}{}
		statements = append(statements, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s;\n", tbl.schema))
	}

	if len(statements) == 0 {
		return ""
	}

	return strings.Join(statements, "")
}

func indexName(table tableIdentifier, suffix string) (string, error) {
	return fitPGIdentifier("idx_", sanitizeIndexBase(table.tableName), suffix)
}

func sanitizeIndexBase(tableName string) string {
	var sb strings.Builder
	sb.Grow(len(tableName))
	for _, r := range tableName {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	return sb.String()
}
