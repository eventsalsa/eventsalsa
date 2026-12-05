package reactors_test

import (
	"testing"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/reactors"
	storepostgres "eventsalsa.dev/store/postgres"
)

func TestNewRelayDaemonValidation(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})
	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	var fakePool *pgxpool.Pool

	if _, err := reactors.NewRelayDaemon(nil, es, ps, reactors.RelayConfig{PoisonTopic: "poison"}); err == nil {
		t.Fatal("expected error for nil pool")
	}
	if _, err := reactors.NewRelayDaemon(fakePool, nil, ps, reactors.RelayConfig{PoisonTopic: "poison"}); err == nil {
		t.Fatal("expected error for nil eventStore")
	}

	fakePool = &pgxpool.Pool{}
	if _, err := reactors.NewRelayDaemon(fakePool, es, nil, reactors.RelayConfig{PoisonTopic: "poison"}); err == nil {
		t.Fatal("expected error for nil publisher")
	}
	if _, err := reactors.NewRelayDaemon(fakePool, es, ps, reactors.RelayConfig{}); err == nil {
		t.Fatal("expected error for empty poison topic")
	}
	daemon, err := reactors.NewRelayDaemon(fakePool, es, ps, reactors.RelayConfig{PoisonTopic: "eventsalsa.poison"})
	if err != nil {
		t.Fatalf("valid NewRelayDaemon: %v", err)
	}
	if daemon == nil {
		t.Fatal("expected non-nil daemon")
	}
}
