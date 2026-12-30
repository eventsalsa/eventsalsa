package eventcheck

import (
	"fmt"
	"strings"
)

type schemaPairKey struct {
	baseKey string
	headKey string
}

type compareCtx struct {
	headEv    *EventInfo
	comparing map[schemaPairKey]bool
	evLabel   string
}

func compareSnapshots(baseSnap, headSnap *snapshot) []Violation {
	headIndex := make(map[eventKey]*EventInfo, len(headSnap.events))
	for i := range headSnap.events {
		ev := &headSnap.events[i]
		k := ev.key()
		if _, exists := headIndex[k]; !exists {
			headIndex[k] = ev
		}
	}

	var violations []Violation
	for i := range baseSnap.events {
		baseEv := &baseSnap.events[i]
		headEv, exists := headIndex[baseEv.key()]
		if !exists {
			violations = append(violations, Violation{
				Code:    CodeEventDeleted,
				Rule:    "event-deleted-or-renamed",
				File:    baseEv.File,
				Line:    baseEv.Line,
				Module:  baseEv.Module,
				Event:   baseEv.Name,
				Version: baseEv.Version,
				Message: fmt.Sprintf("baseline event %s was deleted or renamed", formatEventName(baseEv.Module, baseEv.Name, baseEv.Version)),
			})
			continue
		}
		violations = append(violations, compareEventPair(baseEv, headEv)...)
	}
	return violations
}

func compareEventPair(baseEv, headEv *EventInfo) []Violation {
	ctx := &compareCtx{
		headEv:    headEv,
		evLabel:   formatEventName(headEv.Module, headEv.Name, headEv.Version),
		comparing: make(map[schemaPairKey]bool),
	}

	var violations []Violation
	violations = append(violations, compareMarshalers(
		ctx, "", headEv.File, headEv.Line,
		"event "+headEv.Name, &baseEv.Marshalers, &headEv.Marshalers,
	)...)

	if baseEv.Marshalers.hasMarshal() || headEv.Marshalers.hasMarshal() {
		return violations
	}

	if baseEv.Schema != nil && headEv.Schema != nil && baseEv.Schema.typeKey != "" && headEv.Schema.typeKey != "" {
		pk := schemaPairKey{baseKey: baseEv.Schema.typeKey, headKey: headEv.Schema.typeKey}
		ctx.comparing[pk] = true
		defer delete(ctx.comparing, pk)
	}

	violations = append(violations, compareStructFields(
		ctx, "", headEv.File, headEv.Line, baseEv.Fields, headEv.Fields,
	)...)
	return violations
}

func compareStructFields(
	ctx *compareCtx,
	parentPath string,
	headStructFile string,
	headStructLine int,
	baseFields []FieldInfo,
	headFields []FieldInfo,
) []Violation {
	headByWire := make(map[string]FieldInfo, len(headFields))
	headNameCount := make(map[string]int, len(headFields))
	for _, hf := range headFields {
		headByWire[hf.WireKey] = hf
		headNameCount[hf.Name]++
	}

	baseByWire := make(map[string]FieldInfo, len(baseFields))
	baseNameCount := make(map[string]int, len(baseFields))
	for _, bf := range baseFields {
		baseByWire[bf.WireKey] = bf
		baseNameCount[bf.Name]++
	}

	headByUniqueName := make(map[string]FieldInfo, len(headFields))
	for _, hf := range headFields {
		if headNameCount[hf.Name] == 1 && baseNameCount[hf.Name] == 1 {
			headByUniqueName[hf.Name] = hf
		}
	}

	var violations []Violation
	reportedRenameTargets := make(map[string]bool)

	for i := range baseFields {
		bf := &baseFields[i]
		fieldPath := joinFieldPath(parentPath, bf.WireKey)
		hf, ok := headByWire[bf.WireKey]
		if !ok {
			v := Violation{
				Code:    CodeFieldRemoved,
				Rule:    "field-removed-or-renamed",
				File:    headStructFile,
				Line:    headStructLine,
				Module:  ctx.headEv.Module,
				Event:   ctx.headEv.Name,
				Version: ctx.headEv.Version,
				Field:   fieldPath,
				Message: fmt.Sprintf("persisted JSON wire key %q was removed from %s", fieldPath, ctx.evLabel),
			}
			if renamed, hasGoName := headByUniqueName[bf.Name]; hasGoName {
				v.File = renamed.File
				v.Line = renamed.Line
				v.Message = fmt.Sprintf(
					"persisted JSON wire key %q on %s was renamed to %q",
					fieldPath, ctx.evLabel, joinFieldPath(parentPath, renamed.WireKey),
				)
				reportedRenameTargets[renamed.WireKey] = true
			}
			violations = append(violations, v)
			continue
		}
		violations = append(violations, compareMatchedField(ctx, fieldPath, bf, &hf)...)
	}

	for _, hf := range headFields {
		if _, exists := baseByWire[hf.WireKey]; exists {
			continue
		}
		if reportedRenameTargets[hf.WireKey] {
			continue
		}
		fieldPath := joinFieldPath(parentPath, hf.WireKey)
		violations = append(violations, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  ctx.headEv.Module,
			Event:   ctx.headEv.Name,
			Version: ctx.headEv.Version,
			Field:   fieldPath,
			Message: fmt.Sprintf(
				"committed %s added field %q (%s); introduce v%d instead of mutating v%d",
				ctx.evLabel, fieldPath, hf.Type, ctx.headEv.Version+1, ctx.headEv.Version,
			),
		})
	}

	return violations
}

