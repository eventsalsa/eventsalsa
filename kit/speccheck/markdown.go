package speccheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	atxHeadingRe = regexp.MustCompile(`^#{1,6}[ \t]+(.+?)(?:[ \t]+#+)?[ \t]*$`)
	mdLinkRe     = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\r\n]+)\)`)
	refLinkRe    = regexp.MustCompile(`^\[([^\]]+)\]:[ \t]+(.+?)[ \t]*$`)
	listPrefixRe = regexp.MustCompile(`^(?:[-*+]|\d+[.)])[ \t]+`)
)

type mdScanResult struct {
	openDecisionLines []int
	links             []mdLink
}

type mdLink struct {
	target string
	line   int
}

func scanMarkdown(src []byte) mdScanResult {
	normalized := strings.ReplaceAll(string(src), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	var res mdScanResult
	var fenceChar byte
	fenceLen := 0

	for idx, rawLine := range lines {
		nextChar, nextLen, handled := updateFenceState(rawLine, fenceChar, fenceLen)
		fenceChar, fenceLen = nextChar, nextLen
		if handled || fenceLen > 0 {
			continue
		}
		scanMarkdownLine(rawLine, idx+1, &res)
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

func scanMarkdownLine(rawLine string, lineNum int, res *mdScanResult) {
	if startsAsIndentedCode(rawLine) {
		if !listPrefixRe.MatchString(strings.TrimLeft(rawLine, " \t")) {
			return
		}
	} else {
		trimmed := strings.TrimLeft(rawLine, " ")
		if m := atxHeadingRe.FindStringSubmatch(trimmed); len(m) == 2 && isOpenDecisionsHeading(m[1]) {
			res.openDecisionLines = append(res.openDecisionLines, lineNum)
		}
		if m := refLinkRe.FindStringSubmatch(trimmed); len(m) == 3 {
			if target, ok := normalizeLocalLinkTarget(m[2]); ok {
				res.links = append(res.links, mdLink{target: target, line: lineNum})
			}
			return
		}
	}

	stripped := stripInlineCodeSpans(rawLine)
	for _, match := range mdLinkRe.FindAllStringSubmatch(stripped, -1) {
		if len(match) < 2 {
			continue
		}
		if target, ok := normalizeLocalLinkTarget(match[1]); ok {
			res.links = append(res.links, mdLink{target: target, line: lineNum})
		}
	}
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

func isOpenDecisionsHeading(heading string) bool {
	cleaned := strings.ToLower(strings.TrimSpace(strings.TrimRight(heading, ":# \t")))
	return cleaned == "open decisions" || cleaned == "open decision"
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

func normalizeLocalLinkTarget(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	if strings.HasPrefix(trimmed, "<") {
		end := strings.IndexByte(trimmed, '>')
		if end <= 1 {
			return "", false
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
		return "", false
	}
	if hasURIScheme(trimmed) {
		return "", false
	}
	return trimmed, true
}

func hasURIScheme(s string) bool {
	colon := strings.IndexByte(s, ':')
	if colon <= 0 {
		return false
	}
	slash := strings.IndexByte(s, '/')
	return slash < 0 || colon < slash
}

func resolveRelativeLink(mdFile, target string) (string, bool) {
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return "", false
	}
	joined := filepath.Clean(filepath.Join(filepath.Dir(mdFile), filepath.FromSlash(target)))
	info, err := os.Stat(joined)
	if err != nil || info.IsDir() {
		return "", false
	}
	return joined, true
}
