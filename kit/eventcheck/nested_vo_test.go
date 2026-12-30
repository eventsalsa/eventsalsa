package eventcheck_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"eventsalsa.dev/kit/eventcheck"
)

func TestNestedVO_AllCategories(t *testing.T) {
	t.Parallel()

	t.Run("cat1_same_package_vos", testCat1SamePackageVOs)
	t.Run("cat2_cross_package_vos", testCat2CrossPackageVOs)
	t.Run("cat3_containers_and_composites", testCat3ContainersAndComposites)
	t.Run("cat4_embedding_and_dominance", testCat4EmbeddingAndDominance)
	t.Run("cat5_generics_cycles_diamonds_aliases", testCat5GenericsCyclesDiamondsAliases)
	t.Run("cat6_overlapping_names_and_weird_imports", testCat6OverlappingNamesAndWeirdImports)
	t.Run("cat7_gowork_monorepo_replace_subdirs", testCat7GoWorkMonorepoReplaceSubdirs)
	t.Run("cat8_custom_marshalers_and_ignore", testCat8CustomMarshalersAndIgnore)
	t.Run("cat9_event005_parity_and_resilience", testCat9Event005ParityAndResilience)
}

func testCat1SamePackageVOs(t *testing.T) {
	t.Parallel()

	t.Run("unexported_struct_mutations", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type money struct {
	Amount   int32  ` + "`json:\"amount\"`" + `
	Currency string ` + "`json:\"currency\"`" + `
	Note     string ` + "`json:\"note\"`" + `
	Code     string ` + "`json:\"code\"`" + `
	Qty      int32  ` + "`json:\"qty\"`" + `
	Flag     bool   ` + "`json:\"flag\"`" + `
	NumStr   int64  ` + "`json:\"num_str,string\"`" + `
	OldGo    string ` + "`json:\"same_wire\"`" + `
}
type OrderCreated struct {
	Total money ` + "`json:\"total\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type money struct {
	Amount   int64  ` + "`json:\"amount\"`" + `
	Code     string ` + "`json:\"code_renamed\"`" + `
	Qty      string ` + "`json:\"qty\"`" + `
	Flag     bool   ` + "`json:\"flag,omitempty\"`" + `
	NumStr   int64  ` + "`json:\"num_str\"`" + `
	NewGo    string ` + "`json:\"same_wire\"`" + `
	Added    string ` + "`json:\"added\"`" + `
}
type OrderCreated struct {
	Total money ` + "`json:\"total\"`" + `
}
`,
		}

		want := map[string]string{
			"total.amount":    eventcheck.CodeVersionMutated,
			"total.currency":  eventcheck.CodeFieldRemoved,
			"total.note":      eventcheck.CodeFieldRemoved,
			"total.code":      eventcheck.CodeFieldRemoved,
			"total.qty":       eventcheck.CodeTypeChange,
			"total.flag":      eventcheck.CodeVersionMutated,
			"total.num_str":   eventcheck.CodeTypeChange,
			"total.same_wire": eventcheck.CodeVersionMutated,
			"total.added":     eventcheck.CodeVersionMutated,
		}
		assertFSAndGitViolations(t, baseFiles, headFiles, want)
	})

	t.Run("exported_helper_inline_struct_and_scalar_alias", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type cents int64
type CentsAlias = cents
type Address struct {
	Zip string ` + "`json:\"zip\"`" + `
}
type OrderPlaced struct {
	Fee     cents      ` + "`json:\"fee\"`" + `
	Tax     CentsAlias ` + "`json:\"tax\"`" + `
	Addr    Address    ` + "`json:\"addr\"`" + `
	Payload struct {
		Channel string ` + "`json:\"channel\"`" + `
		Retry   int32  ` + "`json:\"retry\"`" + `
	} ` + "`json:\"payload\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type cents string
type CentsAlias = cents
type Address struct {
	Zip int64 ` + "`json:\"zip\"`" + `
}
type OrderPlaced struct {
	Fee     cents      ` + "`json:\"fee\"`" + `
	Tax     CentsAlias ` + "`json:\"tax\"`" + `
	Addr    Address    ` + "`json:\"addr\"`" + `
	Payload struct {
		Channel int64 ` + "`json:\"channel\"`" + `
		Retry   int64 ` + "`json:\"retry\"`" + `
	} ` + "`json:\"payload\"`" + `
}
`,
		}

		want := map[string]string{
			"Address:zip":                 eventcheck.CodeTypeChange,
			"OrderPlaced:fee":             eventcheck.CodeTypeChange,
			"OrderPlaced:tax":             eventcheck.CodeTypeChange,
			"OrderPlaced:addr.zip":        eventcheck.CodeTypeChange,
			"OrderPlaced:payload.channel": eventcheck.CodeTypeChange,
			"OrderPlaced:payload.retry":   eventcheck.CodeVersionMutated,
		}
		assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, want)
	})

	t.Run("three_level_nested_chain_and_clean_v2_evolution", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type geo struct {
	Lat float64 ` + "`json:\"lat\"`" + `
}
type address struct {
	Geo geo ` + "`json:\"geo\"`" + `
}
type shipping struct {
	Dest address ` + "`json:\"dest\"`" + `
}
type OrderInfo struct {
	Ship shipping ` + "`json:\"ship\"`" + `
}
type OrderCreated struct {
	Info OrderInfo ` + "`json:\"info\"`" + `
}
`,
		}
		// Clean unchanged v1 + new v2 with changed schema.
		cleanHead := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": baseFiles["internal/orders/domain/events/v1/order.go"],
			"internal/orders/domain/events/v2/order.go": `package v2
type OrderCreated struct {
	Info struct {
		Ship struct {
			Dest struct {
				Geo struct {
					Lat float64 ` + "`json:\"lat\"`" + `
					Lng float64 ` + "`json:\"lng\"`" + `
				} ` + "`json:\"geo\"`" + `
			} ` + "`json:\"dest\"`" + `
		} ` + "`json:\"ship\"`" + `
	} ` + "`json:\"info\"`" + `
}
`,
		}
		assertFSAndGitViolations(t, baseFiles, cleanHead, nil)

		brokenHead := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type geo struct {
	Lat string ` + "`json:\"lat\"`" + `
}
type address struct {
	Geo geo ` + "`json:\"geo\"`" + `
}
type shipping struct {
	Dest address ` + "`json:\"dest\"`" + `
}
type OrderInfo struct {
	Ship shipping ` + "`json:\"ship\"`" + `
}
type OrderCreated struct {
	Info OrderInfo ` + "`json:\"info\"`" + `
}
`,
		}
		assertFSAndGitViolationsMultiEvent(t, baseFiles, brokenHead, map[string]string{
			"OrderCreated:info.ship.dest.geo.lat": eventcheck.CodeTypeChange,
			"OrderInfo:ship.dest.geo.lat":         eventcheck.CodeTypeChange,
		})
	})

	t.Run("omitzero_toggle_on_nested_vo", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type window struct {
	Days int64 ` + "`json:\"days\"`" + `
}
type OrderCreated struct {
	W window ` + "`json:\"w\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type window struct {
	Days int64 ` + "`json:\"days,omitzero\"`" + `
}
type OrderCreated struct {
	W window ` + "`json:\"w\"`" + `
}
`,
		}
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"w.days": eventcheck.CodeVersionMutated,
		})
	})
}

