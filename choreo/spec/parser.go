package spec

import (
	"fmt"
	"strconv"
	"strings"

	"eventsalsa.dev/choreo"
)

const maxParseDiagnostics = 256

type parser struct {
	file   string
	tokens []token
	diags  []Diagnostic
	pos    int
}

func (p *parser) ensureProgress(prev int) {
	if p.pos <= prev && !p.atEnd() {
		p.advance()
	}
}

// ParseFile parses one .choreo source buffer with error recovery and returns the partial AST plus diagnostics.
func ParseFile(path string, src []byte) (*File, []Diagnostic) {
	tokens, comments, lexDiags := tokenize(path, src)
	p := &parser{
		file:   path,
		tokens: tokens,
		diags:  lexDiags,
	}
	f := &File{
		Path:     path,
		Comments: comments,
	}

	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.atEnd() {
			break
		}
		tok := p.peek()
		switch {
		case tok.kind == tokIdent && (tok.lexeme == "actor" || tok.lexeme == "external"):
			p.rejectTopLevelTriggerDecl(&tok)
		case tok.kind == tokIdent && tok.lexeme == "context":
			if ctxDecl := p.parseContext(); ctxDecl != nil {
				f.Contexts = append(f.Contexts, ctxDecl)
			}
		case tok.kind == tokIdent && tok.lexeme == "scenario":
			if scDecl := p.parseScenario(); scDecl != nil {
				f.Scenarios = append(f.Scenarios, scDecl)
			}
		default:
			p.errorAt(tok.span, "unexpected top-level token %q (expected context or scenario)", tok.lexeme)
			p.syncTopLevel()
		}
		p.ensureProgress(prev)
	}

	return f, p.diags
}

func (p *parser) atEnd() bool {
	return p.pos >= len(p.tokens) || p.tokens[p.pos].kind == tokEOF
}

func (p *parser) peek() token {
	if p.pos >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[p.pos]
}

func (p *parser) advance() token {
	tok := p.peek()
	if !p.atEnd() {
		p.pos++
	}
	return tok
}

func (p *parser) skipSemi() {
	for p.peek().kind == tokSemi {
		p.advance()
	}
}

func (p *parser) errorAt(sp Span, format string, args ...any) {
	if len(p.diags) >= maxParseDiagnostics {
		return
	}
	p.diags = append(p.diags, Diagnostic{
		Code:     "CHOREO001",
		Severity: SeverityError,
		Message:  fmt.Sprintf(format, args...),
		Span:     sp,
	})
}

func (p *parser) syncTopLevel() {
	for !p.atEnd() {
		tok := p.peek()
		if tok.kind == tokIdent && (tok.lexeme == "actor" || tok.lexeme == "external" || tok.lexeme == "context" || tok.lexeme == "scenario") {
			return
		}
		p.advance()
	}
}

func (p *parser) rejectTopLevelTriggerDecl(kwTok *token) {
	p.advance() // "actor" or "external"
	name := "<Name>"
	if p.peek().kind == tokIdent {
		nameTok := p.advance()
		name = nameTok.lexeme
	}
	if kwTok.lexeme == "actor" {
		p.errorAt(kwTok.span, "top-level actor declarations have been removed; declare 'actor %s { dispatches ... }' inside a context block", name)
	} else {
		p.errorAt(kwTok.span, "top-level external declarations have been removed; declare 'external %s' inside a context block", name)
	}
	if p.peek().kind == tokLBrace {
		p.skipBalancedBraces()
	}
}

func (p *parser) skipBalancedBraces() {
	if p.peek().kind != tokLBrace {
		return
	}
	depth := 0
	for !p.atEnd() {
		tok := p.advance()
		switch tok.kind {
		case tokLBrace:
			depth++
		case tokRBrace:
			depth--
			if depth == 0 {
				return
			}
		default:
		}
	}
}

