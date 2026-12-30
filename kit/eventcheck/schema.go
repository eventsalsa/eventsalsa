package eventcheck

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type wireKind int

const (
	wireScalar wireKind = iota
	wireStruct
	wireSlice
	wireArray
	wireMap
	wirePointer
	wireCycle
)

type wireSchema struct {
	elem        *wireSchema
	keySchema   *wireSchema
	scalarType  string
	displayType string
	typeKey     string
	arrayLen    string
	keyType     string
	declFile    string
	fields      []FieldInfo
	marshalers  marshalerInfo
	kind        wireKind
	declLine    int
	isByteSlice bool
}

func (s *wireSchema) underlyingString() string {
	if s == nil {
		return ""
	}
	switch s.kind {
	case wireScalar:
		return s.scalarType
	case wireStruct:
		if s.typeKey != "" {
			return s.typeKey
		}
		return "struct{}"
	case wirePointer:
		return "*" + s.elem.underlyingString()
	case wireSlice:
		if s.isByteSlice {
			return "[]uint8"
		}
		return "[]" + s.elem.underlyingString()
	case wireArray:
		return "[" + s.arrayLen + "]" + s.elem.underlyingString()
	case wireMap:
		return "map[" + s.keyType + "]" + s.elem.underlyingString()
	case wireCycle:
		return s.typeKey
	default:
		return s.scalarType
	}
}

func (s *wireSchema) isPointer() bool {
	return s != nil && s.kind == wirePointer
}

type typeBinding struct {
	expr       ast.Expr
	rf         *resolvedFile
	env        map[string]typeBinding
	displayKey string
	canonKey   string
}

type promotedMethodCandidate struct {
	file    string
	depth   int
	line    int
	ignored bool
}

type marshalerPromoSet struct {
	candidates map[marshalerMethodKind][]promotedMethodCandidate
}

func newMarshalerPromoSet() *marshalerPromoSet {
	return &marshalerPromoSet{
		candidates: make(map[marshalerMethodKind][]promotedMethodCandidate),
	}
}

func (p *marshalerPromoSet) add(mi *marshalerInfo, depth int) {
	methods := [4]marshalerMethodKind{
		methodMarshalJSON,
		methodUnmarshalJSON,
		methodMarshalText,
		methodUnmarshalText,
	}
	for _, k := range methods {
		if !mi.hasMethod(k) {
			continue
		}
		file, line := mi.location(k)
		p.candidates[k] = append(p.candidates[k], promotedMethodCandidate{
			depth:   depth,
			file:    file,
			line:    line,
			ignored: mi.isIgnored(k),
		})
	}
}

func (p *marshalerPromoSet) resolve(ignoreType bool) marshalerInfo {
	var out marshalerInfo
	out.ignoreType = ignoreType
	methods := [4]marshalerMethodKind{
		methodMarshalJSON,
		methodUnmarshalJSON,
		methodMarshalText,
		methodUnmarshalText,
	}
	for _, k := range methods {
		cands := p.candidates[k]
		if len(cands) == 0 {
			continue
		}
		minDepth := cands[0].depth
		for i := 1; i < len(cands); i++ {
			if cands[i].depth < minDepth {
				minDepth = cands[i].depth
			}
		}
		var shallow []promotedMethodCandidate
		for _, c := range cands {
			if c.depth == minDepth {
				shallow = append(shallow, c)
			}
		}
		if len(shallow) == 1 {
			w := shallow[0]
			out.setMethod(k, w.file, w.line, w.ignored)
		}
	}
	return out
}

type schemaBuilder struct {
	resolver *pkgResolver
	fset     *token.FileSet
}

func (b *schemaBuilder) extractEvent(pkg *resolvedPackage, rf *resolvedFile, ts *ast.TypeSpec, st *ast.StructType, ver int) (EventInfo, error) {
	ownMarshalers := pkg.marshalers[ts.Name.Name]
	instKey := pkg.typeKey(ts.Name.Name)
	declLine := b.fset.Position(ts.Name.Pos()).Line
	visiting := map[string]bool{instKey: true}
	embedOnPath := map[string]bool{instKey: true}

	s, err := b.buildStructSchema(st, rf, nil, visiting, embedOnPath, 0, 0, rf.relToRoot, declLine, &ownMarshalers)
	if err != nil {
		return EventInfo{}, err
	}
	s.typeKey = instKey
	s.displayType = ts.Name.Name

	return EventInfo{
		Module:      "", // filled by caller from virtualFile
		Name:        ts.Name.Name,
		PackageName: pkg.declaredName,
		Version:     ver,
		File:        rf.relToRoot,
		Line:        declLine,
		Fields:      s.fields,
		Schema:      s,
		Marshalers:  s.marshalers,
	}, nil
}

