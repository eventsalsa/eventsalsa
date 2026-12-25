package eventcheck

import (
	"fmt"
	"strings"
)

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
	headByWire := make(map[string]FieldInfo, len(headEv.Fields))
	headNameCount := make(map[string]int, len(headEv.Fields))
	for _, hf := range headEv.Fields {
		headByWire[hf.WireKey] = hf
		headNameCount[hf.Name]++
	}

	baseByWire := make(map[string]FieldInfo, len(baseEv.Fields))
	baseNameCount := make(map[string]int, len(baseEv.Fields))
	for _, bf := range baseEv.Fields {
		baseByWire[bf.WireKey] = bf
		baseNameCount[bf.Name]++
	}

	headByUniqueName := make(map[string]FieldInfo, len(headEv.Fields))
	for _, hf := range headEv.Fields {
		if headNameCount[hf.Name] == 1 && baseNameCount[hf.Name] == 1 {
			headByUniqueName[hf.Name] = hf
		}
	}

	evLabel := formatEventName(headEv.Module, headEv.Name, headEv.Version)
	var violations []Violation
	reportedRenameTargets := make(map[string]bool)

	for i := range baseEv.Fields {
		bf := &baseEv.Fields[i]
		hf, ok := headByWire[bf.WireKey]
		if !ok {
			v := Violation{
				Code:    CodeFieldRemoved,
				Rule:    "field-removed-or-renamed",
				File:    headEv.File,
				Line:    headEv.Line,
				Module:  headEv.Module,
				Event:   headEv.Name,
				Version: headEv.Version,
				Field:   bf.WireKey,
				Message: fmt.Sprintf("persisted JSON wire key %q was removed from %s", bf.WireKey, evLabel),
			}
			if renamed, hasGoName := headByUniqueName[bf.Name]; hasGoName {
				v.Line = renamed.Line
				v.Message = fmt.Sprintf("persisted JSON wire key %q on %s was renamed to %q", bf.WireKey, evLabel, renamed.WireKey)
				reportedRenameTargets[renamed.WireKey] = true
			}
			violations = append(violations, v)
			continue
		}

		violations = append(violations, compareMatchedField(headEv, evLabel, bf, &hf)...)
	}

	for _, hf := range headEv.Fields {
		if _, exists := baseByWire[hf.WireKey]; exists {
			continue
		}
		if reportedRenameTargets[hf.WireKey] {
			continue
		}
		violations = append(violations, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  headEv.Module,
			Event:   headEv.Name,
			Version: headEv.Version,
			Field:   hf.WireKey,
			Message: fmt.Sprintf(
				"committed %s added field %q (%s); introduce v%d instead of mutating v%d",
				evLabel, hf.WireKey, hf.Type, headEv.Version+1, headEv.Version,
			),
		})
	}

	return violations
}

func compareMatchedField(headEv *EventInfo, evLabel string, bf, hf *FieldInfo) []Violation {
	var out []Violation

	switch {
	case bf.JSONString != hf.JSONString:
		out = append(out, Violation{
			Code:    CodeTypeChange,
			Rule:    "incompatible-field-type",
			File:    hf.File,
			Line:    hf.Line,
			Module:  headEv.Module,
			Event:   headEv.Name,
			Version: headEv.Version,
			Field:   hf.WireKey,
			Message: fmt.Sprintf("field %q on %s changed json string encoding option (wire-incompatible)", hf.WireKey, evLabel),
		})
	case !areTypesWireCompatible(bf.UnderlyingType, hf.UnderlyingType):
		out = append(out, Violation{
			Code:    CodeTypeChange,
			Rule:    "incompatible-field-type",
			File:    hf.File,
			Line:    hf.Line,
			Module:  headEv.Module,
			Event:   headEv.Name,
			Version: headEv.Version,
			Field:   hf.WireKey,
			Message: fmt.Sprintf("field %q on %s changed type incompatibly (%s -> %s)", hf.WireKey, evLabel, bf.Type, hf.Type),
		})
	case bf.UnderlyingType != hf.UnderlyingType:
		out = append(out, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  headEv.Module,
			Event:   headEv.Name,
			Version: headEv.Version,
			Field:   hf.WireKey,
			Message: fmt.Sprintf(
				"committed %s changed field %q type from %s to %s; introduce v%d instead",
				evLabel, hf.WireKey, bf.Type, hf.Type, headEv.Version+1,
			),
		})
	}

	if bf.OmitEmpty != hf.OmitEmpty || bf.OmitZero != hf.OmitZero {
		out = append(out, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  headEv.Module,
			Event:   headEv.Name,
			Version: headEv.Version,
			Field:   hf.WireKey,
			Message: fmt.Sprintf(
				"committed %s altered omitempty/omitzero tag options on field %q; introduce v%d instead",
				evLabel, hf.WireKey, headEv.Version+1,
			),
		})
	}

	if bf.Name != hf.Name {
		out = append(out, Violation{
			Code:    CodeVersionMutated,
			Rule:    "committed-version-immutable",
			File:    hf.File,
			Line:    hf.Line,
			Module:  headEv.Module,
			Event:   headEv.Name,
			Version: headEv.Version,
			Field:   hf.WireKey,
			Message: fmt.Sprintf(
				"committed %s renamed Go field %s to %s (wire key %q); introduce v%d instead",
				evLabel, bf.Name, hf.Name, hf.WireKey, headEv.Version+1,
			),
		})
	}

	return out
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
