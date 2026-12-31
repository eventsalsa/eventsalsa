# Venom E2E Reference (`ovh/venom`)

Venom is the recommended primary runner for black-box E2E verification because a single declarative YAML suite covers HTTP calls, bounded eventual-consistency retries, PostgreSQL assertions, and shell/log/broker probes.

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
```

Adjust `build.context`, `dockerfile`, service names, and broker health probe to match your repository layout (use `.` for single-service repos or `infra/e2e/compose.yaml` when no `infra/local/compose.yaml` exists).

## 2. Runner Script (`testing/e2e/run.sh`)

Run every E2E invocation under a unique project name, wait on explicit healthchecks (`--wait`), and guarantee full teardown (containers + volumes + orphans) on exit or failure. Register this script in the `AGENTS.md` **Project Profile** verification gates via `eventsalsa-configure`.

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
export E2E_DB_DSN="${E2E_DB_DSN:-postgres://app:app@127.0.0.1:${E2E_DB_PORT}/app?sslmode=disable}"
export E2E_API_URL="http://127.0.0.1:${E2E_API_PORT}"
export E2E_CANARY="CANARY-E2E-$(date +%s)-$$"

cleanup() {
  docker compose "${COMPOSE_ARGS[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker compose "${COMPOSE_ARGS[@]}" up --build --wait

# Pass real bearer tokens minted by the configured auth flow or test-key issuer
# (never test bypass headers or flags).
venom run testing/e2e/venom/*.yml \
  --var "base_url=${E2E_API_URL}" \
  --var "db_dsn=${E2E_DB_DSN}" \
  --var "compose_project=${PROJECT}" \
  --var "canary=${E2E_CANARY}" \
  --var "operator_token=${E2E_OPERATOR_TOKEN:?set real operator bearer token}" \
  --var "viewer_token=${E2E_VIEWER_TOKEN:?set real viewer bearer token}" \
  --var "poison_topic=${E2E_POISON_TOPIC:-orders.commands.v1}" \
  --var "broker_url=nats://127.0.0.1:${E2E_BROKER_PORT}"
```

Equivalent `Makefile` target:

```makefile
.PHONY: test-e2e
test-e2e:
	./testing/e2e/run.sh
```

## 3. Declarative Venom Suite (`testing/e2e/venom/orders.yml`)

As suites grow, group files under feature subdirectories (e.g., `testing/e2e/venom/orders/*.test.yml`), place reusable user-defined executors under `lib/`, and pass environment overrides via `--var-from-file` / `vars/`. Keep every assertion strictly black-box against external entrypoints, database persistence, logs, and the DLQ sink. Note that Venom `sql` returns `result.queries.queries<N>.rows` (with rows indexed as `rows0`, `rows1`, ...), `http` exposes `result.statuscode`, `result.body`, and `result.bodyjson`, and `exec` exposes `result.code`, `result.systemout`, and `result.systemerr`.

```yaml
name: "Orders E2E suite"
vars:
  base_url: "http://127.0.0.1:18080"
  db_dsn: "postgres://app:app@127.0.0.1:15432/app?sslmode=disable"
  compose_project: "e2e"
  canary: "CANARY-E2E-REPLACE-ME"
  operator_token: ""
  viewer_token: ""
  poison_topic: "orders.commands.v1"
  broker_url: "nats://127.0.0.1:14222"

testcases:
  - name: auth_and_opaque_errors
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

  - name: command_read_model_and_canary_secrecy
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
            "customer_email": "{{.canary}}@example.invalid"
          }
        vars:
          resource_id:
            from: result.bodyjson.id
        assertions:
          - result.statuscode ShouldBeIn 201 202
          - result.bodyjson.id ShouldNotBeEmpty

      - name: poll_read_model_until_settled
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

      - name: db_tables_contain_no_plaintext_canary
        type: sql
        driver: postgres
        dsn: "{{.db_dsn}}"
        commands:
          - "SELECT event_id FROM events WHERE encode(payload, 'escape') LIKE '%{{.canary}}%';"
          - "SELECT id FROM outbox WHERE payload::text LIKE '%{{.canary}}%';"
          - "SELECT id FROM order_summaries_view_v1 WHERE row_to_json(order_summaries_view_v1)::text LIKE '%{{.canary}}%';"
        assertions:
          - result.queries.queries0.rows ShouldHaveLength 0
          - result.queries.queries1.rows ShouldHaveLength 0
          - result.queries.queries2.rows ShouldHaveLength 0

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

  - name: dlq_durability_probe
    steps:
      - name: publish_malformed_message
        type: exec
        script: >-
          printf '%s' '{"malformed":true,"poison":"{{.canary}}-dlq"}'
          | nats pub --server "{{.broker_url}}" "{{.poison_topic}}"
        assertions:
          - result.code ShouldEqual 0

      - name: poll_dlq_table_until_persisted
        type: sql
        driver: postgres
        dsn: "{{.db_dsn}}"
        retry: 20
        delay: 1
        commands:
          - "SELECT id FROM dead_letter_messages WHERE payload::text LIKE '%{{.canary}}-dlq%' LIMIT 1;"
        assertions:
          - result.queries.queries0.rows ShouldHaveLength 1
```

Notes when adapting the suite:
- Cast binary columns (`bytea`) with `encode(col, 'escape')` (safe on arbitrary ciphertext bytes, unlike `convert_from(..., 'UTF8')`) and JSON/row values with `::text` so PostgreSQL scans every column that could hold an `@encrypt(...)` field. Also inspect raw broker payloads (e.g., subscribing or draining the test topic with your broker CLI) to verify plaintext canaries do not leak onto the wire.
- Keep `retry` × `delay` bounded to match real processing timeouts rather than masking hangs or using fixed `sleep` commands.