func (b *schemaBuilder) buildStructSchema(
	st *ast.StructType,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	embedOnPath map[string]bool,
	embedDepth int,
	schemaDepth int,
	declFile string,
	declLine int,
	ownMarshalers *marshalerInfo,
) (*wireSchema, error) {
	if embedDepth > maxTypeDepth {
		return nil, fmt.Errorf("kit/eventcheck: %s: embedded struct nesting exceeds maximum depth (%d)", declFile, maxTypeDepth)
	}
	if schemaDepth > maxSchemaDepth {
		return nil, fmt.Errorf("kit/eventcheck: %s: struct schema nesting exceeds maximum depth (%d)", declFile, maxSchemaDepth)
	}

	promo := newMarshalerPromoSet()
	promo.add(ownMarshalers, 0)

	var candidates []fieldCandidate
	nextOrder := 0
	if err := b.collectStructCandidates(
		st, rf, env, visiting, embedOnPath, embedDepth, schemaDepth, declFile, &nextOrder, &candidates, promo,
	); err != nil {
		return nil, err
	}

	fields := selectDominantFields(candidates)
	effectiveMarshalers := promo.resolve(ownMarshalers.ignoreType)

	return &wireSchema{
		kind:        wireStruct,
		displayType: "struct{...}",
		declFile:    declFile,
		declLine:    declLine,
		fields:      fields,
		marshalers:  effectiveMarshalers,
	}, nil
}

func (b *schemaBuilder) collectStructCandidates(
	st *ast.StructType,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	embedOnPath map[string]bool,
	embedDepth int,
	schemaDepth int,
	declFile string,
	nextOrder *int,
	out *[]fieldCandidate,
	promo *marshalerPromoSet,
) error {
	if st == nil || st.Fields == nil {
		return nil
	}
	if embedDepth > maxTypeDepth {
		return fmt.Errorf("kit/eventcheck: %s: embedded struct nesting exceeds maximum depth (%d)", declFile, maxTypeDepth)
	}
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			if err := b.collectEmbeddedCandidate(
				field, rf, env, visiting, embedOnPath, embedDepth, schemaDepth, declFile, nextOrder, out, promo,
			); err != nil {
				return err
			}
			continue
		}
		for _, name := range field.Names {
			if !name.IsExported() {
				continue
			}
			tag := parseJSONTagDetailed(field.Tag, name.Name)
			if tag.skip {
				continue
			}
			fieldSchema, err := b.resolveExpr(field.Type, rf, env, visiting, schemaDepth+1)
			if err != nil {
				return fmt.Errorf("kit/eventcheck: %s:%d: %w", declFile, b.fset.Position(name.Pos()).Line, err)
			}
			*out = append(*out, fieldCandidate{
				info: FieldInfo{
					Name:           name.Name,
					WireKey:        tag.wireKey,
					Type:           fieldSchema.displayType,
					UnderlyingType: fieldSchema.underlyingString(),
					File:           declFile,
					Line:           b.fset.Position(name.Pos()).Line,
					OmitEmpty:      tag.omitEmpty,
					OmitZero:       tag.omitZero,
					JSONString:     tag.jsonString,
					IsPointer:      fieldSchema.isPointer(),
					Schema:         fieldSchema,
				},
				depth:  embedDepth,
				tagged: tag.hasExplicitName,
				order:  *nextOrder,
			})
			*nextOrder++
		}
	}
	return nil
}