func (p *parser) parseActor(ctxName string) *ActorDecl {
	startTok := p.advance() // "actor"
	nameTok, ok := p.expectIdent("actor name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	act := &ActorDecl{
		Context:  ctxName,
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
		Span:     Span{File: p.file, Start: startTok.span.Start, End: nameTok.span.End},
	}
	if p.peek().kind != tokLBrace {
		return act
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			act.Span.End = endTok.span.End
			return act
		}
		tok := p.peek()
		if tok.kind == tokIdent && tok.lexeme == "dispatches" {
			p.advance()
			refs := p.parseIdentList()
			act.Dispatches = append(act.Dispatches, refs...)
			if act.DispatchesSpan.Start.Line == 0 {
				act.DispatchesSpan = spanWithIdentList(p.file, tok.span, refs)
			}
			if p.peek().kind == tokIdent && p.peek().lexeme == "via" {
				viaTok := p.advance()
				p.errorAt(viaTok.span, "actor dispatches cannot declare 'via'; only external dispatches support inbound ACL labels")
				if p.peek().kind == tokString {
					p.advance()
				}
			}
		} else {
			p.errorAt(tok.span, "unexpected statement %q inside actor %q (expected dispatches)", tok.lexeme, act.Name)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated actor %q", act.Name)
	act.Span.End = p.peek().span.End
	return act
}

func (p *parser) parseExternal(ctxName string) *ExternalDecl {
	startTok := p.advance() // "external"
	nameTok, ok := p.expectIdent("external system name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	ext := &ExternalDecl{
		Context:  ctxName,
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
		Span:     Span{File: p.file, Start: startTok.span.Start, End: nameTok.span.End},
	}
	if p.peek().kind != tokLBrace {
		return ext
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			ext.Span.End = endTok.span.End
			return ext
		}
		tok := p.peek()
		if tok.kind == tokIdent && tok.lexeme == "dispatches" {
			p.advance()
			rules := p.parseExternalDispatchRules(&tok)
			ext.Dispatches = append(ext.Dispatches, rules...)
			if ext.DispatchesSpan.Start.Line == 0 && len(rules) > 0 {
				ext.DispatchesSpan = Span{
					File:  p.file,
					Start: tok.span.Start,
					End:   rules[len(rules)-1].Span.End,
				}
			}
		} else {
			p.errorAt(tok.span, "unexpected statement %q inside external %q (expected dispatches)", tok.lexeme, ext.Name)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated external %q", ext.Name)
	ext.Span.End = p.peek().span.End
	return ext
}

func (p *parser) parseOptionalExternalVia() (via string, end Position, hasVia, viaErr bool) {
	if p.peek().kind != tokIdent || p.peek().lexeme != "via" {
		return "", Position{}, false, false
	}
	p.advance()
	aclTok, ok := p.expectString("inbound ACL name")
	if !ok {
		return "", Position{}, true, true
	}
	if strings.TrimSpace(aclTok.literal) == "" {
		p.errorAt(aclTok.span, "inbound ACL name must not be empty")
		return "", aclTok.span.End, true, true
	}
	return aclTok.literal, aclTok.span.End, true, false
}

func (p *parser) parseExternalDispatchRules(dispTok *token) []ExternalDispatchRule {
	var batch []ExternalDispatchRule
	var hadViaErr []bool
	anyVia := false
	for {
		cmdTok, ok := p.expectIdent("command name")
		if !ok {
			break
		}
		rule := ExternalDispatchRule{
			Command: IdentRef{Name: cmdTok.lexeme, Span: cmdTok.span},
			Span:    cmdTok.span,
		}
		if len(batch) == 0 {
			rule.Span.Start = dispTok.span.Start
		}
		via, end, hasVia, viaErr := p.parseOptionalExternalVia()
		if hasVia {
			rule.ViaACL = via
			if end.Line != 0 {
				rule.Span.End = end
			}
			if !anyVia && len(batch) > 0 {
				for i := range batch {
					batch[i].ViaACL = via
					hadViaErr[i] = viaErr
				}
			}
			anyVia = true
		}
		batch = append(batch, rule)
		hadViaErr = append(hadViaErr, viaErr)
		if p.peek().kind != tokComma {
			break
		}
		p.advance()
	}
	for i := range batch {
		if !hadViaErr[i] && strings.TrimSpace(batch[i].ViaACL) == "" {
			p.errorAt(batch[i].Span, "external dispatches %q requires 'via \"<ACL Name>\"'", batch[i].Command.Name)
		}
	}
	return batch
}

func (p *parser) syncInBlock() {
	depth := 0
	for !p.atEnd() {
		tok := p.peek()
		switch tok.kind {
		case tokLBrace:
			depth++
			p.advance()
		case tokRBrace:
			if depth == 0 {
				return
			}
			depth--
			p.advance()
		case tokSemi:
			if depth == 0 {
				p.advance()
				return
			}
			p.advance()
		case tokIdent:
			if depth == 0 && isContextStmtKeyword(tok.lexeme) {
				return
			}
			p.advance()
		default:
			p.advance()
		}
	}
}

func isContextStmtKeyword(kw string) bool {
	switch kw {
	case "aggregate", "projection", "contract", "event", "command", "on", "policy", "actor", "external", "context", "scenario":
		return true
	default:
		return false
	}
}

func (p *parser) expectIdent(what string) (token, bool) {
	tok := p.peek()
	if tok.kind != tokIdent {
		p.errorAt(tok.span, "expected %s, got %q", what, tok.lexeme)
		return token{}, false
	}
	return p.advance(), true
}

func (p *parser) expectString(what string) (token, bool) {
	tok := p.peek()
	if tok.kind != tokString {
		p.errorAt(tok.span, "expected string %s, got %q", what, tok.lexeme)
		return token{}, false
	}
	return p.advance(), true
}

func (p *parser) expectKind(kind tokenKind, lex string) (token, bool) {
	tok := p.peek()
	if tok.kind != kind {
		p.errorAt(tok.span, "expected %q, got %q", lex, tok.lexeme)
		return token{}, false
	}
	return p.advance(), true
}

func (p *parser) expectKeyword(kw string) bool {
	tok := p.peek()
	if tok.kind != tokIdent || tok.lexeme != kw {
		p.errorAt(tok.span, "expected keyword %q, got %q", kw, tok.lexeme)
		return false
	}
	p.advance()
	return true
}

func (p *parser) parseContext() *ContextDecl {
	startTok := p.advance() // "context"
	nameTok, ok := p.expectIdent("context name")
	if !ok {
		p.syncTopLevel()
		return nil
	}
	if _, ok := p.expectKind(tokLBrace, "{"); !ok {
		p.syncTopLevel()
		return nil
	}

	ctx := &ContextDecl{
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
	}

	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		tok := p.peek()
		if tok.kind == tokRBrace {
			endTok := p.advance()
			ctx.Span = Span{File: p.file, Start: startTok.span.Start, End: endTok.span.End}
			return ctx
		}
		if tok.kind == tokIdent && (tok.lexeme == "context" || tok.lexeme == "scenario") {
			p.errorAt(tok.span, "unterminated context %q (missing '}')", ctx.Name)
			ctx.Span = Span{File: p.file, Start: startTok.span.Start, End: tok.span.Start}
			return ctx
		}
		if tok.kind != tokIdent {
			p.errorAt(tok.span, "unexpected token %q inside context %q", tok.lexeme, ctx.Name)
			p.advance()
			continue
		}
		p.parseContextMember(ctx)
		p.ensureProgress(prev)
	}

	p.errorAt(p.peek().span, "unterminated context %q (missing '}')", ctx.Name)
	ctx.Span = Span{File: p.file, Start: startTok.span.Start, End: p.peek().span.End}
	return ctx
}

func (p *parser) parseContextMember(ctx *ContextDecl) {
	switch p.peek().lexeme {
	case "aggregate":
		if agg := p.parseAggregate(ctx.Name); agg != nil {
			ctx.Aggregates = append(ctx.Aggregates, agg)
		}
	case "projection":
		if proj := p.parseProjection(ctx.Name); proj != nil {
			ctx.Projections = append(ctx.Projections, proj)
		}
	case "contract":
		if ct := p.parseContract(ctx.Name); ct != nil {
			ctx.Contracts = append(ctx.Contracts, ct)
		}
	case "event":
		if ev := p.parseEvent(ctx.Name); ev != nil {
			ctx.Events = append(ctx.Events, ev)
		}
	case "command":
		if cmd := p.parseCommand(ctx.Name); cmd != nil {
			ctx.Commands = append(ctx.Commands, cmd)
		}
	default:
		p.parseContextBehavioralMember(ctx)
	}
}

func (p *parser) parseContextBehavioralMember(ctx *ContextDecl) {
	switch p.peek().lexeme {
	case "actor":
		if act := p.parseActor(ctx.Name); act != nil {
			ctx.Actors = append(ctx.Actors, act)
		}
	case "external":
		if ext := p.parseExternal(ctx.Name); ext != nil {
			ctx.Externals = append(ctx.Externals, ext)
		}
	case "on":
		if rx := p.parseReaction(ctx.Name); rx != nil {
			ctx.Reactions = append(ctx.Reactions, rx)
		}
	case "policy":
		if pol := p.parsePolicy(ctx.Name); pol != nil {
			ctx.Policies = append(ctx.Policies, pol)
		}
	default:
		tok := p.peek()
		p.errorAt(tok.span, "unexpected statement %q inside context %q", tok.lexeme, ctx.Name)
		p.syncInBlock()
	}
}

func (p *parser) parseAggregate(ctxName string) *AggregateDecl {
	startTok := p.advance() // "aggregate"
	nameTok, ok := p.expectIdent("aggregate name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	agg := &AggregateDecl{
		Context:  ctxName,
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
		Span:     Span{File: p.file, Start: startTok.span.Start, End: nameTok.span.End},
	}
	if p.peek().kind != tokLBrace {
		return agg
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			agg.Span.End = endTok.span.End
			return agg
		}
		p.parseAggregateProperty(agg)
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated aggregate %q", agg.Name)
	return agg
}

func (p *parser) parseAggregateProperty(agg *AggregateDecl) {
	tok := p.peek()
	if tok.kind != tokIdent {
		p.errorAt(tok.span, "unexpected token %q in aggregate %q", tok.lexeme, agg.Name)
		p.advance()
		return
	}
	switch tok.lexeme {
	case "snapshot":
		p.advance()
		if p.peek().kind == tokIdent && p.peek().lexeme == "every" {
			p.advance()
		}
		if numTok, ok := p.expectKind(tokInt, "snapshot interval"); ok {
			n, err := strconv.Atoi(numTok.literal)
			if err != nil || n <= 0 {
				p.errorAt(numTok.span, "snapshot interval must be positive, got %q", numTok.literal)
			} else {
				agg.SnapshotEvery = n
				agg.SnapshotSpan = Span{File: p.file, Start: tok.span.Start, End: numTok.span.End}
			}
		}
	case "partition":
		p.advance()
		if partTok, ok := p.expectIdent("partition cadence"); ok {
			agg.Partition = partTok.lexeme
			agg.PartitionSpan = Span{File: p.file, Start: tok.span.Start, End: partTok.span.End}
		}
	case "crypto_shred":
		p.advance()
		end := tok.span.End
		if p.peek().kind == tokIdent {
			end = p.advance().span.End
		}
		p.errorAt(Span{File: p.file, Start: tok.span.Start, End: end},
			"crypto_shred has been removed from .choreo; annotate sensitive fields with @encrypt(erasable) or @encrypt(rotatable) instead")
	default:
		p.errorAt(tok.span, "unexpected aggregate property %q", tok.lexeme)
		p.advance()
	}
}

func (p *parser) parseProjection(ctxName string) *ProjectionDecl {
	startTok := p.advance() // "projection"
	nameTok, ok := p.expectIdent("projection name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	proj := &ProjectionDecl{
		Context:   ctxName,
		Name:      nameTok.lexeme,
		NameSpan:  nameTok.span,
		Table:     ctxName + "." + nameTok.lexeme,
		Delivery:  "inline",
		Operation: "upsert",
		Span:      Span{File: p.file, Start: startTok.span.Start, End: nameTok.span.End},
	}
	if p.peek().kind != tokLBrace {
		return proj
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			proj.Span.End = endTok.span.End
			return proj
		}
		p.parseProjectionProperty(proj)
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated projection %q", proj.Name)
	return proj
}

func (p *parser) parseProjectionProperty(proj *ProjectionDecl) {
	tok := p.peek()
	if tok.kind != tokIdent {
		p.errorAt(tok.span, "unexpected token %q in projection %q", tok.lexeme, proj.Name)
		p.advance()
		return
	}
	switch tok.lexeme {
	case "table":
		p.advance()
		if ref, ok := p.parseStringOrDotted("table name"); ok {
			proj.Table = ref.ID
			proj.ExplicitTable = true
			proj.TableSpan = Span{File: p.file, Start: tok.span.Start, End: ref.Span.End}
		}
	case "delivery":
		p.advance()
		if delTok, ok := p.expectIdent("delivery mode (inline or async)"); ok {
			if delTok.lexeme != "inline" && delTok.lexeme != "async" {
				p.errorAt(delTok.span, "delivery must be inline or async, got %q", delTok.lexeme)
			} else {
				proj.Delivery = delTok.lexeme
				proj.ExplicitDelivery = true
				proj.DeliverySpan = Span{File: p.file, Start: tok.span.Start, End: delTok.span.End}
			}
		}
	case "operation":
		p.advance()
		if opTok, ok := p.expectString("operation"); ok {
			proj.Operation = opTok.literal
			proj.ExplicitOperation = true
			proj.OperationSpan = Span{File: p.file, Start: tok.span.Start, End: opTok.span.End}
		}
	case "on":
		p.parseProjectionOn(proj)
	case "publishes", "triggers", "dispatches":
		p.recordProjectionSideEffect(proj, &tok, false)
	default:
		p.errorAt(tok.span, "unexpected projection property %q", tok.lexeme)
		p.advance()
	}
}

func (p *parser) recordProjectionSideEffect(proj *ProjectionDecl, tok *token, inOnBlock bool) {
	p.advance()
	switch tok.lexeme {
	case "publishes":
		if rule, ok := p.parsePublishRule(); ok {
			rule.Span.Start = tok.span.Start
			proj.SideEffects = append(proj.SideEffects, ProjectionSideEffect{
				Statement: "publishes",
				Publish:   rule,
				Span:      rule.Span,
				InOnBlock: inOnBlock,
			})
		}
	case "triggers", "dispatches":
		refs := p.parseIdentList()
		end := tok.span.End
		if len(refs) > 0 {
			end = refs[len(refs)-1].Span.End
		}
		proj.SideEffects = append(proj.SideEffects, ProjectionSideEffect{
			Targets:   refs,
			Statement: tok.lexeme,
			Span:      Span{File: p.file, Start: tok.span.Start, End: end},
			InOnBlock: inOnBlock,
		})
	}
}

func (p *parser) parseProjectionOn(proj *ProjectionDecl) {
	onTok := p.advance() // "on"
	if proj.OnSpan.Start.Line == 0 {
		proj.OnSpan = Span{File: p.file, Start: onTok.span.Start, End: onTok.span.End}
	}
	lastEnd := onTok.span.End
	for {
		if p.pos+1 < len(p.tokens) && p.tokens[p.pos].kind == tokIdent && p.tokens[p.pos+1].kind == tokDot {
			if q, ok := p.parseQualifiedRef("event name"); ok {
				lastEnd = q.Span.End
				if q.Context != proj.Context {
					proj.SideEffects = append(proj.SideEffects, ProjectionSideEffect{
						Statement: "on",
						CrossBC:   q.Context,
						Event:     q.Name,
						Span:      q.Span,
					})
				} else {
					proj.On = append(proj.On, IdentRef{Name: q.Name, Span: q.Span})
				}
			}
		} else {
			evTok, ok := p.expectIdent("event name")
			if !ok {
				break
			}
			lastEnd = evTok.span.End
			proj.On = append(proj.On, IdentRef{Name: evTok.lexeme, Span: evTok.span})
		}
		if p.peek().kind != tokComma {
			break
		}
		p.advance()
	}
	proj.OnSpan.End = lastEnd
	if p.peek().kind == tokLBrace {
		p.parseProjectionOnBlock(proj)
	}
}

func (p *parser) parseProjectionOnBlock(proj *ProjectionDecl) {
	lbrace := p.advance() // "{"
	if proj.OnBlockSpan.Start.Line == 0 {
		proj.OnBlockSpan.Start = lbrace.span.Start
	}
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			proj.OnBlockSpan.End = endTok.span.End
			return
		}
		tok := p.peek()
		switch {
		case tok.kind == tokIdent && (tok.lexeme == "publishes" || tok.lexeme == "triggers" || tok.lexeme == "dispatches"):
			p.recordProjectionSideEffect(proj, &tok, true)
		case tok.kind == tokIdent && tok.lexeme == "projects":
			p.errorAt(tok.span, "unexpected statement %q inside projection %q on block", tok.lexeme, proj.Name)
			p.advance()
			_ = p.parseIdentList()
		default:
			p.errorAt(tok.span, "unexpected statement %q inside projection %q", tok.lexeme, proj.Name)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated on block in projection %q", proj.Name)
	proj.OnBlockSpan.End = p.peek().span.End
}

func (p *parser) parseContract(ctxName string) *ContractDecl {
	startTok := p.advance() // "contract"
	ref, ok := p.parseContractRef()
	if !ok {
		p.syncInBlock()
		return nil
	}
	ct := &ContractDecl{
		Context:     ctxName,
		ID:          ref.ID,
		NameSpan:    ref.Span,
		DisplayName: defaultContractDisplayName(ref.ID),
		Span:        Span{File: p.file, Start: startTok.span.Start, End: ref.Span.End},
	}
	if p.peek().kind == tokIdent && p.peek().lexeme == "deprecated" {
		tok := p.advance()
		ct.Deprecated = true
		ct.Span.End = tok.span.End
	}
	if p.peek().kind != tokLBrace {
		return ct
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			ct.Span.End = endTok.span.End
			return ct
		}
		tok := p.peek()
		switch {
		case tok.kind == tokIdent && tok.lexeme == "name":
			p.advance()
			if nameTok, ok := p.expectString("contract display name"); ok {
				ct.DisplayName = nameTok.literal
				ct.DisplayNameSpan = Span{File: p.file, Start: tok.span.Start, End: nameTok.span.End}
			}
		case tok.kind == tokIdent && tok.lexeme == "deprecated":
			p.advance()
			ct.Deprecated = true
		case tok.kind == tokIdent && tok.lexeme == "fields":
			p.advance()
			fields, fieldsEnd := p.parseFieldsBlock()
			ct.Fields = append(ct.Fields, fields...)
			if ct.FieldsSpan.Start.Line == 0 {
				ct.FieldsSpan.Start = tok.span.Start
				ct.FieldsSpan.File = p.file
			}
			ct.FieldsSpan.End = fieldsEnd
		default:
			p.errorAt(tok.span, "unexpected contract property %q", tok.lexeme)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated contract %q", ct.ID)
	return ct
}

func (p *parser) parseEvent(ctxName string) *EventDecl {
	startTok := p.advance() // "event"
	nameTok, ok := p.expectIdent("event name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	ev := &EventDecl{
		Context:  ctxName,
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
		Version:  1,
		Span:     Span{File: p.file, Start: startTok.span.Start, End: nameTok.span.End},
	}

	p.parseEventModifiers(ev)
	if p.peek().kind != tokLBrace {
		return ev
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			ev.Span.End = endTok.span.End
			return ev
		}
		p.parseEventProperty(ev)
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated event %q", ev.Name)
	return ev
}

func (p *parser) parseEventProperty(ev *EventDecl) {
	tok := p.peek()
	switch {
	case tok.kind == tokIdent && tok.lexeme == "aggregate":
		p.advance()
		if aggTok, ok := p.expectIdent("aggregate name"); ok {
			ev.Aggregate = IdentRef{Name: aggTok.lexeme, Span: aggTok.span}
			ev.AggregateSpan = Span{File: p.file, Start: tok.span.Start, End: aggTok.span.End}
		}
	case tok.kind == tokIdent && tok.lexeme == "frozen":
		p.advance()
		ev.Frozen = true
	case tok.kind == tokIdent && tok.lexeme == "upcasts":
		p.advance()
		if ver, endPos, ok := p.parseVersion(); ok {
			ev.UpcastsVersion = ver
			ev.Span.End = endPos
		}
	case tok.kind == tokIdent && tok.lexeme == "fields":
		p.advance()
		fields, fieldsEnd := p.parseFieldsBlock()
		ev.Fields = append(ev.Fields, fields...)
		if ev.FieldsSpan.Start.Line == 0 {
			ev.FieldsSpan.Start = tok.span.Start
			ev.FieldsSpan.File = p.file
		}
		ev.FieldsSpan.End = fieldsEnd
	default:
		p.errorAt(tok.span, "unexpected event property %q", tok.lexeme)
		p.advance()
	}
}

func (p *parser) parseEventModifiers(ev *EventDecl) {
	for p.peek().kind == tokIdent {
		lex := p.peek().lexeme
		if ver, ok := parseVersionLexeme(lex); ok {
			tok := p.advance()
			ev.Version = ver
			ev.Span.End = tok.span.End
			continue
		}
		if lex == "frozen" {
			tok := p.advance()
			ev.Frozen = true
			ev.Span.End = tok.span.End
			continue
		}
		if lex == "upcasts" {
			p.advance()
			if ver, endPos, ok := p.parseVersion(); ok {
				ev.UpcastsVersion = ver
				ev.Span.End = endPos
			}
			continue
		}
		break
	}
}

func (p *parser) parseCommand(ctxName string) *CommandDecl {
	startTok := p.advance() // "command"
	nameTok, ok := p.expectIdent("command name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	cmd := &CommandDecl{
		Context:  ctxName,
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
		Span:     Span{File: p.file, Start: startTok.span.Start, End: nameTok.span.End},
	}
	for p.peek().kind == tokIdent {
		switch p.peek().lexeme {
		case "public", "by", "from":
			modTok := p.peek()
			p.rejectRemovedCommandModifier(&modTok)
			continue
		}
		break
	}
	if p.peek().kind != tokLBrace {
		return cmd
	}
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			cmd.Span.End = endTok.span.End
			return cmd
		}
		p.parseCommandProperty(cmd)
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated command %q", cmd.Name)
	return cmd
}

func (p *parser) parseCommandProperty(cmd *CommandDecl) {
	tok := p.peek()
	if tok.kind != tokIdent {
		p.errorAt(tok.span, "unexpected token %q in command %q", tok.lexeme, cmd.Name)
		p.advance()
		return
	}
	switch tok.lexeme {
	case "public", "by", "from":
		p.rejectRemovedCommandModifier(&tok)
	case "aggregate":
		p.advance()
		if aggTok, ok := p.expectIdent("aggregate name"); ok {
			cmd.Aggregate = IdentRef{Name: aggTok.lexeme, Span: aggTok.span}
			cmd.AggregateSpan = Span{File: p.file, Start: tok.span.Start, End: aggTok.span.End}
		}
	case "rejects":
		p.advance()
		cmd.Rejects = append(cmd.Rejects, p.parseStringList()...)
		if cmd.RejectsSpan.Start.Line == 0 {
			cmd.RejectsSpan = tok.span
		}
	case "emits":
		p.advance()
		refs := p.parseIdentList()
		cmd.Emits = append(cmd.Emits, refs...)
		if cmd.EmitsSpan.Start.Line == 0 {
			end := tok.span.End
			if len(refs) > 0 {
				end = refs[len(refs)-1].Span.End
			}
			cmd.EmitsSpan = Span{File: p.file, Start: tok.span.Start, End: end}
		}
	case "calls":
		p.advance()
		if rule, ok := p.parseCallRule("outbound ACL name"); ok {
			rule.Span.Start = tok.span.Start
			cmd.SideEffects = append(cmd.SideEffects, rule)
		}
	default:
		p.errorAt(tok.span, "unexpected command property %q", tok.lexeme)
		p.advance()
	}
}

func (p *parser) rejectRemovedCommandModifier(tok *token) {
	p.advance()
	switch tok.lexeme {
	case "public":
		p.errorAt(tok.span, "command modifier 'public' has been removed; declare 'actor' or 'external' with 'dispatches' inside the context block instead")
	case "by":
		p.errorAt(tok.span, "command modifier 'by' has been removed; declare 'actor <Name> { dispatches <Cmd> }' inside the context block instead")
		p.skipLegacyTargetList(false)
	case "from":
		p.errorAt(tok.span, "command modifier 'from' has been removed; declare 'external <Name> { dispatches <Cmd> via \"<ACL>\" }' inside the context block instead")
		p.skipLegacyTargetList(true)
	}
}

func (p *parser) skipLegacyTargetList(allowVia bool) {
	for p.peek().kind == tokIdent {
		lex := p.peek().lexeme
		if lex == "public" || lex == "by" || lex == "from" {
			break
		}
		p.advance()
		if allowVia && p.peek().kind == tokIdent && p.peek().lexeme == "via" {
			p.advance()
			if p.peek().kind == tokString {
				p.advance()
			}
		}
		if p.peek().kind != tokComma {
			break
		}
		p.advance()
	}
}

func (p *parser) parseViaACL(aclPrompt, missingMsg string, fallbackSpan Span) (string, Position, bool) {
	if p.peek().kind != tokIdent || p.peek().lexeme != "via" {
		p.errorAt(fallbackSpan, "%s", missingMsg)
		return "", fallbackSpan.End, false
	}
	p.advance()
	aclTok, ok := p.expectString(aclPrompt)
	if !ok {
		return "", fallbackSpan.End, false
	}
	if strings.TrimSpace(aclTok.literal) == "" {
		p.errorAt(aclTok.span, "%s must not be empty", aclPrompt)
		return "", aclTok.span.End, false
	}
	return aclTok.literal, aclTok.span.End, true
}

func (p *parser) parseCallRule(aclPrompt string) (CallRule, bool) {
	extTok, ok := p.expectIdent("external system name")
	if !ok {
		return CallRule{}, false
	}
	rule := CallRule{
		External: IdentRef{Name: extTok.lexeme, Span: extTok.span},
		Span:     extTok.span,
	}
	if via, end, ok := p.parseViaACL(aclPrompt, fmt.Sprintf("calls %q requires 'via \"<ACL Name>\"'", extTok.lexeme), extTok.span); ok {
		rule.ViaACL = via
		rule.Span.End = end
	}
	return rule, true
}

func (p *parser) parseReaction(ctxName string) *ReactionDecl {
	startTok := p.advance() // "on"
	evTok, ok := p.expectIdent("event name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	if _, ok := p.expectKind(tokLBrace, "{"); !ok {
		p.syncInBlock()
		return nil
	}
	rx := &ReactionDecl{
		Context: ctxName,
		Event:   IdentRef{Name: evTok.lexeme, Span: evTok.span},
	}
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			rx.Span = Span{File: p.file, Start: startTok.span.Start, End: endTok.span.End}
			return rx
		}
		tok := p.peek()
		switch {
		case tok.kind == tokIdent && tok.lexeme == "projects":
			p.advance()
			refs := p.parseIdentList()
			rx.Projects = append(rx.Projects, refs...)
			if rx.ProjectsSpan.Start.Line == 0 {
				rx.ProjectsSpan = spanWithIdentList(p.file, tok.span, refs)
			}
		case tok.kind == tokIdent && tok.lexeme == "publishes":
			p.advance()
			if rule, ok := p.parsePublishRule(); ok {
				rule.Span.Start = tok.span.Start
				rx.Publishes = append(rx.Publishes, rule)
			}
		case tok.kind == tokIdent && tok.lexeme == "triggers":
			p.advance()
			refs := p.parseIdentList()
			rx.Triggers = append(rx.Triggers, refs...)
			if rx.TriggersSpan.Start.Line == 0 {
				rx.TriggersSpan = spanWithIdentList(p.file, tok.span, refs)
			}
		default:
			p.errorAt(tok.span, "unexpected reaction statement %q", tok.lexeme)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated reaction on %q", rx.Event.Name)
	rx.Span = Span{File: p.file, Start: startTok.span.Start, End: p.peek().span.End}
	return rx
}

func (p *parser) parsePublishRule() (PublishRule, bool) {
	ref, ok := p.parseContractRef()
	if !ok {
		return PublishRule{}, false
	}
	rule := PublishRule{
		Contract: ref,
		Span:     ref.Span,
	}
	if via, end, ok := p.parseViaACL("outbound ACL name", fmt.Sprintf("publishes %q requires 'via \"<ACL Name>\"'", ref.ID), ref.Span); ok {
		rule.ViaACL = via
		rule.Span.End = end
	}
	if when, whenSpan, ok := p.parseWhenClause("publish", "publish guard condition"); ok {
		rule.When = when
		rule.WhenSpan = whenSpan
		if whenSpan.End.Line != 0 {
			rule.Span.End = whenSpan.End
		}
	}
	return rule, true
}

func (p *parser) parsePolicy(ctxName string) *PolicyDecl {
	startTok := p.advance() // "policy"
	nameTok, ok := p.expectIdent("policy name")
	if !ok {
		p.syncInBlock()
		return nil
	}
	if _, ok := p.expectKind(tokLBrace, "{"); !ok {
		p.syncInBlock()
		return nil
	}
	pol := &PolicyDecl{
		Context:  ctxName,
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
	}
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			pol.Span = Span{File: p.file, Start: startTok.span.Start, End: endTok.span.End}
			return pol
		}
		p.parsePolicyStatement(pol)
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated policy %q", pol.Name)
	pol.Span = Span{File: p.file, Start: startTok.span.Start, End: p.peek().span.End}
	return pol
}

func (p *parser) parsePolicyStatement(pol *PolicyDecl) {
	tok := p.peek()
	switch {
	case tok.kind == tokIdent && tok.lexeme == "dispatches":
		p.advance()
		refs := p.parseIdentList()
		pol.Dispatches = append(pol.Dispatches, refs...)
		if pol.DispatchesSpan.Start.Line == 0 {
			pol.DispatchesSpan = spanWithIdentList(p.file, tok.span, refs)
		}
	case tok.kind == tokIdent && tok.lexeme == "calls":
		p.advance()
		if cr, ok := p.parseCallRule("outbound ACL name"); ok {
			cr.Span.Start = tok.span.Start
			pol.Calls = append(pol.Calls, cr)
			if pol.CallsSpan.Start.Line == 0 {
				pol.CallsSpan = cr.Span
			}
		}
	case tok.kind == tokIdent && tok.lexeme == "on":
		onTok := p.advance()
		if p.peek().kind == tokIdent && p.peek().lexeme == "contract" {
			if cr, ok := p.parsePolicyContractRule(onTok.span.Start); ok {
				pol.ContractRules = append(pol.ContractRules, cr)
			}
		} else if er, ok := p.parsePolicyEventRule(onTok.span.Start); ok {
			pol.EventRules = append(pol.EventRules, er)
		}
	default:
		p.errorAt(tok.span, "unexpected statement %q inside policy %q", tok.lexeme, pol.Name)
		p.advance()
	}
}

func (p *parser) parsePolicyWhenClause() (string, Span, bool) {
	return p.parseWhenClause("policy", "policy guard condition")
}

func (p *parser) parseWhenClause(ownerLabel, condPrompt string) (string, Span, bool) {
	if p.peek().kind != tokIdent || p.peek().lexeme != "when" {
		return "", Span{}, true
	}
	whenTok := p.advance()
	strTok, ok := p.expectString(condPrompt)
	if !ok {
		return "", Span{}, false
	}
	guard := strings.TrimSpace(strTok.literal)
	if guard == "" {
		p.errorAt(strTok.span, "%s 'when' condition must not be empty", ownerLabel)
		return "", Span{}, false
	}
	return guard, Span{File: p.file, Start: whenTok.span.Start, End: strTok.span.End}, true
}

func (p *parser) parsePolicyEventRule(startPos Position) (PolicyEventRule, bool) {
	evTok, ok := p.expectIdent("event name")
	if !ok {
		p.syncInBlock()
		return PolicyEventRule{}, false
	}
	rule := PolicyEventRule{
		Event: IdentRef{Name: evTok.lexeme, Span: evTok.span},
	}
	when, whenSpan, ok := p.parsePolicyWhenClause()
	if !ok {
		p.syncInBlock()
		return PolicyEventRule{}, false
	}
	rule.When = when
	rule.WhenSpan = whenSpan
	span, ok := p.parsePolicyRuleStatements(
		"event subscription rule",
		&rule.Dispatches,
		&rule.DispatchesSpan,
		&rule.Calls,
		&rule.CallsSpan,
		startPos,
	)
	if !ok {
		return PolicyEventRule{}, false
	}
	rule.Span = span
	return rule, true
}

func (p *parser) parsePolicyContractRule(startPos Position) (PolicyContractRule, bool) {
	if !p.expectKeyword("contract") {
		p.syncInBlock()
		return PolicyContractRule{}, false
	}
	ref, ok := p.parseContractRef()
	if !ok {
		p.syncInBlock()
		return PolicyContractRule{}, false
	}
	rule := PolicyContractRule{
		Contract: ref,
	}
	if via, _, viaOK := p.parseViaACL("inbound ACL name", fmt.Sprintf("on contract %q requires 'via \"<ACL Name>\"'", ref.ID), ref.Span); viaOK {
		rule.ViaACL = via
	}
	when, whenSpan, ok := p.parsePolicyWhenClause()
	if !ok {
		p.syncInBlock()
		return PolicyContractRule{}, false
	}
	rule.When = when
	rule.WhenSpan = whenSpan
	span, ok := p.parsePolicyRuleStatements(
		"contract subscription rule",
		&rule.Dispatches,
		&rule.DispatchesSpan,
		&rule.Calls,
		&rule.CallsSpan,
		startPos,
	)
	if !ok {
		return PolicyContractRule{}, false
	}
	rule.Span = span
	return rule, true
}

func (p *parser) parsePolicyRuleStatements(
	kindDesc string,
	dispatches *[]IdentRef,
	dispatchesSpan *Span,
	calls *[]CallRule,
	callsSpan *Span,
	startPos Position,
) (Span, bool) {
	if _, ok := p.expectKind(tokLBrace, "{"); !ok {
		p.syncInBlock()
		return Span{}, false
	}
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			return Span{File: p.file, Start: startPos, End: endTok.span.End}, true
		}
		tok := p.peek()
		switch {
		case tok.kind == tokIdent && tok.lexeme == "dispatches":
			dispTok := p.advance()
			refs := p.parseIdentList()
			*dispatches = append(*dispatches, refs...)
			if dispatchesSpan.Start.Line == 0 {
				*dispatchesSpan = spanWithIdentList(p.file, dispTok.span, refs)
			}
		case tok.kind == tokIdent && tok.lexeme == "calls":
			callTok := p.advance()
			if cr, ok := p.parseCallRule("outbound ACL name"); ok {
				cr.Span.Start = callTok.span.Start
				*calls = append(*calls, cr)
				if callsSpan.Start.Line == 0 {
					*callsSpan = cr.Span
				}
			}
		default:
			p.errorAt(tok.span, "unexpected token %q in %s (expected dispatches or calls)", tok.lexeme, kindDesc)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated %s", kindDesc)
	return Span{File: p.file, Start: startPos, End: p.peek().span.End}, true
}

func (p *parser) parseScenario() *ScenarioDecl {
	startTok := p.advance() // "scenario"
	keyTok, ok := p.expectString("scenario flow key")
	if !ok {
		p.syncTopLevel()
		return nil
	}
	if _, ok := p.expectKind(tokLBrace, "{"); !ok {
		p.syncTopLevel()
		return nil
	}
	sc := &ScenarioDecl{
		FlowKey:  keyTok.literal,
		NameSpan: keyTok.span,
	}
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			sc.Span = Span{File: p.file, Start: startTok.span.Start, End: endTok.span.End}
			return sc
		}
		tok := p.peek()
		switch {
		case tok.kind == tokIdent && tok.lexeme == "step":
			if st := p.parseScenarioStep(); st != nil {
				sc.Steps = append(sc.Steps, st)
			}
		case tok.kind == tokIdent && tok.lexeme == "flow":
			p.errorAt(tok.span, "scenario 'flow' syntax has been removed; use 'step <context>.<Command> by <Actor>|from <External>' instead")
			p.skipRemovedFlowStmt(tok.span.Start.Line)
		default:
			p.errorAt(tok.span, "unexpected token %q inside scenario %q (expected step)", tok.lexeme, sc.FlowKey)
			p.advance()
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated scenario %q", sc.FlowKey)
	sc.Span = Span{File: p.file, Start: startTok.span.Start, End: p.peek().span.End}
	return sc
}

func (p *parser) parseScenarioStep() *ScenarioStep {
	startTok := p.advance() // "step"
	cmdRef, ok := p.parseQualifiedRef("scenario root command (<context>.<Command>)")
	if !ok {
		p.syncInBlock()
		return nil
	}
	st := &ScenarioStep{
		Context: cmdRef.Context,
		Command: cmdRef,
		Outcome: choreo.OutcomeSucceeded,
		Span:    Span{File: p.file, Start: startTok.span.Start, End: cmdRef.Span.End},
	}
	p.parseStepInitiator(st)
	if p.peek().kind == tokArrow {
		p.parseStepOutcome(st)
	}
	if p.peek().kind != tokLBrace {
		return st
	}
	st.HasBody = true
	p.advance() // "{"
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			st.Span.End = endTok.span.End
			return st
		}
		p.parseScenarioStepRule(st)
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated step block in scenario")
	return st
}

