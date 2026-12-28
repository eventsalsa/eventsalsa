package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"unicode/utf16"
	"unicode/utf8"

	"eventsalsa.dev/choreo/spec"
)

const (
	semTokNamespace uint32 = iota
	semTokClass
	semTokStruct
	semTokInterface
	semTokEvent
	semTokFunction
	semTokType
	semTokProperty
	semTokDecorator
	semTokKeyword
	semTokEnumMember
)

const (
	semModDeclaration uint32 = 1 << iota
	semModReadonly
	semModDeprecated
	semModModification
)

var (
	semanticTokenTypes = []string{
		"namespace",
		"class",
		"struct",
		"interface",
		"event",
		"function",
		"type",
		"property",
		"decorator",
		"keyword",
		"enumMember",
	}
	semanticTokenModifiers = []string{
		"declaration",
		"readonly",
		"deprecated",
		"modification",
	}
)

type semToken struct {
	line      uint32
	startChar uint32
	length    uint32
	tokType   uint32
	mods      uint32
}

func defaultSemanticTokensOptions() *SemanticTokensOptions {
	return &SemanticTokensOptions{
		Legend: SemanticTokensLegend{
			TokenTypes:     append([]string(nil), semanticTokenTypes...),
			TokenModifiers: append([]string(nil), semanticTokenModifiers...),
		},
		Full: true,
	}
}

func (s *Server) handleSemanticTokensFull(params json.RawMessage) (any, *ResponseError) {
	var p SemanticTokensParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ResponseError{Code: -32602, Message: fmt.Sprintf("invalid semanticTokens params: %v", err)}
	}
	dc, err := s.currentIndexAndSrc(p.TextDocument.URI)
	if err != nil {
		return nil, &ResponseError{Code: -32602, Message: err.Error()}
	}
	if dc.fileAST == nil {
		return SemanticTokens{Data: []uint32{}}, nil
	}
	tokens := collectSemanticTokens(dc.ws, dc.fileAST, dc.src)
	return SemanticTokens{Data: encodeSemanticTokens(tokens)}, nil
}

func collectSemanticTokens(ws *spec.Workspace, f *spec.File, src []byte) []semToken {
	if f == nil {
		return nil
	}
	collector := &semTokenCollector{ws: ws, src: src}

	for _, ctx := range f.Contexts {
		collector.collectContext(ctx)
	}
	for _, sc := range f.Scenarios {
		collector.collectScenario(sc)
	}

	return collector.tokens
}

type semTokenCollector struct {
	ws     *spec.Workspace
	src    []byte
	tokens []semToken
}

func (c *semTokenCollector) collectContext(ctx *spec.ContextDecl) {
	if ctx == nil {
		return
	}
	c.emitSpan(ctx.NameSpan, semTokNamespace, semModDeclaration)
	c.collectContextEntities(ctx)
	c.collectContextCommands(ctx)
	c.collectContextReactions(ctx)
	c.collectContextPolicies(ctx)
}

func (c *semTokenCollector) collectContextEntities(ctx *spec.ContextDecl) {
	for _, act := range ctx.Actors {
		c.emitSpan(act.NameSpan, semTokType, semModDeclaration)
		for _, d := range act.Dispatches {
			c.emitSpan(d.Span, semTokFunction, 0)
		}
	}
	for _, ext := range ctx.Externals {
		c.emitSpan(ext.NameSpan, semTokType, semModDeclaration)
		for i := range ext.Dispatches {
			c.emitSpan(ext.Dispatches[i].Command.Span, semTokFunction, 0)
		}
	}
	for _, agg := range ctx.Aggregates {
		c.emitSpan(agg.NameSpan, semTokClass, semModDeclaration)
	}
	for _, pr := range ctx.Projections {
		c.emitSpan(pr.NameSpan, semTokStruct, semModDeclaration)
		for _, evRef := range pr.On {
			mods := uint32(0)
			if c.isEventFrozen(ctx.Name, evRef.Name) {
				mods |= semModReadonly
			}
			c.emitSpan(evRef.Span, semTokEvent, mods)
		}
	}
	for _, ct := range ctx.Contracts {
		mods := semModDeclaration
		if ct.Deprecated {
			mods |= semModDeprecated
		}
		c.emitSpan(ct.NameSpan, semTokInterface, mods)
		c.collectFields(ct.Fields)
	}
	for _, ev := range ctx.Events {
		mods := semModDeclaration
		if ev.Frozen {
			mods |= semModReadonly
		}
		c.emitSpan(ev.NameSpan, semTokEvent, mods)
		c.emitSpan(ev.Aggregate.Span, semTokClass, 0)
		c.collectFields(ev.Fields)
	}
}