func (b *schemaBuilder) collectEmbeddedCandidate(
	field *ast.Field,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	embedOnPath map[string]bool,
	embedDepth int,
	schemaDepth int,
	declFile string,
	nextOrder *int,
	out *[]fieldCandidate,
	promo *marshalerPromoSet,
) error {
	tag := parseJSONTagDetailed(field.Tag, "")
	line := b.fset.Position(field.Type.Pos()).Line

	target, found, err := b.resolveEmbeddedTarget(field.Type, rf, env, embedDepth)
	if err != nil {
		return fmt.Errorf("kit/eventcheck: %s:%d: %w", declFile, line, err)
	}

	if found {
		if target.isStruct {
			if embedOnPath[target.instKey] {
				return nil
			}
			if !tag.skip && !tag.hasExplicitName {
				embedOnPath[target.instKey] = true
				promo.add(&target.marshalers, embedDepth+1)
				recErr := b.collectStructCandidates(
					target.st, target.rf, target.env, visiting, embedOnPath,
					embedDepth+1, schemaDepth, target.declFile, nextOrder, out, promo,
				)
				delete(embedOnPath, target.instKey)
				return recErr
			}
			// Tagged or json:"-" embedded struct still promotes Go methods.
			b.collectPromotedEmbedMarshalers(&target, embedOnPath, embedDepth+1, promo)
		} else {
			promo.add(&target.marshalers, embedDepth+1)
		}
	}

	if tag.skip {
		return nil
	}

	typeName := embeddedTypeName(field.Type)
	if typeName == "" {
		return nil
	}
	if !ast.IsExported(typeName) && (!found || !target.isStruct) {
		return nil
	}
	wireKey := tag.wireKey
	if !tag.hasExplicitName {
		wireKey = typeName
	}

	fieldSchema, err := b.resolveExpr(field.Type, rf, env, visiting, schemaDepth+1)
	if err != nil {
		return fmt.Errorf("kit/eventcheck: %s:%d: %w", declFile, line, err)
	}
	*out = append(*out, fieldCandidate{
		info: FieldInfo{
			Name:           typeName,
			WireKey:        wireKey,
			Type:           fieldSchema.displayType,
			UnderlyingType: fieldSchema.underlyingString(),
			File:           declFile,
			Line:           line,
			OmitEmpty:      tag.omitEmpty,
			OmitZero:       tag.omitZero,
			JSONString:     tag.jsonString,
			IsPointer:      fieldSchema.isPointer(),
			Schema:         fieldSchema,
		},
		depth:  embedDepth,
		tagged: tag.hasExplicitName,
		order:  *nextOrder,
	})
	*nextOrder++
	return nil
}

func (b *schemaBuilder) collectPromotedEmbedMarshalers(
	target *embeddedTarget,
	embedOnPath map[string]bool,
	depth int,
	promo *marshalerPromoSet,
) {
	if !target.isStruct || target.st == nil || target.st.Fields == nil || depth > maxTypeDepth {
		return
	}
	if embedOnPath[target.instKey] {
		return
	}
	promo.add(&target.marshalers, depth)
	embedOnPath[target.instKey] = true
	defer delete(embedOnPath, target.instKey)

	for _, f := range target.st.Fields.List {
		if len(f.Names) != 0 {
			continue
		}
		nested, ok, err := b.resolveEmbeddedTarget(f.Type, target.rf, target.env, depth)
		if err != nil || !ok {
			continue
		}
		if nested.isStruct {
			b.collectPromotedEmbedMarshalers(&nested, embedOnPath, depth+1, promo)
		} else {
			promo.add(&nested.marshalers, depth+1)
		}
	}
}

type embeddedTarget struct {
	st         *ast.StructType
	rf         *resolvedFile
	env        map[string]typeBinding
	instKey    string
	declFile   string
	marshalers marshalerInfo
	isStruct   bool
}

