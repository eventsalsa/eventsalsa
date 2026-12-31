# Venom E2E Reference (`ovh/venom`)

Venom is the recommended primary runner for black-box E2E verification because declarative YAML suites cover HTTP calls, bounded eventual-consistency retries, CLI/exec probes, and an optional isolated confidentiality suite.

## 1. Thin Compose Override (`infra/e2e/compose.override.yaml`)

Layer a thin override on top of `infra/local/compose.yaml` so E2E stays aligned with the local stack while isolating ports, volumes, and production-like binaries. Parameterize host ports with env vars in `infra/local/compose.yaml` (e.g., `"${DB_PORT:-5432}:5432"`); if the base file hardcodes literal ports instead, Docker Compose v2 supports replacing the sequence with `ports: !override` in the override file.

```yaml
services:
  postgres:
    ports:
      - "${E2E_DB_PORT:-15432}:5432"
    tmpfs:
      - /var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U ${POSTGRES_USER:-app} -d ${POSTGRES_DB:-app}"]
      interval: 2s
      timeout: 2s
      retries: 20

  broker:
    ports:
      - "${E2E_BROKER_PORT:-14222}:4222"
    healthcheck:
      test: ["CMD-SHELL", "curl -fsS http://127.0.0.1:8222/healthz || exit 1"]
      interval: 2s
      timeout: 2s
      retries: 20

  migrate:
    build:
      context: ../..
      dockerfile: services/backend/Dockerfile
    command: ["/app/migrate", "up"]
    environment:
      DATABASE_URL: "postgres://${POSTGRES_USER:-app}:${POSTGRES_PASSWORD:-app}@postgres:5432/${POSTGRES_DB:-app}?sslmode=disable"
    depends_on:
      postgres:
        condition: service_healthy
    restart: "no"

  api:
    build:
      context: ../..
      dockerfile: services/backend/Dockerfile
      target: runtime
    ports:
      - "${E2E_API_PORT:-18080}:8080"
    depends_on:
      migrate:
        condition: service_completed_successfully
      broker:
        condition: service_healthy
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://127.0.0.1:8080/readyz >/dev/null || exit 1"]
      interval: 2s
      timeout: 2s
      retries: 20

  worker:
    build:
      context: ../..
      dockerfile: services/backend/Dockerfile
      target: runtime
    command: ["/app/worker"]
    depends_on:
      migrate:
        condition: service_completed_successfully
      broker:
        condition: service_healthy

  # On-demand operator CLI used by E2E DLQ durability checks (excluded from `up`).
  dlq:
    profiles: ["tools"]
    build:
      context: ../..
      dockerfile: services/backend/Dockerfile
      target: runtime
    entrypoint: ["/app/dlq"]
    environment:
      DATABASE_URL: "postgres://${POSTGRES_USER:-app}:${POSTGRES_PASSWORD:-app}@postgres:5432/${POSTGRES_DB:-app}?sslmode=disable"
```

Adjust `build.context`, `dockerfile`, service names, and broker health probe to match your repository layout (use `.` for single-service repos or `infra/e2e/compose.yaml` when no `infra/local/compose.yaml` exists).

## 2. Runner Script (`testing/e2e/run.sh`)

Run every E2E invocation under a unique project name, wait on explicit healthchecks (`--wait`), and guarantee full teardown (containers + volumes + orphans) on exit or failure. Run behavioral suites separately from the optional `@encrypt(...)` confidentiality audit suite. Register this script in the `AGENTS.md` **Project Profile** verification gates via `eventsalsa-configure`.

```bash
#!/usr/bin/env bash
set -euo pipefail

PROJECT="e2e-$$"
COMPOSE_ARGS=(
  -p "$PROJECT"
  -f infra/local/compose.yaml
  -f infra/e2e/compose.override.yaml
)

export E2E_API_PORT="${E2E_API_PORT:-18080}"
export E2E_DB_PORT="${E2E_DB_PORT:-15432}"
export E2E_BROKER_PORT="${E2E_BROKER_PORT:-14222}"
# Ephemeral audit DSN with read access across user schemas for the optional confidentiality suite
# (distinct from restricted runtime app_rw roles when schema isolation is enabled).
export E2E_AUDIT_DB_DSN="${E2E_AUDIT_DB_DSN:-postgres://app:app@127.0.0.1:${E2E_DB_PORT}/app?sslmode=disable}"
export E2E_API_URL="http://127.0.0.1:${E2E_API_PORT}"
export E2E_CANARY="CANARY-E2E-$(date +%s)-$$"

cleanup() {
  docker compose "${COMPOSE_ARGS[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker compose "${COMPOSE_ARGS[@]}" up --build --wait

# 1. Behavioral black-box suites (zero direct DB SQL).
# Pass real bearer tokens minted by the configured auth flow or test-key issuer
# (never test bypass headers or flags).
venom run testing/e2e/venom/orders/*.test.yml \
  --var "base_url=${E2E_API_URL}" \
  --var "compose_project=${PROJECT}" \
  --var "poison_topic=${E2E_POISON_TOPIC:-orders.commands.v1}" \
  --var "dlq_queue=${E2E_DLQ_QUEUE:-ordering.commands.v1}" \
  --var "broker_url=nats://127.0.0.1:${E2E_BROKER_PORT}" \
  --var "marker=${E2E_CANARY}-dlq" \
  --var "operator_token=${E2E_OPERATOR_TOKEN:?set real operator bearer token}" \
  --var "viewer_token=${E2E_VIEWER_TOKEN:?set real viewer bearer token}"

# 2. Separate confidentiality audit suite (include when @encrypt(...) fields exist).
venom run testing/e2e/venom/security/*.test.yml \
  --var "base_url=${E2E_API_URL}" \
  --var "audit_db_dsn=${E2E_AUDIT_DB_DSN}" \
  --var "compose_project=${PROJECT}" \
  --var "canary=${E2E_CANARY}" \
  --var "operator_token=${E2E_OPERATOR_TOKEN}" \
  --var "viewer_token=${E2E_VIEWER_TOKEN}"
```

