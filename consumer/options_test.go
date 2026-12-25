package consumer

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"
)

func TestApplyOptionsMaxConsecutiveFailures(t *testing.T) {
	defaults := DefaultConfig()

	tests := []struct {
		name    string
		opts    []Option
		want    int
		wantErr error
	}{
		{
			name: "omitted keeps default",
			opts: nil,
			want: defaults.MaxConsecutiveFailures,
		},
		{
			name: "zero disables fatal shutdown",
			opts: []Option{WithMaxConsecutiveFailures(0)},
			want: 0,
		},
		{
			name: "negative value is preserved",
			opts: []Option{WithMaxConsecutiveFailures(-1)},
			want: -1,
		},
		{
			name: "positive value is preserved",
			opts: []Option{WithMaxConsecutiveFailures(12)},
			want: 12,
		},
		{
			name: "later zero overrides earlier positive value",
			opts: []Option{WithMaxConsecutiveFailures(3), WithMaxConsecutiveFailures(0)},
			want: 0,
		},
		{
			name: "later positive value overrides earlier zero",
			opts: []Option{WithMaxConsecutiveFailures(0), WithMaxConsecutiveFailures(3)},
			want: 3,
		},
		{
			name:    "nil option is rejected",
			opts:    []Option{WithMaxConsecutiveFailures(0), nil},
			wantErr: ErrNilOption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := applyOptions(tc.opts...)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("applyOptions() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("applyOptions() error = %v", err)
			}
			if got.MaxConsecutiveFailures != tc.want {
				t.Fatalf("MaxConsecutiveFailures = %d, want %d", got.MaxConsecutiveFailures, tc.want)
			}
		})
	}
}

func TestRunHandlerMaxConsecutiveFailures(t *testing.T) {
	baseOpts := []Option{
		WithPollInterval(time.Millisecond),
		WithMaxPollInterval(2 * time.Millisecond),
		WithBatchPause(time.Millisecond),
	}

	t.Run("default triggers fatal shutdown after five failures", func(t *testing.T) {
		cfg, err := applyOptions(baseOpts...)
		if err != nil {
			t.Fatalf("applyOptions() error = %v", err)
		}
		d, eventStore := newFailureThresholdTestDaemon(t, &cfg, 0)

		done := make(chan struct{})
		go func() {
			defer close(done)
			d.runHandler(context.Background(), context.Background(), context.Background(), d.registrations[0])
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("runHandler did not trigger fatal shutdown at default threshold")
		}

		select {
		case err := <-d.fatalErrCh:
			if !errors.Is(err, ErrConsecutiveFailures) {
				t.Fatalf("fatal error = %v, want ErrConsecutiveFailures", err)
			}
		default:
			t.Fatal("fatalErrCh is empty, want ErrConsecutiveFailures")
		}

		if got := eventStore.ReadCount(); got != 5 {
			t.Fatalf("ReadCount() = %d, want 5", got)
		}
	})

	t.Run("positive threshold triggers fatal shutdown at configured count", func(t *testing.T) {
		opts := append([]Option(nil), baseOpts...)
		opts = append(opts, WithMaxConsecutiveFailures(2))
		cfg, err := applyOptions(opts...)
		if err != nil {
			t.Fatalf("applyOptions() error = %v", err)
		}
		d, eventStore := newFailureThresholdTestDaemon(t, &cfg, 0)

		done := make(chan struct{})
		go func() {
			defer close(done)
			d.runHandler(context.Background(), context.Background(), context.Background(), d.registrations[0])
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("runHandler did not trigger fatal shutdown at configured threshold")
		}

		select {
		case err := <-d.fatalErrCh:
			if !errors.Is(err, ErrConsecutiveFailures) {
				t.Fatalf("fatal error = %v, want ErrConsecutiveFailures", err)
			}
		default:
			t.Fatal("fatalErrCh is empty, want ErrConsecutiveFailures")
		}

		if got := eventStore.ReadCount(); got != 2 {
			t.Fatalf("ReadCount() = %d, want 2", got)
		}
	})

	for _, tc := range []struct {
		name  string
		limit int
	}{
		{name: "zero disables fatal shutdown", limit: 0},
		{name: "negative disables fatal shutdown", limit: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := append([]Option(nil), baseOpts...)
			opts = append(opts, WithMaxConsecutiveFailures(tc.limit))
			cfg, err := applyOptions(opts...)
			if err != nil {
				t.Fatalf("applyOptions() error = %v", err)
			}
			d, eventStore := newFailureThresholdTestDaemon(t, &cfg, 8)

			controlCtx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				d.runHandler(controlCtx, context.Background(), context.Background(), d.registrations[0])
			}()

			select {
			case <-eventStore.reached:
			case <-done:
				t.Fatalf("runHandler stopped prematurely after %d reads", eventStore.ReadCount())
			case <-time.After(2 * time.Second):
				cancel()
				<-done
				t.Fatal("timed out waiting for consecutive failures beyond default threshold")
			}

			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("runHandler did not stop after cancellation")
			}

			select {
			case err := <-d.fatalErrCh:
				t.Fatalf("unexpected fatal error: %v", err)
			default:
			}

			if got := eventStore.ReadCount(); got < 8 {
				t.Fatalf("ReadCount() = %d, want >= 8", got)
			}
		})
	}
}

func newFailureThresholdTestDaemon(t *testing.T, cfg *Config, targetReads int) (*Daemon, *scriptedReadStore) {
	t.Helper()

	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	pool := &trackingCheckpointPool{stubPgxPool: &stubPgxPool{state: state}}
	eventStore := &scriptedReadStore{
		target:  targetReads,
		reached: make(chan struct{}),
		readFn: func(int) error {
			return errors.New("unclassified read failure")
		},
	}

	registry := NewRegistry()
	if err := registry.AddTxProjection(&stubTxProjection{name: "proj-threshold"}); err != nil {
		t.Fatalf("AddTxProjection() error = %v", err)
	}

	return &Daemon{
		id:             instanceID,
		db:             pool,
		store:          eventStore,
		dispatcher:     &testDispatcher{},
		fatalErrCh:     make(chan error, 1),
		failedHandlers: make(map[string]error),
		registrations:  registry.registrations,
		config:         *cfg,
	}, eventStore
}
