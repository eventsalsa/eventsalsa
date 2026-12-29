package speccheck

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	atxHeadingRe = regexp.MustCompile(`^#{1,6}[ \t]+(.+?)(?:[ \t]+#+)?[ \t]*$`)
	refLinkRe    = regexp.MustCompile(`^\[([^\]]+)\]:[ \t]+(.+?)[ \t]*$`)
	refDefOnlyRe = regexp.MustCompile(`^\[([^\]]+)\]:[ \t]*$`)
	listPrefixRe = regexp.MustCompile(`^(?:[-*+]|\d+[.)])[ \t]+`)
)

type mdScanResult struct {
	openDecisionLines []int
	nonLivingHeadings []nonLivingHeading
	links             []mdLink
}

type nonLivingHeading struct {
	text string
	line int
}

type mdLink struct {
	target        string
	invalidReason string
	line          int
}

func scanMarkdown(src []byte) mdScanResult {
	normalized := strings.ReplaceAll(string(src), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	var res mdScanResult
	var fenceChar byte
	fenceLen := 0
	pendingRefDef := false

	for idx, rawLine := range lines {
		nextChar, nextLen, handled := updateFenceState(rawLine, fenceChar, fenceLen)
		fenceChar, fenceLen = nextChar, nextLen
		if handled || fenceLen > 0 {
			pendingRefDef = false
			continue
		}
		scanMarkdownLine(rawLine, idx+1, &pendingRefDef, &res)
	}
	return res
}

func updateFenceState(rawLine string, fenceChar byte, fenceLen int) (nextChar byte, nextLen int, handled bool) {
	ch, n, isFence := parseFenceLine(rawLine)
	if !isFence {
		return fenceChar, fenceLen, false
	}
	if fenceLen == 0 {
		return ch, n, true
	}
	trimmed := strings.TrimSpace(strings.TrimLeft(rawLine, " \t"))
	if ch == fenceChar && n >= fenceLen && trimmed == strings.Repeat(string(ch), n) {
		return 0, 0, true
	}
	return fenceChar, fenceLen, true
}

func scanMarkdownLine(rawLine string, lineNum int, pendingRefDef *bool, res *mdScanResult) {
	if *pendingRefDef {
		*pendingRefDef = false
		if consumePendingRefDef(rawLine, lineNum, res) {
			return
		}
	}
	if startsAsIndentedCode(rawLine) {
		if !listPrefixRe.MatchString(strings.TrimLeft(rawLine, " \t")) {
			return
		}
	} else {
		trimmed := strings.TrimLeft(rawLine, " ")
		if m := atxHeadingRe.FindStringSubmatch(trimmed); len(m) == 2 {
			if isOpenDecisionsHeading(m[1]) {
				res.openDecisionLines = append(res.openDecisionLines, lineNum)
			} else if isNonLivingSpecHeading(m[1]) {
				res.nonLivingHeadings = append(res.nonLivingHeadings, nonLivingHeading{
					text: strings.TrimSpace(strings.TrimRight(m[1], ":# \t")),
					line: lineNum,
				})
			}
		}
		if m := refLinkRe.FindStringSubmatch(trimmed); len(m) == 3 {
			if target, invalidReason, ok := normalizeLocalLinkTarget(m[2]); ok {
				res.links = append(res.links, mdLink{target: target, invalidReason: invalidReason, line: lineNum})
			}
			return
		}
		if refDefOnlyRe.MatchString(trimmed) {
			*pendingRefDef = true
			return
		}
	}

	stripped := stripInlineCodeSpans(rawLine)
	for _, rawTarget := range extractInlineLinks(stripped) {
		if target, invalidReason, ok := normalizeLocalLinkTarget(rawTarget); ok {
			res.links = append(res.links, mdLink{target: target, invalidReason: invalidReason, line: lineNum})
		}
	}
}

func consumePendingRefDef(rawLine string, lineNum int, res *mdScanResult) bool {
	dest := strings.TrimSpace(rawLine)
	if dest == "" {
		return true
	}
	if !startsAsIndentedCode(rawLine) {
		trimmed := strings.TrimLeft(rawLine, " ")
		if atxHeadingRe.MatchString(trimmed) || refLinkRe.MatchString(trimmed) || refDefOnlyRe.MatchString(trimmed) {
			return false
		}
	}
	if target, invalidReason, ok := normalizeLocalLinkTarget(dest); ok {
		res.links = append(res.links, mdLink{target: target, invalidReason: invalidReason, line: lineNum})
	}
	return true
}

func extractInlineLinks(s string) []string {
	var (
		targets []string
		stack   []int
	)
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		switch s[i] {
		case '[':
			stack = append(stack, i)
		case ']':
			if len(stack) == 0 {
				continue
			}
			stack = stack[:len(stack)-1]
			if i+1 >= len(s) || s[i+1] != '(' {
				continue
			}
			destStart := i + 2
			destEnd := strings.IndexByte(s[destStart:], ')')
			if destEnd < 0 {
				return targets
			}
			if destEnd == 0 {
				continue
			}
			targets = append(targets, s[destStart:destStart+destEnd])
		}
	}
	return targets
}

