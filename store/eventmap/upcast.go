package eventmap

import (
	"fmt"
	"go/token"
	"sort"
	"strings"
)

// UpcastSpec identifies a declarative event schema upcast rule passed to eventmap-gen.
//
// When FromVersion and ToVersion are both 0 ("Event"), eventmap-gen generates
// consecutive upcast hooks across every discovered version of Event (requiring
// at least two versions). When both are positive ("Event.vM->vN"), it generates
// a single explicit step from vM to vN.
type UpcastSpec struct {
	Event       string
	FromVersion int
	ToVersion   int
}

type upcastStep struct {
	eventName string
	fromEvent *EventInfo
	toEvent   *EventInfo
	fieldName string
}

type upcastPlan struct {
	bySource map[eventKey]upcastStep
	steps    []upcastStep
}

// ParseUpcastSpec parses a single upcast spec of the form "Event" or "Event.vM->vN".
func ParseUpcastSpec(raw string) (UpcastSpec, error) {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: empty spec", raw)
	}

	if !strings.Contains(spec, ".") {
		if !token.IsIdentifier(spec) {
			return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: invalid event identifier", raw)
		}
		return UpcastSpec{Event: spec}, nil
	}

	eventName, rest, ok := strings.Cut(spec, ".")
	if !ok || !token.IsIdentifier(eventName) {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: expected Event or Event.vM->vN", raw)
	}
	if strings.Contains(rest, ".") {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: expected Event or Event.vM->vN", raw)
	}

	fromStr, toStr, hasArrow := strings.Cut(rest, "->")
	if !hasArrow || strings.Contains(toStr, "->") {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: expected Event or Event.vM->vN", raw)
	}

	fromVer, err := parseSpecVersion(fromStr)
	if err != nil {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: %w", raw, err)
	}
	toVer, err := parseSpecVersion(toStr)
	if err != nil {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: %w", raw, err)
	}
	if toVer <= fromVer {
		return UpcastSpec{}, fmt.Errorf("malformed upcast spec %q: target version v%d must be greater than source version v%d", raw, toVer, fromVer)
	}

	return UpcastSpec{
		Event:       eventName,
		FromVersion: fromVer,
		ToVersion:   toVer,
	}, nil
}

// ParseUpcastSpecs parses a comma-separated list of upcast specs.
// An empty string returns nil without error.
func ParseUpcastSpecs(raw string) ([]UpcastSpec, error) {
	if raw == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	specs := make([]UpcastSpec, 0, len(parts))
	for _, part := range parts {
		spec, err := ParseUpcastSpec(part)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}

	return specs, nil
}

func formatUpcastSpec(spec UpcastSpec) string {
	if spec.FromVersion == 0 && spec.ToVersion == 0 {
		return spec.Event
	}
	return fmt.Sprintf("%s.v%d->v%d", spec.Event, spec.FromVersion, spec.ToVersion)
}

func validateUpcastSpecShape(spec UpcastSpec) error {
	if !token.IsIdentifier(spec.Event) {
		return fmt.Errorf("malformed upcast spec: invalid event name %q", spec.Event)
	}
	if spec.FromVersion == 0 && spec.ToVersion == 0 {
		return nil
	}
	if spec.FromVersion < 1 || spec.ToVersion < 1 {
		return fmt.Errorf("malformed upcast spec %s: both source and target versions must be >= 1", formatUpcastSpec(spec))
	}
	if spec.ToVersion <= spec.FromVersion {
		return fmt.Errorf("malformed upcast spec %s: target version v%d must be greater than source version v%d", formatUpcastSpec(spec), spec.ToVersion, spec.FromVersion)
	}
	return nil
}

func (g *Generator) resolveUpcasts() (*upcastPlan, error) {
	if len(g.config.Upcasts) == 0 {
		return nil, nil
	}

	eventsByName := make(map[string][]*EventInfo)
	for i := range g.events {
		ev := &g.events[i]
		eventsByName[ev.Name] = append(eventsByName[ev.Name], ev)
	}
	for name := range eventsByName {
		sort.Slice(eventsByName[name], func(i, j int) bool {
			return eventsByName[name][i].Version < eventsByName[name][j].Version
		})
	}

	bySource := make(map[eventKey]upcastStep)
	for _, spec := range g.config.Upcasts {
		if err := applyUpcastSpec(spec, eventsByName, bySource); err != nil {
			return nil, err
		}
	}

	steps := sortedUpcastSteps(bySource)
	return &upcastPlan{
		bySource: bySource,
		steps:    steps,
	}, nil
}