func compareMatchedField(ctx *compareCtx, fieldPath string, bf, hf *FieldInfo) []Violation {
	var out []Violation

	if bf.JSONString != hf.JSONString {
		out = append(out, Violation{
			Code:    CodeTypeChange,
			Rule:    "incompatible-field-type",
			File:    hf.File,
			Line:    hf.Line,
			Module:  ctx.headEv.Module,
			Event:   ctx.headEv.Name,
			Version: ctx.headEv.Version,
			Field:   fieldPath,
			Message: fmt.Sprintf("field %q on %s changed json string encoding option (wire-incompatible)", fieldPath, ctx.evLabel),
		})
	} else {
		out = append(out, compareFieldSchemas(ctx, fieldPath, bf, hf)...)
	}

	if bf.OmitEmpty != hf.OmitEmpty || bf.OmitZero != hf.OmitZero {
		out = append(out, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  ctx.headEv.Module,
			Event:   ctx.headEv.Name,
			Version: ctx.headEv.Version,
			Field:   fieldPath,
			Message: fmt.Sprintf(
				"committed %s altered omitempty/omitzero tag options on field %q; introduce v%d instead",
				ctx.evLabel, fieldPath, ctx.headEv.Version+1,
			),
		})
	}

	if bf.Name != hf.Name {
		out = append(out, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  ctx.headEv.Module,
			Event:   ctx.headEv.Name,
			Version: ctx.headEv.Version,
			Field:   fieldPath,
			Message: fmt.Sprintf(
				"committed %s renamed Go field %s to %s (wire key %q); introduce v%d instead",
				ctx.evLabel, bf.Name, hf.Name, fieldPath, ctx.headEv.Version+1,
			),
		})
	}

	return out
}

func compareFieldSchemas(ctx *compareCtx, fieldPath string, bf, hf *FieldInfo) []Violation {
	if bf.Schema == nil || hf.Schema == nil {
		return compareFlatTypes(ctx, fieldPath, hf.File, hf.Line, bf.UnderlyingType, hf.UnderlyingType, bf.Type, hf.Type)
	}
	return compareSchemas(ctx, fieldPath, hf.File, hf.Line, bf.Schema, hf.Schema)
}

func compareSchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	if bs.kind == wireCycle && hs.kind == wireCycle {
		return nil
	}
	if bs.kind == wirePointer || hs.kind == wirePointer {
		return comparePointerSchemas(ctx, fieldPath, headFile, headLine, bs, hs)
	}

	// Custom marshaler transitions apply regardless of underlying Go kind change
	// (e.g., struct <-> scalar when both implement MarshalJSON).
	if bs.kind != hs.kind {
		return compareMismatchedKinds(ctx, fieldPath, headFile, headLine, bs, hs)
	}

	switch bs.kind {
	case wireScalar:
		return compareScalarSchemas(ctx, fieldPath, headFile, headLine, bs, hs)
	case wireStruct:
		return compareStructSchemas(ctx, fieldPath, headFile, headLine, bs, hs)
	case wireSlice:
		return compareSliceSchemas(ctx, fieldPath, headFile, headLine, bs, hs)
	case wireArray:
		return compareArraySchemas(ctx, fieldPath, headFile, headLine, bs, hs)
	case wireMap:
		return compareMapSchemas(ctx, fieldPath, headFile, headLine, bs, hs)
	default:
		return nil
	}
}

func comparePointerSchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	if bs.kind == wirePointer && hs.kind == wirePointer {
		return compareSchemas(ctx, fieldPath, headFile, headLine, bs.elem, hs.elem)
	}
	if bs.kind == wirePointer {
		out := []Violation{typeChangeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType)}
		if bs.elem.kind == wireStruct && hs.kind == wireStruct {
			out = append(out, compareStructSchemas(ctx, fieldPath, headFile, headLine, bs.elem, hs)...)
		}
		return out
	}
	// Non-pointer -> pointer (T -> *T).
	if bs.kind == wireStruct && hs.elem.kind == wireStruct {
		nested := compareStructSchemas(ctx, fieldPath, headFile, headLine, bs, hs.elem)
		out := make([]Violation, 0, 1+len(nested))
		out = append(out, versionMutatedTypeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType))
		return append(out, nested...)
	}
	inner := compareSchemas(ctx, fieldPath, headFile, headLine, bs, hs.elem)
	for i := range inner {
		if inner[i].Code == CodeTypeChange {
			return []Violation{typeChangeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType)}
		}
	}
	out := make([]Violation, 0, 1+len(inner))
	out = append(out, versionMutatedTypeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType))
	return append(out, inner...)
}

func compareMismatchedKinds(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	if bs.marshalers.hasMarshal() || hs.marshalers.hasMarshal() {
		label := marshalerTypeLabel(bs, hs)
		return compareMarshalers(ctx, fieldPath, headFile, headLine, label, &bs.marshalers, &hs.marshalers)
	}
	return []Violation{typeChangeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType)}
}

func compareScalarSchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	label := marshalerTypeLabel(bs, hs)
	mv := compareMarshalers(ctx, fieldPath, headFile, headLine, label, &bs.marshalers, &hs.marshalers)
	if bs.marshalers.hasMarshal() || hs.marshalers.hasMarshal() {
		return mv
	}
	return append(mv, compareFlatTypes(ctx, fieldPath, headFile, headLine, bs.scalarType, hs.scalarType, bs.displayType, hs.displayType)...)
}

func compareStructSchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	label := marshalerTypeLabel(bs, hs)
	structFile, structLine := headFile, headLine
	if hs.declFile != "" {
		structFile = hs.declFile
		if hs.declLine > 0 {
			structLine = hs.declLine
		}
	}

	mv := compareMarshalers(ctx, fieldPath, structFile, structLine, label, &bs.marshalers, &hs.marshalers)
	if bs.marshalers.hasMarshal() || hs.marshalers.hasMarshal() {
		return mv
	}

	var pk schemaPairKey
	if bs.typeKey != "" && hs.typeKey != "" {
		pk = schemaPairKey{baseKey: bs.typeKey, headKey: hs.typeKey}
		if ctx.comparing[pk] {
			return mv
		}
		ctx.comparing[pk] = true
		defer delete(ctx.comparing, pk)
	}

	fv := compareStructFields(ctx, fieldPath, structFile, structLine, bs.fields, hs.fields)
	return append(mv, fv...)
}

func compareSliceSchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	if bs.isByteSlice || hs.isByteSlice {
		if bs.isByteSlice != hs.isByteSlice {
			return []Violation{typeChangeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType)}
		}
		return nil
	}
	childPath := fieldPath
	if schemaHasNestedStruct(bs.elem) || schemaHasNestedStruct(hs.elem) {
		childPath = fieldPath + "[]"
	}
	return compareSchemas(ctx, childPath, headFile, headLine, bs.elem, hs.elem)
}

func compareArraySchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	if bs.arrayLen != hs.arrayLen {
		return []Violation{typeChangeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType)}
	}
	childPath := fieldPath
	if schemaHasNestedStruct(bs.elem) || schemaHasNestedStruct(hs.elem) {
		childPath = fieldPath + "[]"
	}
	return compareSchemas(ctx, childPath, headFile, headLine, bs.elem, hs.elem)
}

func compareMapSchemas(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	bs *wireSchema,
	hs *wireSchema,
) []Violation {
	var out []Violation
	if bs.keySchema != nil && hs.keySchema != nil {
		label := marshalerTypeLabel(bs.keySchema, hs.keySchema)
		out = append(out, compareMarshalers(ctx, fieldPath, headFile, headLine, label, &bs.keySchema.marshalers, &hs.keySchema.marshalers)...)
	}
	if bs.keyType != hs.keyType {
		out = append(out, typeChangeViolation(ctx, fieldPath, headFile, headLine, bs.displayType, hs.displayType))
		return out
	}
	childPath := fieldPath
	if schemaHasNestedStruct(bs.elem) || schemaHasNestedStruct(hs.elem) {
		childPath = fieldPath + "[*]"
	}
	out = append(out, compareSchemas(ctx, childPath, headFile, headLine, bs.elem, hs.elem)...)
	return out
}

func schemaHasNestedStruct(s *wireSchema) bool {
	if s == nil {
		return false
	}
	switch s.kind {
	case wireStruct, wireCycle:
		return true
	case wirePointer, wireSlice, wireArray, wireMap:
		return schemaHasNestedStruct(s.elem)
	default:
		return false
	}
}

func compareMarshalers(
	ctx *compareCtx,
	fieldPath string,
	defaultFile string,
	defaultLine int,
	typeLabel string,
	baseM *marshalerInfo,
	headM *marshalerInfo,
) []Violation {
	var out []Violation
	methods := [4]marshalerMethodKind{
		methodMarshalJSON,
		methodMarshalText,
		methodUnmarshalJSON,
		methodUnmarshalText,
	}
	for _, k := range methods {
		bHas := baseM.hasMethod(k)
		hHas := headM.hasMethod(k)
		if bHas == hHas {
			continue
		}
		if hHas && headM.isIgnored(k) {
			continue
		}
		if !hHas && (headM.isIgnored(k) || baseM.isIgnored(k)) {
			continue
		}
		action := "removed"
		file, line := defaultFile, defaultLine
		if hHas {
			action = "added"
			if mf, ml := headM.location(k); mf != "" {
				file = mf
				line = ml
			}
		}
		code := CodeVersionMutated
		rule := "committed-version-immutable"
		if k.isMarshal() {
			code = CodeTypeChange
			rule = "incompatible-field-type"
		}
		locDesc := ctx.evLabel
		if fieldPath != "" {
			locDesc = fmt.Sprintf("field %q on %s", fieldPath, ctx.evLabel)
		}
		out = append(out, Violation{
			Code:    code,
			Rule:    rule,
			File:    file,
			Line:    line,
			Module:  ctx.headEv.Module,
			Event:   ctx.headEv.Name,
			Version: ctx.headEv.Version,
			Field:   fieldPath,
			Message: fmt.Sprintf(
				"custom %s %s on %s affecting %s; add //%s if wire format is unchanged",
				k.name(), action, typeLabel, locDesc, ignoreCustomMarshalerToken,
			),
		})
	}
	return out
}

func marshalerTypeLabel(bs, hs *wireSchema) string {
	switch {
	case hs.displayType != "":
		return hs.displayType
	case bs.displayType != "":
		return bs.displayType
	case hs.typeKey != "":
		return hs.typeKey
	default:
		return bs.typeKey
	}
}

func compareFlatTypes(
	ctx *compareCtx,
	fieldPath string,
	headFile string,
	headLine int,
	baseUnder string,
	headUnder string,
	baseDisp string,
	headDisp string,
) []Violation {
	if baseDisp == headDisp && baseUnder != headUnder {
		baseDisp = fmt.Sprintf("%s (%s)", baseDisp, baseUnder)
		headDisp = fmt.Sprintf("%s (%s)", headDisp, headUnder)
	}
	if !areTypesWireCompatible(baseUnder, headUnder) {
		return []Violation{typeChangeViolation(ctx, fieldPath, headFile, headLine, baseDisp, headDisp)}
	}
	if baseUnder != headUnder {
		return []Violation{versionMutatedTypeViolation(ctx, fieldPath, headFile, headLine, baseDisp, headDisp)}
	}
	return nil
}