func (b *schemaBuilder) resolveEmbeddedTarget(
	expr ast.Expr,
	rf *resolvedFile,
	env map[string]typeBinding,
	depth int,
) (embeddedTarget, bool, error) {
	if depth > maxTypeDepth {
		return embeddedTarget{}, false, fmt.Errorf("embedded struct type resolution exceeds maximum depth (%d)", maxTypeDepth)
	}
	switch t := unwrapStructExpr(expr).(type) {
	case *ast.Ident:
		if bound, ok := env[t.Name]; ok {
			return b.resolveEmbeddedTarget(bound.expr, bound.rf, bound.env, depth+1)
		}
		pkg, ok, err := b.findPackageForIdent(t.Name, rf)
		if err != nil || !ok {
			return embeddedTarget{}, false, err
		}
		return b.resolveNamedEmbedded(pkg, t.Name, nil, rf, env, depth+1)
	case *ast.SelectorExpr:
		pkg, selName, ok, err := b.resolveSelectorPkg(t, rf)
		if err != nil || !ok {
			return embeddedTarget{}, false, err
		}
		return b.resolveNamedEmbedded(pkg, selName, nil, rf, env, depth+1)
	case *ast.IndexExpr, *ast.IndexListExpr:
		return b.resolveIndexedEmbedded(t, rf, env, depth)
	case *ast.StructType:
		return embeddedTarget{
			isStruct: true,
			st:       t,
			rf:       rf,
			env:      env,
			declFile: rf.relToRoot,
		}, true, nil
	}
	return embeddedTarget{}, false, nil
}

func (b *schemaBuilder) resolveIndexedEmbedded(
	expr ast.Expr,
	rf *resolvedFile,
	env map[string]typeBinding,
	depth int,
) (embeddedTarget, bool, error) {
	base, argExprs := splitIndexedExpr(expr)
	switch bt := base.(type) {
	case *ast.Ident:
		pkg, ok, err := b.findPackageForIdent(bt.Name, rf)
		if err != nil || !ok {
			return embeddedTarget{}, false, err
		}
		return b.resolveNamedEmbedded(pkg, bt.Name, argExprs, rf, env, depth+1)
	case *ast.SelectorExpr:
		pkg, selName, ok, err := b.resolveSelectorPkg(bt, rf)
		if err != nil || !ok {
			return embeddedTarget{}, false, err
		}
		return b.resolveNamedEmbedded(pkg, selName, argExprs, rf, env, depth+1)
	}
	return embeddedTarget{}, false, nil
}

func (b *schemaBuilder) resolveNamedEmbedded(
	pkg *resolvedPackage,
	name string,
	argExprs []ast.Expr,
	callRF *resolvedFile,
	callEnv map[string]typeBinding,
	depth int,
) (embeddedTarget, bool, error) {
	ownM := pkg.marshalers[name]
	if sd, ok := pkg.structs[name]; ok {
		if len(sd.typeParams) != len(argExprs) {
			return embeddedTarget{}, false, nil
		}
		childEnv := b.bindTypeParams(sd.typeParams, argExprs, callRF, callEnv)
		return embeddedTarget{
			isStruct:   true,
			st:         sd.st,
			rf:         sd.file,
			env:        childEnv,
			instKey:    instantiationKey(pkg.typeKey(name), sd.typeParams, childEnv),
			declFile:   sd.declFile,
			marshalers: ownM,
		}, true, nil
	}
	if td, ok := pkg.types[name]; ok {
		if len(td.typeParams) != len(argExprs) {
			return embeddedTarget{}, false, nil
		}
		childEnv := b.bindTypeParams(td.typeParams, argExprs, callRF, callEnv)
		inner, found, err := b.resolveEmbeddedTarget(td.expr, td.file, childEnv, depth+1)
		if err != nil {
			return embeddedTarget{}, false, err
		}
		if !found {
			return embeddedTarget{
				isStruct:   false,
				instKey:    instantiationKey(pkg.typeKey(name), td.typeParams, childEnv),
				marshalers: ownM,
			}, true, nil
		}
		if td.isAlias {
			if td.ignoreCustomMarshaler {
				inner.marshalers.ignoreType = true
			}
			return inner, true, nil
		}
		// Defined type replaces underlying type's own marshalers.
		inner.marshalers = ownM
		inner.instKey = instantiationKey(pkg.typeKey(name), td.typeParams, childEnv)
		return inner, true, nil
	}
	return embeddedTarget{}, false, nil
}