func applyUpcastSpec(spec UpcastSpec, eventsByName map[string][]*EventInfo, bySource map[eventKey]upcastStep) error {
	if err := validateUpcastSpecShape(spec); err != nil {
		return err
	}

	versions := eventsByName[spec.Event]
	if len(versions) == 0 {
		return fmt.Errorf("unknown event %q in upcast spec %s", spec.Event, formatUpcastSpec(spec))
	}

	if spec.FromVersion == 0 && spec.ToVersion == 0 {
		if len(versions) < 2 {
			return fmt.Errorf("upcast spec %s requires at least 2 discovered versions, found %d", spec.Event, len(versions))
		}
		for i := 0; i < len(versions)-1; i++ {
			if err := addUpcastStep(bySource, versions[i], versions[i+1]); err != nil {
				return err
			}
		}
		return nil
	}

	fromEv := findEventVersion(versions, spec.FromVersion)
	if fromEv == nil {
		return fmt.Errorf("unknown source version v%d for event %q in upcast spec %s", spec.FromVersion, spec.Event, formatUpcastSpec(spec))
	}
	toEv := findEventVersion(versions, spec.ToVersion)
	if toEv == nil {
		return fmt.Errorf("unknown target version v%d for event %q in upcast spec %s", spec.ToVersion, spec.Event, formatUpcastSpec(spec))
	}
	return addUpcastStep(bySource, fromEv, toEv)
}

func findEventVersion(versions []*EventInfo, target int) *EventInfo {
	for _, ev := range versions {
		if ev.Version == target {
			return ev
		}
	}
	return nil
}

func addUpcastStep(bySource map[eventKey]upcastStep, from, to *EventInfo) error {
	ek := eventKey{name: from.Name, version: from.Version}
	if existing, exists := bySource[ek]; exists {
		if existing.toEvent.Version == to.Version {
			return fmt.Errorf("duplicate upcast step %s.v%d->v%d", from.Name, from.Version, to.Version)
		}
		return fmt.Errorf("conflicting upcast steps for %s v%d: v%d and v%d", from.Name, from.Version, existing.toEvent.Version, to.Version)
	}
	bySource[ek] = upcastStep{
		eventName: from.Name,
		fromEvent: from,
		toEvent:   to,
		fieldName: fmt.Sprintf("%sV%dToV%d", from.Name, from.Version, to.Version),
	}
	return nil
}

func sortedUpcastSteps(bySource map[eventKey]upcastStep) []upcastStep {
	steps := make([]upcastStep, 0, len(bySource))
	for _, step := range bySource {
		steps = append(steps, step)
	}
	sort.Slice(steps, func(i, j int) bool {
		if steps[i].eventName != steps[j].eventName {
			return steps[i].eventName < steps[j].eventName
		}
		if steps[i].fromEvent.Version != steps[j].fromEvent.Version {
			return steps[i].fromEvent.Version < steps[j].fromEvent.Version
		}
		return steps[i].toEvent.Version < steps[j].toEvent.Version
	})
	return steps
}

func isUpcastSource(up *upcastPlan, eventName string, version int) bool {
	if up == nil {
		return false
	}
	_, ok := up.bySource[eventKey{name: eventName, version: version}]
	return ok
}

func (up *upcastPlan) chainFrom(eventName string, version int) []upcastStep {
	if up == nil {
		return nil
	}
	var chain []upcastStep
	cur := version
	for {
		step, ok := up.bySource[eventKey{name: eventName, version: cur}]
		if !ok {
			return chain
		}
		chain = append(chain, step)
		cur = step.toEvent.Version
	}
}

func (up *upcastPlan) terminalEvent(ev *EventInfo) *EventInfo {
	chain := up.chainFrom(ev.Name, ev.Version)
	if len(chain) == 0 {
		return ev
	}
	return chain[len(chain)-1].toEvent
}

