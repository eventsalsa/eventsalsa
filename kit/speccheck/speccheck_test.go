package speccheck_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit/speccheck"
)

func writeSpecFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func hasCode(vs []speccheck.Violation, code string) bool {
	for _, v := range vs {
		if v.Code == code {
			return true
		}
	}
	return false
}

func TestCheck_ValidStrictBundlePasses(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/infra.md", "# Service Infra\n- Shared pgxpool MaxConns = 40\n")
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  command PlaceOrder {\n    aggregate Order\n  }\n  actor Customer {\n    dispatches PlaceOrder\n  }\n  external Gateway\n}\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", "# Ordering Domain\n1. Order must be positive.\n\n    - See [Refunds](refunds.md#rules)\n    - See [Adjustments][adj]\n\n[adj]: adjustments.md\n")
	writeSpecFile(t, dir, "specs/ordering/refunds.md", "# Refunds\n## Rules\n1. Refund requires paid order.\n")
	writeSpecFile(t, dir, "specs/ordering/adjustments.md", "# Adjustments\n## Rules\n1. Positive adjustments require manager approval.\n")
	writeSpecFile(t, dir, "specs/ordering/refunds.choreo", "context ordering {\n  command RefundOrder {\n    aggregate Order\n  }\n  actor Customer {\n    dispatches RefundOrder\n  }\n  external RefundWebhook {\n    dispatches RefundOrder via \"Refund Webhook ACL\"\n  }\n}\n")
	writeSpecFile(t, dir, "specs/ordering/infra.md", "# Ordering Infra\n- State-based persistence.\n")
	writeSpecFile(t, dir, "specs/ordering/scenarios/place_order.choreo", "scenario \"place\" {\n  step ordering.PlaceOrder by Customer\n}\n")
	writeSpecFile(t, dir, "specs/journeys/checkout.choreo", "scenario \"checkout\" {\n  step ordering.PlaceOrder by Customer\n}\n")
	writeSpecFile(t, dir, "specs/journeys/checkout.md", "# Checkout SLA\nEnd-to-end payment settles within 30s.\n")

	vs, err := speccheck.Check(speccheck.Options{Dir: dir})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	if vs == nil {
		t.Fatal("expected non-nil empty Violations slice")
	}
	if len(vs) != 0 {
		t.Fatalf("expected 0 violations on valid bundle, got: %v", vs)
	}
}

func TestCheck_AllowlistRejectsArbitraryActorsFileAndRootDomainFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/actors.choreo", "actor Customer\n")
	writeSpecFile(t, dir, "specs/domain.md", "# Root God Doc\n")
	writeSpecFile(t, dir, "specs/brief.md", "# Brief\n")
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", "# Ordering\n1. Rule\n")
	writeSpecFile(t, dir, "specs/ordering/scenarios/place.md", "# Scenario MD\n")
	writeSpecFile(t, dir, "specs/extra.choreo", "scenario \"stray\" {}\n")

	strictVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	var actorsRejected, extraRejected bool
	for _, v := range strictVs {
		if v.Code == "SPEC005" {
			t.Fatalf("SPEC005 must never be emitted, got: %v", v)
		}
		if v.Code == speccheck.CodeDisallowedPath && strings.Contains(v.File, "actors.choreo") {
			actorsRejected = true
		}
		if v.Code == speccheck.CodeDisallowedPath && strings.Contains(v.File, "extra.choreo") {
			extraRejected = true
		}
	}
	if !actorsRejected || !extraRejected {
		t.Fatalf("expected SPEC001 for both actors.choreo and extra.choreo in strict mode, got: %v", strictVs)
	}

	looseVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelLoose})
	if err != nil {
		t.Fatalf("Check loose: %v", err)
	}
	// In loose mode, stray .choreo files (including actors.choreo and extra.choreo) are allowed while disallowed .md paths still fail SPEC001.
	for _, v := range looseVs {
		if strings.Contains(v.File, ".choreo") {
			t.Fatalf("did not expect .choreo violation in loose mode, got: %v", v)
		}
	}
	if len(looseVs) != 3 {
		t.Fatalf("expected 3 disallowed .md path violations in loose mode (domain.md, brief.md, scenarios/place.md), got %d: %v", len(looseVs), looseVs)
	}
}

