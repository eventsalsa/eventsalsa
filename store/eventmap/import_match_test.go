package eventmap

import (
	"strings"
	"testing"
)

func TestMatchImportSpec(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		selName     string
		imports     []fileImportInfo
		wantPath    string
		wantMatched bool
		wantErrAll  []string
	}{
		{
			name:    "pass 1 unambiguous explicit alias",
			selName: "yaml",
			imports: []fileImportInfo{
				{alias: "yaml", path: "gopkg.in/yaml.v3"},
			},
			wantPath:    "gopkg.in/yaml.v3",
			wantMatched: true,
		},
		{
			name:    "pass 1 explicit alias disambiguates colliding fuzzy imports",
			selName: "yaml",
			imports: []fileImportInfo{
				{alias: "yaml", path: "gopkg.in/yaml.v3"},
				{path: "gopkg.in/yaml.v2"},
				{path: "example.com/go-yaml"},
			},
			wantPath:    "gopkg.in/yaml.v3",
			wantMatched: true,
		},
		{
			name:    "pass 1 explicit alias ambiguity fails",
			selName: "dup",
			imports: []fileImportInfo{
				{alias: "dup", path: "example.com/b"},
				{alias: "dup", path: "example.com/a"},
			},
			wantErrAll: []string{"ambiguous package identifier \"dup\"", "explicit alias", "example.com/a, example.com/b"},
		},
		{
			name:    "dot import is ignored",
			selName: "foo",
			imports: []fileImportInfo{
				{alias: ".", path: "example.com/foo"},
			},
			wantMatched: false,
		},
		{
			name:    "pass 2 unambiguous exact base path",
			selName: "money",
			imports: []fileImportInfo{
				{path: "example.com/finance/money"},
			},
			wantPath:    "example.com/finance/money",
			wantMatched: true,
		},
		{
			name:    "pass 2 exact base path takes precedence over pass 3 and pass 4",
			selName: "foo",
			imports: []fileImportInfo{
				{path: "example.com/b/foo/v2"},
				{path: "example.com/go-foo"},
				{path: "example.com/a/foo"},
			},
			wantPath:    "example.com/a/foo",
			wantMatched: true,
		},
		{
			name:    "pass 2 ambiguous exact base paths fail listing all sorted candidates",
			selName: "foo",
			imports: []fileImportInfo{
				{path: "example.com/z/foo"},
				{path: "example.com/a/foo"},
			},
			wantErrAll: []string{"ambiguous package identifier \"foo\"", "exact base path", "example.com/a/foo, example.com/z/foo"},
		},
		{
			name:    "pass 3 unambiguous versioned parent path",
			selName: "foo",
			imports: []fileImportInfo{
				{path: "example.com/foo/v2"},
			},
			wantPath:    "example.com/foo/v2",
			wantMatched: true,
		},
		{
			name:    "pass 3 versioned parent path takes precedence over pass 4",
			selName: "foo",
			imports: []fileImportInfo{
				{path: "example.com/go-foo"},
				{path: "example.com/foo/v2"},
			},
			wantPath:    "example.com/foo/v2",
			wantMatched: true,
		},
		{
			name:    "pass 3 ambiguous versioned parent paths fail listing all sorted candidates",
			selName: "foo",
			imports: []fileImportInfo{
				{path: "example.com/b/foo/v3"},
				{path: "example.com/a/foo/v2"},
			},
			wantErrAll: []string{"ambiguous package identifier \"foo\"", "versioned parent path", "example.com/a/foo/v2, example.com/b/foo/v3"},
		},
		{
			name:    "pass 4 unambiguous dot-suffixed path",
			selName: "yaml",
			imports: []fileImportInfo{
				{path: "gopkg.in/yaml.v3"},
			},
			wantPath:    "gopkg.in/yaml.v3",
			wantMatched: true,
		},
		{
			name:    "pass 4 unambiguous go-prefixed path",
			selName: "money",
			imports: []fileImportInfo{
				{path: "example.com/go-money"},
			},
			wantPath:    "example.com/go-money",
			wantMatched: true,
		},
		{
			name:    "pass 4 unambiguous hyphen-removed path",
			selName: "mypkg",
			imports: []fileImportInfo{
				{path: "example.com/my-pkg"},
			},
			wantPath:    "example.com/my-pkg",
			wantMatched: true,
		},
		{
			name:    "pass 4 skips aliased imports",
			selName: "yaml",
			imports: []fileImportInfo{
				{alias: "other", path: "gopkg.in/yaml.v3"},
				{path: "example.com/go-yaml"},
			},
			wantPath:    "example.com/go-yaml",
			wantMatched: true,
		},
		{
			name:    "pass 4 ambiguous dot-suffixed paths fail",
			selName: "yaml",
			imports: []fileImportInfo{
				{path: "gopkg.in/yaml.v3"},
				{path: "gopkg.in/yaml.v2"},
			},
			wantErrAll: []string{"ambiguous package identifier \"yaml\"", "dot-suffixed or hyphenated path", "gopkg.in/yaml.v2, gopkg.in/yaml.v3"},
		},
		{
			name:    "pass 4 ambiguous hyphenated paths fail",
			selName: "money",
			imports: []fileImportInfo{
				{path: "example.com/org/mo-ney"},
				{path: "example.com/go-money"},
			},
			wantErrAll: []string{"ambiguous package identifier \"money\"", "dot-suffixed or hyphenated path", "example.com/go-money, example.com/org/mo-ney"},
		},
		{
			name:    "pass 4 ambiguous mixed dot-suffixed and hyphenated paths fail",
			selName: "yaml",
			imports: []fileImportInfo{
				{path: "gopkg.in/yaml.v3"},
				{path: "example.com/go-yaml"},
			},
			wantErrAll: []string{"ambiguous package identifier \"yaml\"", "dot-suffixed or hyphenated path", "example.com/go-yaml, gopkg.in/yaml.v3"},
		},
		{
			name:    "no match returns false without error",
			selName: "missing",
			imports: []fileImportInfo{
				{path: "example.com/other"},
			},
			wantMatched: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotPath, gotMatched, err := matchImportSpec(tc.selName, tc.imports)
			if len(tc.wantErrAll) > 0 {
				if err == nil {
					t.Fatalf("matchImportSpec(%q) succeeded with (%q, %v), want error", tc.selName, gotPath, gotMatched)
				}
				for _, want := range tc.wantErrAll {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("matchImportSpec(%q) err = %q, want substring %q", tc.selName, err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("matchImportSpec(%q) unexpected error: %v", tc.selName, err)
			}
			if gotMatched != tc.wantMatched || gotPath != tc.wantPath {
				t.Fatalf("matchImportSpec(%q) = (%q, %v), want (%q, %v)",
					tc.selName, gotPath, gotMatched, tc.wantPath, tc.wantMatched)
			}
		})
	}
}