func (c *semTokenCollector) collectContextCommands(ctx *spec.ContextDecl) {
	for _, cmd := range ctx.Commands {
		c.emitSpan(cmd.NameSpan, semTokFunction, semModDeclaration)
		for i := range cmd.SideEffects {
			c.emitSpan(cmd.SideEffects[i].External.Span, semTokType, 0)
		}
		c.emitSpan(cmd.Aggregate.Span, semTokClass, 0)
		for _, em := range cmd.Emits {
			mods := uint32(0)
			if c.isEventFrozen(ctx.Name, em.Name) {
				mods |= semModReadonly
			}
			c.emitSpan(em.Span, semTokEvent, mods)
		}
	}
}

func (c *semTokenCollector) collectContextReactions(ctx *spec.ContextDecl) {
	for _, rx := range ctx.Reactions {
		evMods := uint32(0)
		if c.isEventFrozen(ctx.Name, rx.Event.Name) {
			evMods |= semModReadonly
		}
		c.emitSpan(rx.Event.Span, semTokEvent, evMods)
		for _, pr := range rx.Projects {
			c.emitSpan(pr.Span, semTokStruct, 0)
		}
		for i := range rx.Publishes {
			pub := &rx.Publishes[i]
			c.emitSpan(pub.Contract.Span, semTokInterface, c.contractModifiers(pub.Contract.ID))
		}
		for _, trig := range rx.Triggers {
			c.emitSpan(trig.Span, semTokType, 0)
		}
	}
}

func (c *semTokenCollector) collectContextPolicies(ctx *spec.ContextDecl) {
	for _, pol := range ctx.Policies {
		c.emitSpan(pol.NameSpan, semTokType, semModDeclaration)
		for _, d := range pol.Dispatches {
			c.emitSpan(d.Span, semTokFunction, 0)
		}
		for i := range pol.Calls {
			c.emitSpan(pol.Calls[i].External.Span, semTokType, 0)
		}
		for i := range pol.EventRules {
			er := &pol.EventRules[i]
			evMods := uint32(0)
			if c.isEventFrozen(ctx.Name, er.Event.Name) {
				evMods |= semModReadonly
			}
			c.emitSpan(er.Event.Span, semTokEvent, evMods)
			for _, d := range er.Dispatches {
				c.emitSpan(d.Span, semTokFunction, 0)
			}
			for j := range er.Calls {
				c.emitSpan(er.Calls[j].External.Span, semTokType, 0)
			}
		}
		for i := range pol.ContractRules {
			cr := &pol.ContractRules[i]
			c.emitSpan(cr.Contract.Span, semTokInterface, c.contractModifiers(cr.Contract.ID))
			for _, d := range cr.Dispatches {
				c.emitSpan(d.Span, semTokFunction, 0)
			}
			for j := range cr.Calls {
				c.emitSpan(cr.Calls[j].External.Span, semTokType, 0)
			}
		}
	}
}

