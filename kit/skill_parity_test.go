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
