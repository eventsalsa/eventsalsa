GO_MODULES := store store/examples snapshot snapshot/examples consumer consumer/examples dlq dlq/examples encryption encryption/kek/awskms encryption/kek/gcpkms encryption/examples cqrs cqrs/persistence cqrs/persistence/postgres cqrs/examples spectest choreo choreo/trace choreo/examples kit
SECURITY_MODULES := $(filter-out store/examples snapshot/examples consumer/examples dlq/examples encryption/examples cqrs/examples choreo/examples,$(GO_MODULES))
INTEGRATION_MODULES := store store/examples snapshot snapshot/examples consumer consumer/examples dlq dlq/examples encryption encryption/examples cqrs cqrs/persistence/postgres cqrs/examples choreo/trace choreo/examples

.PHONY: help check fmt fmt-check vet lint build test test-unit test-integration gosec vuln docs-build \
	check-store check-snapshot check-consumer check-dlq check-encryption check-cqrs check-spectest check-choreo check-kit

help: ## Show available targets
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2}'

check: fmt-check vet lint test-unit test-integration gosec vuln docs-build ## Run full local CI checks across all modules and docs

fmt: ## Format Go files across all modules
	@for mod in $(GO_MODULES); do \
		(cd "$$mod" && gofmt -w -s .); \
	done

fmt-check: ## Verify formatting across all modules
	@unformatted=""; \
	for mod in $(GO_MODULES); do \
		out=$$(gofmt -l "$$mod"); \
		if [ -n "$$out" ]; then \
			unformatted="$$unformatted$$out\n"; \
		fi; \
	done; \
	if [ -n "$$unformatted" ]; then \
		printf "Unformatted files:\n%b" "$$unformatted"; \
		echo "Run 'make fmt' to fix"; \
		exit 1; \
	fi

vet: ## Run go vet across all Go modules
	@for mod in $(GO_MODULES); do \
		echo "==> go vet ($$mod)"; \
		go vet -C "$$mod" ./... || exit 1; \
	done

lint: ## Run golangci-lint across all Go modules using root config
	@for mod in $(GO_MODULES); do \
		echo "==> golangci-lint ($$mod)"; \
		(cd "$$mod" && golangci-lint run --config="$(CURDIR)/.golangci.yml" --timeout=5m ./...) || exit 1; \
	done

build: ## Build all Go packages across all modules
	@for mod in $(GO_MODULES); do \
		echo "==> go build ($$mod)"; \
		go build -C "$$mod" -o /dev/null ./... || exit 1; \
	done

test: test-unit ## Alias for test-unit

test-unit: ## Run race-enabled unit tests across all Go modules
	@for mod in $(GO_MODULES); do \
		echo "==> unit tests ($$mod)"; \
		go test -C "$$mod" -race -count=1 ./... || exit 1; \
	done

test-integration: ## Run testcontainers-go integration tests (requires Docker)
	@for mod in $(INTEGRATION_MODULES); do \
		echo "==> integration tests ($$mod)"; \
		go test -C "$$mod" -p 1 -race -count=1 -tags=integration -timeout=300s ./... || exit 1; \
	done

gosec: ## Run gosec across all published Go modules
	@for mod in $(SECURITY_MODULES); do \
		echo "==> gosec ($$mod)"; \
		tmp=$$(mktemp --suffix=.sarif); \
		extra=""; \
		if [ "$$mod" = "store" ] || [ "$$mod" = "snapshot" ] || [ "$$mod" = "consumer" ] || [ "$$mod" = "dlq" ]; then \
			extra="-exclude-dir=examples"; \
		elif [ "$$mod" = "encryption" ]; then \
			extra="-exclude-dir=kek/awskms -exclude-dir=kek/gcpkms -exclude-dir=examples"; \
		elif [ "$$mod" = "cqrs" ]; then \
			extra="-exclude-dir=examples -exclude-dir=persistence"; \
		elif [ "$$mod" = "cqrs/persistence" ]; then \
			extra="-exclude-dir=postgres"; \
		elif [ "$$mod" = "choreo" ]; then \
			extra="-exclude-dir=trace -exclude-dir=examples"; \
		fi; \
		(cd "$$mod" && gosec $$extra -fmt sarif -out "$$tmp" ./...) || { rm -f "$$tmp"; exit 1; }; \
		rm -f "$$tmp"; \
	done

vuln: ## Run govulncheck across all published Go modules
	@for mod in $(SECURITY_MODULES); do \
		echo "==> govulncheck ($$mod)"; \
		govulncheck -C "$$mod" ./... || exit 1; \
	done

docs-build: ## Type-check docs and Cloudflare Worker, run docs tests, lint prose, and build Astro site
	@echo "==> docs type-check, test, prose lint & build"
	(cd docs && ./node_modules/.bin/astro sync && ./node_modules/.bin/tsc --noEmit && ./node_modules/.bin/tsc -p tsconfig.worker.json)
	npm --prefix docs test
	npm --prefix docs run lint:prose
	npm --prefix docs run build

check-store: ## Run full Go check suite for store and examples
	$(MAKE) -C store check

check-snapshot: ## Run full Go check suite for snapshot and examples
	$(MAKE) -C snapshot check

check-consumer: ## Run full Go check suite for consumer and examples
	$(MAKE) -C consumer check

check-dlq: ## Run full Go check suite for dlq and examples
	$(MAKE) -C dlq check

check-encryption: ## Run full Go check suite for encryption and KMS/example submodules
	$(MAKE) -C encryption check

check-cqrs: ## Run full Go check suite for cqrs and examples
	$(MAKE) -C cqrs check

check-spectest: ## Run full Go check suite for spectest
	$(MAKE) -C spectest check

check-choreo: ## Run full Go check suite for choreo, choreo/trace, and choreo/examples
	$(MAKE) -C choreo check

check-kit: ## Run full Go check suite for kit
	$(MAKE) -C kit check