func (up *upcastPlan) generateUpcastersType(aliases map[string]string) (string, error) {
	var sb strings.Builder

	sb.WriteString("// Upcasters holds compile-time-typed version-to-version event upcast hooks.\n")
	sb.WriteString("type Upcasters struct {\n")
	for _, step := range up.steps {
		fromAlias, err := eventPkgAlias(step.fromEvent, aliases)
		if err != nil {
			return "", err
		}
		toAlias, err := eventPkgAlias(step.toEvent, aliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\t%s func(%s.%s) (%s.%s, error)\n",
			step.fieldName, fromAlias, step.fromEvent.Name, toAlias, step.toEvent.Name)
	}
	sb.WriteString("}\n\n")

	sb.WriteString("// Validate verifies that all required upcast callbacks are non-nil.\n")
	sb.WriteString("//\n")
	sb.WriteString("//nolint:gocritic // hugeParam: matches value construction ergonomics\n")
	sb.WriteString("func (u Upcasters) Validate() error {\n")
	for _, step := range up.steps {
		fmt.Fprintf(&sb, "\tif u.%s == nil {\n", step.fieldName)
		fmt.Fprintf(&sb, "\t\treturn fmt.Errorf(\"upcaster %s: callback must not be nil\")\n", step.fieldName)
		sb.WriteString("\t}\n")
	}
	sb.WriteString("\treturn nil\n}")

	return sb.String(), nil
}

func writeUpcastChain(sb *strings.Builder, up *upcastPlan, receiver string, ev *EventInfo) {
	chain := up.chainFrom(ev.Name, ev.Version)
	if len(chain) == 0 {
		sb.WriteString("\t\t\treturn e, nil\n")
		return
	}

	curVar := "e"
	for i, step := range chain {
		nextVar := fmt.Sprintf("u%d", i+1)
		fmt.Fprintf(sb, "\t\t\t%s, err := %s.%s(%s)\n", nextVar, receiver, step.fieldName, curVar)
		sb.WriteString("\t\t\tif err != nil {\n")
		fmt.Fprintf(sb, "\t\t\t\treturn nil, fmt.Errorf(\"failed to upcast %s v%d -> v%d: %%w\", err)\n",
			step.eventName, step.fromEvent.Version, step.toEvent.Version)
		sb.WriteString("\t\t\t}\n")
		curVar = nextVar
	}
	fmt.Fprintf(sb, "\t\t\treturn %s, nil\n", curVar)
}

func (g *Generator) generateDecoderCode(up *upcastPlan, aliases map[string]string) (string, error) {
	var sb strings.Builder

	upcastersCode, err := up.generateUpcastersType(aliases)
	if err != nil {
		return "", err
	}
	sb.WriteString(upcastersCode)
	sb.WriteString("\n\n")

	sb.WriteString(`// Decoder converts persisted events into domain events, applying configured
// upcast chains deterministically so callers receive the latest version.
type Decoder struct {
	upcasters Upcasters
}

// NewDecoder validates upcasters and returns a configured Decoder.
//
//nolint:gocritic // hugeParam: matches value construction ergonomics
func NewDecoder(upcasters Upcasters) (*Decoder, error) {
	if err := upcasters.Validate(); err != nil {
		return nil, err
	}
	return &Decoder{upcasters: upcasters}, nil
}

// Decode converts a single persisted event into a domain event, upcasting
// older versions through their configured chains.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func (d *Decoder) Decode(pe store.PersistedEvent) (any, error) {
	if d == nil {
		return nil, fmt.Errorf("decoder must not be nil")
	}

	switch pe.EventType {
`)

	eventsByType := groupSortedEvents(g.events)
	eventTypes := sortedEventTypeNames(eventsByType)

	for _, eventType := range eventTypes {
		versions := eventsByType[eventType]
		fmt.Fprintf(&sb, "\tcase %q:\n", eventType)
		sb.WriteString("\t\tswitch pe.EventVersion {\n")

		for i := range versions {
			ev := &versions[i]
			alias, err := eventPkgAlias(ev, aliases)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&sb, "\t\tcase %d:\n", ev.Version)
			fmt.Fprintf(&sb, "\t\t\tvar e %s.%s\n", alias, ev.Name)
			sb.WriteString("\t\t\tif err := json.Unmarshal(pe.Payload, &e); err != nil {\n")
			fmt.Fprintf(&sb, "\t\t\t\treturn nil, fmt.Errorf(\"failed to unmarshal %s v%d: %%w\", err)\n", ev.Name, ev.Version)
			sb.WriteString("\t\t\t}\n")
			writeUpcastChain(&sb, up, "d.upcasters", ev)
		}

		sb.WriteString("\t\tdefault:\n")
		fmt.Fprintf(&sb, "\t\t\treturn nil, fmt.Errorf(\"%%w: unknown version %%d for event type %s\", store.ErrUnknownEvent, pe.EventVersion)\n",
			eventType)
		sb.WriteString("\t\t}\n")
	}

	sb.WriteString(`	default:
		return nil, fmt.Errorf("%w: unknown event type %s", store.ErrUnknownEvent, pe.EventType)
	}
}

// DecodeWith decodes a single persisted event into type T using d.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func DecodeWith[T any](d *Decoder, pe store.PersistedEvent) (T, error) {
	var zero T
	if d == nil {
		return zero, fmt.Errorf("decoder must not be nil")
	}

	domainEvent, err := d.Decode(pe)
	if err != nil {
		return zero, err
	}

	typedEvent, ok := domainEvent.(T)
	if !ok {
		return zero, fmt.Errorf(
			"event %s v%d has type %T, want %s",
			pe.EventType, pe.EventVersion, domainEvent, reflect.TypeFor[T](),
		)
	}

	return typedEvent, nil
}

// DecodeEventsWith decodes a slice of persisted events into []T using d.
func DecodeEventsWith[T any](d *Decoder, events []store.PersistedEvent) ([]T, error) {
	if d == nil {
		return nil, fmt.Errorf("decoder must not be nil")
	}

	result := make([]T, 0, len(events))
	for i, pe := range events {
		typedEvent, err := DecodeWith[T](d, pe)
		if err != nil {
			return nil, fmt.Errorf("failed to decode event at index %d: %w", i, err)
		}
		result = append(result, typedEvent)
	}
	return result, nil
}`)

	return sb.String(), nil
}