func TestCheck_OpenDecisionsAndFencedBlocks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", "# Ordering\n```markdown\n## Open Decisions\nIgnored inside fence\n```\n    ## Open Decisions\n    See [ignored](missing_in_indent.md)\n1. Example:\n\n    ```md\n    ## Open Decisions\n    ```\n\n## Open Decisions\nTBD threshold\n")

	for _, lvl := range []speccheck.Level{speccheck.LevelStrict, speccheck.LevelLoose} {
		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: lvl})
		if err != nil {
			t.Fatalf("Check(%s): %v", lvl, err)
		}
		var openCount int
		for _, v := range vs {
			if v.Code == speccheck.CodeBrokenOrOrphan {
				t.Fatalf("level %s: unexpected broken link violation in indented code: %v", lvl, v)
			}
			if v.Code == speccheck.CodeOpenDecisions {
				openCount++
				if v.Line != 14 {
					t.Errorf("expected Open Decisions on line 14, got line %d", v.Line)
				}
			}
		}
		wantOpen := 1
		if lvl == speccheck.LevelLoose {
			wantOpen = 0
		}
		if openCount != wantOpen {
			t.Fatalf("level %s: expected %d SPEC002 violation(s), got %d (%v)", lvl, wantOpen, openCount, vs)
		}
	}
}

func TestCheck_LinksAndOrphans(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", "# Ordering\nSee `[ignored](missing_in_code.md)` and [Broken](missing.md) and [HTTP](https://example.com) and `#local`.\n")
	writeSpecFile(t, dir, "specs/ordering/unlinked.md", "# Unlinked split\n")
	writeSpecFile(t, dir, "specs/journeys/orphan.md", "# Orphan journey\n")

	strictVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	var broken, unlinked, orphan bool
	for _, v := range strictVs {
		if v.Code != speccheck.CodeBrokenOrOrphan {
			continue
		}
		switch {
		case strings.Contains(v.Message, "missing.md"):
			broken = true
		case strings.Contains(v.Message, "unlinked.md"):
			unlinked = true
		case strings.Contains(v.Message, "orphan.md"):
			orphan = true
		}
	}
	if !broken || !unlinked || !orphan {
		t.Fatalf("expected broken, unlinked, and orphan SPEC003 violations, got: %v", strictVs)
	}

	looseVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelLoose})
	if err != nil {
		t.Fatalf("Check loose: %v", err)
	}
	if len(looseVs) != 1 || !strings.Contains(looseVs[0].Message, "missing.md") {
		t.Fatalf("loose mode should catch broken link missing.md only, got: %v", looseVs)
	}
}

func TestCheck_ContextParityAndNoSPEC005(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "actor LegacyTopLevel\nexternal LegacyExt\ncontext ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n  external Gateway\n}\ncontext billing {\n  aggregate Invoice\n}\n")
	writeSpecFile(t, dir, "specs/legacy/domain.md", "# Stale context directory\n")

	vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	if hasCode(vs, "SPEC005") {
		t.Fatalf("expected zero SPEC005 violations, got: %v", vs)
	}
	var missingOrderingMD, missingBillingChoreo, staleLegacyDir bool
	for _, v := range vs {
		if v.Code != speccheck.CodeContextMismatch {
			continue
		}
		switch {
		case strings.Contains(v.Message, "specs/ordering/domain.md"):
			missingOrderingMD = true
		case strings.Contains(v.Message, "specs/billing/billing.choreo"):
			missingBillingChoreo = true
		case strings.Contains(v.Message, "specs/legacy/"):
			staleLegacyDir = true
		}
	}
	if !missingOrderingMD || !missingBillingChoreo || !staleLegacyDir {
		t.Fatalf("expected missing ordering domain.md, missing billing.choreo, and stale legacy dir, got: %v", vs)
	}
}

