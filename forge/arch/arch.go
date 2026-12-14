// Package arch enforces Eventsalsa Clean Architecture import boundaries over Go ASTs.
package arch

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxGoFileBytes = 4 << 20 // 4 MiB
	maxGoModBytes  = 1 << 20 // 1 MiB
	choreoPkg      = "eventsalsa.dev/choreo"
	spectestPkg    = "eventsalsa.dev/spectest"
)

// Violation describes one Clean Architecture dependency rule breach.
type Violation struct {
	Rule    string `json:"rule"`
	Code    string `json:"code"`
	File    string `json:"file"`
	Import  string `json:"import"`
	Message string `json:"message"`
	Line    int    `json:"line"`
}

// String formats v in compiler diagnostic style (file:line: [CODE] message (import)).
func (v Violation) String() string {
	return fmt.Sprintf("%s:%d: [%s] %s (%s)", v.File, v.Line, v.Code, v.Message, v.Import)
}

// CheckDir inspects all non-ignored Go files under dir against FORGE001-FORGE008.
func CheckDir(dir string) ([]Violation, error) {
	root := filepath.Clean(strings.TrimSpace(dir))
	if root == "" {
		root = "."
	}
	modPath, err := readModulePath(root)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	var violations []Violation

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.IsDir() {
			if shouldSkipDir(path, d.Name(), root) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		fileViolations, err := checkGoFile(fset, root, path, modPath)
		if err != nil {
			return err
		}
		violations = append(violations, fileViolations...)
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("forge/arch: walk %s: %w", root, walkErr)
	}

	sortViolations(violations)
	return violations, nil
}

func checkGoFile(fset *token.FileSet, root, path, modPath string) ([]Violation, error) {
	info, statErr := os.Stat(path)
	if statErr != nil {
		return nil, fmt.Errorf("forge/arch: stat %s: %w", path, statErr)
	}
	if info.Size() > maxGoFileBytes {
		return nil, fmt.Errorf("forge/arch: %s exceeds maximum file size (%d bytes)", path, maxGoFileBytes)
	}

	f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if parseErr != nil {
		return nil, fmt.Errorf("forge/arch: parse %s: %w", path, parseErr)
	}

	relOS, err := filepath.Rel(root, path)
	if err != nil {
		relOS = path
	}
	rel := filepath.ToSlash(relOS)
	isTest := strings.HasSuffix(rel, "_test.go")
	isIntegration := strings.HasPrefix(rel, "integration_test/") || strings.Contains(rel, "/integration_test/")

	var out []Violation
	for _, imp := range f.Imports {
		impPath := strings.Trim(imp.Path.Value, `"`)
		line := fset.Position(imp.Pos()).Line
		if v := inspectImport(rel, modPath, impPath, line, isTest, isIntegration); v != nil {
			out = append(out, *v)
		}
	}
	return out, nil
}

func inspectImport(rel, modPath, impPath string, line int, isTest, isIntegration bool) *Violation {
	if !isTest && !isIntegration && !hasImportPrefix(impPath, modPath) && hasImportPrefix(impPath, choreoPkg) {
		return &Violation{
			Code:    "FORGE005",
			Rule:    "choreo-isolation",
			File:    rel,
			Line:    line,
			Import:  impPath,
			Message: "production files must not import eventsalsa.dev/choreo (keep tracing inside tests)",
		}
	}

	if strings.HasPrefix(rel, "bootstrap/") {
		if hasImportPrefix(impPath, "net/http") || hasImportPrefix(impPath, modPath+"/http") {
			return &Violation{
				Code:    "FORGE003",
				Rule:    "bootstrap-transport-separation",
				File:    rel,
				Line:    line,
				Import:  impPath,
				Message: "bootstrap must not import HTTP transport packages",
			}
		}
	}

	if strings.HasPrefix(rel, "http/") || strings.HasPrefix(rel, "grpc/") {
		if targetMod, sub, ok := splitInternalImport(impPath, modPath); ok {
			if isSubpackageOrExact(sub, "domain") || isSubpackageOrExact(sub, "infra") {
				return &Violation{
					Code:    "FORGE004",
					Rule:    "transport-encapsulation",
					File:    rel,
					Line:    line,
					Import:  impPath,
					Message: fmt.Sprintf("transport layer cannot import internal/%s/%s directly", targetMod, sub),
				}
			}
		}
	}

	if strings.HasPrefix(rel, "internal/") {
		return inspectInternalImport(rel, modPath, impPath, line, isTest)
	}
	return nil
}

