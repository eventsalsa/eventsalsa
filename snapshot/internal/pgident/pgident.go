// Package pgident parses, validates, and formats PostgreSQL [schema.]table identifiers.
package pgident

import (
	"fmt"
	"strings"
)

// Table holds formatted SQL identifier tokens for an optional schema and table name.
// Simple unquoted ASCII identifiers remain unquoted; explicitly double-quoted
// identifiers are preserved with embedded double quotes doubled.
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

// ParseTable parses a [schema.]table identifier using quote-aware dot splitting.
func ParseTable(raw string) (Table, error) {
	parts, err := splitQualified(raw)
	if err != nil {
		return Table{}, err
	}
	if len(parts) > 2 {
		return Table{}, fmt.Errorf("invalid table identifier %q: expected [schema.]table", raw)
	}

	if len(parts) == 1 {
		name, fmtErr := formatSegment(parts[0])
		if fmtErr != nil {
			return Table{}, fmt.Errorf("invalid table identifier %q: %w", raw, fmtErr)
		}
		return Table{Name: name}, nil
	}

	schema, schemaErr := formatSegment(parts[0])
	if schemaErr != nil {
		return Table{}, fmt.Errorf("invalid schema identifier in %q: %w", raw, schemaErr)
	}
	name, nameErr := formatSegment(parts[1])
	if nameErr != nil {
		return Table{}, fmt.Errorf("invalid table identifier in %q: %w", raw, nameErr)
	}

	return Table{
		Schema: schema,
		Name:   name,
	}, nil
}

func splitQualified(raw string) ([]string, error) {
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

func formatSegment(ident string) (string, error) {
	if ident == "" {
		return "", fmt.Errorf("empty identifier")
	}
	if ident[0] != '"' {
		if strings.ContainsRune(ident, '"') {
			return "", fmt.Errorf("unexpected quote in unquoted identifier %q", ident)
		}
		if strings.ContainsRune(ident, '\x00') {
			return "", fmt.Errorf("identifier %q contains NUL byte", ident)
		}
		if !isSimpleUnquoted(ident) {
			return "", fmt.Errorf("invalid unquoted identifier %q: must start with an ASCII letter or underscore and contain only ASCII letters, digits, or underscores (wrap special identifiers in double quotes)", ident)
		}
		return ident, nil
	}

	unquoted, err := unquote(ident)
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(unquoted, '\x00') {
		return "", fmt.Errorf("identifier %q contains NUL byte", ident)
	}
	return quote(unquoted), nil
}

func unquote(ident string) (string, error) {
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

func isSimpleUnquoted(ident string) bool {
	if ident == "" {
		return false
	}
	if !isIdentStart(ident[0]) {
		return false
	}
	for i := 1; i < len(ident); i++ {
		if !isIdentContinue(ident[i]) {
			return false
		}
	}
	return true
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentContinue(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

func quote(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}