func (g *Generator) generateCodeWithUpcasts(up *upcastPlan) (string, error) {
	aliases, paths, err := g.resolveImportAliases()
	if err != nil {
		return "", err
	}
	var sb strings.Builder

	sb.WriteString(g.generateHeader())
	sb.WriteString("\n\n")
	sb.WriteString(g.generateImportsWithAliases(aliases, paths))
	sb.WriteString("\n\n")
	sb.WriteString(g.generateOptionsType())
	sb.WriteString("\n\n")
	decoderCode, err := g.generateDecoderCode(up, aliases)
	if err != nil {
		return "", err
	}
	sb.WriteString(decoderCode)
	sb.WriteString("\n\n")
	eventTypeOf, err := g.generateEventTypeOfWithAliases(aliases)
	if err != nil {
		return "", err
	}
	sb.WriteString(eventTypeOf)
	sb.WriteString("\n\n")
	sb.WriteString(g.generateMarshalEvent())
	sb.WriteString("\n\n")
	toESEvents, err := g.generateToESEventsWithPlan(false, aliases)
	if err != nil {
		return "", err
	}
	sb.WriteString(toESEvents)
	sb.WriteString("\n\n")
	fromESEvents, err := g.generateFromESEventsWithPlans(nil, up, aliases)
	if err != nil {
		return "", err
	}
	sb.WriteString(fromESEvents)
	sb.WriteString("\n\n")
	helpers, err := g.generateTypeHelpersWithCustom(nil, up, aliases)
	if err != nil {
		return "", err
	}
	sb.WriteString(helpers)

	return sb.String(), nil
}

func (g *Generator) generateTestCodeWithUpcasts(up *upcastPlan) (string, error) {
	aliases, paths, err := g.resolveImportAliases()
	if err != nil {
		return "", err
	}
	var sb strings.Builder

	fmt.Fprintf(&sb, `// Code generated by eventmap-gen. DO NOT EDIT.

package %s

import (
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/store"
`, g.config.PackageName)

	if len(paths) > 0 {
		sb.WriteString("\n")
		for _, p := range paths {
			fmt.Fprintf(&sb, "\t%s %q\n", aliases[p], p)
		}
	}

	sb.WriteString(")\n\n")
	var nonUpcasted []EventInfo
	var upcasted []EventInfo
	for i := range g.events {
		ev := g.events[i]
		if isUpcastSource(up, ev.Name, ev.Version) {
			upcasted = append(upcasted, ev)
		} else {
			nonUpcasted = append(nonUpcasted, ev)
		}
	}

	sections := []func() (string, error){
		func() (string, error) { return g.generateTestEventTypeOfWithAliases(aliases) },
	}
	if len(g.events) > 0 {
		first := &g.events[0]
		sections = append(sections,
			func() (string, error) { return generateTestMarshalEventFor(first, aliases) },
			func() (string, error) { return generateTestToESEventsFor(first, aliases) },
		)
	}
	if len(nonUpcasted) > 0 {
		first := &nonUpcasted[0]
		sections = append(sections,
			func() (string, error) { return generateTestFromESEventsFor(first, aliases) },
			func() (string, error) { return generateTestFromESEventAsFor(first, aliases) },
		)
	}
	if len(g.events) > 0 {
		first := &g.events[0]
		sections = append(sections,
			func() (string, error) { return generateTestOptionsFor(first, aliases) },
		)
	}
	if len(nonUpcasted) > 0 {
		first := &nonUpcasted[0]
		sections = append(sections,
			func() (string, error) { return generateTestTypeHelpersFor(first, aliases) },
		)
	}
	sections = append(sections,
		func() (string, error) { return g.generateTestDecoderUpcasts(up, upcasted, aliases) },
		g.generateTestErrorCases,
	)

	if err := writeSections(&sb, sections...); err != nil {
		return "", err
	}

	return sb.String(), nil
}