func testCat2CrossPackageVOs(t *testing.T) {
	t.Parallel()

	t.Run("shared_address_mutation_and_file_line_attribution", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/address.go": `package vo
type Address struct {
	Street     string ` + "`json:\"street\"`" + `
	PostalCode string ` + "`json:\"postal_code\"`" + `
	Country    string ` + "`json:\"country\"`" + `
}
`,
			"ordering/domain/order.go": `package domain
import "example.com/app/shared/vo"
type Shipment struct {
	Dest vo.Address ` + "`json:\"dest\"`" + `
}
`,
			"ordering/domain/events/v1/order.go": `package v1
import "example.com/app/ordering/domain"
type OrderShipped struct {
	Shipping domain.Shipment ` + "`json:\"shipping\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/address.go": `package vo
type Address struct {
	Street  string ` + "`json:\"street\"`" + `
	Country int64  ` + "`json:\"country\"`" + `
	Region  string ` + "`json:\"region\"`" + `
}
`,
			"ordering/domain/order.go":           baseFiles["ordering/domain/order.go"],
			"ordering/domain/events/v1/order.go": baseFiles["ordering/domain/events/v1/order.go"],
		}

		vs := assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"shipping.dest.postal_code": eventcheck.CodeFieldRemoved,
			"shipping.dest.country":     eventcheck.CodeTypeChange,
			"shipping.dest.region":      eventcheck.CodeVersionMutated,
		})
		for i := range vs {
			v := &vs[i]
			if !strings.HasSuffix(filepath.ToSlash(v.File), "shared/vo/address.go") {
				t.Errorf("expected violation file shared/vo/address.go, got %q (%+v)", v.File, *v)
			}
			if v.Line <= 0 {
				t.Errorf("expected positive line number for %+v", *v)
			}
		}
	})

	t.Run("cross_package_scalar_definition_and_alias", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/raw/raw.go": `package raw
type RawEmail string
`,
			"shared/vo/email.go": `package vo
import "example.com/app/shared/raw"
type Email string
type Phone string
type AliasEmail = string
type RawAlias = raw.RawEmail
`,
			"ordering/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type CustomerUpdated struct {
	Email      vo.Email      ` + "`json:\"email\"`" + `
	Phone      vo.Phone      ` + "`json:\"phone\"`" + `
	AliasEmail vo.AliasEmail ` + "`json:\"alias_email\"`" + `
	RawAlias   vo.RawAlias   ` + "`json:\"raw_alias\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/raw/raw.go": `package raw
type RawEmail int64
`,
			"shared/vo/email.go": `package vo
import "example.com/app/shared/raw"
type Email int64
type Phone struct {
	Value string ` + "`json:\"value\"`" + `
}
type AliasEmail = int64
type RawAlias = raw.RawEmail
`,
			"ordering/domain/events/v1/order.go": baseFiles["ordering/domain/events/v1/order.go"],
		}

		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"email":       eventcheck.CodeTypeChange,
			"phone":       eventcheck.CodeTypeChange,
			"alias_email": eventcheck.CodeTypeChange,
			"raw_alias":   eventcheck.CodeTypeChange,
		})
	})

	t.Run("three_hop_transitive_cross_package_chain", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/currency/currency.go": `package currency
type Currency struct {
	Code string ` + "`json:\"code\"`" + `
}
`,
			"shared/money/money.go": `package money
import "example.com/app/shared/currency"
type Money struct {
	AmountCents int64             ` + "`json:\"amount_cents\"`" + `
	Currency    currency.Currency ` + "`json:\"currency\"`" + `
}
`,
			"ordering/domain/order.go": `package domain
import "example.com/app/shared/money"
type Invoice struct {
	Total money.Money ` + "`json:\"total\"`" + `
}
`,
			"ordering/domain/events/v1/order.go": `package v1
import "example.com/app/ordering/domain"
type OrderInvoiced struct {
	Invoice domain.Invoice ` + "`json:\"invoice\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/currency/currency.go"] = `package currency
type Currency struct {
	ISO string ` + "`json:\"iso\"`" + `
}
`
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"invoice.total.currency.code": eventcheck.CodeFieldRemoved,
			"invoice.total.currency.iso":  eventcheck.CodeVersionMutated,
		})
	})
}

