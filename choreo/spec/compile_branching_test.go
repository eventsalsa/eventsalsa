package spec_test

import (
	"os"
	"path/filepath"
	"testing"

	"eventsalsa.dev/choreo/spec"
)

func TestCompileSnapshot_PrunesUnselectedConditionalBranches(t *testing.T) {
	t.Parallel()

	src := `
actor Clerk
external AuditAPI
external EmailAPI

context loans {
  event LoanReturned v1
  event CopyRestocked v1
  event CopyQuarantined v1
  contract loans.integration.loan_returned.v1

  command ReturnLoan public by Clerk {
    emits LoanReturned
  }
  command RestockCopy {
    emits CopyRestocked
  }
  command QuarantineCopy {
    emits CopyQuarantined
  }

  on LoanReturned {
    publishes loans.integration.loan_returned.v1 via "LoanReturned Outbound ACL"
  }

  policy RestockPolicy {
    on LoanReturned {
      dispatches RestockCopy
    }
  }
  policy DamagePolicy {
    on LoanReturned {
      dispatches QuarantineCopy
    }
  }
  policy NotifyPolicy {
    on LoanReturned {
      calls AuditAPI via "Audit ACL"
      calls EmailAPI via "Email ACL"
    }
  }
}

context archive {
  event ReturnArchived v1
  command ArchiveReturn { emits ReturnArchived }
  policy ArchivePolicy {
    on contract loans.integration.loan_returned.v1 via "Archive Inbound ACL" {
      dispatches ArchiveReturn
    }
  }
}

context billing {
  event FeeAssessed v1
  command AssessFee { emits FeeAssessed }
  policy BillingPolicy {
    on contract loans.integration.loan_returned.v1 via "Billing Inbound ACL" {
      dispatches AssessFee
    }
  }
}

scenario "return-good" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, loans.CopyRestocked
  }
}

scenario "return-archived" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned, archive.ReturnArchived
    publishes loans.integration.loan_returned.v1
  }
}

scenario "return-audit-only" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned
    calls AuditAPI
  }
}

scenario "return-fallback" {
  flow loans.ReturnLoan by Clerk -> succeeded {
    reaches loans.LoanReturned
  }
}
`

	dir := t.TempDir()
	path := filepath.Join(dir, "branching.choreo")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	flowNodes := func(flowKey string) map[string]bool {
		out := make(map[string]bool)
		for _, n := range snap.Nodes {
			if n.FlowKey == flowKey {
				out[n.Name] = true
			}
		}
		return out
	}

	good := flowNodes("return-good")
	if !good["RestockPolicy"] || !good["CopyRestocked"] {
		t.Fatalf("return-good missing restock branch: %+v", good)
	}
	// Policy siblings on LoanReturned are pruned when another sibling policy matches;
	// the single unconditional `on LoanReturned { publishes ... }` reaction is kept
	// independently (matching real flows where outbound publishes run alongside policies).
	if good["DamagePolicy"] || good["CopyQuarantined"] || good["NotifyPolicy"] || good["AuditAPI"] || good["EmailAPI"] {
		t.Fatalf("return-good leaked unselected sibling policy branches: %+v", good)
	}
	if !good["LoanReturned Outbound ACL"] {
		t.Fatalf("return-good should retain independent single reaction publish: %+v", good)
	}

	archived := flowNodes("return-archived")
	if !archived["ArchivePolicy"] || !archived["ReturnArchived"] {
		t.Fatalf("return-archived missing archive subscriber: %+v", archived)
	}
	if archived["BillingPolicy"] || archived["FeeAssessed"] {
		t.Fatalf("return-archived leaked unselected subscriber: %+v", archived)
	}

	audit := flowNodes("return-audit-only")
	if !audit["AuditAPI"] || audit["EmailAPI"] || audit["DamagePolicy"] {
		t.Fatalf("return-audit-only failed to narrow policy calls: %+v", audit)
	}

	fallback := flowNodes("return-fallback")
	if !fallback["RestockPolicy"] || !fallback["DamagePolicy"] || !fallback["NotifyPolicy"] {
		t.Fatalf("return-fallback should retain full expansion when no branch matches downstream targets: %+v", fallback)
	}
}

func TestCompileSnapshot_PrunesReactionsPublishesAndTriggers(t *testing.T) {
	t.Parallel()

	src := `
actor Clerk

context shipping {
  event ShipmentReady v1
  event LabelCreated v1
  event ManifestQueued v1
  contract shipping.integration.label.v1
  contract shipping.integration.manifest.v1

  command PrepareShipment public by Clerk {
    emits ShipmentReady
  }
  command CreateLabel {
    emits LabelCreated
  }
  command QueueManifest {
    emits ManifestQueued
  }

  on ShipmentReady {
    publishes shipping.integration.label.v1 via "Label Outbound ACL"
    publishes shipping.integration.manifest.v1 via "Manifest Outbound ACL"
  }

  on ShipmentReady {
    triggers LabelPolicy
    triggers ManifestPolicy
  }

  policy LabelPolicy {
    dispatches CreateLabel
  }

  policy ManifestPolicy {
    dispatches QueueManifest
  }
}

scenario "label-only" {
  flow shipping.PrepareShipment by Clerk -> succeeded {
    reaches shipping.ShipmentReady, shipping.LabelCreated
    publishes shipping.integration.label.v1
  }
}
`

	dir := t.TempDir()
	path := filepath.Join(dir, "reactions.choreo")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	ws, diags, err := spec.LoadPath(dir)
	if err != nil || len(diags) > 0 {
		t.Fatalf("LoadPath: err=%v diags=%+v", err, diags)
	}
	snap, err := spec.CompileSnapshot(ws)
	if err != nil {
		t.Fatalf("CompileSnapshot: %v", err)
	}

	nodes := make(map[string]bool)
	for _, n := range snap.Nodes {
		if n.FlowKey == "label-only" {
			nodes[n.Name] = true
		}
	}
	if !nodes["Label Outbound ACL"] || nodes["Manifest Outbound ACL"] {
		t.Fatalf("expected only label publish branch, got: %+v", nodes)
	}
	if !nodes["LabelPolicy"] || !nodes["LabelCreated"] || nodes["ManifestPolicy"] || nodes["ManifestQueued"] {
		t.Fatalf("expected only label trigger branch, got: %+v", nodes)
	}
}