Equivalent `Makefile` target:

```makefile
.PHONY: test-e2e
test-e2e:
	./testing/e2e/run.sh
```

## 3. Behavioral Venom Suite (`testing/e2e/venom/orders/order_lifecycle.test.yml`)

Group behavioral files under feature subdirectories (e.g., `testing/e2e/venom/orders/*.test.yml`), place reusable user-defined executors under `lib/`, and keep every behavioral assertion strictly black-box against external entrypoints, public read APIs, and operator CLIs (`cmd/dlq` or an admin API)—free of raw SQL against internal tables. Venom `http` exposes `result.statuscode`, `result.body`, and `result.bodyjson`, and `exec` exposes `result.code`, `result.systemout`, and `result.systemerr`.

```yaml
name: "Order lifecycle"
vars:
  base_url: "http://127.0.0.1:18080"
  compose_project: "e2e"
  operator_token: ""
  viewer_token: ""
  poison_topic: "orders.commands.v1"
  dlq_queue: "ordering.commands.v1"
  broker_url: "nats://127.0.0.1:14222"
  marker: "E2E-POISON-REPLACE-ME"

testcases:
  - name: restricted_order_actions
    steps:
      - name: unauthenticated_returns_401
        type: http
        method: POST
        url: "{{.base_url}}/v1/orders"
        headers:
          Content-Type: "application/json"
        body: |-
          {"customer_note": "unauth"}
        assertions:
          - result.statuscode ShouldEqual 401
          - result.body ShouldNotContainSubstring "sqlstate"
          - result.body ShouldNotContainSubstring "panic"
          - result.body ShouldNotContainSubstring "goroutine"

      - name: forbidden_role_returns_403
        type: http
        method: POST
        url: "{{.base_url}}/v1/orders"
        headers:
          Authorization: "Bearer {{.viewer_token}}"
          Content-Type: "application/json"
        body: |-
          {"customer_note": "wrong-role"}
        assertions:
          - result.statuscode ShouldEqual 403
          - result.body ShouldNotContainSubstring "sqlstate"
          - result.body ShouldNotContainSubstring "panic"
          - result.body ShouldNotContainSubstring "goroutine"

  - name: order_confirmation_flow
    steps:
      - name: submit_order_command
        type: http
        method: POST
        url: "{{.base_url}}/v1/orders"
        headers:
          Authorization: "Bearer {{.operator_token}}"
          Content-Type: "application/json"
        body: |-
          {
            "sku": "PASS-001",
            "quantity": 1,
            "customer_email": "buyer@example.invalid"
          }
        vars:
          resource_id:
            from: result.bodyjson.id
        assertions:
          - result.statuscode ShouldBeIn 201 202
          - result.bodyjson.id ShouldNotBeEmpty

      - name: poll_order_summary_until_confirmed
        type: http
        method: GET
        url: "{{.base_url}}/v1/orders/{{.resource_id}}"
        headers:
          Authorization: "Bearer {{.viewer_token}}"
        retry: 20
        delay: 1
        assertions:
          - result.statuscode ShouldEqual 200
          - result.bodyjson.id ShouldEqual "{{.resource_id}}"
          - result.bodyjson.status ShouldEqual "confirmed"

  - name: unrecoverable_order_delivery
    steps:
      - name: publish_malformed_message
        type: exec
        script: >-
          printf '%s' '{"malformed":true,"marker":"{{.marker}}"}'
          | nats pub --server "{{.broker_url}}" "{{.poison_topic}}"
        assertions:
          - result.code ShouldEqual 0

      - name: poll_dlq_cli_until_captured
        type: exec
        retry: 20
        delay: 1
        script: >-
          docker compose -p "{{.compose_project}}"
          -f infra/local/compose.yaml
          -f infra/e2e/compose.override.yaml
          run --rm --no-deps dlq list -queue "{{.dlq_queue}}" -limit 10
        assertions:
          - result.code ShouldEqual 0
          - result.systemout ShouldContainSubstring "{{.dlq_queue}}"
```

