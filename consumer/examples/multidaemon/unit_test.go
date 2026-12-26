package main

import "testing"

func TestDomainConfig(t *testing.T) {
	cfg := domainConfig("ordering", "ordering_events", "ordering_summary", "OrderPlaced")
	if err := validateDomainConfig(cfg); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if cfg.EventsTable != "ordering.events" ||
		cfg.StreamHeadsTable != "ordering.stream_heads" ||
		cfg.InstancesTable != "ordering.consumer_instances" ||
		cfg.AssignmentsTable != "ordering.consumer_assignments" ||
		cfg.CheckpointsTable != "ordering.consumer_checkpoints" ||
		cfg.LeasesTable != "ordering.consumer_leader_leases" {
		t.Fatalf("unexpected schema-qualified table names: %+v", cfg)
	}
}

func TestValidateDomainConfig_RejectsMissingFields(t *testing.T) {
	cases := []struct {
		name string
		cfg  *DomainConfig
	}{
		{"nil config", nil},
		{"empty schema", domainConfig("", "ch", "h", "E")},
		{"empty notify channel", domainConfig("s", "", "h", "E")},
		{"empty handler name", domainConfig("s", "ch", "", "E")},
		{"empty event type", domainConfig("s", "ch", "h", "")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateDomainConfig(tc.cfg); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