func (p *parser) parseStepInitiator(st *ScenarioStep) {
	hasBy, hasFrom := false, false
	for p.peek().kind == tokIdent && (p.peek().lexeme == "by" || p.peek().lexeme == "from") {
		kw := p.advance()
		if kw.lexeme == "by" {
			actorTok, ok := p.expectIdent("actor name after 'by'")
			if ok {
				if hasBy || hasFrom {
					p.errorAt(kw.span, "step %s.%s must declare exactly one initiator ('by <Actor>' or 'from <External>')", st.Context, st.Command.Name)
				} else {
					st.Actor = IdentRef{Name: actorTok.lexeme, Span: actorTok.span}
					st.InitiatorSpan = Span{File: p.file, Start: kw.span.Start, End: actorTok.span.End}
				}
				st.Span.End = actorTok.span.End
			}
			hasBy = true
			continue
		}
		extTok, ok := p.expectIdent("external system name after 'from'")
		if ok {
			if hasBy || hasFrom {
				p.errorAt(kw.span, "step %s.%s must declare exactly one initiator ('by <Actor>' or 'from <External>')", st.Context, st.Command.Name)
			} else {
				st.External = IdentRef{Name: extTok.lexeme, Span: extTok.span}
				st.InitiatorSpan = Span{File: p.file, Start: kw.span.Start, End: extTok.span.End}
			}
			st.Span.End = extTok.span.End
		}
		hasFrom = true
	}
	if !hasBy && !hasFrom {
		p.errorAt(st.Command.Span, "step %s.%s requires an initiator ('by <Actor>' or 'from <External>')", st.Context, st.Command.Name)
	}
}