func testCat3ContainersAndComposites(t *testing.T) {
	t.Parallel()

	t.Run("slice_nested_slice_pointer_map_array_bytes", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type Money struct {
	AmountCents int32 ` + "`json:\"amount_cents\"`" + `
}
type OrderLine struct {
	UnitPrice Money ` + "`json:\"unit_price\"`" + `
}
type Cell struct {
	Value string ` + "`json:\"value\"`" + `
}
type Address struct {
	Zip string ` + "`json:\"zip\"`" + `
}
type Tag struct {
	Label string ` + "`json:\"label\"`" + `
}
type Slot struct {
	Name string ` + "`json:\"name\"`" + `
}
type Key string
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	Lines       []vo.OrderLine    ` + "`json:\"lines\"`" + `
	PtrLines    []*vo.OrderLine   ` + "`json:\"ptr_lines\"`" + `
	Grid        [][]vo.Cell       ` + "`json:\"grid\"`" + `
	Shipping    *vo.Address       ` + "`json:\"shipping\"`" + `
	BecomePtr   vo.Address        ` + "`json:\"become_ptr\"`" + `
	LosePtr     *vo.Address       ` + "`json:\"lose_ptr\"`" + `
	Tags        map[string]vo.Tag ` + "`json:\"tags\"`" + `
	Keyed       map[vo.Key]string ` + "`json:\"keyed\"`" + `
	Slots       [2]vo.Slot        ` + "`json:\"slots\"`" + `
	FixedBytes  [32]byte          ` + "`json:\"fixed_bytes\"`" + `
	RawPayload  []byte            ` + "`json:\"raw_payload\"`" + `
	RawUint8    []uint8           ` + "`json:\"raw_uint8\"`" + `
	BecomeSlice []byte            ` + "`json:\"become_slice\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type Money struct {
	AmountCents int64 ` + "`json:\"amount_cents\"`" + `
}
type OrderLine struct {
	UnitPrice Money ` + "`json:\"unit_price\"`" + `
}
type Cell struct {
	Value int64 ` + "`json:\"value\"`" + `
}
type Address struct {
	Zip string ` + "`json:\"zip\"`" + `
}
type Tag struct {
	Label int64 ` + "`json:\"label\"`" + `
}
type Slot struct {
	Name string ` + "`json:\"name\"`" + `
}
type Key int64
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	Lines       []vo.OrderLine    ` + "`json:\"lines\"`" + `
	PtrLines    []*vo.OrderLine   ` + "`json:\"ptr_lines\"`" + `
	Grid        [][]vo.Cell       ` + "`json:\"grid\"`" + `
	Shipping    *vo.Address       ` + "`json:\"shipping\"`" + `
	BecomePtr   *vo.Address       ` + "`json:\"become_ptr\"`" + `
	LosePtr     vo.Address        ` + "`json:\"lose_ptr\"`" + `
	Tags        map[string]vo.Tag ` + "`json:\"tags\"`" + `
	Keyed       map[vo.Key]string ` + "`json:\"keyed\"`" + `
	Slots       [3]vo.Slot        ` + "`json:\"slots\"`" + `
	FixedBytes  [16]byte          ` + "`json:\"fixed_bytes\"`" + `
	RawPayload  []uint8           ` + "`json:\"raw_payload\"`" + `
	RawUint8    []byte            ` + "`json:\"raw_uint8\"`" + `
	BecomeSlice []int             ` + "`json:\"become_slice\"`" + `
}
`,
		}

		want := map[string]string{
			"lines[].unit_price.amount_cents":     eventcheck.CodeVersionMutated,
			"ptr_lines[].unit_price.amount_cents": eventcheck.CodeVersionMutated,
			"grid[][].value":                      eventcheck.CodeTypeChange,
			"become_ptr":                          eventcheck.CodeVersionMutated,
			"lose_ptr":                            eventcheck.CodeTypeChange,
			"tags[*].label":                       eventcheck.CodeTypeChange,
			"keyed":                               eventcheck.CodeTypeChange,
			"slots":                               eventcheck.CodeTypeChange,
			"fixed_bytes":                         eventcheck.CodeTypeChange,
			"become_slice":                        eventcheck.CodeTypeChange,
		}
		assertFSAndGitViolations(t, baseFiles, headFiles, want)
	})
}

func testCat4EmbeddingAndDominance(t *testing.T) {
	t.Parallel()

	t.Run("cross_package_embedded_promoted_tagged_and_pointer", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/meta.go": `package vo
type BaseEvent struct {
	EventID    string ` + "`json:\"event_id\"`" + `
	OccurredAt string ` + "`json:\"occurred_at\"`" + `
}
type AuditMeta struct {
	ActorID string ` + "`json:\"actor_id\"`" + `
}
type IgnoredMeta struct {
	Secret string ` + "`json:\"secret\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type PromotedEvent struct {
	vo.BaseEvent
	*vo.AuditMeta
	vo.IgnoredMeta ` + "`json:\"-\"`" + `
}
type TaggedEmbedEvent struct {
	vo.BaseEvent ` + "`json:\"meta\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/meta.go": `package vo
type BaseEvent struct {
	EventID    int64  ` + "`json:\"event_id\"`" + `
	OccurredAt string ` + "`json:\"occurred_at\"`" + `
}
type AuditMeta struct {
	ActorID string ` + "`json:\"actor_id\"`" + `
	Role    string ` + "`json:\"role\"`" + `
}
type IgnoredMeta struct {
	Secret int64 ` + "`json:\"secret\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": baseFiles["internal/orders/domain/events/v1/order.go"],
		}

		vs := assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, map[string]string{
			"PromotedEvent:event_id":         eventcheck.CodeTypeChange,
			"PromotedEvent:role":             eventcheck.CodeVersionMutated,
			"TaggedEmbedEvent:meta.event_id": eventcheck.CodeTypeChange,
		})
		_ = vs
	})

	t.Run("shadowing_and_ambiguous_same_depth_collision", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/shadow.go": `package vo
type Inner struct {
	ID string ` + "`json:\"id\"`" + `
}
type Left struct {
	Code string
}
type Right struct {
	Code int64
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type Shadowed struct {
	vo.Inner
	ID string ` + "`json:\"id\"`" + `
}
type Ambiguous struct {
	vo.Left
	vo.Right
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/shadow.go": `package vo
type Inner struct {
	ID int64 ` + "`json:\"id\"`" + `
}
type Left struct {
	Code string ` + "`json:\"Code\"`" + `
}
type Right struct {
	Code int64
}
`,
			"internal/orders/domain/events/v1/order.go": baseFiles["internal/orders/domain/events/v1/order.go"],
		}
		// Shadowed: outer ID wins, mutating vo.Inner.ID causes 0 violations!
		// Ambiguous: adding json:"Code" tag on Left breaks tie and exposes Code field (EVENT004)!
		assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, map[string]string{
			"Ambiguous:Code": eventcheck.CodeVersionMutated,
		})
	})
}