If your service records a unique ID or correlation token returned by `cmd/dlq list` (or an admin DLQ API), assert that exact entry rather than only the queue name. Keep `retry` × `delay` bounded to match real processing timeouts rather than masking hangs or using fixed `sleep` commands.

## 4. Separate Confidentiality Audit Suite (`testing/e2e/venom/security/customer_data_confidentiality.test.yml`)

Use this isolated suite strictly when the service declares `@encrypt(...)` fields. It exercises the real public API with a unique plaintext canary, then runs a **schema-agnostic whole-DB byte scan** over every base table in user schemas (so it never hardcodes `events`, `snapshots`, `outbox`, or view names, works across both event-sourced and state-based contexts, and checks raw `bytea` bytes with `position(convert_to(..., 'UTF8') IN col)` rather than `::text` hex). Keep direct DB scanning strictly inside this confidentiality suite—do not copy SQL steps into behavioral feature suites.

```yaml
name: "Customer data confidentiality"
vars:
  base_url: "http://127.0.0.1:18080"
  audit_db_dsn: "postgres://app:app@127.0.0.1:15432/app?sslmode=disable"
  compose_project: "e2e"
  canary: "CANARY-E2E-REPLACE-ME"
  operator_token: ""
  viewer_token: ""

testcases:
  - name: customer_data_confidentiality
    steps:
      - name: submit_order_with_canary
        type: http
        method: POST
        url: "{{.base_url}}/v1/orders"
        headers:
          Authorization: "Bearer {{.operator_token}}"
          Content-Type: "application/json"
        body: |-
          {
            "sku": "PASS-001",
            "quantity": 1,
            "customer_email": "{{.canary}}@example.invalid"
          }
        vars:
          resource_id:
            from: result.bodyjson.id
        assertions:
          - result.statuscode ShouldBeIn 201 202
          - result.bodyjson.id ShouldNotBeEmpty

      - name: wait_for_order_processing
        type: http
        method: GET
        url: "{{.base_url}}/v1/orders/{{.resource_id}}"
        headers:
          Authorization: "Bearer {{.viewer_token}}"
        retry: 20
        delay: 1
        assertions:
          - result.statuscode ShouldEqual 200
          - result.bodyjson.id ShouldEqual "{{.resource_id}}"

      - name: database_contains_no_plaintext_canary
        type: exec
        script: |
          psql "{{.audit_db_dsn}}" -X -v ON_ERROR_STOP=1 -v canary="{{.canary}}" <<'SQL'
          BEGIN;
          SET LOCAL app.canary = :'canary';
          DO $$
          DECLARE
            v_canary text := current_setting('app.canary');
            v_canary_bytes bytea := convert_to(v_canary, 'UTF8');
            r record;
            v_hit boolean;
          BEGIN
            IF v_canary IS NULL OR v_canary = '' THEN
              RAISE EXCEPTION 'canary must be non-empty';
            END IF;
            FOR r IN
              SELECT c.table_schema, c.table_name, c.column_name, c.data_type
              FROM information_schema.columns c
              JOIN information_schema.tables t
                ON t.table_schema = c.table_schema
               AND t.table_name = c.table_name
              WHERE t.table_type = 'BASE TABLE'
                AND c.table_schema NOT IN ('pg_catalog', 'information_schema')
            LOOP
              IF r.data_type = 'bytea' THEN
                EXECUTE format(
                  'SELECT EXISTS (SELECT 1 FROM %I.%I WHERE %I IS NOT NULL AND position($1 IN %I) > 0)',
                  r.table_schema, r.table_name, r.column_name, r.column_name
                ) INTO v_hit USING v_canary_bytes;
              ELSE
                EXECUTE format(
                  'SELECT EXISTS (SELECT 1 FROM %I.%I WHERE %I IS NOT NULL AND strpos(%I::text, $1) > 0)',
                  r.table_schema, r.table_name, r.column_name, r.column_name
                ) INTO v_hit USING v_canary;
              END IF;
              IF v_hit THEN
                RAISE EXCEPTION 'plaintext canary leaked in %.%.%', r.table_schema, r.table_name, r.column_name;
              END IF;
            END LOOP;
          END $$;
          ROLLBACK;
          SQL
        assertions:
          - result.code ShouldEqual 0

      - name: container_logs_contain_no_plaintext_canary
        type: exec
        script: >-
          docker compose -p "{{.compose_project}}"
          -f infra/local/compose.yaml
          -f infra/e2e/compose.override.yaml
          logs --no-color api worker
        assertions:
          - result.code ShouldEqual 0
          - result.systemout ShouldNotContainSubstring "{{.canary}}"
          - result.systemerr ShouldNotContainSubstring "{{.canary}}"
```

Also inspect raw broker payloads (e.g., subscribing or draining the test topic with your broker CLI) to verify plaintext canaries do not appear on the wire.
