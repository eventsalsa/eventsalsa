-- Consumer Infrastructure Migration
-- Generated: 2026-12-01T19:27:38+01:00
--
-- These tables coordinate distributed consumer execution:
-- - consumer_instances tracks consumer instances and heartbeats
-- - consumer_assignments maps handlers to consumer instances
-- - consumer_checkpoints stores each handler's last processed event cursor (last_transaction_id, last_position)
-- - consumer_leader_leases manages active leader leases

CREATE TABLE IF NOT EXISTS consumer_instances (
    instance_id UUID PRIMARY KEY,
    heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_consumer_instances_heartbeat
    ON consumer_instances (heartbeat_at);

CREATE TABLE IF NOT EXISTS consumer_assignments (
    handler_name TEXT PRIMARY KEY,
    instance_id UUID REFERENCES consumer_instances(instance_id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_consumer_assignments_instance
    ON consumer_assignments (instance_id);

CREATE TABLE IF NOT EXISTS consumer_checkpoints (
    handler_name TEXT PRIMARY KEY,
    last_transaction_id xid8 NOT NULL DEFAULT '0',
    last_position BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS consumer_leader_leases (
    lease_key TEXT PRIMARY KEY,
    leader_id UUID REFERENCES consumer_instances(instance_id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
