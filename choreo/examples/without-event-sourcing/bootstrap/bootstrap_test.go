package bootstrap

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestModuleIsolationBoundaries(t *testing.T) {
	t.Parallel()

	const base = "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/"
	rules := []struct {
		dir       string
		forbidden []string
	}{
		{
			dir: ".",
			forbidden: []string{
				"eventsalsa.dev/choreo",
				"eventsalsa.dev/store",
				"eventsalsa.dev/snapshot",
				"eventsalsa.dev/consumer",
			},
		},
		{
			dir: filepath.Join("..", "cmd"),
			forbidden: []string{
				"eventsalsa.dev/choreo",
			},
		},
		{
			dir: filepath.Join("..", "internal", "invoicing", "domain"),
			forbidden: []string{
				base + "invoicing/infra",
				base + "invoicing/public",
				"eventsalsa.dev/choreo",
				"eventsalsa.dev/store",
				"eventsalsa.dev/encryption",
				"eventsalsa.dev/cqrs",
				"github.com/jackc/pgx",
				"net/http",
			},
		},
		{
			dir: filepath.Join("..", "internal", "invoicing", "infra", "persistence"),
			forbidden: []string{
				base + "invoicing/infra/cqrs",
				base + "invoicing/infra/gateways",
				base + "invoicing/infra/policies",
				"eventsalsa.dev/choreo",
				"net/http",
			},
		},
		{
			dir: filepath.Join("..", "internal", "delivery", "http"),
			forbidden: []string{
				base + "invoicing/domain",
				base + "invoicing/infra",
				"eventsalsa.dev/choreo",
				"github.com/jackc/pgx",
			},
		},
		{
			dir: filepath.Join("..", "internal"),
			forbidden: []string{
				"eventsalsa.dev/choreo",
				"eventsalsa.dev/encryption/testutil",
			},
		},
	}

	fset := token.NewFileSet()
	for _, rule := range rules {
		walkErr := filepath.WalkDir(rule.dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				return parseErr
			}
			for _, imp := range f.Imports {
				importPath := strings.Trim(imp.Path.Value, `"`)
				for _, banned := range rule.forbidden {
					if banned == "eventsalsa.dev/choreo" && strings.HasPrefix(importPath, "eventsalsa.dev/choreo/examples/") {
						continue
					}
					if importPath == banned || strings.HasPrefix(importPath, banned+"/") {
						t.Errorf("%s imports forbidden package %s", path, importPath)
					}
				}
			}
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk %s: %v", rule.dir, walkErr)
		}
	}
}