func TestCheck_WithEventSourcingExamplePassesStrictAndLoose(t *testing.T) {
	t.Parallel()

	exampleSpecs := filepath.Join("..", "..", "choreo", "examples", "with-event-sourcing", "specs")
	if _, err := os.Stat(exampleSpecs); err != nil {
		t.Skipf("with-event-sourcing specs not present: %v", err)
	}

	looseVs, err := speccheck.Check(speccheck.Options{
		Specs: exampleSpecs,
		Level: speccheck.LevelLoose,
	})
	if err != nil {
		t.Fatalf("Check loose on example: %v", err)
	}
	if len(looseVs) != 0 {
		t.Fatalf("expected 0 violations in loose mode on with-event-sourcing, got: %v", looseVs)
	}

	strictVs, err := speccheck.Check(speccheck.Options{
		Specs: exampleSpecs,
		Level: speccheck.LevelStrict,
	})
	if err != nil {
		t.Fatalf("Check strict on example: %v", err)
	}
	if len(strictVs) != 0 {
		t.Fatalf("expected 0 violations in strict mode on with-event-sourcing, got: %v", strictVs)
	}
}

func TestCheck_RelativeSpecsResolutionUnterminatedStringAndContextPlacement(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	writeSpecFile(t, base, "specs/unscoped_file.txt", "keep\n")
	writeSpecFile(t, base, "svc/specs/ordering/billing_misplaced.choreo", "context billing { aggregate Invoice }\n")
	writeSpecFile(t, base, "svc/specs/ordering/ordering.choreo", "// unterminated string should not swallow declarations on subsequent lines\n\"unterminated\ncontext ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n\"second unterminated\ncontext after_unterm { aggregate Recover }\n")
	writeSpecFile(t, base, "svc/specs/ordering/domain.md", "# Ordering\n1. Valid.\n")
	writeSpecFile(t, base, "svc/specs/ordering/scenarios/s.choreo", "context phantom {\n  aggregate Ghost\n}\n")
	writeSpecFile(t, base, "svc/specs/openapi.yaml", "openapi: 3.1.0\n")

	// When passing Dir + relative Specs from another CWD, baseDir/Specs resolves first without touching base/specs.
	vs, err := speccheck.Check(speccheck.Options{
		Dir:   filepath.Join(base, "svc"),
		Specs: "specs",
	})
	if err != nil {
		t.Fatalf("Check svc/specs: %v", err)
	}
	var badBillingCtx, badScenarioCtx, missingBilling, recoveredCtx, orderingMisplaced bool
	for _, v := range vs {
		if v.Code == "SPEC005" {
			t.Fatalf("SPEC005 must never be emitted, got: %v", v)
		}
		if v.Code != speccheck.CodeContextMismatch {
			continue
		}
		if strings.Contains(v.File, "billing_misplaced.choreo") && strings.Contains(v.Message, "must be declared under specs/billing/") {
			badBillingCtx = true
		}
		if strings.Contains(v.File, "scenarios/s.choreo") && strings.Contains(v.Message, "must be declared under specs/phantom/") {
			badScenarioCtx = true
		}
		if strings.Contains(v.Message, "specs/billing/billing.choreo") {
			missingBilling = true
		}
		if v.Context == "after_unterm" && v.Line == 8 {
			recoveredCtx = true
		}
		if v.Context == "ordering" {
			orderingMisplaced = true
		}
	}
	if !badBillingCtx || !badScenarioCtx || !missingBilling || !recoveredCtx || orderingMisplaced {
		t.Fatalf("unexpected context placement or unterminated-string recovery results (billing=%v scenario=%v missingBilling=%v recoveredCtx=%v orderingMisplaced=%v): %v", badBillingCtx, badScenarioCtx, missingBilling, recoveredCtx, orderingMisplaced, vs)
	}

	// Empty-of-choreo/md specs directory under auto-discovery must not crash strict mode.
	nonSpecDir := t.TempDir()
	writeSpecFile(t, nonSpecDir, "specs/openapi.yaml", "openapi: 3.1.0\n")
	nonSpecVs, err := speccheck.Check(speccheck.Options{Dir: nonSpecDir})
	if err != nil {
		t.Fatalf("Check auto non-choreo specs: %v", err)
	}
	if len(nonSpecVs) != 0 {
		t.Fatalf("expected 0 violations on specs dir with only openapi.yaml, got: %v", nonSpecVs)
	}
}

