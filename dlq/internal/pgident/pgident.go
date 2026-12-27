// Package pgident validates and formats PostgreSQL identifiers used by dlq
// packages. Only simple unquoted ASCII identifiers ([A-Za-z_][A-Za-z0-9_]*)
// up to 63 bytes per part that are not PostgreSQL reserved keywords are
// accepted.
package pgident

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"eventsalsa.dev/dlq"
)

const (
	// MaxBytes is PostgreSQL's NAMEDATALEN - 1 identifier length limit.
	MaxBytes = 63

	identHashBytes = 4
)

// Table represents a validated [schema.]table identifier.
type Table struct {
	Schema string
	Name   string
}

// Qualified returns the SQL-safe [schema.]table reference.
func (t Table) Qualified() string {
	if t.Schema == "" {
		return t.Name
	}
	return t.Schema + "." + t.Name
}

// Canonical returns the case-folded schema.table identity assuming PostgreSQL's
// default "public" schema when unqualified.
func (t Table) Canonical() string {
	schema := strings.ToLower(t.Schema)
	if schema == "" {
		schema = "public"
	}
	return schema + "." + strings.ToLower(t.Name)
}

// ParseTable strictly validates a [schema.]table identifier.
// Parts must be 1..63 bytes, begin with an ASCII letter or underscore, and
// contain only ASCII letters, digits, or underscores.
func ParseTable(raw string) (Table, error) {
	if raw == "" {
		return Table{}, fmt.Errorf("%w: identifier cannot be empty", dlq.ErrInvalidTableName)
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 2 {
		return Table{}, fmt.Errorf("%w: %q (expected [schema.]table)", dlq.ErrInvalidTableName, raw)
	}

	if len(parts) == 1 {
		if err := ValidatePart(parts[0]); err != nil {
			return Table{}, fmt.Errorf("%w: %q: %w", dlq.ErrInvalidTableName, raw, err)
		}
		return Table{Name: parts[0]}, nil
	}

	if err := ValidatePart(parts[0]); err != nil {
		return Table{}, fmt.Errorf("%w: schema in %q: %w", dlq.ErrInvalidTableName, raw, err)
	}
	if err := ValidatePart(parts[1]); err != nil {
		return Table{}, fmt.Errorf("%w: table in %q: %w", dlq.ErrInvalidTableName, raw, err)
	}

	return Table{
		Schema: parts[0],
		Name:   parts[1],
	}, nil
}

// ValidatePart validates a single PostgreSQL identifier part such as a schema,
// table, or index segment.
func ValidatePart(part string) error {
	if part == "" {
		return fmt.Errorf("empty identifier")
	}
	if len(part) > MaxBytes {
		return fmt.Errorf("identifier exceeds %d bytes (got %d)", MaxBytes, len(part))
	}
	if !isIdentStart(part[0]) {
		return fmt.Errorf("identifier %q must start with an ASCII letter or underscore", part)
	}
	for i := 1; i < len(part); i++ {
		if !isIdentContinue(part[i]) {
			return fmt.Errorf("identifier %q contains disallowed character %q", part, part[i])
		}
	}
	if _, reserved := pgReservedKeywords[strings.ToLower(part)]; reserved {
		return fmt.Errorf("identifier %q is a reserved PostgreSQL keyword", part)
	}
	return nil
}

// pgReservedKeywords contains PostgreSQL 16 reserved keywords (pg_get_keywords
// where catcode = 'R'), which are invalid as unquoted table or schema names.
var pgReservedKeywords = map[string]struct{}{
	"all":               {},
	"analyse":           {}, //nolint:misspell // PostgreSQL reserved keyword spelling
	"analyze":           {},
	"and":               {},
	"any":               {},
	"array":             {},
	"as":                {},
	"asc":               {},
	"asymmetric":        {},
	"both":              {},
	"case":              {},
	"cast":              {},
	"check":             {},
	"collate":           {},
	"column":            {},
	"constraint":        {},
	"create":            {},
	"current_catalog":   {},
	"current_date":      {},
	"current_role":      {},
	"current_time":      {},
	"current_timestamp": {},
	"current_user":      {},
	"default":           {},
	"deferrable":        {},
	"desc":              {},
	"distinct":          {},
	"do":                {},
	"else":              {},
	"end":               {},
	"except":            {},
	"false":             {},
	"fetch":             {},
	"for":               {},
	"foreign":           {},
	"from":              {},
	"grant":             {},
	"group":             {},
	"having":            {},
	"in":                {},
	"initially":         {},
	"intersect":         {},
	"into":              {},
	"lateral":           {},
	"leading":           {},
	"limit":             {},
	"localtime":         {},
	"localtimestamp":    {},
	"not":               {},
	"null":              {},
	"offset":            {},
	"on":                {},
	"only":              {},
	"or":                {},
	"order":             {},
	"placing":           {},
	"primary":           {},
	"references":        {},
	"returning":         {},
	"select":            {},
	"session_user":      {},
	"some":              {},
	"symmetric":         {},
	"system_user":       {},
	"table":             {},
	"then":              {},
	"to":                {},
	"trailing":          {},
	"true":              {},
	"union":             {},
	"unique":            {},
	"user":              {},
	"using":             {},
	"variadic":          {},
	"when":              {},
	"where":             {},
	"window":            {},
	"with":              {},
}

// Fit constructs a derived identifier within PostgreSQL's 63-byte limit,
// appending a deterministic SHA-256 suffix when truncation is required.
func Fit(prefix, base, suffix string) (string, error) {
	full := prefix + base + suffix
	if len(full) <= MaxBytes {
		return full, nil
	}

	sum := sha256.Sum256([]byte(full))
	hash := hex.EncodeToString(sum[:identHashBytes])
	maxBase := MaxBytes - len(prefix) - 1 - len(hash) - len(suffix)
	if maxBase < 0 {
		return "", fmt.Errorf("identifier prefix %q and suffix %q leave no room for hash within %d bytes", prefix, suffix, MaxBytes)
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

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentContinue(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}
