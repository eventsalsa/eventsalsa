package kit_test

import (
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
		"messaging.EncryptionNone",
		"_, ok := src[messaging.MetaEncryption]",
	} {
		if !strings.Contains(encryption, want) {
			t.Errorf("eventsalsa-encryption skill must document %q", want)
		}
	}
	if strings.Contains(encryption, "require a declared encryption mode instead of defaulting missing headers to plaintext") {
		t.Error("eventsalsa-encryption skill must accurately document ParseFromMap defaulting absent MetaEncryption to EncryptionNone")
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