func (p *parser) parseStepOutcome(st *ScenarioStep) {
	arrowTok := p.advance() // "->"
	kind, emits, endPos, ok := p.parseOutcomeExpr("step")
	if !ok {
		return
	}
	st.Span.End = endPos
	switch kind {
	case StepRuleRejected:
		st.Outcome = choreo.OutcomeRejected
		st.Noop = false
	case StepRuleNoop:
		st.Outcome = choreo.OutcomeSucceeded
		st.Noop = true
	case StepRuleEmits:
		st.Outcome = choreo.OutcomeSucceeded
		st.ExplicitEmits = true
		st.Emits = emits
		st.EmitsSpan = Span{File: p.file, Start: arrowTok.span.Start, End: endPos}
	case StepRuleWhen:
	}
}

func (p *parser) parseOutcomeExpr(ctxLabel string) (kind StepRuleKind, emits []IdentRef, endPos Position, ok bool) {
	firstTok, tokOK := p.expectIdent(ctxLabel + " outcome (rejected, noop, or event name)")
	if !tokOK {
		return 0, nil, Position{}, false
	}
	switch firstTok.lexeme {
	case string(choreo.OutcomeSucceeded):
		p.errorAt(firstTok.span, "'-> succeeded' has been removed; omit '->' for default success or specify emitted event(s)")
		return 0, nil, firstTok.span.End, false
	case string(choreo.OutcomeRejected):
		return StepRuleRejected, nil, firstTok.span.End, true
	case "noop":
		return StepRuleNoop, nil, firstTok.span.End, true
	}
	emits = append(emits, IdentRef{Name: firstTok.lexeme, Span: firstTok.span})
	endPos = firstTok.span.End
	for p.peek().kind == tokComma {
		p.advance()
		nextTok, nextOK := p.expectIdent("event name after ','")
		if !nextOK {
			break
		}
		if nextTok.lexeme == string(choreo.OutcomeRejected) || nextTok.lexeme == "noop" || nextTok.lexeme == string(choreo.OutcomeSucceeded) {
			p.errorAt(nextTok.span, "cannot combine %q with emitted events in %s outcome", nextTok.lexeme, ctxLabel)
			continue
		}
		emits = append(emits, IdentRef{Name: nextTok.lexeme, Span: nextTok.span})
		endPos = nextTok.span.End
	}
	return StepRuleEmits, emits, endPos, true
}

