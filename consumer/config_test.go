package consumer

import (
	"context"
	"errors"
	"testing"
	"time"

	"eventsalsa.dev/store"

	"eventsalsa.dev/consumer/postgres"
)

func TestDefaultConfig(t *testing.T) {
	config := DefaultConfig()

	if config.BatchSize != 100 {
		t.Fatalf("BatchSize = %d, want 100", config.BatchSize)
	}
	if config.PollInterval != time.Second {
		t.Fatalf("PollInterval = %v, want %v", config.PollInterval, time.Second)
	}
	if config.MaxPollInterval != 30*time.Second {
		t.Fatalf("MaxPollInterval = %v, want %v", config.MaxPollInterval, 30*time.Second)
	}
	if config.DispatcherInterval != 200*time.Millisecond {
		t.Fatalf("DispatcherInterval = %v, want %v", config.DispatcherInterval, 200*time.Millisecond)
	}
	if config.HeartbeatInterval != 5*time.Second {
		t.Fatalf("HeartbeatInterval = %v, want %v", config.HeartbeatInterval, 5*time.Second)
	}
	if config.HeartbeatTimeout != 30*time.Second {
		t.Fatalf("HeartbeatTimeout = %v, want %v", config.HeartbeatTimeout, 30*time.Second)
	}
	if config.RebalanceInterval != 5*time.Second {
		t.Fatalf("RebalanceInterval = %v, want %v", config.RebalanceInterval, 5*time.Second)
	}
	if config.BatchPause != 200*time.Millisecond {
		t.Fatalf("BatchPause = %v, want %v", config.BatchPause, 200*time.Millisecond)
	}
	if config.BatchTimeout != 30*time.Second {
		t.Fatalf("BatchTimeout = %v, want %v", config.BatchTimeout, 30*time.Second)
	}
	if config.DetachedApplyTimeout != 30*time.Second {
		t.Fatalf("DetachedApplyTimeout = %v, want %v", config.DetachedApplyTimeout, 30*time.Second)
	}
	if config.CheckpointTimeout != 5*time.Second {
		t.Fatalf("CheckpointTimeout = %v, want %v", config.CheckpointTimeout, 5*time.Second)
	}
	if config.ShutdownTimeout != 5*time.Second {
		t.Fatalf("ShutdownTimeout = %v, want %v", config.ShutdownTimeout, 5*time.Second)
	}
	if config.MaxConsecutiveFailures != 5 {
		t.Fatalf("MaxConsecutiveFailures = %d, want 5", config.MaxConsecutiveFailures)
	}
	if config.InstancesTable != postgres.DefaultInstancesTable {
		t.Fatalf("InstancesTable = %q, want %q", config.InstancesTable, postgres.DefaultInstancesTable)
	}
	if config.AssignmentsTable != postgres.DefaultAssignmentsTable {
		t.Fatalf("AssignmentsTable = %q, want %q", config.AssignmentsTable, postgres.DefaultAssignmentsTable)
	}
	if config.CheckpointsTable != postgres.DefaultCheckpointsTable {
		t.Fatalf("CheckpointsTable = %q, want %q", config.CheckpointsTable, postgres.DefaultCheckpointsTable)
	}
	if config.LeaderLeasesTable != postgres.DefaultLeaderLeasesTable {
		t.Fatalf("LeaderLeasesTable = %q, want %q", config.LeaderLeasesTable, postgres.DefaultLeaderLeasesTable)
	}
	if config.LeaderLockKey != nil {
		t.Fatalf("LeaderLockKey = %v, want nil", *config.LeaderLockKey)
	}
	if config.NotifyChannel != "" {
		t.Fatalf("NotifyChannel = %q, want empty", config.NotifyChannel)
	}
	if _, ok := config.Logger.(store.NoOpLogger); !ok {
		t.Fatalf("Logger = %T, want store.NoOpLogger", config.Logger)
	}
	if config.Observer != nil {
		t.Fatalf("Observer = %v, want nil", config.Observer)
	}
}