func (b *schemaBuilder) resolveExpr(
	expr ast.Expr,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	if depth > maxSchemaDepth {
		loc := ""
		if rf != nil {
			loc = rf.relToRoot
		}
		return nil, fmt.Errorf("kit/eventcheck: %s: schema resolution exceeds maximum depth (%d)", loc, maxSchemaDepth)
	}
	switch t := expr.(type) {
	case *ast.ParenExpr:
		return b.resolveExpr(t.X, rf, env, visiting, depth)
	case *ast.StarExpr:
		return b.resolveStarExpr(t, rf, env, visiting, depth)
	case *ast.ArrayType:
		return b.resolveArrayExpr(t, rf, env, visiting, depth)
	case *ast.MapType:
		return b.resolveMapExpr(t, rf, env, visiting, depth)
	case *ast.InterfaceType:
		return b.resolveInterfaceExpr(t), nil
	case *ast.StructType:
		return b.resolveInlineStructExpr(t, rf, env, visiting, depth)
	case *ast.Ident:
		return b.resolveIdentExpr(t.Name, rf, env, visiting, depth)
	case *ast.SelectorExpr:
		return b.resolveSelectorExpr(t, rf, env, visiting, depth)
	case *ast.IndexExpr, *ast.IndexListExpr:
		return b.resolveIndexedExpr(t, rf, env, visiting, depth)
	default:
		s := types.ExprString(expr)
		if s == emptyInterfaceGo {
			s = "any"
		}
		return &wireSchema{kind: wireScalar, scalarType: s, displayType: s}, nil
	}
}

func (b *schemaBuilder) resolveInterfaceExpr(t *ast.InterfaceType) *wireSchema {
	if t.Methods == nil || len(t.Methods.List) == 0 {
		return &wireSchema{kind: wireScalar, scalarType: "any", displayType: "any"}
	}
	s := types.ExprString(t)
	return &wireSchema{kind: wireScalar, scalarType: s, displayType: s}
}

func (b *schemaBuilder) resolveInlineStructExpr(
	t *ast.StructType,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	rel := ""
	if rf != nil {
		rel = rf.relToRoot
	}
	line := b.fset.Position(t.Pos()).Line
	s, err := b.buildStructSchema(t, rf, env, visiting, make(map[string]bool), 0, depth+1, rel, line, &marshalerInfo{})
	if err != nil {
		return nil, err
	}
	s.typeKey = ""
	s.displayType = "struct{...}"
	return s, nil
}

func (b *schemaBuilder) resolveStarExpr(
	t *ast.StarExpr,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	inner, err := b.resolveExpr(t.X, rf, env, visiting, depth+1)
	if err != nil {
		return nil, err
	}
	return &wireSchema{
		kind:        wirePointer,
		elem:        inner,
		displayType: "*" + inner.displayType,
	}, nil
}

func (b *schemaBuilder) resolveArrayExpr(
	t *ast.ArrayType,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	elem, err := b.resolveExpr(t.Elt, rf, env, visiting, depth+1)
	if err != nil {
		return nil, err
	}
	if t.Len == nil {
		isBytes := elem.kind == wireScalar && elem.scalarType == "uint8" && !elem.marshalers.hasMarshal()
		disp := "[]" + elem.displayType
		return &wireSchema{
			kind:        wireSlice,
			elem:        elem,
			displayType: disp,
			isByteSlice: isBytes,
		}, nil
	}
	lenStr := types.ExprString(t.Len)
	return &wireSchema{
		kind:        wireArray,
		arrayLen:    lenStr,
		elem:        elem,
		displayType: "[" + lenStr + "]" + elem.displayType,
	}, nil
}

func (b *schemaBuilder) resolveMapExpr(
	t *ast.MapType,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	keySchema, err := b.resolveExpr(t.Key, rf, env, visiting, depth+1)
	if err != nil {
		return nil, err
	}
	valSchema, err := b.resolveExpr(t.Value, rf, env, visiting, depth+1)
	if err != nil {
		return nil, err
	}
	return &wireSchema{
		kind:        wireMap,
		keyType:     keySchema.underlyingString(),
		keySchema:   keySchema,
		elem:        valSchema,
		displayType: "map[" + keySchema.displayType + "]" + valSchema.displayType,
	}, nil
}

func (b *schemaBuilder) resolveIdentExpr(
	name string,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	if bound, ok := env[name]; ok {
		return b.resolveExpr(bound.expr, bound.rf, bound.env, visiting, depth+1)
	}
	if rf != nil {
		pkg, found, err := b.findPackageForIdent(name, rf)
		if err != nil {
			return nil, err
		}
		if found {
			return b.resolveNamedDef(pkg, name, name, nil, rf, env, visiting, depth+1)
		}
	}
	switch name {
	case "byte":
		return &wireSchema{kind: wireScalar, scalarType: "uint8", displayType: "byte"}, nil
	case "rune":
		return &wireSchema{kind: wireScalar, scalarType: "int32", displayType: "rune"}, nil
	default:
		return &wireSchema{kind: wireScalar, scalarType: name, displayType: name}, nil
	}
}