func inspectInternalImport(rel, modPath, impPath string, line int, isTest bool) *Violation {
	modName, subpath := splitRelInternal(rel)
	if modName == "" {
		return nil
	}

	if isSubpackageOrExact(subpath, "domain") && !isAllowedDomainImport(modPath, modName, impPath, isTest) {
		return &Violation{
			Code:    "FORGE001",
			Rule:    "domain-purity",
			File:    rel,
			Line:    line,
			Import:  impPath,
			Message: fmt.Sprintf("internal/%s/domain may only import stdlib and local domain packages", modName),
		}
	}

	if targetMod, targetSub, ok := splitInternalImport(impPath, modPath); ok {
		if targetMod != modName && !isSubpackageOrExact(targetSub, "public/events") {
			return &Violation{
				Code:   "FORGE002",
				Rule:   "cross-module-boundary",
				File:   rel,
				Line:   line,
				Import: impPath,
				Message: fmt.Sprintf(
					"module %q cannot import internal/%s/%s (only public/events contracts are allowed)",
					modName, targetMod, targetSub,
				),
			}
		}
	}

	return checkInfraBoundaryImport(rel, modPath, modName, subpath, impPath, line, isTest)
}

type infraBoundaryRule struct {
	subpath   string
	code      string
	rule      string
	message   string
	forbidden []string
	skipTests bool
}

func checkInfraBoundaryImport(
	rel, modPath, modName, subpath, impPath string,
	line int,
	isTest bool,
) *Violation {
	modPrefix := modPath + "/internal/" + modName
	rules := []infraBoundaryRule{
		{
			subpath: "infra/persistence",
			code:    "FORGE006",
			rule:    "persistence-isolation",
			forbidden: []string{
				modPrefix + "/infra/projections",
				modPrefix + "/infra/reactors",
				modPrefix + "/infra/messaging",
				modPrefix + "/infra/subscribers",
			},
			message: fmt.Sprintf(
				"internal/%s/infra/persistence must not import sibling projections, reactors, messaging, or subscribers",
				modName,
			),
		},
		{
			subpath:   "infra/subscribers",
			code:      "FORGE007",
			rule:      "subscriber-tx-boundary",
			skipTests: true,
			forbidden: []string{
				modPrefix + "/infra/persistence",
				modPrefix + "/infra/projections",
				modPrefix + "/infra/reactors",
				"database/sql",
				"github.com/jackc/pgx",
				"eventsalsa.dev/store",
				"eventsalsa.dev/consumer",
			},
			message: fmt.Sprintf(
				"internal/%s/infra/subscribers must stay a stateless ACL into command.Bus without persistence or SQL imports",
				modName,
			),
		},
		{
			subpath:   "infra/reactors",
			code:      "FORGE008",
			rule:      "reactor-event-boundary",
			skipTests: true,
			forbidden: []string{
				modPrefix + "/infra/projections",
				"database/sql",
				"github.com/jackc/pgx",
			},
			message: fmt.Sprintf(
				"internal/%s/infra/reactors must derive strictly from settled events without projections or SQL imports",
				modName,
			),
		},
	}

	for _, r := range rules {
		if r.skipTests && isTest {
			continue
		}
		if isSubpackageOrExact(subpath, r.subpath) && hasAnyImportPrefix(impPath, r.forbidden...) {
			return &Violation{
				Code:    r.code,
				Rule:    r.rule,
				File:    rel,
				Line:    line,
				Import:  impPath,
				Message: r.message,
			}
		}
	}
	return nil
}

