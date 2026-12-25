package postgres

import (
	"errors"
	"testing"
)

func TestDeriveLeaderLockKey_DefaultsPreserveLeaderLockKey(t *testing.T) {
	cases := []struct {
		name        string
		instances   string
		assignments string
		checkpoints string
	}{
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
			checkpoints: " " + DefaultCheckpointsTable + " ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DeriveLeaderLockKey(tc.instances, tc.assignments, tc.checkpoints)
			if err != nil {
				t.Fatalf("DeriveLeaderLockKey(%q, %q, %q) unexpected error = %v", tc.instances, tc.assignments, tc.checkpoints, err)
			}
			if got != LeaderLockKey {
				t.Fatalf("DeriveLeaderLockKey(%q, %q, %q) = %d, want %d", tc.instances, tc.assignments, tc.checkpoints, got, LeaderLockKey)
			}
		})
	}
}

func TestDeriveLeaderLockKey_RejectsBlankTables(t *testing.T) {
	cases := []struct {
		name        string
		instances   string
		assignments string
		checkpoints string
	}{
		{name: "blank instances", instances: "", assignments: DefaultAssignmentsTable, checkpoints: DefaultCheckpointsTable},
		{name: "whitespace instances", instances: "  \t ", assignments: DefaultAssignmentsTable, checkpoints: DefaultCheckpointsTable},
		{name: "blank assignments", instances: DefaultInstancesTable, assignments: "", checkpoints: DefaultCheckpointsTable},
		{name: "blank checkpoints", instances: DefaultInstancesTable, assignments: DefaultAssignmentsTable, checkpoints: " "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DeriveLeaderLockKey(tc.instances, tc.assignments, tc.checkpoints); !errors.Is(err, ErrEmptyTableName) {
				t.Fatalf("DeriveLeaderLockKey(%q, %q, %q) error = %v, want ErrEmptyTableName", tc.instances, tc.assignments, tc.checkpoints, err)
			}
		})
	}
}

func TestDeriveLeaderLockKey_ScopesCustomAndSchemaQualifiedTables(t *testing.T) {
	orderingKey, err := DeriveLeaderLockKey(
		"ordering.consumer_instances",
		"ordering.consumer_assignments",
		"ordering.consumer_checkpoints",
	)
	if err != nil {
		t.Fatalf("ordering DeriveLeaderLockKey error = %v", err)
	}
	paymentsKey, err := DeriveLeaderLockKey(
		"payments.consumer_instances",
		"payments.consumer_assignments",
		"payments.consumer_checkpoints",
	)
	if err != nil {
		t.Fatalf("payments DeriveLeaderLockKey error = %v", err)
	}
	customSingleTableKey, err := DeriveLeaderLockKey(
		DefaultInstancesTable,
		"custom_assignments",
		DefaultCheckpointsTable,
	)
	if err != nil {
		t.Fatalf("custom single-table DeriveLeaderLockKey error = %v", err)
	}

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

	orderingAgain, err := DeriveLeaderLockKey(
		" ordering.consumer_instances ",
		"ordering.consumer_assignments",
		"ordering.consumer_checkpoints",
	)
	if err != nil {
		t.Fatalf("orderingAgain DeriveLeaderLockKey error = %v", err)
	}
	if orderingAgain != orderingKey {
		t.Fatalf("DeriveLeaderLockKey not deterministic: got %d, want %d", orderingAgain, orderingKey)
	}
}