func startsAsIndentedCode(line string) bool {
	if strings.HasPrefix(line, "\t") {
		return true
	}
	trimmed := strings.TrimLeft(line, " ")
	return len(line)-len(trimmed) >= 4
}

func parseFenceLine(line string) (fenceChar byte, fenceLen int, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.ContainsRune(trimmed[n:], '`') {
		return 0, 0, false
	}
	return ch, n, true
}

func normalizeHeading(heading string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimRight(heading, ":# \t")))
}

func isOpenDecisionsHeading(heading string) bool {
	cleaned := normalizeHeading(heading)
	return cleaned == "open decisions" || cleaned == "open decision"
}

func isNonLivingSpecHeading(heading string) bool {
	switch normalizeHeading(heading) {
	case "out of scope", "non-goals", "non goals",
		"deferred", "deferred work", "future work",
		"rejected decisions", "rejected decision",
		"rejected alternatives", "rejected alternative",
		"alternatives considered", "alternative considered",
		"decision log", "decisions log",
		"changelog", "change log", "revision history", "history",
		"migration notes", "session notes",
		"agent notes", "prompt notes", "notes for agents":
		return true
	default:
		return false
	}
}

func stripInlineCodeSpans(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	n := len(line)
	for i := 0; i < n; {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		tickLen := 0
		for i+tickLen < n && line[i+tickLen] == '`' {
			tickLen++
		}
		closeIdx := findClosingTicks(line, i+tickLen, tickLen)
		if closeIdx < 0 {
			b.WriteString(line[i : i+tickLen])
			i += tickLen
			continue
		}
		i = closeIdx + tickLen
	}
	return b.String()
}

func findClosingTicks(s string, start, tickLen int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := 0
		for i+run < len(s) && s[i+run] == '`' {
			run++
		}
		if run == tickLen {
			return i
		}
		i += run
	}
	return -1
}

func normalizeLocalLinkTarget(raw string) (target, invalidReason string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	if strings.HasPrefix(trimmed, "<") {
		end := strings.IndexByte(trimmed, '>')
		if end <= 1 {
			return "", "", false
		}
		trimmed = strings.TrimSpace(trimmed[1:end])
	} else if ws := strings.IndexAny(trimmed, " \t"); ws >= 0 {
		trimmed = trimmed[:ws]
	}

	if cut := strings.IndexAny(trimmed, "#?"); cut >= 0 {
		trimmed = trimmed[:cut]
	}
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return "", "", false
	}
	if strings.HasPrefix(trimmed, "//") || hasURIScheme(trimmed) {
		return "", "", false
	}
	unescaped, err := url.PathUnescape(trimmed)
	if err != nil {
		return trimmed, fmt.Sprintf("invalid percent-encoding in local link %q: %v", trimmed, err), true
	}
	return unescaped, "", true
}

func hasURIScheme(s string) bool {
	colon := strings.IndexByte(s, ':')
	if colon <= 0 {
		return false
	}
	slash := strings.IndexByte(s, '/')
	return slash < 0 || colon < slash
}

// resolveRelativeLink resolves target relative to mdRel inside rootFS and rejects
// paths or symlinks that escape rootFS. It returns either the slash-separated
// relative path inside rootFS or a diagnostic message explaining the failure.
func resolveRelativeLink(rootFS *os.Root, mdRel, target string) (resolvedRel, diag string) {
	if target == "" {
		return "", fmt.Sprintf("broken local link %q", target)
	}
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return "", fmt.Sprintf("local link %q escapes specs root", target)
	}
	dir := filepath.Dir(filepath.FromSlash(mdRel))
	relTarget := filepath.FromSlash(target)
	joined := filepath.Clean(filepath.Join(dir, relTarget))
	if !filepath.IsLocal(joined) {
		return "", fmt.Sprintf("local link %q escapes specs root", target)
	}
	if joined == "." {
		return "", fmt.Sprintf("broken local link %q", target)
	}
	unclean := relTarget
	if dir != "." {
		unclean = dir + string(filepath.Separator) + relTarget
	}
	info, err := rootFS.Stat(unclean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Sprintf("broken local link %q", target)
		}
		return "", fmt.Sprintf("broken local link %q: %v", target, err)
	}
	if info.IsDir() {
		return "", fmt.Sprintf("broken local link %q", target)
	}
	return filepath.ToSlash(joined), ""
}