func testCat5GenericsCyclesDiamondsAliases(t *testing.T) {
	t.Parallel()

	t.Run("generic_vo_across_packages", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/gen.go": `package vo
type Money struct {
	AmountCents int64 ` + "`json:\"amount_cents\"`" + `
}
type Address struct {
	City string ` + "`json:\"city\"`" + `
}
type Range[T any] struct {
	Min T ` + "`json:\"min\"`" + `
	Max T ` + "`json:\"max\"`" + `
}
type Pair[A, B any] struct {
	First  A ` + "`json:\"first\"`" + `
	Second B ` + "`json:\"second\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type Quoted struct {
	PriceRange vo.Range[vo.Money]             ` + "`json:\"price_range\"`" + `
	DestPrice  vo.Pair[vo.Address, vo.Money]  ` + "`json:\"dest_price\"`" + `
	PriceDest  vo.Pair[vo.Money, vo.Address]  ` + "`json:\"price_dest\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/gen.go"] = `package vo
type Money struct {
	AmountCents string ` + "`json:\"amount_cents\"`" + `
}
type Address struct {
	City string ` + "`json:\"city\"`" + `
}
type Range[T any] struct {
	Min T ` + "`json:\"min\"`" + `
	Max T ` + "`json:\"max\"`" + `
}
type Pair[A, B any] struct {
	First  A ` + "`json:\"first\"`" + `
	Second B ` + "`json:\"second\"`" + `
}
`
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"price_range.min.amount_cents":   eventcheck.CodeTypeChange,
			"price_range.max.amount_cents":   eventcheck.CodeTypeChange,
			"dest_price.second.amount_cents": eventcheck.CodeTypeChange,
			"price_dest.first.amount_cents":  eventcheck.CodeTypeChange,
		})
	})

	t.Run("diamond_dag_expands_both_paths", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/address.go": `package vo
type Address struct {
	Zip string ` + "`json:\"zip\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	Billing  vo.Address ` + "`json:\"billing\"`" + `
	Shipping vo.Address ` + "`json:\"shipping\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/address.go"] = `package vo
type Address struct {
	Zip int64 ` + "`json:\"zip\"`" + `
}
`
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"billing.zip":  eventcheck.CodeTypeChange,
			"shipping.zip": eventcheck.CodeTypeChange,
		})
	})

	t.Run("self_recursive_and_mutually_recursive_cross_package_structs", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"pkga/node.go": `package pkga
import "example.com/app/pkgb"
type NodeA struct {
	Name string      ` + "`json:\"name\"`" + `
	B    *pkgb.NodeB ` + "`json:\"b\"`" + `
}
`,
			"pkgb/node.go": `package pkgb
import "example.com/app/pkga"
type NodeB struct {
	Count int32       ` + "`json:\"count\"`" + `
	A     *pkga.NodeA ` + "`json:\"a\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/pkga"
type TreeNode struct {
	Value    string     ` + "`json:\"value\"`" + `
	Parent   *TreeNode  ` + "`json:\"parent\"`" + `
	Children []TreeNode ` + "`json:\"children\"`" + `
}
type GraphUpdated struct {
	Root pkga.NodeA ` + "`json:\"root\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["pkgb/node.go"] = `package pkgb
import "example.com/app/pkga"
type NodeB struct {
	Count int64       ` + "`json:\"count\"`" + `
	A     *pkga.NodeA ` + "`json:\"a\"`" + `
}
`
		headFiles["internal/orders/domain/events/v1/order.go"] = `package v1
import "example.com/app/pkga"
type TreeNode struct {
	Value    int64      ` + "`json:\"value\"`" + `
	Parent   *TreeNode  ` + "`json:\"parent\"`" + `
	Children []TreeNode ` + "`json:\"children\"`" + `
}
type GraphUpdated struct {
	Root pkga.NodeA ` + "`json:\"root\"`" + `
}
`
		assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, map[string]string{
			"TreeNode:value":            eventcheck.CodeTypeChange,
			"GraphUpdated:root.b.count": eventcheck.CodeVersionMutated,
		})
	})

	t.Run("type_alias_vs_defined_type_method_inheritance", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/money.go": `package vo
type Money struct {
	Cents int64 ` + "`json:\"cents\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type MoneyAlias = vo.Money
type LocalMoney vo.Money
type OrderPriced struct {
	Alias   MoneyAlias ` + "`json:\"alias\"`" + `
	Defined LocalMoney ` + "`json:\"defined\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/money.go"] = `package vo
type Money struct {
	Cents int64 ` + "`json:\"cents\"`" + `
}
func (m Money) MarshalJSON() ([]byte, error) { return []byte("0"), nil }
`
		// Alias inherits vo.Money.MarshalJSON -> EVENT003.
		// Defined LocalMoney does NOT inherit vo.Money.MarshalJSON -> 0 violations on "defined"!
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"alias": eventcheck.CodeTypeChange,
		})
	})
}

func testCat6OverlappingNamesAndWeirdImports(t *testing.T) {
	t.Parallel()

	t.Run("same_last_segment_aliased_and_separate_files", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"billing/money/money.go": `package money
type Amount struct {
	Fiat string ` + "`json:\"fiat\"`" + `
}
`,
			"crypto/money/money.go": `package money
type Amount struct {
	Sats int64 ` + "`json:\"sats\"`" + `
}
`,
			"internal/orders/domain/events/v1/a.go": `package v1
import (
	"example.com/app/billing/money"
	cmoney "example.com/app/crypto/money"
)
type PaidBoth struct {
	Fiat   money.Amount  ` + "`json:\"fiat_amt\"`" + `
	Crypto cmoney.Amount ` + "`json:\"crypto_amt\"`" + `
}
`,
			"internal/orders/domain/events/v1/b.go": `package v1
import "example.com/app/crypto/money"
type PaidCrypto struct {
	Crypto money.Amount ` + "`json:\"crypto_amt\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["crypto/money/money.go"] = `package money
type Amount struct {
	Sats string ` + "`json:\"sats\"`" + `
}
`
		assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, map[string]string{
			"PaidBoth:crypto_amt.sats":   eventcheck.CodeTypeChange,
			"PaidCrypto:crypto_amt.sats": eventcheck.CodeTypeChange,
		})
	})

	t.Run("dir_name_mismatch_major_ver_dot_import_ignored_files_multifile", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo_v2/price.go": `package money
type Price struct {
	Value int64 ` + "`json:\"value\"`" + `
}
`,
			"shared/vo_v2/price_test.go": `package money
func brokenTestSyntax(
`,
			"shared/vo_v2/ext_test.go": `package money_test
type Price struct { Value string ` + "`json:\"value\"`" + ` }
`,
			"shared/vo_v2/ignored_new.go": `//go:build ignore
package money
type Price struct { Value bool ` + "`json:\"value\"`" + ` }
`,
			"shared/vo_v2/ignored_old.go": `// +build ignore
package money
type Price struct { Value float64 ` + "`json:\"value\"`" + ` }
`,
			"shared/v2/go.mod": "module example.com/shared/v2\n\ngo 1.27.4\n",
			"shared/v2/token.go": `package shared
type Token struct {
	ID string ` + "`json:\"id\"`" + `
}
`,
			"go.work": "go 1.27.4\n\nuse (\n\t.\n\t./shared/v2\n)\n",
			"shared/dotpkg/dot.go": `package dotpkg
type Label struct {
	Text string ` + "`json:\"text\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import (
	"example.com/app/shared/vo_v2"
	"example.com/shared/v2"
	. "example.com/app/shared/dotpkg"
)
type OrderCreated struct {
	Price money.Price  ` + "`json:\"price\"`" + `
	Token shared.Token ` + "`json:\"token\"`" + `
	Lbl   Label        ` + "`json:\"lbl\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo_v2/price.go"] = `package money
type Price struct {
	Value string ` + "`json:\"value\"`" + `
}
`
		headFiles["shared/vo_v2/price_json.go"] = `package money
func (p Price) MarshalJSON() ([]byte, error) { return []byte("0"), nil }
`
		headFiles["shared/v2/token.go"] = `package shared
type Token struct {
	ID int64 ` + "`json:\"id\"`" + `
}
`
		headFiles["shared/dotpkg/dot.go"] = `package dotpkg
type Label struct {
	Text int64 ` + "`json:\"text\"`" + `
}
`
		// price gains MarshalJSON in a separate file (price_json.go) -> EVENT003 on price!
		// token.id changes string->int64 -> EVENT003 on token.id!
		// lbl.text changes string->int64 (resolved via dot import!) -> EVENT003 on lbl.text!
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"price":    eventcheck.CodeTypeChange,
			"token.id": eventcheck.CodeTypeChange,
			"lbl.text": eventcheck.CodeTypeChange,
		})
	})
}

