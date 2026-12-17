package speccheck

import "strings"

type topDecl struct {
	kind string // "context", "actor", "external"
	name string
	line int
}

type token struct {
	lexeme string
	line   int
	isWord bool
}

func scanTopLevelDecls(src []byte) []topDecl {
	tokens := scanChoreoTokens(src)
	var decls []topDecl
	depth := 0

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch tok.lexeme {
		case "{":
			depth++
		case "}":
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && tok.isWord {
				if decl, nextIdx, ok := parseTopDeclAt(tokens, i); ok {
					decls = append(decls, decl)
					i = nextIdx
				}
			}
		}
	}
	return decls
}

func parseTopDeclAt(tokens []token, idx int) (topDecl, int, bool) {
	kw := tokens[idx].lexeme
	switch kw {
	case "context", "actor", "external":
		if idx+1 < len(tokens) && tokens[idx+1].isWord {
			return topDecl{
				kind: kw,
				name: tokens[idx+1].lexeme,
				line: tokens[idx].line,
			}, idx + 1, true
		}
	}
	return topDecl{}, idx, false
}

func scanChoreoTokens(src []byte) []token {
	s := strings.ReplaceAll(string(src), "\r\n", "\n")
	var tokens []token
	line := 1
	n := len(s)

	for i := 0; i < n; {
		ch := s[i]
		if ch == '\n' {
			line++
			i++
			continue
		}
		if isSpaceByte(ch) {
			i++
			continue
		}
		if ch == '/' && i+1 < n {
			if s[i+1] == '/' {
				i = skipLineComment(s, i+2)
				continue
			}
			if s[i+1] == '*' {
				var linesAdded int
				i, linesAdded = skipBlockComment(s, i+2)
				line += linesAdded
				continue
			}
		}
		if ch == '"' {
			var linesAdded int
			i, linesAdded = skipStringLiteral(s, i+1)
			line += linesAdded
			continue
		}
		if ch == '{' || ch == '}' {
			tokens = append(tokens, token{lexeme: string(ch), line: line})
			i++
			continue
		}
		if isWordStart(ch) {
			start := i
			i++
			for i < n && isWordPart(s[i]) {
				i++
			}
			tokens = append(tokens, token{lexeme: s[start:i], line: line, isWord: true})
			continue
		}
		i++
	}
	return tokens
}

func skipLineComment(s string, i int) int {
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

func skipBlockComment(s string, i int) (nextIdx, linesAdded int) {
	lines := 0
	for i < len(s) {
		if s[i] == '\n' {
			lines++
			i++
			continue
		}
		if s[i] == '*' && i+1 < len(s) && s[i+1] == '/' {
			return i + 2, lines
		}
		i++
	}
	return len(s), lines
}

func skipStringLiteral(s string, i int) (nextIdx, linesAdded int) {
	for i < len(s) {
		ch := s[i]
		if ch == '\\' {
			if i+1 < len(s) && s[i+1] == '\n' {
				return i + 1, 0
			}
			i += 2
			continue
		}
		if ch == '\n' {
			return i, 0
		}
		if ch == '"' {
			return i + 1, 0
		}
		i++
	}
	return len(s), 0
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\f' || b == '\v'
}

func isWordStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isWordPart(b byte) bool {
	return isWordStart(b) || (b >= '0' && b <= '9') || b == '-'
}

func isContextDeclAllowedInRel(rel, ctxName string) bool {
	parts := strings.Split(rel, "/")
	return len(parts) == 2 && parts[0] != "journeys" && parts[0] != "scenarios" && parts[0] == ctxName
}
