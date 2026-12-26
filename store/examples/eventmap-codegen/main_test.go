package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestEventmapCodegenExample_Run(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	if err := run(t.Context(), &out); err != nil {
		t.Fatalf("run() failed: %v\noutput:\n%s", err, out.String())
	}

	output := out.String()
	for _, want := range []string{
		"MarshalEvent: UserRegistered v2",
		"Rejected blank TraceID",
		"FromESEventAs[v1.UserEmailChanged]: alice@example.com -> alice.smith@example.com",
		"Upcasted UserRegistered v1 -> v2: Alice Smith (alice@example.com) country=UNKNOWN",
		`"email":"vault:dave@example.com"`,
		"Decoded email: dave@example.com",
		"Registrations: 2, Email Changes: 1, Deletions: 0",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
}