func testCat7GoWorkMonorepoReplaceSubdirs(t *testing.T) {
	t.Parallel()

	t.Run("gowork_root_subdir_and_git_subdir", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.work":            "go 1.27.4\n\nuse (\n\t./services/orders\n\t./libs/shared\n)\n",
			"libs/shared/go.mod": "module example.com/shared\n\ngo 1.27.4\n",
			"libs/shared/vo/money.go": `package vo
type Money struct {
	Cents int64 ` + "`json:\"cents\"`" + `
}
`,
			"services/orders/go.mod": "module example.com/orders\n\ngo 1.27.4\n",
			"services/orders/domain/events/v1/order.go": `package v1
import "example.com/shared/vo"
type OrderCreated struct {
	Total vo.Money ` + "`json:\"total\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["libs/shared/vo/money.go"] = `package vo
type Money struct {
	Cents string ` + "`json:\"cents\"`" + `
}
`
		base := t.TempDir()
		head := t.TempDir()
		writeFiles(t, base, baseFiles)
		writeFiles(t, head, headFiles)

		// 1. FS from repo root
		vs, err := eventcheck.Check(eventcheck.Options{Dir: head, Against: base})
		if err != nil {
			t.Fatalf("FS root Check error: %v", err)
		}
		assertViolationsMap(t, vs, map[string]string{"total.cents": eventcheck.CodeTypeChange}, false)

		// 2. FS from subdir ./services/orders (walks up to parent go.work!)
		vs, err = eventcheck.Check(eventcheck.Options{
			Dir:     filepath.Join(head, "services", "orders"),
			Against: filepath.Join(base, "services", "orders"),
		})
		if err != nil {
			t.Fatalf("FS subdir Check error: %v", err)
		}
		assertViolationsMap(t, vs, map[string]string{"total.cents": eventcheck.CodeTypeChange}, false)

		// 3. Git from root & Git subdir fragment
		repo := t.TempDir()
		initGitWithBaseline(t, repo, baseFiles, headFiles)

		vs, err = eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"})
		if err != nil {
			t.Fatalf("Git root Check error: %v", err)
		}
		assertViolationsMap(t, vs, map[string]string{"total.cents": eventcheck.CodeTypeChange}, false)

		vs, err = eventcheck.Check(eventcheck.Options{
			Dir:     filepath.Join(repo, "services", "orders"),
			Against: filepath.Join(repo, ".git") + "#branch=main,subdir=services/orders",
		})
		if err != nil {
			t.Fatalf("Git subdir fragment Check error: %v", err)
		}
		assertViolationsMap(t, vs, map[string]string{"total.cents": eventcheck.CodeTypeChange}, false)
	})

	t.Run("gomod_local_replace_single_and_block_and_gowork_replace", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"libs/shared/go.mod": "module example.com/shared\n\ngo 1.27.4\n",
			"libs/shared/vo/addr.go": `package vo
type Addr struct {
	City string ` + "`json:\"city\"`" + `
}
`,
			"libs/alt/go.mod": "module example.com/alt\n\ngo 1.27.4\n",
			"libs/alt/alt.go": `package alt
type Code struct {
	Val string ` + "`json:\"val\"`" + `
}
`,
			"services/orders/go.mod": `module example.com/orders

go 1.27.4

replace example.com/shared => ../../libs/shared

replace (
	example.com/alt v1.0.0 => ../../libs/alt
)
`,
			"services/orders/domain/events/v1/order.go": `package v1
import (
	"example.com/alt"
	"example.com/shared/vo"
)
type OrderCreated struct {
	Addr vo.Addr  ` + "`json:\"addr\"`" + `
	Code alt.Code ` + "`json:\"code\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["libs/shared/vo/addr.go"] = `package vo
type Addr struct {
	City int64 ` + "`json:\"city\"`" + `
}
`
		headFiles["libs/alt/alt.go"] = `package alt
type Code struct {
	Val int64 ` + "`json:\"val\"`" + `
}
`
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"addr.city": eventcheck.CodeTypeChange,
			"code.val":  eventcheck.CodeTypeChange,
		})

		// go.work replace overrides module directory
		wsBase := map[string]string{
			"go.work":         "go 1.27.4\n\nuse ./svc\n\nreplace example.com/lib => ./lib_override\n",
			"lib_orig/go.mod": "module example.com/lib\n\ngo 1.27.4\n",
			"lib_orig/lib.go": `package lib
type Item struct { X string ` + "`json:\"x\"`" + ` }
`,
			"lib_override/go.mod": "module example.com/lib\n\ngo 1.27.4\n",
			"lib_override/lib.go": `package lib
type Item struct { Y string ` + "`json:\"y\"`" + ` }
`,
			"svc/go.mod": "module example.com/svc\n\ngo 1.27.4\n",
			"svc/domain/events/v1/e.go": `package v1
import "example.com/lib"
type E struct { Item lib.Item ` + "`json:\"item\"`" + ` }
`,
		}
		wsHead := copyMap(wsBase)
		wsHead["lib_override/lib.go"] = `package lib
type Item struct { Y int64 ` + "`json:\"y\"`" + ` }
`
		assertFSAndGitViolations(t, wsBase, wsHead, map[string]string{
			"item.y": eventcheck.CodeTypeChange,
		})
	})

	t.Run("nested_gomod_boundary_isolation_and_single_dir_parent_walk", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod":        "module example.com/repo\n\ngo 1.27.4\n",
			"shared/go.mod": "module example.com/other/shared\n\ngo 1.27.4\n",
			"shared/vo/x.go": `package vo
type Box struct {
	V string ` + "`json:\"v\"`" + `
}
`,
			"ordering/domain/order.go": `package domain
type Ref struct {
	ID string ` + "`json:\"id\"`" + `
}
`,
			"ordering/domain/events/v1/order.go": `package v1
import (
	"net/url"
	"time"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"example.com/other/shared/vo"
	"example.com/repo/ordering/domain"
)
type OrderCreated struct {
	Box   vo.Box          ` + "`json:\"box\"`" + `
	Ref   domain.Ref      ` + "`json:\"ref\"`" + `
	At    time.Time       ` + "`json:\"at\"`" + `
	Link  url.URL         ` + "`json:\"link\"`" + `
	ID    uuid.UUID       ` + "`json:\"id\"`" + `
	Price decimal.Decimal ` + "`json:\"price\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/x.go"] = `package vo
type Box struct {
	V int64 ` + "`json:\"v\"`" + `
}
`
		headFiles["ordering/domain/order.go"] = `package domain
type Ref struct {
	ID int64 ` + "`json:\"id\"`" + `
}
`
		// 1. From repo root (discovers nested shared/go.mod and isolates root module).
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"box.v":  eventcheck.CodeTypeChange,
			"ref.id": eventcheck.CodeTypeChange,
		})

		// 2. Single standalone events dir walking up to parent go.mod resolves sibling ordering/domain.
		base := t.TempDir()
		head := t.TempDir()
		writeFiles(t, base, baseFiles)
		writeFiles(t, head, headFiles)

		vs, err := eventcheck.Check(eventcheck.Options{
			Dir:     filepath.Join(head, "ordering", "domain", "events"),
			Against: filepath.Join(base, "ordering", "domain", "events"),
		})
		if err != nil {
			t.Fatalf("single events dir Check error: %v", err)
		}
		assertViolationsMap(t, vs, map[string]string{
			"ref.id": eventcheck.CodeTypeChange,
		}, false)
	})

	t.Run("root_module_never_leaks_into_nested_module", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod":        "module example.com/repo\n\ngo 1.27.4\n",
			"shared/go.mod": "module example.com/other/shared\n\ngo 1.27.4\n",
			"shared/vo/x.go": `package vo
type Box struct {
	V string ` + "`json:\"v\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/repo/shared/vo"
type OrderCreated struct {
	Box vo.Box ` + "`json:\"box\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/x.go"] = `package vo
type Box struct {
	V int64 ` + "`json:\"v\"`" + `
}
`
		// Because shared/ declares a different module path, example.com/repo/shared/vo
		// must NOT leak into shared/vo/x.go.
		assertFSAndGitViolations(t, baseFiles, headFiles, nil)
	})
}