func (b *schemaBuilder) resolveSelectorExpr(
	t *ast.SelectorExpr,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	id, ok := t.X.(*ast.Ident)
	if !ok {
		s := types.ExprString(t)
		return &wireSchema{kind: wireScalar, scalarType: s, displayType: s}, nil
	}
	impPath := ""
	foundImp := false
	if rf != nil {
		impPath, foundImp = rf.imports[id.Name]
	}
	if !foundImp {
		s := id.Name + "." + t.Sel.Name
		return &wireSchema{kind: wireScalar, scalarType: s, displayType: s}, nil
	}
	display := id.Name + "." + t.Sel.Name
	canon := impPath + "." + t.Sel.Name
	if b.resolver != nil && rf != nil && rf.pkg != nil {
		targetPkg, err := b.resolver.loadImportPackage(impPath, rf.pkg.modDir)
		if err != nil {
			return nil, err
		}
		if targetPkg != nil && pkgDefinesType(targetPkg, t.Sel.Name) {
			return b.resolveNamedDef(targetPkg, t.Sel.Name, display, nil, rf, env, visiting, depth+1)
		}
	}
	return &wireSchema{kind: wireScalar, scalarType: canon, displayType: canon, typeKey: canon}, nil
}

func (b *schemaBuilder) resolveIndexedExpr(
	expr ast.Expr,
	rf *resolvedFile,
	env map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	base, argExprs := splitIndexedExpr(expr)
	if argExprs == nil {
		s := types.ExprString(expr)
		return &wireSchema{kind: wireScalar, scalarType: s, displayType: s}, nil
	}
	switch bt := base.(type) {
	case *ast.Ident:
		if rf != nil {
			pkg, found, err := b.findPackageForIdent(bt.Name, rf)
			if err != nil {
				return nil, err
			}
			if found {
				disp := b.formatIndexedDisplay(bt.Name, argExprs, rf, env)
				return b.resolveNamedDef(pkg, bt.Name, disp, argExprs, rf, env, visiting, depth+1)
			}
		}
	case *ast.SelectorExpr:
		pkg, selName, found, err := b.resolveSelectorPkg(bt, rf)
		if err != nil {
			return nil, err
		}
		if found && pkgDefinesType(pkg, selName) {
			baseDisp := b.formatSelectorDisplay(bt, rf)
			disp := b.formatIndexedDisplay(baseDisp, argExprs, rf, env)
			return b.resolveNamedDef(pkg, selName, disp, argExprs, rf, env, visiting, depth+1)
		}
	}
	argDisplays := make([]string, len(argExprs))
	argUnder := make([]string, len(argExprs))
	for i, a := range argExprs {
		as, err := b.resolveExpr(a, rf, env, visiting, depth+1)
		if err != nil {
			return nil, err
		}
		argDisplays[i] = as.displayType
		argUnder[i] = as.underlyingString()
	}
	baseSchema, err := b.resolveExpr(base, rf, env, visiting, depth+1)
	if err != nil {
		return nil, err
	}
	joinedUnder := baseSchema.underlyingString() + "[" + strings.Join(argUnder, ", ") + "]"
	joinedDisp := baseSchema.displayType + "[" + strings.Join(argDisplays, ", ") + "]"
	return &wireSchema{kind: wireScalar, scalarType: joinedUnder, displayType: joinedDisp}, nil
}

