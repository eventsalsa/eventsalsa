package kit_test

import (
	"regexp"
	"strings"
	"testing"

	"eventsalsa.dev/kit"
)

func TestSkillRuntimeParity_StormingAndEncryption(t *testing.T) {
	t.Parallel()

	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	var storming string
	for _, a := range addons {
		if a.ID == kit.AddonStorming {
			storming = a.Content
			break
		}
	}
	if storming == "" {
		t.Fatal("missing embedded storming add-on")
	}

	for _, want := range []string{
		"inside `context { ... }` blocks",
		"CHOREO001",
		"choreo_fmt",
		"choreo_lint",
		"choreo_render",
		"regardless of `strict`",
	} {
		if !strings.Contains(storming, want) {
			t.Errorf("storming add-on must document %q", want)
		}
	}
	if strings.Contains(storming, "top-level actor declarations inside draft context files") {
		t.Error("storming add-on must not claim top-level actor declarations are non-blocking")
	}

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	var encryption string
	for _, sk := range skills {
		if sk.Name == "eventsalsa-encryption" {
			encryption = sk.Content
			break
		}
	}
	if encryption == "" {
		t.Fatal("missing embedded eventsalsa-encryption skill")
	}

	for _, want := range []string{
		"CREATE SCHEMA IF NOT EXISTS infrastructure;",
		"001_encryption_keys.sql",
		"migrations.SQL",
		"messaging.ParseFromMap",
		"messaging.MetaEncryption",
		"messaging.ErrInvalidEncryption",
		"requires `messaging.MetaEncryption` on the wire",
	} {
		if !strings.Contains(encryption, want) {
			t.Errorf("eventsalsa-encryption skill must document %q", want)
		}
	}
	if strings.Contains(encryption, "defaults an absent `messaging.MetaEncryption` header") {
		t.Error("eventsalsa-encryption skill must document that ParseFromMap rejects absent MetaEncryption with ErrInvalidEncryption")
	}
}

