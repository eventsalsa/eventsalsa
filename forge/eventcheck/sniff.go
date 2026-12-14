package eventcheck

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const maxGoModBytes = 1 << 20 // 1 MiB

type goModEntry struct {
	modulePrefix string
	targetBase   string
}

type generatedImportCandidate struct {
	relGoDir   string
	importPath string
}

type sniffCollector struct {
	goMods     []goModEntry
	rawGenDirs []string
	genImports []generatedImportCandidate
}

func (c *sniffCollector) addGoMod(relGoModDir, modToScanRel, modulePath string) {
	if modulePath == "" {
		return
	}
	if modToScanRel == "" {
		c.goMods = append(c.goMods, goModEntry{
			modulePrefix: modulePath,
			targetBase:   strings.Trim(relGoModDir, "/"),
		})
		return
	}
	trimmedSub := strings.Trim(modToScanRel, "/")
	c.goMods = append(c.goMods, goModEntry{
		modulePrefix: modulePath + "/" + trimmedSub,
		targetBase:   "",
	})
}

func (c *sniffCollector) inspectGoFile(relGoFile string, raw []byte) {
	if !bytes.Contains(raw, []byte("eventmap-gen")) {
		return
	}
	slashedFile := filepath.ToSlash(relGoFile)
	goDir := path.Dir(slashedFile)
	if goDir == "." {
		goDir = ""
	}

	if inputs, ok := parseGoGenerateEventmapInputs(raw); ok {
		for _, in := range inputs {
			if resolved, valid := resolveRelInputDir(goDir, in); valid && !hasIgnoredRelDir(resolved) {
				c.rawGenDirs = append(c.rawGenDirs, resolved)
			}
		}
	}

	if hasEventmapGeneratedBanner(raw) {
		imps := parseGeneratedEventmapImports(slashedFile, raw)
		for _, impPath := range imps {
			c.genImports = append(c.genImports, generatedImportCandidate{
				relGoDir:   goDir,
				importPath: impPath,
			})
		}
	}
}

func (c *sniffCollector) resolve() []string {
	if len(c.rawGenDirs) == 0 && len(c.genImports) == 0 {
		return nil
	}

	sortedMods := make([]goModEntry, len(c.goMods))
	copy(sortedMods, c.goMods)
	sort.Slice(sortedMods, func(i, j int) bool {
		if len(sortedMods[i].modulePrefix) != len(sortedMods[j].modulePrefix) {
			return len(sortedMods[i].modulePrefix) > len(sortedMods[j].modulePrefix)
		}
		return sortedMods[i].targetBase > sortedMods[j].targetBase
	})

	dirs := make([]string, 0, len(c.rawGenDirs)+len(c.genImports))
	dirs = append(dirs, c.rawGenDirs...)
	for i := range c.genImports {
		if resolved, ok := resolveGeneratedImportDir(c.genImports[i], sortedMods); ok {
			dirs = append(dirs, resolved)
		}
	}

	return normalizeEventRootDirs(dirs)
}

func resolveGeneratedImportDir(cand generatedImportCandidate, sortedMods []goModEntry) (string, bool) {
	for _, m := range sortedMods {
		sub, ok := strings.CutPrefix(cand.importPath, m.modulePrefix+"/")
		if !ok || sub == "" {
			continue
		}
		pkgDir := sub
		if m.targetBase != "" {
			pkgDir = m.targetBase + "/" + sub
		}
		pkgDir = path.Clean(pkgDir)
		if majorVerPathRegexp.MatchString(path.Base(pkgDir)) {
			pkgDir = path.Dir(pkgDir)
		}
		relSelf := cand.relGoDir
		if relSelf == "" {
			relSelf = "."
		}
		if pkgDir == relSelf || hasIgnoredRelDir(pkgDir) {
			return "", false
		}
		return pkgDir, true
	}
	return "", false
}

func parseGoModModulePath(raw []byte) string {
	lines := strings.SplitSeq(string(raw), "\n")
	for rawLine := range lines {
		line := rawLine
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			mod := strings.TrimSpace(fields[1])
			if unq, err := strconv.Unquote(mod); err == nil {
				return unq
			}
			return mod
		}
	}
	return ""
}

func parseGoGenerateEventmapInputs(raw []byte) (inputs []string, ok bool) {
	lines := strings.SplitSeq(string(raw), "\n")
	for rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		if !strings.HasPrefix(line, "//go:generate") || len(line) == len("//go:generate") {
			continue
		}
		next := line[len("//go:generate")]
		if next != ' ' && next != '\t' {
			continue
		}
		rest := strings.TrimSpace(line[len("//go:generate"):])
		args := splitCommandArgs(rest)
		if inputDir, matched := extractEventmapInputArg(args); matched {
			ok = true
			inputs = append(inputs, inputDir)
		}
	}
	return inputs, ok
}

func splitCommandArgs(cmd string) []string {
	var args []string
	var cur strings.Builder
	var quote byte
	inTok := false

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			inTok = true
		case ' ', '\t':
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteByte(ch)
			inTok = true
		}
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args
}

func extractEventmapInputArg(args []string) (inputDir string, matched bool) {
	toolIdx := -1
	for i, tok := range args {
		if isEventmapGenToolToken(tok) {
			toolIdx = i
			break
		}
	}
	if toolIdx < 0 {
		return "", false
	}

	chdir := extractGoChdirArg(args[:toolIdx])
	inputVal := extractInputFlagValue(args[toolIdx+1:])
	if inputVal == "" || strings.Contains(inputVal, "$") {
		return "", false
	}
	if chdir != "" && !filepath.IsAbs(inputVal) {
		return filepath.ToSlash(filepath.Join(chdir, inputVal)), true
	}
	return filepath.ToSlash(inputVal), true
}