func (c *semTokenCollector) collectScenario(sc *spec.ScenarioDecl) {
	if sc == nil {
		return
	}
	for _, st := range sc.Steps {
		c.emitQualified(&st.Command, semTokFunction, 0)
		c.emitSpan(st.Actor.Span, semTokType, 0)
		c.emitSpan(st.External.Span, semTokType, 0)
		for _, ev := range st.Emits {
			mods := uint32(0)
			if c.isEventFrozen(st.Context, ev.Name) {
				mods |= semModReadonly
			}
			c.emitSpan(ev.Span, semTokEvent, mods)
		}
		for i := range st.Rules {
			r := &st.Rules[i]
			tokType, tokMods := c.stepRuleTargetToken(r)
			c.emitQualified(&r.Target, tokType, tokMods)
			for _, ev := range r.Emits {
				mods := uint32(0)
				if c.isEventFrozen(r.Target.Context, ev.Name) {
					mods |= semModReadonly
				}
				c.emitSpan(ev.Span, semTokEvent, mods)
			}
		}
	}
}

func (c *semTokenCollector) stepRuleTargetToken(r *spec.StepRule) (tokType, tokMods uint32) {
	bc, name := r.Target.Context, r.Target.Name
	if c.ws == nil || c.ws.Contexts[bc] == nil {
		return semTokType, 0
	}
	mc := c.ws.Contexts[bc]
	if r.Kind == spec.StepRuleWhen {
		if policyMatchesGuard(mc, name, r.When) {
			return semTokType, 0
		}
		if eventMatchesPublishGuard(mc, name, r.When) || hasEventDecl(mc, name) {
			if hasPolicyDecl(mc, name) && !eventMatchesPublishGuard(mc, name, r.When) {
				return semTokType, 0
			}
			mods := uint32(0)
			if c.isEventFrozen(bc, name) {
				mods |= semModReadonly
			}
			return semTokEvent, mods
		}
	}
	for _, cmd := range mc.Commands {
		if cmd.Name == name {
			return semTokFunction, 0
		}
	}
	return semTokType, 0
}

func hasPolicyDecl(mc *spec.MergedContext, name string) bool {
	for _, pol := range mc.Policies {
		if pol.Name == name {
			return true
		}
	}
	return false
}

func hasEventDecl(mc *spec.MergedContext, name string) bool {
	for _, ev := range mc.Events {
		if ev.Name == name {
			return true
		}
	}
	return false
}

func policyMatchesGuard(mc *spec.MergedContext, name, guard string) bool {
	for _, pol := range mc.Policies {
		if pol.Name != name {
			continue
		}
		for i := range pol.EventRules {
			if pol.EventRules[i].When == guard {
				return true
			}
		}
		for i := range pol.ContractRules {
			if pol.ContractRules[i].When == guard {
				return true
			}
		}
	}
	return false
}

func eventMatchesPublishGuard(mc *spec.MergedContext, name, guard string) bool {
	for _, rx := range mc.Reactions {
		if rx.Event.Name != name {
			continue
		}
		for i := range rx.Publishes {
			if rx.Publishes[i].When == guard {
				return true
			}
		}
	}
	return false
}

func (c *semTokenCollector) collectFields(fields []spec.FieldDecl) {
	for i := range fields {
		f := &fields[i]
		c.emitSpan(f.NameSpan, semTokProperty, 0)
		c.emitFieldExtras(f)
	}
}

func (c *semTokenCollector) emitFieldExtras(f *spec.FieldDecl) {
	if len(c.src) == 0 || !isValidSpan(f.Span) || !isValidSpan(f.NameSpan) {
		return
	}
	startOff := f.NameSpan.End.Offset
	endOff := f.Span.End.Offset
	if startOff >= 0 && endOff > startOff && endOff <= len(c.src) {
		pos := specPosToLSP(c.src, f.NameSpan.End)
		c.scanFieldSegmentTokens(c.src, startOff, endOff, pos.Line, pos.Character)
		return
	}
	c.emitFieldExtrasFallback(f)
}