func testCat8CustomMarshalersAndIgnore(t *testing.T) {
	t.Parallel()

	t.Run("add_remove_marshal_and_unmarshal_json_text", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type AddMJ struct{ X string ` + "`json:\"x\"`" + ` }
type RemMJ struct{ X string ` + "`json:\"x\"`" + ` }
func (RemMJ) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type AddMT struct{ X string ` + "`json:\"x\"`" + ` }
type AddUJ struct{ X string ` + "`json:\"x\"`" + ` }
type AddUT struct{ X string ` + "`json:\"x\"`" + ` }
type ExistingMJ struct{ internal string }
func (*ExistingMJ) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type EmbeddedBase struct{ E string ` + "`json:\"e\"`" + ` }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	A vo.AddMJ      ` + "`json:\"a\"`" + `
	B vo.RemMJ      ` + "`json:\"b\"`" + `
	C vo.AddMT      ` + "`json:\"c\"`" + `
	D vo.AddUJ      ` + "`json:\"d\"`" + `
	E vo.AddUT      ` + "`json:\"e\"`" + `
	F vo.ExistingMJ ` + "`json:\"f\"`" + `
}
type EmbeddedHijack struct {
	vo.EmbeddedBase
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type AddMJ struct{ X string ` + "`json:\"x\"`" + ` }
func (*AddMJ) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type RemMJ struct{ X string ` + "`json:\"x\"`" + ` }
type AddMT struct{ X string ` + "`json:\"x\"`" + ` }
func (AddMT) MarshalText() ([]byte, error) { return []byte(""), nil }
type AddUJ struct{ X int64 ` + "`json:\"x\"`" + ` }
func (*AddUJ) UnmarshalJSON([]byte) error { return nil }
type AddUT struct{ X string ` + "`json:\"x\"`" + ` }
func (*AddUT) UnmarshalText([]byte) error { return nil }
type ExistingMJ struct{ renamedInternal int64 }
func (*ExistingMJ) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type EmbeddedBase struct{ E string ` + "`json:\"e\"`" + ` }
func (EmbeddedBase) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
`,
			"internal/orders/domain/events/v1/order.go": baseFiles["internal/orders/domain/events/v1/order.go"],
		}

		vs := assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, nil)
		got := make(map[string]int)
		for i := range vs {
			v := &vs[i]
			key := v.Event + ":" + v.Field + ":" + v.Code
			got[key]++
			if !strings.Contains(v.Message, "eventcheck:ignore=custom-marshaler") && v.Field != "d.x" {
				t.Errorf("expected ignore directive hint in message for %+v", *v)
			}
		}
		wantKeys := []string{
			"OrderCreated:a:EVENT003",
			"OrderCreated:b:EVENT003",
			"OrderCreated:c:EVENT003",
			"OrderCreated:d:EVENT004",
			"OrderCreated:d.x:EVENT003",
			"OrderCreated:e:EVENT004",
			"EmbeddedHijack::EVENT003",
		}
		if len(vs) != len(wantKeys) {
			t.Fatalf("got %d violations %+v, want %d keys %v", len(vs), vs, len(wantKeys), wantKeys)
		}
		for _, wk := range wantKeys {
			if got[wk] != 1 {
				t.Errorf("missing expected violation %q (got=%v)", wk, got)
			}
		}
	})

	t.Run("ignore_comment_on_method_and_type_with_rationale", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type MethodIgnored struct{ X string ` + "`json:\"x\"`" + ` }
type TypeIgnored struct{ X string ` + "`json:\"x\"`" + ` }
type UnmarshalIgnoredWithBreak struct{ X string ` + "`json:\"x\"`" + ` }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	M vo.MethodIgnored             ` + "`json:\"m\"`" + `
	T vo.TypeIgnored               ` + "`json:\"t\"`" + `
	U vo.UnmarshalIgnoredWithBreak ` + "`json:\"u\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type MethodIgnored struct{ X string ` + "`json:\"x\"`" + ` }
//eventcheck:ignore=custom-marshaler preserves exact wire encoding
func (MethodIgnored) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }

//eventcheck:ignore=custom-marshaler
type TypeIgnored struct{ X string ` + "`json:\"x\"`" + ` }
func (TypeIgnored) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }

type UnmarshalIgnoredWithBreak struct{ X int64 ` + "`json:\"x\"`" + ` }
// eventcheck:ignore=custom-marshaler: tolerates legacy string payloads
func (*UnmarshalIgnoredWithBreak) UnmarshalJSON([]byte) error { return nil }
`,
			"internal/orders/domain/events/v1/order.go": baseFiles["internal/orders/domain/events/v1/order.go"],
		}
		// MethodIgnored & TypeIgnored suppressed; UnmarshalIgnoredWithBreak suppresses UnmarshalJSON
		// EVENT004 BUT still catches X string -> int64 (EVENT003)!
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"u.x": eventcheck.CodeTypeChange,
		})
	})

	t.Run("event_level_custom_marshaler_added_and_existing_refactor", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type AddedEv struct{ ID string ` + "`json:\"id\"`" + ` }
type StableEv struct{ raw string }
func (StableEv) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"internal/orders/domain/events/v1/order.go": `package v1
type AddedEv struct{ ID string ` + "`json:\"id\"`" + ` }
func (AddedEv) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type StableEv struct{ internalBytes []byte }
func (StableEv) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
`,
		}
		assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, map[string]string{
			"AddedEv:": eventcheck.CodeTypeChange,
		})
	})

	t.Run("tagged_embedded_struct_and_alias_to_defined_marshaler_behavior", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type Inner struct{ X string ` + "`json:\"x\"`" + ` }
type Custom struct{ raw string }
func (Custom) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type TaggedHijack struct {
	vo.Inner ` + "`json:\"inner\"`" + `
}
type SwappedAlias = vo.Custom
type Holder struct {
	Val SwappedAlias ` + "`json:\"val\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type Inner struct{ X string ` + "`json:\"x\"`" + ` }
func (Inner) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type Custom struct{ raw string }
func (Custom) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type TaggedHijack struct {
	vo.Inner ` + "`json:\"inner\"`" + `
}
type SwappedAlias vo.Custom
type Holder struct {
	Val SwappedAlias ` + "`json:\"val\"`" + `
}
`,
		}
		// Tagged embedding still promotes Inner.MarshalJSON -> EVENT003 on TaggedHijack.
		// Changing SwappedAlias from alias (=) to defined type drops inherited MarshalJSON -> EVENT003 on val.
		assertFSAndGitViolationsMultiEvent(t, baseFiles, headFiles, map[string]string{
			"TaggedHijack:": eventcheck.CodeTypeChange,
			"Holder:val":    eventcheck.CodeTypeChange,
		})
	})

	t.Run("ignore_on_marshal_removal_and_marshal_text_and_unmarshal_text", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
//eventcheck:ignore=custom-marshaler removing legacy encoder
type RemoveIgnored struct{ X string ` + "`json:\"x\"`" + ` }
func (RemoveIgnored) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
type TextIgnored struct{ X string ` + "`json:\"x\"`" + ` }
type UTextIgnored struct{ X string ` + "`json:\"x\"`" + ` }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	A vo.RemoveIgnored ` + "`json:\"a\"`" + `
	B vo.TextIgnored   ` + "`json:\"b\"`" + `
	C vo.UTextIgnored  ` + "`json:\"c\"`" + `
}
`,
		}
		headFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
//eventcheck:ignore=custom-marshaler removing legacy encoder
type RemoveIgnored struct{ X string ` + "`json:\"x\"`" + ` }
type TextIgnored struct{ X string ` + "`json:\"x\"`" + ` }
//eventcheck:ignore=custom-marshaler
func (TextIgnored) MarshalText() ([]byte, error) { return []byte(""), nil }
type UTextIgnored struct{ X string ` + "`json:\"x\"`" + ` }
//eventcheck:ignore=custom-marshaler
func (*UTextIgnored) UnmarshalText([]byte) error { return nil }
`,
			"internal/orders/domain/events/v1/order.go": baseFiles["internal/orders/domain/events/v1/order.go"],
		}
		assertFSAndGitViolations(t, baseFiles, headFiles, nil)
	})

	t.Run("custom_marshaler_struct_to_scalar_refactor_allowed", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type Opaque struct{ raw string }
func (Opaque) MarshalJSON() ([]byte, error) { return []byte("\"\""), nil }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	O vo.Opaque ` + "`json:\"o\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/types.go"] = `package vo
type Opaque string
func (Opaque) MarshalJSON() ([]byte, error) { return []byte("\"\""), nil }
`
		assertFSAndGitViolations(t, baseFiles, headFiles, nil)
	})

	t.Run("generic_vo_with_custom_marshaler_on_generic_receiver", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/types.go": `package vo
type Box[T any] struct{ V T ` + "`json:\"v\"`" + ` }
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	B vo.Box[string] ` + "`json:\"b\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/types.go"] = `package vo
type Box[T any] struct{ V T ` + "`json:\"v\"`" + ` }
func (b *Box[T]) MarshalJSON() ([]byte, error) { return []byte("{}"), nil }
`
		assertFSAndGitViolations(t, baseFiles, headFiles, map[string]string{
			"b": eventcheck.CodeTypeChange,
		})
	})
}