func (p *parser) parseScenarioStepRule(st *ScenarioStep) {
	tok := p.peek()
	if tok.kind == tokIdent && (tok.lexeme == "reaches" || tok.lexeme == "publishes" || tok.lexeme == "calls") {
		p.errorAt(tok.span, "scenario %q statement has been removed; use '<context>.<Target> -> ...' or '<context>.<Policy|Event> when \"...\"'", tok.lexeme)
		p.skipLine(tok.span.Start.Line)
		return
	}
	target, ok := p.parseQualifiedRef("step rule target (<context>.<Symbol>)")
	if !ok {
		p.skipLine(tok.span.Start.Line)
		return
	}
	rule := StepRule{
		Target:     target,
		TargetSpan: target.Span,
		Span:       target.Span,
	}
	next := p.peek()
	switch {
	case next.kind == tokArrow:
		p.advance()
		kind, emits, endPos, outOK := p.parseOutcomeExpr("step rule")
		if !outOK {
			p.skipLine(target.Span.Start.Line)
			return
		}
		rule.Kind = kind
		rule.Emits = emits
		rule.Span.End = endPos
		st.Rules = append(st.Rules, rule)
	case next.kind == tokIdent && next.lexeme == "when":
		whenTok := p.advance()
		strTok, strOK := p.expectString("guard condition")
		if !strOK {
			return
		}
		guard := strings.TrimSpace(strTok.literal)
		if guard == "" {
			p.errorAt(strTok.span, "step rule 'when' condition must not be empty")
			return
		}
		rule.Kind = StepRuleWhen
		rule.When = guard
		rule.WhenSpan = Span{File: p.file, Start: whenTok.span.Start, End: strTok.span.End}
		rule.Span.End = strTok.span.End
		st.Rules = append(st.Rules, rule)
	default:
		p.errorAt(next.span, "expected '->' or 'when' after %s.%s in step rule, got %q", target.Context, target.Name, next.lexeme)
		p.skipLine(target.Span.Start.Line)
	}
}