func (b *schemaBuilder) resolveNamedDef(
	pkg *resolvedPackage,
	name string,
	display string,
	argExprs []ast.Expr,
	callRF *resolvedFile,
	callEnv map[string]typeBinding,
	visiting map[string]bool,
	depth int,
) (*wireSchema, error) {
	ownM := pkg.marshalers[name]

	if sd, ok := pkg.structs[name]; ok {
		if len(sd.typeParams) > 0 && len(argExprs) != len(sd.typeParams) {
			k := pkg.typeKey(name)
			return &wireSchema{kind: wireScalar, scalarType: k, displayType: display, typeKey: k, marshalers: ownM}, nil
		}
		childEnv := b.bindTypeParams(sd.typeParams, argExprs, callRF, callEnv)
		instKey := instantiationKey(pkg.typeKey(name), sd.typeParams, childEnv)
		if visiting[instKey] {
			return &wireSchema{kind: wireCycle, typeKey: instKey, displayType: display, marshalers: ownM}, nil
		}
		visiting[instKey] = true
		defer delete(visiting, instKey)

		embedOnPath := map[string]bool{instKey: true}
		s, err := b.buildStructSchema(sd.st, sd.file, childEnv, visiting, embedOnPath, 0, depth+1, sd.declFile, sd.declLine, &ownM)
		if err != nil {
			return nil, err
		}
		s.typeKey = instKey
		s.displayType = display
		return s, nil
	}

	if td, ok := pkg.types[name]; ok {
		if len(td.typeParams) > 0 && len(argExprs) != len(td.typeParams) {
			k := pkg.typeKey(name)
			return &wireSchema{kind: wireScalar, scalarType: k, displayType: display, typeKey: k, marshalers: ownM}, nil
		}
		childEnv := b.bindTypeParams(td.typeParams, argExprs, callRF, callEnv)
		instKey := instantiationKey(pkg.typeKey(name), td.typeParams, childEnv)
		if visiting[instKey] {
			return &wireSchema{kind: wireCycle, typeKey: instKey, displayType: display, marshalers: ownM}, nil
		}
		visiting[instKey] = true
		defer delete(visiting, instKey)

		inner, err := b.resolveExpr(td.expr, td.file, childEnv, visiting, depth+1)
		if err != nil {
			return nil, err
		}
		if td.isAlias {
			if td.ignoreCustomMarshaler {
				inner.marshalers.ignoreType = true
			}
			if inner.displayType == "" {
				inner.displayType = display
			}
			return inner, nil
		}
		// Defined type: distinct Go type, does NOT inherit underlying type's methods.
		cloned := *inner
		cloned.marshalers = ownM
		cloned.typeKey = instKey
		cloned.displayType = display
		if cloned.kind == wireStruct {
			cloned.declFile = td.declFile
			cloned.declLine = td.declLine
		}
		return &cloned, nil
	}

	return &wireSchema{kind: wireScalar, scalarType: name, displayType: display}, nil
}

func (b *schemaBuilder) bindTypeParams(
	params []string,
	argExprs []ast.Expr,
	callRF *resolvedFile,
	callEnv map[string]typeBinding,
) map[string]typeBinding {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]typeBinding, len(params))
	for i, p := range params {
		canon := b.quickCanonKey(argExprs[i], callRF, callEnv, 0)
		out[p] = typeBinding{
			expr:       argExprs[i],
			rf:         callRF,
			env:        callEnv,
			displayKey: canon,
			canonKey:   canon,
		}
	}
	return out
}

func (b *schemaBuilder) quickCanonKey(expr ast.Expr, rf *resolvedFile, env map[string]typeBinding, depth int) string {
	if depth > maxTypeDepth {
		return types.ExprString(expr)
	}
	switch t := expr.(type) {
	case *ast.ParenExpr:
		return b.quickCanonKey(t.X, rf, env, depth)
	case *ast.StarExpr:
		return "*" + b.quickCanonKey(t.X, rf, env, depth+1)
	case *ast.ArrayType:
		return b.quickArrayCanonKey(t, rf, env, depth)
	case *ast.MapType:
		return "map[" + b.quickCanonKey(t.Key, rf, env, depth+1) + "]" + b.quickCanonKey(t.Value, rf, env, depth+1)
	case *ast.Ident:
		return quickIdentCanonKey(t.Name, rf, env)
	case *ast.SelectorExpr:
		return quickSelectorCanonKey(t, rf)
	case *ast.IndexExpr, *ast.IndexListExpr:
		base, args := splitIndexedExpr(t)
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = b.quickCanonKey(a, rf, env, depth+1)
		}
		return b.quickCanonKey(base, rf, env, depth+1) + "[" + strings.Join(parts, ",") + "]"
	default:
		return types.ExprString(expr)
	}
}

