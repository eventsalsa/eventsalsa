package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf16"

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

	for _, act := range f.Actors {
		collector.emitSpan(act.NameSpan, semTokType, semModDeclaration)
	}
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
	c.collectContextReactors(ctx)
	c.collectContextPolicies(ctx)
}

func (c *semTokenCollector) collectContextEntities(ctx *spec.ContextDecl) {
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
		for _, act := range cmd.Actors {
			c.emitSpan(act.Span, semTokType, 0)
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

func (c *semTokenCollector) collectContextReactors(ctx *spec.ContextDecl) {
	for _, r := range ctx.Reactors {
		c.emitSpan(r.NameSpan, semTokType, semModDeclaration)
		for ri := range r.Rules {
			rule := &r.Rules[ri]
			evMods := uint32(0)
			if c.isEventFrozen(ctx.Name, rule.Event.Name) {
				evMods |= semModReadonly
			}
			c.emitSpan(rule.Event.Span, semTokEvent, evMods)
			for _, pr := range rule.Projects {
				c.emitSpan(pr.Span, semTokStruct, 0)
			}
			for pi := range rule.Publishes {
				pub := &rule.Publishes[pi]
				c.emitSpan(pub.Contract.Span, semTokInterface, c.contractModifiers(pub.Contract.ID))
			}
			for _, trig := range rule.Triggers {
				c.emitSpan(trig.Span, semTokType, 0)
			}
			for _, d := range rule.Dispatches {
				c.emitSpan(d.Span, semTokFunction, 0)
			}
		}
	}
}

func (c *semTokenCollector) collectContextPolicies(ctx *spec.ContextDecl) {
	for _, pol := range ctx.Policies {
		c.emitSpan(pol.NameSpan, semTokType, semModDeclaration)
		for _, d := range pol.Dispatches {
			c.emitSpan(d.Span, semTokFunction, 0)
		}
		for i := range pol.ContractRules {
			cr := &pol.ContractRules[i]
			c.emitSpan(cr.Contract.Span, semTokInterface, c.contractModifiers(cr.Contract.ID))
			for _, d := range cr.Dispatches {
				c.emitSpan(d.Span, semTokFunction, 0)
			}
		}
	}
}

func (c *semTokenCollector) collectScenario(sc *spec.ScenarioDecl) {
	if sc == nil {
		return
	}
	for _, fl := range sc.Flows {
		c.emitQualified(&fl.Command, semTokFunction, 0)
		c.emitSpan(fl.Actor.Span, semTokType, 0)
		for i := range fl.Reaches {
			ev := &fl.Reaches[i]
			mods := uint32(0)
			if c.isEventFrozen(ev.Context, ev.Name) {
				mods |= semModReadonly
			}
			c.emitQualified(ev, semTokEvent, mods)
		}
		for _, pub := range fl.Publishes {
			c.emitSpan(pub.Span, semTokInterface, c.contractModifiers(pub.ID))
		}
	}
}

func (c *semTokenCollector) collectFields(fields []spec.FieldDecl) {
	for i := range fields {
		f := &fields[i]
		nameMods := uint32(0)
		if f.PII || f.BlindIndex {
			nameMods |= semModModification
		}
		c.emitSpan(f.NameSpan, semTokProperty, nameMods)
		c.emitFieldExtras(f)
	}
}

func (c *semTokenCollector) emitFieldExtras(f *spec.FieldDecl) {
	if len(c.src) == 0 || !isValidSpan(f.Span) || f.Span.Start.Line != f.Span.End.Line {
		return
	}
	r := SpanToRange(c.src, f.Span)
	if r.Start.Line != r.End.Line {
		return
	}
	lineBytes := lineSlice(c.src, f.Span.Start.Line)
	if len(lineBytes) == 0 {
		return
	}
	lineStr := string(lineBytes)
	searchFrom := 0
	if colonIdx := strings.IndexByte(lineStr, ':'); colonIdx >= 0 {
		searchFrom = colonIdx + 1
	}
	if f.Type != "" {
		if rel := strings.Index(lineStr[searchFrom:], f.Type); rel >= 0 {
			c.emitLineSliceToken(f.Span.Start.Line, searchFrom+rel, len(f.Type), lineBytes, semTokType, 0)
		}
	}
	for _, attr := range []string{"@pii", "@blind_index"} {
		if rel := strings.Index(lineStr[searchFrom:], attr); rel >= 0 {
			c.emitLineSliceToken(f.Span.Start.Line, searchFrom+rel, len(attr), lineBytes, semTokDecorator, semModModification)
		}
	}
}

func (c *semTokenCollector) emitLineSliceToken(
	line1 int,
	byteStart int,
	byteLen int,
	lineBytes []byte,
	tokType uint32,
	mods uint32,
) {
	if line1 <= 0 || byteStart < 0 || byteLen <= 0 || byteStart+byteLen > len(lineBytes) {
		return
	}
	prefix := string(lineBytes[:byteStart])
	seg := string(lineBytes[byteStart : byteStart+byteLen])
	c.appendToken(line1-1, utf16Len(prefix), utf16Len(seg), tokType, mods)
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