func (p *parser) skipLine(line int) {
	for !p.atEnd() {
		tok := p.peek()
		if tok.kind == tokRBrace || tok.kind == tokSemi || tok.span.Start.Line > line {
			return
		}
		p.advance()
	}
}

func (p *parser) skipRemovedFlowStmt(line int) {
	for !p.atEnd() {
		tok := p.peek()
		if tok.kind == tokLBrace && tok.span.Start.Line == line {
			p.skipBalancedBraces()
			return
		}
		if tok.kind == tokRBrace || tok.kind == tokSemi || tok.span.Start.Line > line {
			return
		}
		p.advance()
	}
}

func (p *parser) parseFieldsBlock() ([]FieldDecl, Position) {
	if _, ok := p.expectKind(tokLBrace, "{"); !ok {
		return nil, Position{}
	}
	var fields []FieldDecl
	for !p.atEnd() {
		prev := p.pos
		p.skipSemi()
		if p.peek().kind == tokRBrace {
			endTok := p.advance()
			return fields, endTok.span.End
		}
		if fd, ok := p.parseFieldDecl(); ok {
			fields = append(fields, fd)
		}
		p.ensureProgress(prev)
	}
	p.errorAt(p.peek().span, "unterminated fields block")
	return fields, p.peek().span.End
}

func spanWithIdentList(file string, kwSpan Span, refs []IdentRef) Span {
	end := kwSpan.End
	if len(refs) > 0 {
		end = refs[len(refs)-1].Span.End
	}
	return Span{File: file, Start: kwSpan.Start, End: end}
}

