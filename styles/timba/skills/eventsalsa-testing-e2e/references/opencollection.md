# Bruno OpenCollection E2E Reference (`opencollection.yml` + `bru run`)

Bruno **OpenCollection** is an optional interactive/CLI convenience for HTTP flows. Unlike Venom, OpenCollection does not natively manage declarative step-level retry/delay polling, operator CLI probes, or container/broker shell checks.

| Concern | Venom (primary) | Bruno OpenCollection (optional) |
| --- | --- | --- |
| Compose cold-start & teardown | External shell/Makefile (`--wait` + `trap`) | External shell/Makefile (`--wait` + `trap`) |
| HTTP requests & `401`/`403` checks | Built-in (`type: http`) | Built-in (`runtime.scripts`, `type: tests`) |
| Bounded eventual-consistency polling | Built-in (`retry` + `delay`) | Manual loop in JS script or external runner |
| DLQ durability via operator CLI (`cmd/dlq`) | Built-in (`type: exec`) | Reuse Venom *(standalone only if Venom is absent)* |
| Isolated `@encrypt(...)` confidentiality audit | Separate suite (`venom/security/*.test.yml`) | Reuse Venom *(standalone only if Venom is absent)* |
| Interactive exploratory debugging | CLI only | GUI + CLI (`bru run`) |

## 1. Collection Layout

```text
testing/e2e/opencollection/
├── opencollection.yml
├── environments/
│   └── e2e.yml
├── 01-unauth-rejected.yml
├── 02-create-resource.yml
└── 03-get-read-model.yml
```

## 2. Root Collection (`opencollection.yml`) & Environment (`environments/e2e.yml`)

```yaml
# testing/e2e/opencollection/opencollection.yml
opencollection: "1.0.0"
info:
  name: "Orders E2E OpenCollection"
```

```yaml
# testing/e2e/opencollection/environments/e2e.yml
name: e2e
variables:
  - name: baseUrl
    value: "http://127.0.0.1:18080"
  - name: operatorToken
    value: ""
    secret: true
  - name: viewerToken
    value: ""
    secret: true
  - name: canary
    value: "CANARY-E2E-REPLACE-ME"
```

Pass real secret tokens via `--env-var` at runtime rather than committing credentials.

## 3. Request Files

### Unauthenticated `401` Opaque Contract (`01-unauth-rejected.yml`)

```yaml
info:
  name: "Unauthenticated request returns opaque 401"
  type: http
  seq: 1

http:
  method: POST
  url: "{{baseUrl}}/v1/orders"
  headers:
    - name: Content-Type
      value: "application/json"
  body:
    type: json
    data: |-
      {
        "customer_note": "unauth"
      }

runtime:
  scripts:
    - type: tests
      code: |
        test("returns opaque 401", function () {
          expect(res.getStatus()).to.equal(401);
          const raw = JSON.stringify(res.getBody() || "");
          expect(raw).to.not.include("sqlstate");
          expect(raw).to.not.include("panic");
          expect(raw).to.not.include("goroutine");
        });
```

### Create Resource Capturing ID (`02-create-resource.yml`)

```yaml
info:
  name: "Create order command"
  type: http
  seq: 2

http:
  method: POST
  url: "{{baseUrl}}/v1/orders"
  headers:
    - name: Authorization
      value: "Bearer {{operatorToken}}"
    - name: Content-Type
      value: "application/json"
  body:
    type: json
    data: |-
      {
        "sku": "PASS-001",
        "quantity": 1,
        "customer_email": "{{canary}}@example.invalid"
      }

runtime:
  scripts:
    - type: after-response
      code: |
        const body = res.getBody();
        if (body && body.id) {
          bru.setVar("resourceId", body.id);
        }
    - type: tests
      code: |
        test("command accepted with resource id", function () {
          expect([201, 202]).to.include(res.getStatus());
          expect(res.getBody().id).to.be.a("string").and.not.be.empty;
        });
```

### Get Read Model (`03-get-read-model.yml`)

Because OpenCollection has no native declarative `retry`/`delay` fields on HTTP steps, this request asserts the read model once during interactive runs (re-run manually or wrap with bounded polling in your CLI runner).

```yaml
info:
  name: "Get order read model"
  type: http
  seq: 3

http:
  method: GET
  url: "{{baseUrl}}/v1/orders/{{resourceId}}"
  headers:
    - name: Authorization
      value: "Bearer {{viewerToken}}"

runtime:
  scripts:
    - type: tests
      code: |
        test("read model matches created resource", function () {
          expect(res.getStatus()).to.equal(200);
          const body = res.getBody();
          expect(body.id).to.equal(bru.getVar("resourceId"));
          expect(body.status).to.equal("confirmed");
        });
```

## 4. Runner Script (`testing/e2e/run-bruno.sh`)

When Venom is already configured in the repository, keep OpenCollection purely as an interactive HTTP collection and do not duplicate DLQ or confidentiality scripts. Only use this standalone runner script when running Bruno *without* Venom (adding the `dlq list` check and `pg_dump --data-only` / log confidentiality check from [`venom.md`](venom.md) when needed).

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
export E2E_API_URL="http://127.0.0.1:${E2E_API_PORT}"
export E2E_CANARY="CANARY-E2E-$(date +%s)-$$"

cleanup() {
  docker compose "${COMPOSE_ARGS[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker compose "${COMPOSE_ARGS[@]}" up --build --wait

# Execute HTTP collection from its root (where opencollection.yml resides).
(
  cd testing/e2e/opencollection
  bru run --env e2e \
    --env-var "baseUrl=${E2E_API_URL}" \
    --env-var "canary=${E2E_CANARY}" \
    --env-var "operatorToken=${E2E_OPERATOR_TOKEN:?set real operator bearer token}" \
    --env-var "viewerToken=${E2E_VIEWER_TOKEN:?set real viewer bearer token}"
)
```

If async projections take longer than the immediate `02` → `03` sequence in `bru run`, run `03-get-read-model.yml` inside a bounded polling loop (or prefer Venom for CI gates).