func TestApplyOptionsComposesMultipleOptions(t *testing.T) {
	logger := configTestLogger{}

	config, err := applyOptions(
		WithBatchSize(17),
		WithPollInterval(2*time.Second),
		WithMaxPollInterval(9*time.Second),
		WithDispatcherInterval(250*time.Millisecond),
		WithHeartbeatInterval(6*time.Second),
		WithHeartbeatTimeout(45*time.Second),
		WithRebalanceInterval(7*time.Second),
		WithBatchPause(300*time.Millisecond),
		WithBatchTimeout(15*time.Second),
		WithDetachedApplyTimeout(11*time.Second),
		WithCheckpointTimeout(3*time.Second),
		WithShutdownTimeout(12*time.Second),
		WithInstancesTable("custom_instances"),
		WithAssignmentsTable("custom_assignments"),
		WithCheckpointsTable("custom_checkpoints"),
		WithLeaderLeasesTable("custom_leases"),
		WithLeaderLockKey(42),
		WithLogger(logger),
		WithObserver(&recordingObserver{}),
	)
	if err != nil {
		t.Fatalf("applyOptions() error = %v", err)
	}

	if config.BatchSize != 17 {
		t.Fatalf("BatchSize = %d, want 17", config.BatchSize)
	}
	if config.PollInterval != 2*time.Second {
		t.Fatalf("PollInterval = %v, want %v", config.PollInterval, 2*time.Second)
	}
	if config.MaxPollInterval != 9*time.Second {
		t.Fatalf("MaxPollInterval = %v, want %v", config.MaxPollInterval, 9*time.Second)
	}
	if config.DispatcherInterval != 250*time.Millisecond {
		t.Fatalf("DispatcherInterval = %v, want %v", config.DispatcherInterval, 250*time.Millisecond)
	}
	if config.HeartbeatInterval != 6*time.Second {
		t.Fatalf("HeartbeatInterval = %v, want %v", config.HeartbeatInterval, 6*time.Second)
	}
	if config.HeartbeatTimeout != 45*time.Second {
		t.Fatalf("HeartbeatTimeout = %v, want %v", config.HeartbeatTimeout, 45*time.Second)
	}
	if config.RebalanceInterval != 7*time.Second {
		t.Fatalf("RebalanceInterval = %v, want %v", config.RebalanceInterval, 7*time.Second)
	}
	if config.BatchPause != 300*time.Millisecond {
		t.Fatalf("BatchPause = %v, want %v", config.BatchPause, 300*time.Millisecond)
	}
	if config.BatchTimeout != 15*time.Second {
		t.Fatalf("BatchTimeout = %v, want %v", config.BatchTimeout, 15*time.Second)
	}
	if config.DetachedApplyTimeout != 11*time.Second {
		t.Fatalf("DetachedApplyTimeout = %v, want %v", config.DetachedApplyTimeout, 11*time.Second)
	}
	if config.CheckpointTimeout != 3*time.Second {
		t.Fatalf("CheckpointTimeout = %v, want %v", config.CheckpointTimeout, 3*time.Second)
	}
	if config.ShutdownTimeout != 12*time.Second {
		t.Fatalf("ShutdownTimeout = %v, want %v", config.ShutdownTimeout, 12*time.Second)
	}
	if config.InstancesTable != "custom_instances" {
		t.Fatalf("InstancesTable = %q, want %q", config.InstancesTable, "custom_instances")
	}
	if config.AssignmentsTable != "custom_assignments" {
		t.Fatalf("AssignmentsTable = %q, want %q", config.AssignmentsTable, "custom_assignments")
	}
	if config.CheckpointsTable != "custom_checkpoints" {
		t.Fatalf("CheckpointsTable = %q, want %q", config.CheckpointsTable, "custom_checkpoints")
	}
	if config.LeaderLeasesTable != "custom_leases" {
		t.Fatalf("LeaderLeasesTable = %q, want %q", config.LeaderLeasesTable, "custom_leases")
	}
	if config.LeaderLockKey == nil || *config.LeaderLockKey != 42 {
		t.Fatalf("LeaderLockKey = %v, want 42", config.LeaderLockKey)
	}
	if config.Logger != logger {
		t.Fatalf("Logger = %v, want %v", config.Logger, logger)
	}
	if _, ok := config.Observer.(*recordingObserver); !ok {
		t.Fatalf("Observer = %T, want *recordingObserver", config.Observer)
	}
}