func testCat9Event005ParityAndResilience(t *testing.T) {
	t.Parallel()

	t.Run("choreo_cross_package_scalar_vos_and_methods_pass", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"specs/ordering/ordering.choreo": `context ordering {
	event OrderPlaced {
		fields {
			email: string
			status: string
			tags: []string
			optional_tag: string?
			shipping: any
			lines: []any
			created_at: timestamp
			order_id: uuid
		}
	}
}
`,
			"internal/ordering/domain/types/types.go": `package types
type OrderStatus string
func (s OrderStatus) IsValid() bool { return s != "" }
func (s *OrderStatus) UnmarshalText([]byte) error { return nil }
type OrderTag string
func (r OrderTag) MarshalText() ([]byte, error) { return []byte(r), nil }
type Email string
`,
			"shared/vo/order.go": `package vo
type Address struct {
	City string ` + "`json:\"city\"`" + `
}
type OrderLine struct {
	SKU string ` + "`json:\"sku\"`" + `
}
`,
			"internal/ordering/domain/events/v1/order.go": `package v1
import (
	"time"
	"github.com/google/uuid"
	"example.com/app/internal/ordering/domain/types"
	"example.com/app/shared/vo"
)
type OrderPlaced struct {
	Email       types.Email      ` + "`json:\"email\"`" + `
	Status      types.OrderStatus ` + "`json:\"status\"`" + `
	Tags        []types.OrderTag ` + "`json:\"tags\"`" + `
	OptionalTag *types.OrderTag  ` + "`json:\"optional_tag,omitempty\"`" + `
	Shipping    vo.Address       ` + "`json:\"shipping\"`" + `
	Lines       []vo.OrderLine   ` + "`json:\"lines\"`" + `
	CreatedAt   time.Time        ` + "`json:\"created_at\"`" + `
	OrderID     uuid.UUID        ` + "`json:\"order_id\"`" + `
}
`,
		})

		vs, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir error: %v", err)
		}
		if len(vs) != 0 {
			t.Fatalf("expected 0 EVENT005 violations, got %+v", vs)
		}
	})

	t.Run("choreo_catches_scalar_vo_type_mismatch", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"specs/ordering/ordering.choreo": `context ordering {
	event OrderPlaced {
		fields {
			status: string
		}
	}
}
`,
			"internal/ordering/domain/types/types.go": `package types
type OrderStatus int64
`,
			"internal/ordering/domain/events/v1/order.go": `package v1
import "example.com/app/internal/ordering/domain/types"
type OrderPlaced struct {
	Status types.OrderStatus ` + "`json:\"status\"`" + `
}
`,
		})

		vs, err := eventcheck.CheckDir(dir)
		if err != nil {
			t.Fatalf("CheckDir error: %v", err)
		}
		assertViolationsMap(t, vs, map[string]string{
			"status": eventcheck.CodeSpecParityDrift,
		}, false)
	})

	t.Run("private_and_json_dash_fields_inside_vo_cause_zero_false_positives", func(t *testing.T) {
		t.Parallel()

		baseFiles := map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/meta.go": `package vo
type Meta struct {
	ID       string ` + "`json:\"id\"`" + `
	internal string
	Ignored  int ` + "`json:\"-\"`" + `
}
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	Meta vo.Meta ` + "`json:\"meta\"`" + `
}
`,
		}
		headFiles := copyMap(baseFiles)
		headFiles["shared/vo/meta.go"] = `package vo
type Meta struct {
	ID         string ` + "`json:\"id\"`" + `
	renamedInt int64
	IgnoredNew bool ` + "`json:\"-\"`" + `
}
`
		assertFSAndGitViolations(t, baseFiles, headFiles, nil)
	})

	t.Run("syntax_error_in_referenced_vo_fails_loudly", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.27.4\n",
			"shared/vo/broken.go": `package vo
type Broken struct {
	Field string
`,
			"internal/orders/domain/events/v1/order.go": `package v1
import "example.com/app/shared/vo"
type OrderCreated struct {
	B vo.Broken ` + "`json:\"b\"`" + `
}
`,
		})

		_, err := eventcheck.CheckDir(dir)
		if err == nil || !strings.Contains(err.Error(), "parse") {
			t.Fatalf("expected loud parse error for broken VO, got err=%v", err)
		}
	})
}

