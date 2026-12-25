package migrations

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"eventsalsa.dev/encryption/postgres"
)

var validIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Config configures migration generation.
type Config struct {
	// OutputFolder is the directory where the migration file will be written.
	OutputFolder string

	// OutputFilename is the name of the migration file.
	OutputFilename string

	// Postgres controls schema and table overrides using postgres.Config.
	Postgres postgres.Config
}

// DefaultConfig returns the default migration generator configuration.
func DefaultConfig() Config {
	return Config{
		OutputFolder:   "migrations",
		OutputFilename: timestampedFilename(),
		Postgres:       postgres.DefaultConfig(),
	}
}

// SQL returns the PostgreSQL keystore migration SQL for the given config,
// combining all embedded SQL migration files in filename order.
func SQL(cfg postgres.Config) (string, error) {
	if err := validateConfig(cfg); err != nil {
		return "", err
	}

	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		return "", fmt.Errorf("read embedded migrations directory: %w", err)
	}

	var parts []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		data, err := FS.ReadFile(entry.Name())
		if err != nil {
			return "", fmt.Errorf("read embedded migration %s: %w", entry.Name(), err)
		}
		parts = append(parts, strings.TrimSpace(string(data)))
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("no embedded SQL migrations found")
	}

	defaults := postgres.DefaultConfig()
	sql := strings.Join(parts, "\n\n") + "\n"
	replacer := strings.NewReplacer(
		quoteIdent(defaults.Schema)+"."+quoteIdent(defaults.Table+"_tombstones"),
		quoteIdent(cfg.Schema)+"."+quoteIdent(cfg.Table+"_tombstones"),
		quoteIdent(defaults.Schema)+"."+quoteIdent(defaults.Table),
		quoteIdent(cfg.Schema)+"."+quoteIdent(cfg.Table),
		quoteIdent("idx_"+defaults.Table+"_active"),
		quoteIdent("idx_"+cfg.Table+"_active"),
		quoteIdent("idx_"+defaults.Table+"_kek_id"),
		quoteIdent("idx_"+cfg.Table+"_kek_id"),
	)
	sql = replacer.Replace(sql)

	return sql, nil
}

// GeneratePostgres writes the PostgreSQL keystore migration file.
func GeneratePostgres(config *Config) error {
	if config == nil {
		return fmt.Errorf("config is required")
	}

	if strings.TrimSpace(config.OutputFolder) == "" {
		return fmt.Errorf("output folder cannot be empty")
	}
	if strings.TrimSpace(config.OutputFilename) == "" ||
		config.OutputFilename == "." ||
		config.OutputFilename == ".." ||
		strings.HasSuffix(config.OutputFilename, string(os.PathSeparator)) {
		return fmt.Errorf("invalid output filename %q", config.OutputFilename)
	}

	sql, err := SQL(config.Postgres)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(config.OutputFolder, 0o750); err != nil {
		return fmt.Errorf("create output folder: %w", err)
	}

	outputPath := filepath.Join(config.OutputFolder, config.OutputFilename)
	if err := os.WriteFile(outputPath, []byte(sql), 0o600); err != nil {
		return fmt.Errorf("write migration file: %w", err)
	}

	return nil
}

func timestampedFilename() string {
	return fmt.Sprintf("%s_init_encryption_keys.sql", time.Now().Format("20060102150405"))
}

func validateConfig(cfg postgres.Config) error {
	if !validIdentifier.MatchString(cfg.Schema) {
		return fmt.Errorf("invalid schema %q: must be a PostgreSQL identifier", cfg.Schema)
	}
	if !validIdentifier.MatchString(cfg.Table) {
		return fmt.Errorf("invalid table %q: must be a PostgreSQL identifier", cfg.Table)
	}
	return nil
}

func quoteIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}