func TestOptionFunctions(t *testing.T) {
	logger := store.NoOpLogger{}
	obs := &recordingObserver{}
	config := Config{}

	WithBatchSize(17)(&config)
	WithPollInterval(2 * time.Second)(&config)
	WithMaxPollInterval(9 * time.Second)(&config)
	WithDispatcherInterval(250 * time.Millisecond)(&config)
	WithHeartbeatInterval(6 * time.Second)(&config)
	WithHeartbeatTimeout(45 * time.Second)(&config)
	WithRebalanceInterval(7 * time.Second)(&config)
	WithBatchPause(300 * time.Millisecond)(&config)
	WithBatchTimeout(20 * time.Second)(&config)
	WithDetachedApplyTimeout(14 * time.Second)(&config)
	WithCheckpointTimeout(4 * time.Second)(&config)
	WithShutdownTimeout(8 * time.Second)(&config)
	WithInstancesTable("custom_instances")(&config)
	WithAssignmentsTable("custom_assignments")(&config)
	WithCheckpointsTable("custom_checkpoints")(&config)
	WithLeaderLeasesTable("custom_leases")(&config)
	WithLeaderLockKey(0)(&config)
	WithLogger(logger)(&config)
	WithObserver(obs)(&config)

	if config.BatchSize != 17 {
		t.Fatalf("BatchSize = %d, want 17", config.BatchSize)
	}
	if config.PollInterval != 2*time.Second {
		t.Fatalf("PollInterval = %v, want %v", config.PollInterval, 2*time.Second)
	}
	if config.MaxPollInterval != 9*time.Second {
		t.Fatalf("MaxPollInterval = %v, want %v", config.MaxPollInterval, 9*time.Second)
	}
	if config.DispatcherInterval != 250*time.Millisecond {
		t.Fatalf("DispatcherInterval = %v, want %v", config.DispatcherInterval, 250*time.Millisecond)
	}
	if config.HeartbeatInterval != 6*time.Second {
		t.Fatalf("HeartbeatInterval = %v, want %v", config.HeartbeatInterval, 6*time.Second)
	}
	if config.HeartbeatTimeout != 45*time.Second {
		t.Fatalf("HeartbeatTimeout = %v, want %v", config.HeartbeatTimeout, 45*time.Second)
	}
	if config.RebalanceInterval != 7*time.Second {
		t.Fatalf("RebalanceInterval = %v, want %v", config.RebalanceInterval, 7*time.Second)
	}
	if config.BatchPause != 300*time.Millisecond {
		t.Fatalf("BatchPause = %v, want %v", config.BatchPause, 300*time.Millisecond)
	}
	if config.BatchTimeout != 20*time.Second {
		t.Fatalf("BatchTimeout = %v, want %v", config.BatchTimeout, 20*time.Second)
	}
	if config.DetachedApplyTimeout != 14*time.Second {
		t.Fatalf("DetachedApplyTimeout = %v, want %v", config.DetachedApplyTimeout, 14*time.Second)
	}
	if config.CheckpointTimeout != 4*time.Second {
		t.Fatalf("CheckpointTimeout = %v, want %v", config.CheckpointTimeout, 4*time.Second)
	}
	if config.ShutdownTimeout != 8*time.Second {
		t.Fatalf("ShutdownTimeout = %v, want %v", config.ShutdownTimeout, 8*time.Second)
	}
	if config.InstancesTable != "custom_instances" {
		t.Fatalf("InstancesTable = %q, want %q", config.InstancesTable, "custom_instances")
	}
	if config.AssignmentsTable != "custom_assignments" {
		t.Fatalf("AssignmentsTable = %q, want %q", config.AssignmentsTable, "custom_assignments")
	}
	if config.CheckpointsTable != "custom_checkpoints" {
		t.Fatalf("CheckpointsTable = %q, want %q", config.CheckpointsTable, "custom_checkpoints")
	}
	if config.LeaderLeasesTable != "custom_leases" {
		t.Fatalf("LeaderLeasesTable = %q, want %q", config.LeaderLeasesTable, "custom_leases")
	}
	if config.LeaderLockKey == nil || *config.LeaderLockKey != 0 {
		t.Fatalf("LeaderLockKey = %v, want 0", config.LeaderLockKey)
	}
	if config.Logger != logger {
		t.Fatalf("Logger = %v, want %v", config.Logger, logger)
	}
	if config.Observer != obs {
		t.Fatalf("Observer = %v, want %v", config.Observer, obs)
	}
}

func TestApplyOptionsRejectsNilOption(t *testing.T) {
	nilOption := Option(nil)

	if _, err := applyOptions(WithBatchSize(23), nilOption); !errors.Is(err, ErrNilOption) {
		t.Fatalf("applyOptions(nil) error = %v, want ErrNilOption", err)
	}
}