func (g *Generator) generateTestDecoderUpcasts(up *upcastPlan, upcasted []EventInfo, aliases map[string]string) (string, error) {
	var sb strings.Builder
	sb.WriteString(`// TestDecoderUpcasts verifies NewDecoder validation, legacy fail-closed checks, and upcast chaining.
func TestDecoderUpcasts(t *testing.T) {
	if _, err := NewDecoder(Upcasters{}); err == nil {
		t.Fatal("NewDecoder expected error when upcast callbacks are nil")
	}

	upcasters := Upcasters{
`)
	for _, step := range up.steps {
		fromAlias, err := eventPkgAlias(step.fromEvent, aliases)
		if err != nil {
			return "", err
		}
		toAlias, err := eventPkgAlias(step.toEvent, aliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\t\t%s: func(_ %s.%s) (%s.%s, error) { return %s.%s{}, nil },\n",
			step.fieldName, fromAlias, step.fromEvent.Name, toAlias, step.toEvent.Name, toAlias, step.toEvent.Name)
	}
	sb.WriteString(`	}

	dec, err := NewDecoder(upcasters)
	if err != nil {
		t.Fatalf("NewDecoder() failed: %v", err)
	}
`)

	for i := range upcasted {
		ev := &upcasted[i]
		term := up.terminalEvent(ev)
		termAlias, err := eventPkgAlias(term, aliases)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "\tt.Run(%q, func(t *testing.T) {\n", fmt.Sprintf("%sV%d", ev.Name, ev.Version))
		sb.WriteString("\t\tpe := store.PersistedEvent{\n")
		sb.WriteString("\t\t\tCreatedAt:      time.Now(),\n")
		sb.WriteString("\t\t\tStreamType:     \"TestStream\",\n")
		fmt.Fprintf(&sb, "\t\t\tEventType:      %q,\n", ev.Name)
		sb.WriteString("\t\t\tStreamID:       uuid.New().String(),\n")
		sb.WriteString("\t\t\tPayload:        []byte(\"{}\"),\n")
		sb.WriteString("\t\t\tMetadata:       []byte(\"{}\"),\n")
		sb.WriteString("\t\t\tGlobalPosition: 1,\n")
		sb.WriteString("\t\t\tStreamVersion:  1,\n")
		fmt.Fprintf(&sb, "\t\t\tEventVersion:   %d,\n", ev.Version)
		sb.WriteString("\t\t\tEventID:        uuid.New(),\n")
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t\tif _, err := FromESEvent(pe); err == nil {\n")
		sb.WriteString("\t\t\tt.Error(\"FromESEvent expected fail-closed error for upcasted event\")\n")
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tif _, err := From%sV%d(pe); err == nil {\n", ev.Name, ev.Version)
		fmt.Fprintf(&sb, "\t\t\tt.Error(\"From%sV%d expected fail-closed error for upcasted event\")\n", ev.Name, ev.Version)
		sb.WriteString("\t\t}\n")
		fmt.Fprintf(&sb, "\t\tif _, err := DecodeWith[%s.%s](dec, pe); err != nil {\n", termAlias, term.Name)
		sb.WriteString("\t\t\tt.Fatalf(\"DecodeWith() failed: %v\", err)\n")
		sb.WriteString("\t\t}\n")
		sb.WriteString("\t})\n")
	}

	sb.WriteString("}")
	return sb.String(), nil
}