func hasAnyImportPrefix(impPath string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if hasImportPrefix(impPath, prefix) {
			return true
		}
	}
	return false
}

func isAllowedDomainImport(modPath, modName, impPath string, isTest bool) bool {
	if isStdlibImport(impPath) {
		return true
	}
	if hasImportPrefix(impPath, modPath+"/internal/"+modName+"/domain") {
		return true
	}
	if isTest && hasImportPrefix(impPath, spectestPkg) {
		return true
	}
	return false
}

func isStdlibImport(impPath string) bool {
	if impPath == "" {
		return false
	}
	firstSeg := impPath
	if idx := strings.IndexByte(impPath, '/'); idx >= 0 {
		firstSeg = impPath[:idx]
	}
	return !strings.Contains(firstSeg, ".")
}

func splitRelInternal(rel string) (modName, subpath string) {
	rest := strings.TrimPrefix(rel, "internal/")
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) < 2 || parts[0] == "" {
		return "", ""
	}
	dirPart := parts[1]
	if lastSlash := strings.LastIndexByte(dirPart, '/'); lastSlash >= 0 {
		return parts[0], dirPart[:lastSlash]
	}
	return parts[0], ""
}

func splitInternalImport(impPath, modPath string) (modName, subpath string, ok bool) {
	prefix := modPath + "/internal/"
	if !strings.HasPrefix(impPath, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(impPath, prefix)
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) < 2 || parts[0] == "" {
		return parts[0], "", parts[0] != ""
	}
	return parts[0], parts[1], true
}

func isSubpackageOrExact(subpath, target string) bool {
	return subpath == target || strings.HasPrefix(subpath, target+"/")
}

func hasImportPrefix(impPath, prefix string) bool {
	return impPath == prefix || strings.HasPrefix(impPath, prefix+"/")
}

func readModulePath(dir string) (string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = filepath.Clean(dir)
	}
	cur := absDir
	for range 16 {
		goModPath := filepath.Join(cur, "go.mod")
		if info, statErr := os.Stat(goModPath); statErr == nil && !info.IsDir() {
			rawMod, modErr := parseGoModPath(goModPath, info.Size())
			if modErr != nil {
				return "", modErr
			}
			rel, relErr := filepath.Rel(cur, absDir)
			if relErr != nil || rel == "." || rel == "" {
				return rawMod, nil
			}
			return rawMod + "/" + filepath.ToSlash(rel), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", fmt.Errorf("forge/arch: no go.mod found in %s or parent directories", absDir)
}

func parseGoModPath(goModPath string, size int64) (string, error) {
	if size > maxGoModBytes {
		return "", fmt.Errorf("forge/arch: %s exceeds maximum allowed size", goModPath)
	}
	// #nosec G304 -- go.mod path discovered from caller target directory
	//nolint:gosec // G304: go.mod path discovered from caller target directory
	raw, err := os.ReadFile(goModPath)
	if err != nil {
		return "", fmt.Errorf("forge/arch: read %s: %w", goModPath, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(trimmed, "module "))
			if idx := strings.Index(mod, "//"); idx >= 0 {
				mod = strings.TrimSpace(mod[:idx])
			}
			if mod != "" {
				return mod, nil
			}
		}
	}
	return "", fmt.Errorf("forge/arch: no module directive found in %s", goModPath)
}

func shouldSkipDir(path, name, root string) bool {
	if path == root {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "vendor", "node_modules", "dist", "target":
		return true
	default:
		return false
	}
}

func sortViolations(items []Violation) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].File != items[j].File {
			return items[i].File < items[j].File
		}
		if items[i].Line != items[j].Line {
			return items[i].Line < items[j].Line
		}
		return items[i].Code < items[j].Code
	})
}