func TestApplyOptionsAllowsZeroBatchPauseAndDisabledMaxFailures(t *testing.T) {
	cfg, err := applyOptions(
		WithBatchPause(0),
		WithMaxConsecutiveFailures(0),
		WithObserver(nil),
	)
	if err != nil {
		t.Fatalf("applyOptions() error = %v", err)
	}
	if cfg.BatchPause != 0 {
		t.Fatalf("BatchPause = %v, want 0", cfg.BatchPause)
	}
	if cfg.MaxConsecutiveFailures != 0 || !cfg.maxConsecutiveFailuresSet {
		t.Fatalf("MaxConsecutiveFailures = %d (set=%v), want 0 (set=true)", cfg.MaxConsecutiveFailures, cfg.maxConsecutiveFailuresSet)
	}
	if cfg.Observer != nil {
		t.Fatalf("Observer = %v, want nil", cfg.Observer)
	}

	cfgNeg, err := applyOptions(WithMaxConsecutiveFailures(-1))
	if err != nil {
		t.Fatalf("applyOptions(negative max failures) error = %v", err)
	}
	if cfgNeg.MaxConsecutiveFailures != -1 || !cfgNeg.maxConsecutiveFailuresSet {
		t.Fatalf("MaxConsecutiveFailures = %d (set=%v), want -1 (set=true)", cfgNeg.MaxConsecutiveFailures, cfgNeg.maxConsecutiveFailuresSet)
	}
}

func TestApplyOptionsRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		opts    []Option
		wantErr error
	}{
		{name: "batch size zero", opts: []Option{WithBatchSize(0)}, wantErr: ErrInvalidConfig},
		{name: "batch size negative", opts: []Option{WithBatchSize(-5)}, wantErr: ErrInvalidConfig},
		{name: "poll interval zero", opts: []Option{WithPollInterval(0)}, wantErr: ErrInvalidConfig},
		{name: "poll interval negative", opts: []Option{WithPollInterval(-time.Second)}, wantErr: ErrInvalidConfig},
		{name: "max poll interval below poll interval", opts: []Option{WithPollInterval(5 * time.Second), WithMaxPollInterval(time.Second)}, wantErr: ErrInvalidConfig},
		{name: "dispatcher interval zero", opts: []Option{WithDispatcherInterval(0)}, wantErr: ErrInvalidConfig},
		{name: "heartbeat interval zero", opts: []Option{WithHeartbeatInterval(0)}, wantErr: ErrInvalidConfig},
		{name: "heartbeat timeout zero", opts: []Option{WithHeartbeatTimeout(0)}, wantErr: ErrInvalidConfig},
		{name: "rebalance interval zero", opts: []Option{WithRebalanceInterval(0)}, wantErr: ErrInvalidConfig},
		{name: "batch pause negative", opts: []Option{WithBatchPause(-time.Second)}, wantErr: ErrInvalidConfig},
		{name: "batch timeout zero", opts: []Option{WithBatchTimeout(0)}, wantErr: ErrInvalidConfig},
		{name: "detached apply timeout zero", opts: []Option{WithDetachedApplyTimeout(0)}, wantErr: ErrInvalidConfig},
		{name: "checkpoint timeout zero", opts: []Option{WithCheckpointTimeout(0)}, wantErr: ErrInvalidConfig},
		{name: "shutdown timeout zero", opts: []Option{WithShutdownTimeout(0)}, wantErr: ErrInvalidConfig},
		{name: "nil logger", opts: []Option{WithLogger(nil)}, wantErr: ErrInvalidConfig},
		{name: "empty instances table", opts: []Option{WithInstancesTable("")}, wantErr: ErrInvalidConfig},
		{name: "whitespace instances table", opts: []Option{WithInstancesTable("   ")}, wantErr: ErrInvalidConfig},
		{name: "empty assignments table", opts: []Option{WithAssignmentsTable("")}, wantErr: ErrInvalidConfig},
		{name: "whitespace assignments table", opts: []Option{WithAssignmentsTable("\t")}, wantErr: ErrInvalidConfig},
		{name: "empty checkpoints table", opts: []Option{WithCheckpointsTable("")}, wantErr: ErrInvalidConfig},
		{name: "whitespace checkpoints table", opts: []Option{WithCheckpointsTable("  ")}, wantErr: ErrInvalidConfig},
		{name: "empty leader leases table", opts: []Option{WithLeaderLeasesTable("")}, wantErr: ErrInvalidConfig},
		{name: "whitespace leader leases table", opts: []Option{WithLeaderLeasesTable("\n")}, wantErr: ErrInvalidConfig},
		{name: "empty leader strategy", opts: []Option{WithLeaderStrategy("")}, wantErr: ErrInvalidLeaderStrategy},
		{name: "whitespace leader strategy", opts: []Option{WithLeaderStrategy("  ")}, wantErr: ErrInvalidLeaderStrategy},
		{name: "unknown leader strategy", opts: []Option{WithLeaderStrategy("leas")}, wantErr: ErrInvalidLeaderStrategy},
		{name: "empty dispatcher strategy", opts: []Option{WithDispatcherStrategy("")}, wantErr: ErrInvalidDispatcherStrategy},
		{name: "whitespace dispatcher strategy", opts: []Option{WithDispatcherStrategy("  ")}, wantErr: ErrInvalidDispatcherStrategy},
		{name: "unknown dispatcher strategy", opts: []Option{WithDispatcherStrategy("notif")}, wantErr: ErrInvalidDispatcherStrategy},
		{name: "notify without conn str", opts: []Option{WithDispatcherStrategy(DispatcherStrategyNotify), WithNotifyChannel("ch")}, wantErr: ErrMissingNotifyConnectionString},
		{name: "notify whitespace conn str", opts: []Option{WithDispatcherStrategy(DispatcherStrategyNotify), WithNotifyConnectionString("  "), WithNotifyChannel("ch")}, wantErr: ErrMissingNotifyConnectionString},
		{name: "notify without channel", opts: []Option{WithDispatcherStrategy(DispatcherStrategyNotify), WithNotifyConnectionString("postgres://localhost/db")}, wantErr: ErrMissingNotifyChannel},
		{name: "notify whitespace channel", opts: []Option{WithDispatcherStrategy(DispatcherStrategyNotify), WithNotifyConnectionString("postgres://localhost/db"), WithNotifyChannel("  ")}, wantErr: ErrMissingNotifyChannel},
		{name: "heartbeat interval equal heartbeat timeout", opts: []Option{WithHeartbeatInterval(5 * time.Second), WithHeartbeatTimeout(5 * time.Second)}, wantErr: ErrInvalidConfig},
		{name: "heartbeat interval greater than heartbeat timeout", opts: []Option{WithHeartbeatInterval(6 * time.Second), WithHeartbeatTimeout(5 * time.Second)}, wantErr: ErrInvalidConfig},
		{name: "lease rebalance equal heartbeat timeout", opts: []Option{WithLeaderStrategy(LeaderStrategyLease), WithHeartbeatInterval(time.Second), WithRebalanceInterval(5 * time.Second), WithHeartbeatTimeout(5 * time.Second)}, wantErr: ErrInvalidRebalanceInterval},
		{name: "lease rebalance greater than heartbeat timeout", opts: []Option{WithLeaderStrategy(LeaderStrategyLease), WithHeartbeatInterval(time.Second), WithRebalanceInterval(6 * time.Second), WithHeartbeatTimeout(5 * time.Second)}, wantErr: ErrInvalidRebalanceInterval},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := applyOptions(tc.opts...); !errors.Is(err, tc.wantErr) {
				t.Fatalf("applyOptions() error = %v, want %v", err, tc.wantErr)
			}
		})
	}

	customLogger := &configTestLogger{}
	config, err := applyOptions(WithLogger(customLogger))
	if err != nil {
		t.Fatalf("applyOptions(customLogger) error = %v", err)
	}
	if config.Logger != customLogger {
		t.Fatalf("Logger = %v, want %v", config.Logger, customLogger)
	}
}