func TestCheck_RelativeSpecsPrefersDirOverCWD(t *testing.T) {
	base := t.TempDir()
	writeSpecFile(t, base, "specs/broken.md", "# Broken root in CWD\n")
	writeSpecFile(t, base, "svc/specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeSpecFile(t, base, "svc/specs/ordering/domain.md", "# Ordering\n1. Valid.\n")

	t.Chdir(base)
	vs, err := speccheck.Check(speccheck.Options{
		Dir:   filepath.Join(base, "svc"),
		Specs: "specs",
	})
	if err != nil {
		t.Fatalf("Check with CWD specs present: %v", err)
	}
	if len(vs) != 0 {
		t.Fatalf("expected svc/specs to win over CWD specs and pass, got: %v", vs)
	}
}

func TestCheck_RelativeSpecsErrorsWhenMissingUnderDirDespiteCWD(t *testing.T) {
	base := t.TempDir()
	writeSpecFile(t, base, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeSpecFile(t, base, "specs/ordering/domain.md", "# Ordering\n1. Valid.\n")
	svc := filepath.Join(base, "svc")
	if err := os.MkdirAll(svc, 0o750); err != nil {
		t.Fatalf("mkdir svc: %v", err)
	}

	t.Chdir(base)
	_, err := speccheck.Check(speccheck.Options{
		Dir:   svc,
		Specs: "specs",
	})
	if err == nil {
		t.Fatal("expected error when opts.Dir/specs is missing even if CWD has specs/")
	}
	wantPath := filepath.Join(svc, "specs")
	if !strings.Contains(err.Error(), wantPath) {
		t.Fatalf("expected error to reference %s, got: %v", wantPath, err)
	}
}

func TestCheck_UnderscoreUXDirectoryIsPassThrough(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ui/ui.choreo", "context ui {\n  aggregate Preference\n  actor User { dispatches UpdatePreference }\n}\n")
	writeSpecFile(t, dir, "specs/ui/domain.md", "# UI Context\n1. Users control theme preferences.\n\nSee [Client UX](../_ux/ux.md).\n")
	writeSpecFile(t, dir, "specs/_ux/DESIGN.md", "# Design System\n## Open Decisions\n- Accent shade TBD\n")
	writeSpecFile(t, dir, "specs/_ux/ux.md", "# UX\nScreens and flows.\n")
	writeSpecFile(t, dir, "specs/_ux/web/DESIGN.md", "# Web Design Overrides\n")
	writeSpecFile(t, dir, "specs/_ux/web/ux.md", "# Web UX\nSee [Missing](does-not-exist.md).\n")

	for _, level := range []speccheck.Level{speccheck.LevelStrict, speccheck.LevelLoose} {
		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: level})
		if err != nil {
			t.Fatalf("Check %s: %v", level, err)
		}
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations with specs/_ux/ pass-through (%s), got: %v", level, vs)
		}
	}

	// Non-_ux unknown directories remain checked in strict mode.
	writeSpecFile(t, dir, "specs/random/notes.md", "# Stray\n")
	vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict with stray dir: %v", err)
	}
	if !hasCode(vs, speccheck.CodeContextMismatch) {
		t.Fatalf("expected SPEC004 for specs/random/, got: %v", vs)
	}
}

func TestCheck_NonLivingHeadingsRejectedInStrictMode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", strings.Join([]string{
		"# Ordering",
		"1. An order cannot be canceled after shipment.",
		"```markdown",
		"## Rejected Alternatives",
		"Ignored inside fenced block.",
		"```",
		"## Business Rules",
		"1. Valid heading.",
		"## Rejected Decisions",
		"- Did not use boolean flag.",
		"## Out of Scope",
		"- Refunds.",
		"## Changelog",
		"- v2 changed.",
		"### Agent Notes",
		"- Remember to run tests.",
	}, "\n")+"\n")
	writeSpecFile(t, dir, "specs/ordering/infra.md", "# Ordering Infra\n## Deferred Work\n- Partitioning.\n")

	strictVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	var got []string
	for _, v := range strictVs {
		if v.Code == speccheck.CodeNonLivingHeading {
			got = append(got, v.File+":"+v.Message)
		}
	}
	if len(got) != 5 {
		t.Fatalf("expected 5 SPEC006 violations in strict mode, got %d: %v", len(got), strictVs)
	}

	looseVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelLoose})
	if err != nil {
		t.Fatalf("Check loose: %v", err)
	}
	if hasCode(looseVs, speccheck.CodeNonLivingHeading) {
		t.Fatalf("did not expect SPEC006 in loose mode, got: %v", looseVs)
	}
}