// --- Test helpers ---

func assertFSAndGitViolations(
	t *testing.T,
	baseFiles, headFiles map[string]string,
	want map[string]string,
) []eventcheck.Violation {
	t.Helper()

	baseDir := t.TempDir()
	headDir := t.TempDir()
	writeFiles(t, baseDir, baseFiles)
	writeFiles(t, headDir, headFiles)

	fsVs, err := eventcheck.Check(eventcheck.Options{Dir: headDir, Against: baseDir})
	if err != nil {
		t.Fatalf("FS Check failed: %v", err)
	}
	assertViolationsMap(t, fsVs, want, false)

	repo := t.TempDir()
	initGitWithBaseline(t, repo, baseFiles, headFiles)
	gitVs, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"})
	if err != nil {
		t.Fatalf("Git Check failed: %v", err)
	}
	assertViolationsMap(t, gitVs, want, false)
	return fsVs
}

func assertFSAndGitViolationsMultiEvent(
	t *testing.T,
	baseFiles, headFiles map[string]string,
	want map[string]string,
) []eventcheck.Violation {
	t.Helper()

	baseDir := t.TempDir()
	headDir := t.TempDir()
	writeFiles(t, baseDir, baseFiles)
	writeFiles(t, headDir, headFiles)

	fsVs, err := eventcheck.Check(eventcheck.Options{Dir: headDir, Against: baseDir})
	if err != nil {
		t.Fatalf("FS Check failed: %v", err)
	}
	if want != nil {
		assertViolationsMap(t, fsVs, want, true)
	}

	repo := t.TempDir()
	initGitWithBaseline(t, repo, baseFiles, headFiles)
	gitVs, err := eventcheck.Check(eventcheck.Options{Dir: repo, Against: "main"})
	if err != nil {
		t.Fatalf("Git Check failed: %v", err)
	}
	if want != nil {
		assertViolationsMap(t, gitVs, want, true)
	}
	return fsVs
}

func assertViolationsMap(t *testing.T, vs []eventcheck.Violation, want map[string]string, includeEvent bool) {
	t.Helper()

	got := make(map[string]string, len(vs))
	for i := range vs {
		k := vs[i].Field
		if includeEvent {
			k = vs[i].Event + ":" + k
		}
		got[k] = vs[i].Code
	}
	if len(got) != len(want) {
		t.Fatalf("violation count mismatch:\n  got  = %v\n  want = %v\n  all  = %+v", got, want, vs)
	}
	for k, wantCode := range want {
		if got[k] != wantCode {
			t.Errorf("violation %q: got code %q, want %q", k, got[k], wantCode)
		}
	}
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
}

func initGitWithBaseline(t *testing.T, repo string, baseFiles, headFiles map[string]string) {
	t.Helper()
	runGitCmd(t, repo, "init", "-b", "main")
	runGitCmd(t, repo, "config", "user.email", "test@eventsalsa.dev")
	runGitCmd(t, repo, "config", "user.name", "Test")
	runGitCmd(t, repo, "config", "commit.gpgsign", "false")

	writeFiles(t, repo, baseFiles)
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "baseline")

	// Clear working tree files (except .git) before writing headFiles.
	entries, err := os.ReadDir(repo)
	if err != nil {
		t.Fatalf("readdir %s: %v", repo, err)
	}
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		if rmErr := os.RemoveAll(filepath.Join(repo, e.Name())); rmErr != nil {
			t.Fatalf("remove %s: %v", e.Name(), rmErr)
		}
	}
	writeFiles(t, repo, headFiles)
}

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func copyMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