func TestApplyOptionsDetachedTimeoutsKeepIndependentDefaults(t *testing.T) {
	defaults := DefaultConfig()
	config, err := applyOptions(WithBatchTimeout(2 * time.Second))
	if err != nil {
		t.Fatalf("applyOptions() error = %v", err)
	}

	if config.DetachedApplyTimeout != defaults.DetachedApplyTimeout {
		t.Fatalf("DetachedApplyTimeout = %v, want default %v", config.DetachedApplyTimeout, defaults.DetachedApplyTimeout)
	}
	if config.CheckpointTimeout != defaults.CheckpointTimeout {
		t.Fatalf("CheckpointTimeout = %v, want default %v", config.CheckpointTimeout, defaults.CheckpointTimeout)
	}

	config, err = applyOptions(
		WithBatchTimeout(2*time.Second),
		WithDetachedApplyTimeout(500*time.Millisecond),
		WithCheckpointTimeout(750*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("applyOptions() error = %v", err)
	}

	if config.DetachedApplyTimeout != 500*time.Millisecond {
		t.Fatalf("DetachedApplyTimeout = %v, want %v", config.DetachedApplyTimeout, 500*time.Millisecond)
	}
	if config.CheckpointTimeout != 750*time.Millisecond {
		t.Fatalf("CheckpointTimeout = %v, want %v", config.CheckpointTimeout, 750*time.Millisecond)
	}
}

type configTestLogger struct{}

func (configTestLogger) Debug(_ context.Context, _ string, _ ...interface{}) {}
func (configTestLogger) Info(_ context.Context, _ string, _ ...interface{})  {}
func (configTestLogger) Error(_ context.Context, _ string, _ ...interface{}) {}