func typeChangeViolation(ctx *compareCtx, fieldPath, file string, line int, baseDisp, headDisp string) Violation {
	return Violation{
		Code:    CodeTypeChange,
		Rule:    "incompatible-field-type",
		File:    file,
		Line:    line,
		Module:  ctx.headEv.Module,
		Event:   ctx.headEv.Name,
		Version: ctx.headEv.Version,
		Field:   fieldPath,
		Message: fmt.Sprintf("field %q on %s changed type incompatibly (%s -> %s)", fieldPath, ctx.evLabel, baseDisp, headDisp),
	}
}

func versionMutatedTypeViolation(ctx *compareCtx, fieldPath, file string, line int, baseDisp, headDisp string) Violation {
	return Violation{
		Code:    CodeVersionMutated,
		Rule:    "committed-version-immutable",
		File:    file,
		Line:    line,
		Module:  ctx.headEv.Module,
		Event:   ctx.headEv.Name,
		Version: ctx.headEv.Version,
		Field:   fieldPath,
		Message: fmt.Sprintf(
			"committed %s changed field %q type from %s to %s; introduce v%d instead",
			ctx.evLabel, fieldPath, baseDisp, headDisp, ctx.headEv.Version+1,
		),
	}
}

func joinFieldPath(parent, child string) string {
	if parent == "" {
		return child
	}
	return parent + "." + child
}

func formatEventName(module, name string, version int) string {
	if module == "" {
		return fmt.Sprintf("%s v%d", name, version)
	}
	return fmt.Sprintf("%s.%s v%d", module, name, version)
}

func areTypesWireCompatible(baseType, headType string) bool {
	if baseType == headType {
		return true
	}

	if strings.HasPrefix(baseType, "*") {
		if !strings.HasPrefix(headType, "*") {
			return false
		}
		return areTypesWireCompatible(baseType[1:], headType[1:])
	}
	if strings.HasPrefix(headType, "*") {
		return areTypesWireCompatible(baseType, headType[1:])
	}

	if strings.HasPrefix(baseType, "[]") && strings.HasPrefix(headType, "[]") {
		if baseType == "[]uint8" || headType == "[]uint8" {
			return baseType == headType
		}
		return areTypesWireCompatible(baseType[2:], headType[2:])
	}

	if bk, bv, bOK := splitMapType(baseType); bOK {
		if hk, hv, hOK := splitMapType(headType); hOK {
			return bk == hk && areTypesWireCompatible(bv, hv)
		}
		return false
	}

	return isNumericWidening(baseType, headType)
}

func splitMapType(t string) (key, val string, ok bool) {
	if !strings.HasPrefix(t, "map[") {
		return "", "", false
	}
	depth := 0
	for i := len("map"); i < len(t); i++ {
		switch t[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return t[len("map["):i], t[i+1:], true
			}
		}
	}
	return "", "", false
}

var wideningTargets = map[string]map[string]bool{
	"int8":    {"int16": true, "int32": true, "int": true, "int64": true, "float32": true, "float64": true},
	"int16":   {"int32": true, "int": true, "int64": true, "float32": true, "float64": true},
	"int32":   {"int": true, "int64": true, "float64": true},
	"int":     {"int64": true},
	"uint8":   {"uint16": true, "uint32": true, "uint": true, "uint64": true, "int16": true, "int32": true, "int": true, "int64": true, "float32": true, "float64": true},
	"uint16":  {"uint32": true, "uint": true, "uint64": true, "int32": true, "int": true, "int64": true, "float32": true, "float64": true},
	"uint32":  {"uint": true, "uint64": true, "int64": true, "float64": true},
	"uint":    {"uint64": true},
	"float32": {"float64": true},
}

func isNumericWidening(baseType, headType string) bool {
	targets, ok := wideningTargets[baseType]
	if !ok {
		return false
	}
	return targets[headType]
}