func (c *semTokenCollector) emitFieldExtrasFallback(f *spec.FieldDecl) {
	if f.Span.Start.Line != f.Span.End.Line {
		return
	}
	lineBytes := lineSlice(c.src, f.Span.Start.Line)
	if len(lineBytes) == 0 {
		return
	}
	startByte := colToByteOffset(lineBytes, f.NameSpan.End.Column)
	endByte := len(lineBytes)
	if f.Span.End.Column > 0 {
		endByte = colToByteOffset(lineBytes, f.Span.End.Column)
	}
	if endByte <= startByte {
		return
	}
	startChar := utf16Len(string(lineBytes[:startByte]))
	c.scanFieldSegmentTokens(lineBytes, startByte, endByte, f.Span.Start.Line-1, startChar)
}

type fieldSegScanner struct {
	src     []byte
	off     int
	endOff  int
	curLine int
	curChar int
}

func (s *fieldSegScanner) advanceRune() (r rune, w int) {
	r, w = utf8.DecodeRune(s.src[s.off:])
	if w <= 0 {
		return 0, 0
	}
	s.off += w
	if r == '\n' {
		s.curLine++
		s.curChar = 0
	} else {
		s.curChar += max(utf16.RuneLen(r), 1)
	}
	return r, w
}

func (s *fieldSegScanner) skipLineComment() {
	for s.off < s.endOff {
		ch, cw := s.advanceRune()
		if cw == 0 || ch == '\n' {
			break
		}
	}
}

func (s *fieldSegScanner) skipBlockComment() {
	s.advanceRune() // '/'
	s.advanceRune() // '*'
	for s.off < s.endOff {
		if s.src[s.off] == '*' && s.off+1 < s.endOff && s.src[s.off+1] == '/' {
			s.advanceRune() // '*'
			s.advanceRune() // '/'
			return
		}
		if _, cw := s.advanceRune(); cw == 0 {
			return
		}
	}
}

func (s *fieldSegScanner) scanIdentRun() int {
	tokLen := 0
	for s.off < s.endOff {
		nr, nw := utf8.DecodeRune(s.src[s.off:])
		if nw <= 0 || !isSemIdentContinue(nr, s.src[s.off:s.endOff]) {
			break
		}
		s.advanceRune()
		tokLen += max(utf16.RuneLen(nr), 1)
	}
	return tokLen
}

func (c *semTokenCollector) scanFieldSegmentTokens(src []byte, startOff, endOff, line0, charUTF16 int) {
	sc := fieldSegScanner{
		src:     src,
		off:     startOff,
		endOff:  endOff,
		curLine: line0,
		curChar: charUTF16,
	}
	for sc.off < sc.endOff {
		r, w := utf8.DecodeRune(sc.src[sc.off:])
		if w <= 0 {
			break
		}
		switch {
		case r == '/' && sc.off+1 < sc.endOff && sc.src[sc.off+1] == '/':
			sc.skipLineComment()
		case r == '/' && sc.off+1 < sc.endOff && sc.src[sc.off+1] == '*':
			sc.skipBlockComment()
		case r == '@':
			tokLine, tokStart, attrStart := sc.curLine, sc.curChar, sc.off
			sc.advanceRune()
			tokLen := 1 + sc.scanIdentRun()
			attr := string(sc.src[attrStart:sc.off])
			if attr == "@encrypt" {
				c.appendToken(tokLine, tokStart, tokLen, semTokDecorator, semModModification)
				c.scanEncryptClauseTokens(&sc)
			} else if mods, ok := fieldAttrModifiers(attr); ok {
				c.appendToken(tokLine, tokStart, tokLen, semTokDecorator, mods)
			}
		case isSemIdentStart(r):
			tokLine, tokStart := sc.curLine, sc.curChar
			tokLen := sc.scanIdentRun()
			c.appendToken(tokLine, tokStart, tokLen, semTokType, 0)
		default:
			if _, cw := sc.advanceRune(); cw == 0 {
				return
			}
		}
	}
}