func TestSkillRuntimeParity_MetadataSentinelsDefaultsAndInterfaces(t *testing.T) {
	t.Parallel()

	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	skillByName := make(map[string]string, len(skills))
	for _, sk := range skills {
		skillByName[sk.Name] = sk.Content
	}

	addons, err := kit.Addons()
	if err != nil {
		t.Fatalf("Addons: %v", err)
	}
	addonByID := make(map[kit.Addon]string, len(addons))
	for _, a := range addons {
		addonByID[a.ID] = a.Content
	}

	requireContains := func(label, doc string, wants []string) {
		t.Helper()
		if doc == "" {
			t.Fatalf("missing embedded doc %s", label)
		}
		for _, want := range wants {
			if !strings.Contains(doc, want) {
				t.Errorf("%s must document %q", label, want)
			}
		}
	}
	requireExcludes := func(label, doc string, forbiddens []string) {
		t.Helper()
		for _, forbidden := range forbiddens {
			if strings.Contains(doc, forbidden) {
				t.Errorf("%s must not contain %q", label, forbidden)
			}
		}
	}

	// 1. actor/external placement enforced by choreo lint (CHOREO001), not check-specs SPEC004.
	requireContains("eventsalsa-choreo", skillByName["eventsalsa-choreo"], []string{
		"directory-to-`context` declaration symmetry",
		"choreo lint` as `CHOREO001`",
	})
	requireExcludes("eventsalsa-choreo", skillByName["eventsalsa-choreo"], []string{
		"context symmetry with `actor`/`external` declared inside `<ctx>/*.choreo`",
	})

	// 2. Canonical wire metadata keys from cqrs/messaging.
	for _, name := range []string{"eventsalsa-watermill", "eventsalsa-cqrs"} {
		requireContains(name, skillByName[name], []string{
			"eventsalsa_event_id",
			"eventsalsa_causation_id",
			"eventsalsa_trace_id",
			"meta[messaging.MetaEventID]",
		})
		requireExcludes(name, skillByName[name], []string{
			"CausationID = event_id",
		})
	}
	requireExcludes("eventsalsa-watermill", skillByName["eventsalsa-watermill"], []string{
		"Forward `event_id` / `MetaEventID`",
	})
	requireContains("eventsalsa-encryption", skillByName["eventsalsa-encryption"], []string{
		"`eventsalsa_type` / `MetaType`",
		"`eventsalsa_bc` / `MetaBC`",
		"`eventsalsa_event_id` / `MetaEventID`",
	})
	requireExcludes("eventsalsa-encryption", skillByName["eventsalsa-encryption"], []string{
		"(`type`, `bc`, `event_id`)",
	})

	// 3. GetKey/GetActiveKey return ErrKeyNotFound after DestroyKeys.
	requireContains("eventsalsa-watermill", skillByName["eventsalsa-watermill"], []string{
		"`GetKey` and `GetActiveKey` return **`encryption.ErrKeyNotFound`** after `DestroyKeys`",
		"IsDestroyed",
	})
	requireExcludes("eventsalsa-watermill", skillByName["eventsalsa-watermill"], []string{
		"If decryption returns **`encryption.ErrKeyDestroyed`**",
		"acks & skips `ErrKeyDestroyed`",
	})
	requireContains("eventsalsa-encryption", skillByName["eventsalsa-encryption"], []string{
		"`GetKey`/`GetActiveKey` returning `ErrKeyNotFound`; `CreateKey`, `RotateKey`, and `IsDestroyed` surfacing `ErrKeyDestroyed`",
		"`GetKey`/`GetActiveKey` returning `ErrKeyNotFound`, verified with `IsDestroyed`",
	})
	requireExcludes("eventsalsa-encryption", skillByName["eventsalsa-encryption"], []string{
		"(`ErrKeyNotFound` / `ErrKeyDestroyed`)",
		"`ErrKeyDestroyed` skip semantics",
	})

	// 4. snapshot/migrations default table & automatic CREATE SCHEMA when qualified.
	requireContains("eventsalsa-event-sourcing", skillByName["eventsalsa-event-sourcing"], []string{
		"unqualified `snapshots` table",
		"-snapshots-table <schema>.snapshots",
		"automatically emits `CREATE SCHEMA IF NOT EXISTS <schema>;`",
	})
	requireExcludes("eventsalsa-event-sourcing", skillByName["eventsalsa-event-sourcing"], []string{
		"Run `CREATE SCHEMA IF NOT EXISTS` in a preceding migration before `snapshot/migrations`.",
	})

	// 5. store/migrations defaults to PartitionStrategyNone.
	requireContains("eventsalsa-event-sourcing", skillByName["eventsalsa-event-sourcing"], []string{
		"PartitionStrategyNone",
		"-partition-strategy native",
		"-partition-strategy partman",
	})

	// 6. consumer.New requires store.EventReader + dispatcher.HeadQuerier.
	requireContains("eventsalsa-choreo-trace", skillByName["eventsalsa-choreo-trace"], []string{
		"`store.EventReader` + `dispatcher.HeadQuerier`",
	})
	requireExcludes("eventsalsa-choreo-trace", skillByName["eventsalsa-choreo-trace"], []string{
		"`EventReader` + `HeadReader`",
	})
	requireContains("addon:fx", addonByID["fx"], []string{
		"`store.EventReader` + `dispatcher.HeadQuerier`",
	})
	requireExcludes("addon:fx", addonByID["fx"], []string{
		"`EventReader` + `HeadReader`",
	})
}