func TestCheck_CaseInsensitiveExtensions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/infra.MD", "# Service Infra\n")
	writeSpecFile(t, dir, "specs/ordering/ordering.CHOREO", "context ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeSpecFile(t, dir, "specs/ordering/domain.MD", "# Ordering\nSee [Refunds](Refunds.MD).\n")
	writeSpecFile(t, dir, "specs/ordering/Refunds.MD", "# Refunds\n")
	writeSpecFile(t, dir, "specs/ordering/infra.MD", "# Ordering Infra\n")
	writeSpecFile(t, dir, "specs/ordering/scenarios/place.CHOREO", "scenario \"place\" {\n  step ordering.PlaceOrder by Customer\n}\n")
	writeSpecFile(t, dir, "specs/journeys/Checkout.MD", "# Checkout\n")
	writeSpecFile(t, dir, "specs/journeys/Checkout.CHOREO", "scenario \"checkout\" {\n  step ordering.PlaceOrder by Customer\n}\n")

	for _, lvl := range []speccheck.Level{speccheck.LevelStrict, speccheck.LevelLoose} {
		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: lvl})
		if err != nil {
			t.Fatalf("Check(%s): %v", lvl, err)
		}
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations with uppercase extensions (%s), got: %v", lvl, vs)
		}
	}

	writeSpecFile(t, dir, "specs/journeys/Unpaired.MD", "# Unpaired\n")

	looseVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelLoose})
	if err != nil {
		t.Fatalf("Check loose with unpaired journey: %v", err)
	}
	if len(looseVs) != 0 {
		t.Fatalf("expected 0 violations in loose mode with Unpaired.MD, got: %v", looseVs)
	}

	strictVs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict with unpaired journey: %v", err)
	}
	if len(strictVs) != 1 || strictVs[0].Code != speccheck.CodeBrokenOrOrphan ||
		!strings.Contains(strictVs[0].Message, "specs/journeys/Unpaired.choreo") ||
		strings.Contains(strictVs[0].Message, "Unpaired.MD.choreo") {
		t.Fatalf("expected SPEC003 requesting specs/journeys/Unpaired.choreo, got: %v", strictVs)
	}
}

func TestCheck_PercentEncodedAndProtocolRelativeLinks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeSpecFile(t, dir, "specs/ordering/fee rules.md", "# Fee Rules\n## Rules\n1. Flat fee.\n")
	writeSpecFile(t, dir, "specs/ordering/literal%ZZ.md", "# Literal Percent\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", strings.Join([]string{
		"# Ordering",
		"- [Fee Rules](fee%20rules.md#rules)",
		"- [Fee Rules Angle](<fee%20rules.md> \"Fee Rules\")",
		"- [Ext](//example.com/x)",
		"- [Ext Angle](<//example.com/y> \"External\")",
		"- [Literal Encoded](literal%25ZZ.md)",
		"- [Literal](literal%ZZ.md)",
		"- [Bad Escape](bad%ZZ.md)",
	}, "\n")+"\n")

	vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	if len(vs) != 2 {
		t.Fatalf("expected 2 SPEC003 invalid percent-encoding violations, got: %v", vs)
	}
	if vs[0].Code != speccheck.CodeBrokenOrOrphan || vs[0].Line != 7 || !strings.Contains(vs[0].Message, "invalid percent-encoding") || !strings.Contains(vs[0].Message, "literal%ZZ.md") {
		t.Fatalf("unexpected first violation: %+v", vs[0])
	}
	if vs[1].Code != speccheck.CodeBrokenOrOrphan || vs[1].Line != 8 || !strings.Contains(vs[1].Message, "invalid percent-encoding") || !strings.Contains(vs[1].Message, "bad%ZZ.md") {
		t.Fatalf("unexpected second violation: %+v", vs[1])
	}
}

