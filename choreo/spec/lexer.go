package spec

import (
	"fmt"
	"strconv"
	"unicode/utf8"
)

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokIllegal
	tokIdent
	tokString
	tokInt
	tokAt
	tokLBrace
	tokRBrace
	tokLBracket
	tokRBracket
	tokLAngle
	tokRAngle
	tokQuestion
	tokComma
	tokArrow
	tokDot
	tokColon
	tokSemi
)

type token struct {
	lexeme  string
	literal string
	span    Span
	kind    tokenKind
}

type lexer struct {
	file     string
	src      []byte
	comments []Comment
	diags    []Diagnostic
	offset   int
	line     int
	col      int
}

func tokenize(file string, src []byte) ([]token, []Comment, []Diagnostic) {
	l := &lexer{
		file: file,
		src:  src,
		line: 1,
		col:  1,
	}
	var tokens []token
	for {
		tok := l.nextToken()
		tokens = append(tokens, tok)
		if tok.kind == tokEOF {
			break
		}
	}
	return tokens, l.comments, l.diags
}

func (l *lexer) pos() Position {
	return Position{
		Offset: l.offset,
		Line:   l.line,
		Column: l.col,
	}
}

func (l *lexer) peek() rune {
	if l.offset >= len(l.src) {
		return 0
	}
	r, _ := utf8.DecodeRune(l.src[l.offset:])
	return r
}

func (l *lexer) peekNext() rune {
	if l.offset >= len(l.src) {
		return 0
	}
	_, w := utf8.DecodeRune(l.src[l.offset:])
	if l.offset+w >= len(l.src) {
		return 0
	}
	r, _ := utf8.DecodeRune(l.src[l.offset+w:])
	return r
}

func (l *lexer) advance() rune {
	if l.offset >= len(l.src) {
		return 0
	}
	r, w := utf8.DecodeRune(l.src[l.offset:])
	l.offset += w
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

func (l *lexer) skipWhitespaceAndComments() {
	for l.offset < len(l.src) {
		r := l.peek()
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			l.advance()
			continue
		}
		if r == '/' && l.peekNext() == '/' {
			start := l.pos()
			l.advance()
			l.advance()
			textStart := l.offset
			for l.offset < len(l.src) && l.peek() != '\n' {
				l.advance()
			}
			end := l.pos()
			l.comments = append(l.comments, Comment{
				Text: string(l.src[textStart:l.offset]),
				Span: Span{File: l.file, Start: start, End: end},
			})
			continue
		}
		if r == '/' && l.peekNext() == '*' {
			l.skipBlockComment()
			continue
		}
		break
	}
}

func (l *lexer) skipBlockComment() {
	start := l.pos()
	l.advance() // '/'
	l.advance() // '*'
	textStart := l.offset
	for l.offset < len(l.src) {
		if l.peek() == '*' && l.peekNext() == '/' {
			textEnd := l.offset
			l.advance() // '*'
			l.advance() // '/'
			end := l.pos()
			l.comments = append(l.comments, Comment{
				Text:  string(l.src[textStart:textEnd]),
				Span:  Span{File: l.file, Start: start, End: end},
				Block: true,
			})
			return
		}
		l.advance()
	}
	l.addDiag(Span{File: l.file, Start: start, End: l.pos()}, "unterminated block comment")
}

func (l *lexer) addDiag(sp Span, format string, args ...any) {
	if len(l.diags) >= maxParseDiagnostics {
		return
	}
	l.diags = append(l.diags, Diagnostic{
		Code:     "CHOREO001",
		Severity: SeverityError,
		Message:  fmt.Sprintf(format, args...),
		Span:     sp,
	})
}

func (l *lexer) nextToken() token {
	l.skipWhitespaceAndComments()
	start := l.pos()
	if l.offset >= len(l.src) {
		return token{kind: tokEOF, span: Span{File: l.file, Start: start, End: start}}
	}

	if tok, handled := l.scanSymbolOrPunct(start); handled {
		return tok
	}
	if r := l.peek(); r == '"' {
		return l.scanString(start)
	}
	if r := l.peek(); isDigit(r) {
		return l.scanInt(start)
	}
	if r := l.peek(); isIdentStart(r) {
		return l.scanIdent(start)
	}

	bad := l.advance()
	end := l.pos()
	sp := Span{File: l.file, Start: start, End: end}
	l.addDiag(sp, "unexpected character %q", bad)
	return token{kind: tokIllegal, lexeme: string(bad), span: sp}
}

func (l *lexer) scanSymbolOrPunct(start Position) (token, bool) {
	var kind tokenKind
	switch l.peek() {
	case '{':
		kind = tokLBrace
	case '}':
		kind = tokRBrace
	case '[':
		kind = tokLBracket
	case ']':
		kind = tokRBracket
	case '<':
		kind = tokLAngle
	case '>':
		kind = tokRAngle
	case '?':
		kind = tokQuestion
	case ',':
		kind = tokComma
	case '.':
		kind = tokDot
	case ':':
		kind = tokColon
	case ';':
		kind = tokSemi
	case '@':
		kind = tokAt
	case '-':
		if l.peekNext() == '>' {
			l.advance()
			l.advance()
			return token{kind: tokArrow, lexeme: "->", span: Span{File: l.file, Start: start, End: l.pos()}}, true
		}
		return token{}, false
	default:
		return token{}, false
	}
	ch := l.advance()
	return token{kind: kind, lexeme: string(ch), span: Span{File: l.file, Start: start, End: l.pos()}}, true
}

func (l *lexer) scanString(start Position) token {
	rawStart := l.offset
	l.advance() // opening quote
	for l.offset < len(l.src) {
		r := l.peek()
		if r == '\n' {
			break
		}
		if r == '\\' {
			l.advance()
			if l.offset < len(l.src) && l.peek() != '\n' {
				l.advance()
			}
			continue
		}
		if r == '"' {
			l.advance()
			raw := string(l.src[rawStart:l.offset])
			end := l.pos()
			sp := Span{File: l.file, Start: start, End: end}
			val, err := strconv.Unquote(raw)
			if err != nil {
				l.addDiag(sp, "invalid string literal: %v", err)
				return token{kind: tokIllegal, lexeme: raw, span: sp}
			}
			return token{kind: tokString, lexeme: raw, literal: val, span: sp}
		}
		l.advance()
	}

	end := l.pos()
	sp := Span{File: l.file, Start: start, End: end}
	l.addDiag(sp, "unterminated string literal")
	return token{kind: tokIllegal, lexeme: string(l.src[rawStart:l.offset]), span: sp}
}

func (l *lexer) scanInt(start Position) token {
	rawStart := l.offset
	for l.offset < len(l.src) && isDigit(l.peek()) {
		l.advance()
	}
	lex := string(l.src[rawStart:l.offset])
	return token{kind: tokInt, lexeme: lex, literal: lex, span: Span{File: l.file, Start: start, End: l.pos()}}
}

func (l *lexer) scanIdent(start Position) token {
	rawStart := l.offset
	for l.offset < len(l.src) {
		r := l.peek()
		if r == '-' && l.peekNext() == '>' {
			break
		}
		if !isIdentContinue(r) {
			break
		}
		l.advance()
	}
	lex := string(l.src[rawStart:l.offset])
	return token{kind: tokIdent, lexeme: lex, literal: lex, span: Span{File: l.file, Start: start, End: l.pos()}}
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isIdentStart(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
}

func isIdentContinue(r rune) bool {
	return isIdentStart(r) || isDigit(r) || r == '-'
}
