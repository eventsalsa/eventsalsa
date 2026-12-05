package postgres

import "testing"

func TestDeriveLeaderLockKey_DefaultsPreserveLeaderLockKey(t *testing.T) {
	cases := []struct {
		name        string
		instances   string
		assignments string
		checkpoints string
	}{
		{
			name:        "empty strings",
			instances:   "",
			assignments: "",
			checkpoints: "",
		},
		{
			name:        "default table names",
			instances:   DefaultInstancesTable,
			assignments: DefaultAssignmentsTable,
			checkpoints: DefaultCheckpointsTable,
		},
		{
			name:        "explicit public schema",
			instances:   "public." + DefaultInstancesTable,
			assignments: "public." + DefaultAssignmentsTable,
			checkpoints: "public." + DefaultCheckpointsTable,
		},
		{
			name:        "padded whitespace public schema",
			instances:   "  public." + DefaultInstancesTable + "  ",
			assignments: DefaultAssignmentsTable,
			checkpoints: " ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveLeaderLockKey(tc.instances, tc.assignments, tc.checkpoints); got != LeaderLockKey {
				t.Fatalf("DeriveLeaderLockKey(%q, %q, %q) = %d, want %d", tc.instances, tc.assignments, tc.checkpoints, got, LeaderLockKey)
			}
		})
	}
}

func TestDeriveLeaderLockKey_ScopesCustomAndSchemaQualifiedTables(t *testing.T) {
	orderingKey := DeriveLeaderLockKey(
		"ordering.consumer_instances",
		"ordering.consumer_assignments",
		"ordering.consumer_checkpoints",
	)
	paymentsKey := DeriveLeaderLockKey(
		"payments.consumer_instances",
		"payments.consumer_assignments",
		"payments.consumer_checkpoints",
	)
	customSingleTableKey := DeriveLeaderLockKey(
		DefaultInstancesTable,
		"custom_assignments",
		DefaultCheckpointsTable,
	)

	if orderingKey == LeaderLockKey {
		t.Fatalf("ordering derived key unexpectedly equaled default LeaderLockKey (%d)", LeaderLockKey)
	}
	if paymentsKey == LeaderLockKey {
		t.Fatalf("payments derived key unexpectedly equaled default LeaderLockKey (%d)", LeaderLockKey)
	}
	if customSingleTableKey == LeaderLockKey {
		t.Fatalf("custom single-table key unexpectedly equaled default LeaderLockKey (%d)", LeaderLockKey)
	}
	if orderingKey == paymentsKey {
		t.Fatalf("ordering (%d) and payments (%d) keys must be distinct", orderingKey, paymentsKey)
	}
	if orderingKey == customSingleTableKey || paymentsKey == customSingleTableKey {
		t.Fatalf("custom single-table key (%d) collided with schema keys (%d, %d)", customSingleTableKey, orderingKey, paymentsKey)
	}

	orderingAgain := DeriveLeaderLockKey(
		" ordering.consumer_instances ",
		"ordering.consumer_assignments",
		"ordering.consumer_checkpoints",
	)
	if orderingAgain != orderingKey {
		t.Fatalf("DeriveLeaderLockKey not deterministic: got %d, want %d", orderingAgain, orderingKey)
	}
}