func TestCheck_MultilineRefLinksAndNestedImageLinks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeSpecFile(t, dir, "specs/ordering/adjustments.md", "# Adjustments\n")
	writeSpecFile(t, dir, "specs/ordering/indented.md", "# Indented\n")
	writeSpecFile(t, dir, "specs/ordering/fee rules.md", "# Fee Rules\n")
	writeSpecFile(t, dir, "specs/ordering/b.svg", "<svg/>")
	writeSpecFile(t, dir, "specs/ordering/fees.md", "# Fees\n")
	writeSpecFile(t, dir, "specs/ordering/webhooks.md", "# Webhooks\n")
	writeSpecFile(t, dir, "specs/ordering/callbacks.md", "# Callbacks\n")
	writeSpecFile(t, dir, "specs/ordering/domain.md", strings.Join([]string{
		"# Ordering",
		"- See [Adjustments][adj]",
		"- See [Indented][ind]",
		"- See [Fees][pct]",
		"- [![b](b.svg)](fees.md)",
		"- [![badge](https://example.com/badge.svg)](webhooks.md)",
		"- [![missing-img](missing.svg)](callbacks.md)",
		"",
		"[adj]:",
		"  adjustments.md",
		"[ind]:",
		"    indented.md \"Indented\"",
		"[pct]:",
		"  fee%20rules.md",
		"[ext]:",
		"  //example.com/ext",
		"[empty]:",
		"## Open Decisions",
	}, "\n")+"\n")

	vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict: %v", err)
	}
	var openDecisions, brokenMissingImg bool
	for _, v := range vs {
		switch {
		case v.Code == speccheck.CodeOpenDecisions && v.Line == 18:
			openDecisions = true
		case v.Code == speccheck.CodeBrokenOrOrphan && v.Line == 7 && strings.Contains(v.Message, "missing.svg"):
			brokenMissingImg = true
		default:
			t.Fatalf("unexpected violation: %v", v)
		}
	}
	if !openDecisions || !brokenMissingImg || len(vs) != 2 {
		t.Fatalf("expected Open Decisions on line 18 and broken missing.svg on line 7, got: %v", vs)
	}

	// Blank line ends a pending reference definition without treating subsequent text as a link target.
	blankDir := t.TempDir()
	writeSpecFile(t, blankDir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n  actor Customer { dispatches PlaceOrder }\n}\n")
	writeSpecFile(t, blankDir, "specs/ordering/domain.md", "# Ordering\n[dangling]:\n\nPlain prose after blank line.\n")
	blankVs, err := speccheck.Check(speccheck.Options{Dir: blankDir, Level: speccheck.LevelStrict})
	if err != nil {
		t.Fatalf("Check strict blank ref def: %v", err)
	}
	if len(blankVs) != 0 {
		t.Fatalf("expected 0 violations after blank line ends ref def, got: %v", blankVs)
	}
}

func TestCheck_RelativeLinkTraversalRejectedAndInternalLinksAllowed(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	outsideFile := filepath.Join(base, "outside.md")
	if err := os.WriteFile(outsideFile, []byte("# Outside\n"), 0o600); err != nil {
		t.Fatalf("write outside.md: %v", err)
	}
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.md"), []byte("# Secret\n"), 0o600); err != nil {
		t.Fatalf("write secret.md: %v", err)
	}

	root := filepath.Join(base, "repo")
	writeSpecFile(t, root, "specs/ui/ui.choreo", "context ui {\n  aggregate Preference\n  actor User { dispatches UpdatePreference }\n}\n")
	writeSpecFile(t, root, "specs/ui/details.md", "# Details\n")
	writeSpecFile(t, root, "specs/_ux/ux.md", "# UX\n")
	writeSpecFile(t, root, "specs/ui/domain.md", strings.Join([]string{
		"# UI Domain",
		"- [UX](../_ux/ux.md)",
		"- [Self](./details.md)",
		"- [Same](../ui/details.md)",
		"- [Hosts](../../../../etc/hosts)",
		"- [Abs](/etc/hosts)",
		"- [Parent](../../outside.md)",
		"- [Encoded](..%2f..%2foutside.md)",
		"- [RootParent](../..)",
		"- [SymlinkDirTraverse](escdir/../_ux/ux.md)",
	}, "\n")+"\n")

	if err := os.Symlink(outsideDir, filepath.Join(root, "specs", "ui", "escdir")); err != nil {
		t.Fatalf("symlink escdir: %v", err)
	}

	for _, lvl := range []speccheck.Level{speccheck.LevelStrict, speccheck.LevelLoose} {
		vs, err := speccheck.Check(speccheck.Options{Dir: root, Level: lvl})
		if err != nil {
			t.Fatalf("Check(%s): %v", lvl, err)
		}
		wantLines := map[int]string{
			5:  "escapes specs root",
			6:  "escapes specs root",
			7:  "escapes specs root",
			8:  "escapes specs root",
			9:  "escapes specs root",
			10: "escdir/../_ux/ux.md",
		}
		if len(vs) != len(wantLines) {
			t.Fatalf("Check(%s): expected %d violations, got %d: %v", lvl, len(wantLines), len(vs), vs)
		}
		for _, v := range vs {
			wantSubstr, ok := wantLines[v.Line]
			if !ok || v.Code != speccheck.CodeBrokenOrOrphan || !strings.Contains(v.Message, wantSubstr) {
				t.Fatalf("Check(%s): unexpected violation: %v", lvl, v)
			}
			delete(wantLines, v.Line)
		}
	}
}