func (s *fieldSegScanner) skipHorizontalSpace() {
	for s.off < s.endOff && (s.src[s.off] == ' ' || s.src[s.off] == '\t') {
		s.advanceRune()
	}
}

func (c *semTokenCollector) scanEncryptClauseTokens(sc *fieldSegScanner) {
	sc.skipHorizontalSpace()
	if sc.off >= sc.endOff || sc.src[sc.off] != '(' {
		return
	}
	sc.advanceRune() // '('

	afterColon := false
	sawLifecycle := false
	for sc.off < sc.endOff {
		r, w := utf8.DecodeRune(sc.src[sc.off:])
		if w <= 0 {
			return
		}
		if r == ')' || r == '\n' {
			sc.advanceRune()
			return
		}
		if c.handleEncryptClauseToken(sc, r, &afterColon, &sawLifecycle) {
			return
		}
	}
}

func (c *semTokenCollector) handleEncryptClauseToken(
	sc *fieldSegScanner,
	r rune,
	afterColon, sawLifecycle *bool,
) (stop bool) {
	switch {
	case r == '/' && sc.off+1 < sc.endOff && sc.src[sc.off+1] == '/':
		sc.skipLineComment()
		return true
	case r == '/' && sc.off+1 < sc.endOff && sc.src[sc.off+1] == '*':
		sc.skipBlockComment()
	case r == ':':
		*afterColon = true
		sc.advanceRune()
	case r == ',':
		*afterColon = false
		sc.advanceRune()
	case isSemIdentStart(r):
		c.emitEncryptClauseIdent(sc, afterColon, sawLifecycle)
	default:
		if _, cw := sc.advanceRune(); cw == 0 {
			return true
		}
	}
	return false
}

func (c *semTokenCollector) emitEncryptClauseIdent(
	sc *fieldSegScanner,
	afterColon, sawLifecycle *bool,
) {
	tokLine, tokStart, idStart := sc.curLine, sc.curChar, sc.off
	tokLen := sc.scanIdentRun()
	ident := string(sc.src[idStart:sc.off])
	switch {
	case *afterColon:
		c.appendToken(tokLine, tokStart, tokLen, semTokProperty, 0)
		*afterColon = false
	case !*sawLifecycle && (ident == "erasable" || ident == "rotatable"):
		c.appendToken(tokLine, tokStart, tokLen, semTokEnumMember, 0)
		*sawLifecycle = true
	case ident == "by":
		c.appendToken(tokLine, tokStart, tokLen, semTokKeyword, 0)
	}
}

func isSemIdentStart(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
}

func isSemIdentContinue(r rune, rest []byte) bool {
	if r == '-' && len(rest) > 1 && rest[1] == '>' {
		return false
	}
	return isSemIdentStart(r) || (r >= '0' && r <= '9') || r == '-'
}

func fieldAttrModifiers(attr string) (uint32, bool) {
	switch attr {
	case "@optional", "@nullable":
		return 0, true
	default:
		return 0, false
	}
}

func colToByteOffset(lineBytes []byte, col1 int) int {
	if col1 <= 1 {
		return 0
	}
	off := 0
	for i := 1; i < col1 && off < len(lineBytes); i++ {
		_, w := utf8.DecodeRune(lineBytes[off:])
		if w <= 0 {
			break
		}
		off += w
	}
	return off
}

func (c *semTokenCollector) emitQualified(q *spec.QualifiedRef, tokType, mods uint32) {
	if q == nil || !isValidSpan(q.Span) || q.Span.Start.Line != q.Span.End.Line {
		return
	}
	r := SpanToRange(c.src, q.Span)
	if r.Start.Line != r.End.Line || r.End.Character <= r.Start.Character {
		return
	}
	ctxLen := utf16Len(q.Context)
	nameLen := utf16Len(q.Name)
	if ctxLen > 0 && nameLen > 0 && ctxLen+1+nameLen == r.End.Character-r.Start.Character {
		c.appendToken(r.Start.Line, r.Start.Character, ctxLen, semTokNamespace, 0)
		c.appendToken(r.Start.Line, r.Start.Character+ctxLen+1, nameLen, tokType, mods)
		return
	}
	c.emitRange(r, tokType, mods)
}