func (p *parser) parseFieldDecl() (FieldDecl, bool) {
	nameTok, ok := p.expectIdent("field name")
	if !ok {
		p.skipToNextField(p.peek().span.Start.Line)
		return FieldDecl{}, false
	}
	colTok, colOK := p.expectKind(tokColon, ":")
	if !colOK {
		p.skipToNextField(nameTok.span.End.Line)
		return FieldDecl{}, false
	}
	typeStr, typeSpan, typeOK := p.parseFieldType(colTok.span.End.Line)
	if !typeOK {
		p.skipToNextField(colTok.span.End.Line)
		return FieldDecl{}, false
	}
	fd := FieldDecl{
		Name:     nameTok.lexeme,
		NameSpan: nameTok.span,
		Type:     typeStr,
		Span:     Span{File: p.file, Start: nameTok.span.Start, End: typeSpan.End},
	}
	if p.parseFieldAttributes(&fd) {
		p.checkTrailingFieldTokens(&fd)
	} else {
		p.skipToNextField(fd.Span.End.Line)
	}
	return fd, true
}

func (p *parser) parseFieldType(fieldLine int) (string, Span, bool) {
	typ, sp, ok := p.parsePrimaryFieldType(fieldLine)
	if !ok {
		return "", Span{}, false
	}
	if p.peek().kind == tokQuestion && p.peek().span.Start.Line == sp.End.Line {
		qTok := p.advance()
		typ += "?"
		sp.End = qTok.span.End
	}
	return typ, sp, true
}

func (p *parser) parsePrimaryFieldType(fieldLine int) (string, Span, bool) {
	if p.looksLikeNewField(fieldLine) {
		tok := p.peek()
		p.errorAt(tok.span, "expected field type, got %q", tok.lexeme)
		return "", Span{}, false
	}
	tok := p.peek()
	switch tok.kind {
	case tokLBracket:
		return p.parseSliceFieldType()
	case tokIdent:
		if isGenericTypeWrapper(tok.lexeme) {
			return p.parseGenericFieldType()
		}
		p.advance()
		return tok.lexeme, tok.span, true
	case tokIllegal:
		p.advance()
		return "", Span{}, false
	default:
		p.errorAt(tok.span, "expected field type, got %q", tok.lexeme)
		return "", Span{}, false
	}
}

func (p *parser) parseSliceFieldType() (string, Span, bool) {
	openTok := p.advance() // "["
	closeTok, ok := p.expectKind(tokRBracket, "]")
	if !ok {
		return "", Span{}, false
	}
	elem, elemSpan, ok := p.parsePrimaryFieldType(closeTok.span.End.Line)
	if !ok {
		return "", Span{}, false
	}
	return "[]" + elem, Span{File: p.file, Start: openTok.span.Start, End: elemSpan.End}, true
}

func (p *parser) parseGenericFieldType() (string, Span, bool) {
	wrapTok := p.advance() // "list", "array", or "optional"
	if p.peek().kind != tokLAngle {
		p.errorAt(p.peek().span, "expected \"<\" after %s type wrapper, got %q", wrapTok.lexeme, p.peek().lexeme)
		return "", Span{}, false
	}
	openAngle := p.advance() // "<"
	inner, _, ok := p.parseFieldType(openAngle.span.End.Line)
	if !ok {
		return "", Span{}, false
	}
	if p.looksLikeNewField(openAngle.span.End.Line) {
		tok := p.peek()
		p.errorAt(tok.span, "expected \">\" to close %s type, got %q", wrapTok.lexeme, tok.lexeme)
		return "", Span{}, false
	}
	closeTok, ok := p.expectKind(tokRAngle, ">")
	if !ok {
		return "", Span{}, false
	}
	return wrapTok.lexeme + "<" + inner + ">", Span{File: p.file, Start: wrapTok.span.Start, End: closeTok.span.End}, true
}

func isGenericTypeWrapper(name string) bool {
	return name == "list" || name == "array" || name == "optional"
}

func (p *parser) parseFieldAttributes(fd *FieldDecl) bool {
	for p.peek().kind == tokAt {
		if p.peek().span.Start.Line != fd.Span.End.Line {
			return true
		}
		atTok := p.advance()
		attrTok, ok := p.expectIdent("field attribute (@encrypt, @optional, or @nullable)")
		if !ok {
			return false
		}
		fd.Span.End = attrTok.span.End
		switch attrTok.lexeme {
		case "pii", "blind_index":
			p.errorAt(Span{File: p.file, Start: atTok.span.Start, End: attrTok.span.End},
				"@%s has been removed from .choreo; use @encrypt(erasable) or @encrypt(rotatable) instead", attrTok.lexeme)
		case "encrypt":
			if !p.parseEncryptAttribute(fd, &atTok, &attrTok) {
				return false
			}
		case "optional":
			fd.Optional = true
		case "nullable":
			fd.Nullable = true
		default:
			p.errorAt(attrTok.span, "unknown field attribute @%s", attrTok.lexeme)
		}
	}
	return true
}

func (p *parser) parseEncryptAttribute(fd *FieldDecl, atTok, attrTok *token) bool {
	next := p.peek()
	if next.kind != tokLParen || next.span.Start.Line != attrTok.span.End.Line {
		p.errorAt(Span{File: p.file, Start: atTok.span.Start, End: attrTok.span.End},
			"@encrypt requires an explicit lifecycle (@encrypt(erasable) or @encrypt(rotatable))")
		return next.kind == tokAt || next.kind == tokSemi || next.kind == tokRBrace ||
			next.kind == tokEOF || next.span.Start.Line != attrTok.span.End.Line
	}

	lparen := p.advance() // "("
	enc, endPos, ok := p.parseEncryptClause(atTok, &lparen)
	fd.Span.End = endPos
	if ok {
		if fd.Encrypt != nil {
			p.errorAt(enc.Span, "duplicate @encrypt attribute on field %q", fd.Name)
		} else {
			fd.Encrypt = enc
		}
	}
	return true
}

func (p *parser) parseEncryptClause(atTok, lparen *token) (*EncryptSpec, Position, bool) {
	attrLine := lparen.span.Start.Line
	if p.peek().kind == tokRParen && p.peek().span.Start.Line == attrLine {
		rp := p.advance()
		p.errorAt(Span{File: p.file, Start: atTok.span.Start, End: rp.span.End},
			"@encrypt requires an explicit lifecycle (@encrypt(erasable) or @encrypt(rotatable))")
		return nil, rp.span.End, false
	}
	if !p.peekSameLine(attrLine) {
		p.errorAt(Span{File: p.file, Start: atTok.span.Start, End: lparen.span.End},
			"unterminated @encrypt attribute (expected erasable or rotatable)")
		return nil, lparen.span.End, false
	}
	if p.peek().kind != tokIdent {
		bad := p.peek()
		p.errorAt(bad.span, "expected @encrypt lifecycle (erasable or rotatable), got %q", bad.lexeme)
		end := p.skipToRParenOnLine(attrLine, bad.span.End)
		return nil, end, false
	}

	lcTok := p.advance()
	var lifecycle EncryptLifecycle
	switch lcTok.lexeme {
	case string(EncryptErasable):
		lifecycle = EncryptErasable
	case string(EncryptRotatable):
		lifecycle = EncryptRotatable
	default:
		p.errorAt(lcTok.span, "unknown @encrypt lifecycle %q (expected erasable or rotatable)", lcTok.lexeme)
		end := p.skipToRParenOnLine(attrLine, lcTok.span.End)
		return nil, end, false
	}

	if p.peek().kind == tokRParen && p.peek().span.Start.Line == attrLine {
		rp := p.advance()
		return &EncryptSpec{
			Lifecycle:     lifecycle,
			Span:          Span{File: p.file, Start: atTok.span.Start, End: rp.span.End},
			LifecycleSpan: lcTok.span,
		}, rp.span.End, true
	}
	if p.peek().kind != tokComma || p.peek().span.Start.Line != attrLine {
		if !p.peekSameLine(attrLine) {
			p.errorAt(Span{File: p.file, Start: atTok.span.Start, End: lcTok.span.End},
				"unterminated @encrypt attribute (missing ')')")
			return nil, lcTok.span.End, false
		}
		bad := p.peek()
		p.errorAt(bad.span, "expected ',' or ')' in @encrypt attribute, got %q", bad.lexeme)
		end := p.skipToRParenOnLine(attrLine, lcTok.span.End)
		return nil, end, false
	}

	commaTok := p.advance() // ","
	byFieldTok, endPos, ok := p.parseEncryptByClause(attrLine, &commaTok)
	if !ok {
		return nil, endPos, false
	}
	return &EncryptSpec{
		Lifecycle:     lifecycle,
		ByField:       byFieldTok.lexeme,
		Span:          Span{File: p.file, Start: atTok.span.Start, End: endPos},
		LifecycleSpan: lcTok.span,
		ByFieldSpan:   byFieldTok.span,
	}, endPos, true
}