func TestCheck_SymlinkEscapesRejected(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	outsideMD := filepath.Join(outside, "outside.md")
	outsideChoreo := filepath.Join(outside, "outside.choreo")
	outsideAsset := filepath.Join(outside, "secret.svg")
	for path, content := range map[string]string{
		outsideMD:     "# Outside\n## Open Decisions\nTBD\n",
		outsideChoreo: "context outside { aggregate Secret }\n",
		outsideAsset:  "<svg/>",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	t.Run("escaping markdown symlink", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name   string
			target string
		}{
			{name: "absolute", target: outsideMD},
			{name: "relative", target: ""}, // filled below relative to specs/ordering
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
				linkPath := filepath.Join(dir, "specs", "ordering", "domain.md")
				target := tc.target
				if target == "" {
					rel, err := filepath.Rel(filepath.Dir(linkPath), outsideMD)
					if err != nil {
						t.Fatalf("rel: %v", err)
					}
					target = rel
				}
				if err := os.Symlink(target, linkPath); err != nil {
					t.Fatalf("symlink domain.md: %v", err)
				}

				for _, lvl := range []speccheck.Level{speccheck.LevelStrict, speccheck.LevelLoose} {
					_, err := speccheck.Check(speccheck.Options{Dir: dir, Level: lvl})
					if err == nil {
						t.Fatalf("Check(%s): expected error for escaping markdown symlink", lvl)
					}
					if !strings.Contains(err.Error(), "specs/ordering/domain.md") {
						t.Fatalf("Check(%s): expected error to reference specs/ordering/domain.md, got: %v", lvl, err)
					}
				}
			})
		}
	})

	t.Run("escaping choreo symlink", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeSpecFile(t, dir, "specs/ordering/domain.md", "# Ordering\n1. Valid.\n")
		linkPath := filepath.Join(dir, "specs", "ordering", "ordering.choreo")
		if err := os.Symlink(outsideChoreo, linkPath); err != nil {
			t.Fatalf("symlink ordering.choreo: %v", err)
		}

		_, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err == nil {
			t.Fatal("expected error for escaping .choreo symlink in strict mode")
		}
		if !strings.Contains(err.Error(), "specs/ordering/ordering.choreo") {
			t.Fatalf("expected error to reference specs/ordering/ordering.choreo, got: %v", err)
		}
	})

	t.Run("escaping symlink targets of relative links", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
		writeSpecFile(t, dir, "specs/ordering/domain.md", strings.Join([]string{
			"# Ordering",
			"- [Asset](secret.svg)",
			"- [DirFile](extdir/outside.md)",
			"- [UX](../_ux/ux.md)",
		}, "\n")+"\n")
		if err := os.MkdirAll(filepath.Join(dir, "specs", "_ux"), 0o750); err != nil {
			t.Fatalf("mkdir _ux: %v", err)
		}
		if err := os.Symlink(outsideAsset, filepath.Join(dir, "specs", "ordering", "secret.svg")); err != nil {
			t.Fatalf("symlink secret.svg: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "specs", "ordering", "extdir")); err != nil {
			t.Fatalf("symlink extdir: %v", err)
		}
		if err := os.Symlink(outsideMD, filepath.Join(dir, "specs", "_ux", "ux.md")); err != nil {
			t.Fatalf("symlink _ux/ux.md: %v", err)
		}

		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err != nil {
			t.Fatalf("Check strict: %v", err)
		}
		wantLines := map[int]string{
			2: "secret.svg",
			3: "extdir/outside.md",
			4: "../_ux/ux.md",
		}
		if len(vs) != len(wantLines) {
			t.Fatalf("expected %d violations, got %d: %v", len(wantLines), len(vs), vs)
		}
		for _, v := range vs {
			wantSubstr, ok := wantLines[v.Line]
			if !ok || v.Code != speccheck.CodeBrokenOrOrphan || !strings.Contains(v.Message, wantSubstr) {
				t.Fatalf("unexpected violation: %v", v)
			}
			delete(wantLines, v.Line)
		}
	})

	t.Run("symlinked specs dir ignored during auto discovery", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dir, "specs")); err != nil {
			t.Fatalf("symlink specs: %v", err)
		}
		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err != nil {
			t.Fatalf("Check auto discovery: %v", err)
		}
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations when specs/ is a symlink, got: %v", vs)
		}
	})
}