func (b *schemaBuilder) quickArrayCanonKey(t *ast.ArrayType, rf *resolvedFile, env map[string]typeBinding, depth int) string {
	if t.Len == nil {
		return "[]" + b.quickCanonKey(t.Elt, rf, env, depth+1)
	}
	return "[" + types.ExprString(t.Len) + "]" + b.quickCanonKey(t.Elt, rf, env, depth+1)
}

func quickIdentCanonKey(name string, rf *resolvedFile, env map[string]typeBinding) string {
	if bound, ok := env[name]; ok {
		return bound.canonKey
	}
	if rf != nil && rf.pkg != nil && pkgDefinesType(rf.pkg, name) {
		return rf.pkg.typeKey(name)
	}
	return name
}

func quickSelectorCanonKey(t *ast.SelectorExpr, rf *resolvedFile) string {
	if id, ok := t.X.(*ast.Ident); ok && rf != nil {
		if impPath, found := rf.imports[id.Name]; found {
			return impPath + "." + t.Sel.Name
		}
	}
	return types.ExprString(t)
}

func (b *schemaBuilder) findPackageForIdent(name string, rf *resolvedFile) (*resolvedPackage, bool, error) {
	if rf == nil || rf.pkg == nil {
		return nil, false, nil
	}
	if pkgDefinesType(rf.pkg, name) {
		return rf.pkg, true, nil
	}
	if isGoPredeclaredType(name) || b.resolver == nil || len(rf.dotImports) == 0 {
		return nil, false, nil
	}
	for _, dotImp := range rf.dotImports {
		targetPkg, err := b.resolver.loadImportPackage(dotImp, rf.pkg.modDir)
		if err != nil {
			return nil, false, err
		}
		if targetPkg != nil && targetPkg != rf.pkg && pkgDefinesType(targetPkg, name) {
			return targetPkg, true, nil
		}
	}
	return nil, false, nil
}

func (b *schemaBuilder) resolveSelectorPkg(t *ast.SelectorExpr, rf *resolvedFile) (pkg *resolvedPackage, selName string, found bool, err error) {
	id, ok := t.X.(*ast.Ident)
	if !ok || rf == nil || rf.pkg == nil || b.resolver == nil {
		return nil, "", false, nil
	}
	impPath, ok := rf.imports[id.Name]
	if !ok {
		return nil, "", false, nil
	}
	targetPkg, loadErr := b.resolver.loadImportPackage(impPath, rf.pkg.modDir)
	if loadErr != nil {
		return nil, "", false, loadErr
	}
	if targetPkg == nil {
		return nil, "", false, nil
	}
	return targetPkg, t.Sel.Name, true, nil
}

func (b *schemaBuilder) formatSelectorDisplay(t *ast.SelectorExpr, rf *resolvedFile) string {
	if id, ok := t.X.(*ast.Ident); ok {
		if rf != nil {
			if impPath, found := rf.imports[id.Name]; found {
				return impPath + "." + t.Sel.Name
			}
		}
		return id.Name + "." + t.Sel.Name
	}
	return types.ExprString(t)
}

func (b *schemaBuilder) formatIndexedDisplay(base string, args []ast.Expr, rf *resolvedFile, env map[string]typeBinding) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = b.quickCanonKey(a, rf, env, 0)
	}
	return base + "[" + strings.Join(parts, ", ") + "]"
}

func pkgDefinesType(pkg *resolvedPackage, name string) bool {
	if pkg == nil {
		return false
	}
	if _, ok := pkg.structs[name]; ok {
		return true
	}
	_, ok := pkg.types[name]
	return ok
}

func instantiationKey(base string, params []string, env map[string]typeBinding) string {
	if len(params) == 0 {
		return base
	}
	parts := make([]string, len(params))
	for i, p := range params {
		if bound, ok := env[p]; ok {
			parts[i] = bound.canonKey
		} else {
			parts[i] = p
		}
	}
	return base + "[" + strings.Join(parts, ",") + "]"
}

func isGoPredeclaredType(name string) bool {
	switch name {
	case "any", "bool", "byte", "comparable",
		"complex64", "complex128",
		"error",
		"float32", "float64",
		"int", "int8", "int16", "int32", "int64",
		"rune", "string",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr":
		return true
	default:
		return false
	}
}