func (c *semTokenCollector) emitSpan(sp spec.Span, tokType, mods uint32) {
	if !isValidSpan(sp) || sp.Start.Line != sp.End.Line {
		return
	}
	c.emitRange(SpanToRange(c.src, sp), tokType, mods)
}

func (c *semTokenCollector) emitRange(r Range, tokType, mods uint32) {
	if r.End.Line != r.Start.Line {
		return
	}
	c.appendToken(r.Start.Line, r.Start.Character, r.End.Character-r.Start.Character, tokType, mods)
}

func (c *semTokenCollector) appendToken(line, startChar, length int, tokType, mods uint32) {
	l, okL := safeUint32(line)
	s, okS := safeUint32(startChar)
	n, okN := safeUint32(length)
	if !okL || !okS || !okN || n == 0 {
		return
	}
	c.tokens = append(c.tokens, semToken{
		line:      l,
		startChar: s,
		length:    n,
		tokType:   tokType,
		mods:      mods,
	})
}

func safeUint32(v int) (uint32, bool) {
	if v < 0 || v > math.MaxUint32 {
		return 0, false
	}
	return uint32(v), true
}

func (c *semTokenCollector) isEventFrozen(bc, name string) bool {
	if c.ws == nil {
		return false
	}
	mc := c.ws.Contexts[bc]
	if mc == nil {
		return false
	}
	bestVer := -1
	frozen := false
	for _, ev := range mc.Events {
		if ev.Name == name && ev.Version > bestVer {
			bestVer = ev.Version
			frozen = ev.Frozen
		}
	}
	return frozen
}

func (c *semTokenCollector) contractModifiers(id string) uint32 {
	if c.ws == nil {
		return 0
	}
	for _, mc := range c.ws.Contexts {
		for _, ct := range mc.Contracts {
			if ct.ID == id && ct.Deprecated {
				return semModDeprecated
			}
		}
	}
	return 0
}

func encodeSemanticTokens(tokens []semToken) []uint32 {
	if len(tokens) == 0 {
		return []uint32{}
	}
	sort.Slice(tokens, func(i, j int) bool {
		if tokens[i].line != tokens[j].line {
			return tokens[i].line < tokens[j].line
		}
		if tokens[i].startChar != tokens[j].startChar {
			return tokens[i].startChar < tokens[j].startChar
		}
		return tokens[i].length < tokens[j].length
	})

	data := make([]uint32, 0, len(tokens)*5)
	var prevLine, prevStart, prevEnd uint32
	hasPrev := false

	for _, tok := range tokens {
		if tok.length == 0 {
			continue
		}
		if hasPrev && tok.line == prevLine && tok.startChar < prevEnd {
			continue
		}
		var deltaLine, deltaStart uint32
		if !hasPrev {
			deltaLine = tok.line
			deltaStart = tok.startChar
		} else {
			deltaLine = tok.line - prevLine
			if deltaLine == 0 {
				deltaStart = tok.startChar - prevStart
			} else {
				deltaStart = tok.startChar
			}
		}
		data = append(data, deltaLine, deltaStart, tok.length, tok.tokType, tok.mods)
		prevLine = tok.line
		prevStart = tok.startChar
		prevEnd = tok.startChar + tok.length
		hasPrev = true
	}
	return data
}

func lineSlice(src []byte, line1 int) []byte {
	start := lineStartOffset(src, line1)
	if start >= len(src) {
		return nil
	}
	relEnd := bytes.IndexByte(src[start:], '\n')
	if relEnd < 0 {
		return src[start:]
	}
	return src[start : start+relEnd]
}

func utf16Len(s string) int {
	units := 0
	for _, r := range s {
		units += max(utf16.RuneLen(r), 1)
	}
	return units
}