func isEventmapGenToolToken(tok string) bool {
	return tok == "eventmap-gen" ||
		strings.HasSuffix(tok, "/eventmap-gen") ||
		strings.HasSuffix(tok, "\\eventmap-gen")
}

func extractGoChdirArg(prefixArgs []string) string {
	if len(prefixArgs) == 0 || prefixArgs[0] != "go" {
		return ""
	}
	for i := 1; i < len(prefixArgs); i++ {
		arg := prefixArgs[i]
		if arg == "-C" && i+1 < len(prefixArgs) {
			return prefixArgs[i+1]
		}
		if after, ok := strings.CutPrefix(arg, "-C="); ok {
			return after
		}
	}
	return ""
}

func extractInputFlagValue(flagArgs []string) string {
	for i := 0; i < len(flagArgs); i++ {
		arg := flagArgs[i]
		if (arg == "-input" || arg == "--input") && i+1 < len(flagArgs) {
			return flagArgs[i+1]
		}
		if after, ok := strings.CutPrefix(arg, "-input="); ok {
			return after
		}
		if after, ok := strings.CutPrefix(arg, "--input="); ok {
			return after
		}
	}
	return ""
}

func resolveRelInputDir(goDir, inputArg string) (string, bool) {
	slashed := filepath.ToSlash(inputArg)
	if slashed == "" || strings.HasPrefix(slashed, "/") {
		return "", false
	}
	joined := slashed
	if goDir != "" {
		joined = goDir + "/" + slashed
	}
	cleaned := path.Clean(joined)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

func hasEventmapGeneratedBanner(raw []byte) bool {
	return bytes.Contains(raw, []byte("// Code generated by eventmap-gen"))
}

func parseGeneratedEventmapImports(relGoFile string, raw []byte) []string {
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, relGoFile, raw, parser.ImportsOnly|parser.ParseComments)
	if err != nil || !hasGeneratedBannerInComments(af) {
		return nil
	}
	out := make([]string, 0, len(af.Imports))
	for _, imp := range af.Imports {
		impPath, uErr := strconv.Unquote(imp.Path.Value)
		if uErr != nil || impPath == "" || impPath == "eventsalsa.dev/store" {
			continue
		}
		out = append(out, impPath)
	}
	return out
}

func hasGeneratedBannerInComments(af *ast.File) bool {
	if af == nil {
		return false
	}
	for _, cg := range af.Comments {
		if strings.Contains(cg.Text(), "Code generated by eventmap-gen") {
			return true
		}
	}
	return false
}

func mergeEventRootDirs(groups ...[]string) []string {
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	if total == 0 {
		return nil
	}
	combined := make([]string, 0, total)
	for _, g := range groups {
		combined = append(combined, g...)
	}
	return normalizeEventRootDirs(combined)
}

func normalizeEventRootDirs(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(dirs))
	unique := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		cleaned := path.Clean(filepath.ToSlash(raw))
		if cleaned == "" {
			cleaned = "."
		}
		if cleaned == ".." || strings.HasPrefix(cleaned, "../") || hasIgnoredRelDir(cleaned) {
			continue
		}
		if !seen[cleaned] {
			seen[cleaned] = true
			unique = append(unique, cleaned)
		}
	}
	sort.Strings(unique)

	kept := make([]string, 0, len(unique))
	for _, cand := range unique {
		nested := false
		for _, parent := range kept {
			if parent == "." || strings.HasPrefix(cand, parent+"/") {
				nested = true
				break
			}
		}
		if !nested {
			kept = append(kept, cand)
		}
	}
	return kept
}

func hasIgnoredRelDir(rel string) bool {
	if rel == "." {
		return false
	}
	for seg := range strings.SplitSeq(strings.Trim(filepath.ToSlash(rel), "/"), "/") {
		if seg == "" || seg == "." {
			continue
		}
		if isIgnoredGitTreeSegment(seg) {
			return true
		}
	}
	return false
}

func containsPathSegment(rel, want string) bool {
	for seg := range strings.SplitSeq(strings.Trim(filepath.ToSlash(rel), "/"), "/") {
		if seg == want {
			return true
		}
	}
	return false
}

func isAllowedEventsRelDir(trimmed string) bool {
	return trimmed != "" && trimmed != "." && !hasIgnoredRelDir(trimmed) && !containsPathSegment(trimmed, "public")
}

func isDomainEventsRelDir(rel string) bool {
	trimmed := strings.Trim(filepath.ToSlash(rel), "/")
	if !isAllowedEventsRelDir(trimmed) {
		return false
	}
	return trimmed == "domain/events" || strings.HasSuffix(trimmed, "/domain/events")
}

func isPlainEventsRelDir(rel string) bool {
	trimmed := strings.Trim(filepath.ToSlash(rel), "/")
	if !isAllowedEventsRelDir(trimmed) || isDomainEventsRelDir(trimmed) {
		return false
	}
	return trimmed == "events" || strings.HasSuffix(trimmed, "/events")
}

func moduleKeyFromEventDir(relEventsDir string) string {
	trimmed := strings.Trim(filepath.ToSlash(relEventsDir), "/")
	if trimmed == "" || trimmed == "." {
		return ""
	}
	prefix := trimmed
	switch {
	case prefix == "domain/events" || prefix == "events":
		prefix = ""
	case strings.HasSuffix(prefix, "/domain/events"):
		prefix = strings.TrimSuffix(prefix, "/domain/events")
	case strings.HasSuffix(prefix, "/events"):
		prefix = strings.TrimSuffix(prefix, "/events")
	}
	return moduleKeyFromPrefix(prefix)
}