func TestCheck_InternalAndBrokenSymlinks(t *testing.T) {
	t.Parallel()

	t.Run("internal relative symlinks pass", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
		writeSpecFile(t, dir, "specs/ordering/refunds.md", "# Refunds\n")
		writeSpecFile(t, dir, "specs/_ux/ux.md", "# UX\n")
		writeSpecFile(t, dir, "specs/ordering/domain.md", strings.Join([]string{
			"# Ordering",
			"- [Refunds](refunds.md)",
			"- [Alias](alias.md)",
			"- [UX](ux-link.svg)",
		}, "\n")+"\n")
		if err := os.Symlink("refunds.md", filepath.Join(dir, "specs", "ordering", "alias.md")); err != nil {
			t.Fatalf("symlink alias.md: %v", err)
		}
		if err := os.Symlink("../_ux/ux.md", filepath.Join(dir, "specs", "ordering", "ux-link.svg")); err != nil {
			t.Fatalf("symlink ux-link.svg: %v", err)
		}

		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err != nil {
			t.Fatalf("Check strict: %v", err)
		}
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations with internal relative symlinks, got: %v", vs)
		}
	})

	t.Run("broken symlink spec file returns error", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
		if err := os.Symlink("nonexistent.md", filepath.Join(dir, "specs", "ordering", "domain.md")); err != nil {
			t.Fatalf("symlink dangling domain.md: %v", err)
		}

		_, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err == nil {
			t.Fatal("expected error for broken symlink spec file")
		}
		if !strings.Contains(err.Error(), "specs/ordering/domain.md") {
			t.Fatalf("expected error to reference specs/ordering/domain.md, got: %v", err)
		}
	})

	t.Run("broken symlink link target reports SPEC003", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
		writeSpecFile(t, dir, "specs/ordering/domain.md", "# Ordering\n- [Diagram](dangling.svg)\n")
		if err := os.Symlink("missing.svg", filepath.Join(dir, "specs", "ordering", "dangling.svg")); err != nil {
			t.Fatalf("symlink dangling.svg: %v", err)
		}

		vs, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err != nil {
			t.Fatalf("Check strict: %v", err)
		}
		if len(vs) != 1 || vs[0].Code != speccheck.CodeBrokenOrOrphan || !strings.Contains(vs[0].Message, "dangling.svg") {
			t.Fatalf("expected single SPEC003 for dangling.svg, got: %v", vs)
		}
	})

	t.Run("symlinked markdown file pointing to internal directory returns error", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeSpecFile(t, dir, "specs/ordering/ordering.choreo", "context ordering {\n  aggregate Order\n}\n")
		if err := os.MkdirAll(filepath.Join(dir, "specs", "_ux"), 0o750); err != nil {
			t.Fatalf("mkdir _ux: %v", err)
		}
		if err := os.Symlink("../_ux", filepath.Join(dir, "specs", "ordering", "domain.md")); err != nil {
			t.Fatalf("symlink dir domain.md: %v", err)
		}

		_, err := speccheck.Check(speccheck.Options{Dir: dir, Level: speccheck.LevelStrict})
		if err == nil {
			t.Fatal("expected error for symlinked markdown file pointing to directory")
		}
		if !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("expected directory error, got: %v", err)
		}
	})
}