func TestSkillRuntimeParity_TrustBoundaryErrorOpacity(t *testing.T) {
	t.Parallel()

	rules, err := kit.RulesContent()
	if err != nil {
		t.Fatalf("RulesContent: %v", err)
	}
	skills, err := kit.Skills()
	if err != nil {
		t.Fatalf("Skills: %v", err)
	}
	skillByName := make(map[string]string, len(skills))
	for _, sk := range skills {
		skillByName[sk.Name] = sk.Content
	}

	requireContains := func(label, doc string, wants []string) {
		t.Helper()
		if doc == "" {
			t.Fatalf("missing embedded doc %s", label)
		}
		for _, want := range wants {
			if !strings.Contains(doc, want) {
				t.Errorf("%s must document %q", label, want)
			}
		}
	}
	requireExcludes := func(label, doc string, forbiddens []string) {
		t.Helper()
		for _, forbidden := range forbiddens {
			if strings.Contains(doc, forbidden) {
				t.Errorf("%s must not contain %q", label, forbidden)
			}
		}
	}

	// 1. rules/eventsalsa.md: trust-boundary outward opacity and protocol-outcome decoupling.
	requireContains("rules/eventsalsa.md", rules, []string{
		"trust boundaries",
		"keep internal errors explicit for domain logic and observability",
		"uniform, non-disclosing external responses",
		"transport acknowledgements decoupled from domain outcomes",
	})

	// 2. eventsalsa-boundaries: Delivery error mapping & outward opacity.
	boundaries := skillByName["eventsalsa-boundaries"]
	requireContains("eventsalsa-boundaries", boundaries, []string{
		"Delivery error mapping & outward opacity",
		"public/errors.go",
		"collapse internal auth, credential/signature, tenant, and lookup failure distinctions",
		"uniform, non-disclosing external responses",
		"internal error taxonomy across untrusted edges",
	})

	// 3. eventsalsa-cqrs: transport-agnostic edge auth and outward opacity/protocol decoupling.
	cqrs := skillByName["eventsalsa-cqrs"]
	requireContains("eventsalsa-cqrs", cqrs, []string{
		"external ingress credential, signature, and replay verification",
		"never add test-only authentication bypasses to production handlers",
		"Outward error opacity & protocol decoupling",
		"uniform, non-disclosing external responses",
		"internal outcomes (accepted, domain refusal, idempotent no-op, infrastructure fault)",
		"specs/**/infra.md",
		"keeping transport acknowledgement rules out of domain logic and choreography tracing",
	})
	requireExcludes("eventsalsa-cqrs", cqrs, []string{
		"webhook signature/replay verification",
	})

	// 4. eventsalsa-oracle: Blind Acceptance Probes verify uniform, non-disclosing external responses.
	oracle := skillByName["eventsalsa-oracle"]
	probesStart := strings.Index(oracle, "## 3. Blind Acceptance Probes")
	probesEnd := strings.Index(oracle, "## 4. Clean-Room Semantic Fidelity")
	if probesStart < 0 || probesEnd <= probesStart {
		t.Fatal("eventsalsa-oracle missing expected Blind Acceptance Probes section boundaries")
	}
	oracleProbes := oracle[probesStart:probesEnd]
	requireContains("eventsalsa-oracle (Blind Acceptance Probes)", oracleProbes, []string{
		"invalid credentials or signatures",
		"unknown tenants or resources",
		"malformed inputs",
		"infrastructure faults",
		"uniform, non-disclosing external responses",
		"distinguishable auth/existence signals",
	})

	// 5. None of the 4 docs hardcode webhook-specific HTTP status codes.
	hardcodedStatus := regexp.MustCompile(`\b(?i:400|401|403|2xx|4xx)\b`)
	for _, tc := range []struct {
		label string
		doc   string
	}{
		{label: "rules/eventsalsa.md", doc: rules},
		{label: "eventsalsa-boundaries", doc: boundaries},
		{label: "eventsalsa-cqrs", doc: cqrs},
		{label: "eventsalsa-oracle", doc: oracle},
	} {
		if match := hardcodedStatus.FindString(tc.doc); match != "" {
			t.Errorf("%s must stay transport-agnostic and not hardcode HTTP status code %q", tc.label, match)
		}
	}
}