func (p *parser) parseEncryptByClause(attrLine int, commaTok *token) (token, Position, bool) {
	if !p.peekSameLine(attrLine) {
		p.errorAt(commaTok.span, "unterminated @encrypt attribute after ',' (expected 'by: <field>')")
		return token{}, commaTok.span.End, false
	}
	if p.peek().kind == tokRParen {
		rp := p.advance()
		p.errorAt(commaTok.span, "expected 'by: <field>' after ',' in @encrypt")
		return token{}, rp.span.End, false
	}
	byTok := p.peek()
	if byTok.kind != tokIdent || byTok.lexeme != "by" {
		p.errorAt(byTok.span, "expected 'by: <field>' in @encrypt, got %q", byTok.lexeme)
		end := p.skipToRParenOnLine(attrLine, byTok.span.End)
		return token{}, end, false
	}
	p.advance()

	if !p.peekSameLine(attrLine) {
		p.errorAt(byTok.span, "expected ':' after 'by' in @encrypt")
		return token{}, byTok.span.End, false
	}
	if p.peek().kind != tokColon {
		bad := p.peek()
		p.errorAt(bad.span, "expected ':' after 'by' in @encrypt, got %q", bad.lexeme)
		end := p.skipToRParenOnLine(attrLine, byTok.span.End)
		return token{}, end, false
	}
	colTok := p.advance()

	if !p.peekSameLine(attrLine) {
		p.errorAt(colTok.span, "expected field name after 'by:' in @encrypt")
		return token{}, colTok.span.End, false
	}
	if p.peek().kind != tokIdent {
		bad := p.peek()
		p.errorAt(bad.span, "expected field name after 'by:' in @encrypt, got %q", bad.lexeme)
		end := p.skipToRParenOnLine(attrLine, colTok.span.End)
		return token{}, end, false
	}
	fieldTok := p.advance()

	if !p.peekSameLine(attrLine) {
		p.errorAt(fieldTok.span, "unterminated @encrypt attribute (missing ')')")
		return token{}, fieldTok.span.End, false
	}
	if p.peek().kind != tokRParen {
		bad := p.peek()
		p.errorAt(bad.span, "expected ')' after @encrypt(by: %s), got %q", fieldTok.lexeme, bad.lexeme)
		end := p.skipToRParenOnLine(attrLine, fieldTok.span.End)
		return token{}, end, false
	}
	rp := p.advance()
	return fieldTok, rp.span.End, true
}

func (p *parser) peekSameLine(line int) bool {
	tok := p.peek()
	return tok.kind != tokEOF && tok.kind != tokRBrace && tok.kind != tokSemi && tok.span.Start.Line == line
}

func (p *parser) skipToRParenOnLine(line int, fallbackEnd Position) Position {
	end := fallbackEnd
	for p.peekSameLine(line) {
		tok := p.advance()
		end = tok.span.End
		if tok.kind == tokRParen {
			return end
		}
	}
	return end
}

func (p *parser) checkTrailingFieldTokens(fd *FieldDecl) {
	fieldLine := fd.Span.End.Line
	hasUnexpected := false
	for !p.atEnd() {
		tok := p.peek()
		if tok.kind == tokRBrace || tok.kind == tokSemi || tok.span.Start.Line > fieldLine {
			return
		}
		if !hasUnexpected {
			hasUnexpected = true
			if tok.kind != tokIllegal {
				p.errorAt(tok.span, "unexpected trailing token %q in field %q", tok.lexeme, fd.Name)
			}
		}
		p.advance()
	}
}

func (p *parser) looksLikeNewField(curLine int) bool {
	tok := p.peek()
	if tok.span.Start.Line <= curLine {
		return false
	}
	if tok.kind == tokRBrace || tok.kind == tokEOF {
		return true
	}
	return tok.kind == tokIdent && p.pos+1 < len(p.tokens) && p.tokens[p.pos+1].kind == tokColon
}

func (p *parser) skipToNextField(line int) {
	for !p.atEnd() {
		tok := p.peek()
		if tok.kind == tokRBrace || tok.kind == tokSemi || tok.span.Start.Line > line {
			return
		}
		p.advance()
	}
}

func (p *parser) parseStringOrDotted(what string) (ContractRef, bool) {
	if p.peek().kind == tokString {
		tok := p.advance()
		return ContractRef{ID: tok.literal, Span: tok.span}, true
	}
	return p.parseDottedIdent(what)
}

func (p *parser) parseContractRef() (ContractRef, bool) {
	return p.parseStringOrDotted("contract identifier")
}

func (p *parser) parseDottedIdent(what string) (ContractRef, bool) {
	first, ok := p.expectIdent(what)
	if !ok {
		return ContractRef{}, false
	}
	parts := []string{first.lexeme}
	end := first.span.End
	for p.peek().kind == tokDot {
		p.advance()
		seg, ok := p.expectIdent("identifier segment after '.'")
		if !ok {
			break
		}
		parts = append(parts, seg.lexeme)
		end = seg.span.End
	}
	return ContractRef{
		ID:   strings.Join(parts, "."),
		Span: Span{File: p.file, Start: first.span.Start, End: end},
	}, true
}

func (p *parser) parseQualifiedRef(what string) (QualifiedRef, bool) {
	ctxTok, ok := p.expectIdent(what)
	if !ok {
		return QualifiedRef{}, false
	}
	if _, dotOK := p.expectKind(tokDot, "."); !dotOK {
		return QualifiedRef{}, false
	}
	nameTok, ok := p.expectIdent("symbol name after '.'")
	if !ok {
		return QualifiedRef{}, false
	}
	return QualifiedRef{
		Context: ctxTok.lexeme,
		Name:    nameTok.lexeme,
		Span:    Span{File: p.file, Start: ctxTok.span.Start, End: nameTok.span.End},
	}, true
}

func (p *parser) parseIdentList() []IdentRef {
	var out []IdentRef
	first, ok := p.expectIdent("identifier")
	if !ok {
		return out
	}
	out = append(out, IdentRef{Name: first.lexeme, Span: first.span})
	for p.peek().kind == tokComma {
		p.advance()
		next, ok := p.expectIdent("identifier after ','")
		if !ok {
			break
		}
		out = append(out, IdentRef{Name: next.lexeme, Span: next.span})
	}
	return out
}

func (p *parser) parseStringList() []string {
	var out []string
	first, ok := p.expectString("reason")
	if !ok {
		return out
	}
	out = append(out, first.literal)
	for p.peek().kind == tokComma {
		p.advance()
		next, ok := p.expectString("reason after ','")
		if !ok {
			break
		}
		out = append(out, next.literal)
	}
	return out
}

func (p *parser) parseVersion() (int, Position, bool) {
	tok := p.peek()
	if tok.kind == tokIdent {
		if ver, ok := parseVersionLexeme(tok.lexeme); ok {
			p.advance()
			return ver, tok.span.End, true
		}
	}
	if tok.kind == tokInt {
		p.advance()
		ver, err := strconv.Atoi(tok.literal)
		if err == nil && ver > 0 {
			return ver, tok.span.End, true
		}
	}
	p.errorAt(tok.span, "expected version (e.g. v1), got %q", tok.lexeme)
	return 0, Position{}, false
}

func parseVersionLexeme(lex string) (int, bool) {
	if len(lex) < 2 || lex[0] != 'v' {
		return 0, false
	}
	n, err := strconv.Atoi(lex[1:])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func defaultContractDisplayName(contractID string) string {
	parts := strings.Split(contractID, ".")
	if len(parts) == 0 {
		return contractID
	}
	if len(parts) >= 2 && strings.HasPrefix(parts[len(parts)-1], "v") {
		base := toPascal(parts[len(parts)-2])
		return base + " " + parts[len(parts)-1]
	}
	return toPascal(parts[len(parts)-1])
}

func toPascal(snake string) string {
	segments := strings.Split(snake, "_")
	var sb strings.Builder
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		sb.WriteString(strings.ToUpper(seg[:1]))
		if len(seg) > 1 {
			sb.WriteString(seg[1:])
		}
	}
	if sb.Len() == 0 {
		return snake
	}
	return sb.String()
}
