.PHONY: help check test test-unit test-integration lint fmt fmt-check vet gosec govulncheck build

SUBMODULES := examples
ROOT_CONFIG := $(abspath $(CURDIR)/../.golangci.yml)

help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-25s\033[0m %s\n", $$1, $$2}'

check: fmt-check vet lint test-unit test-integration gosec govulncheck ## Run all checks (lint, unit tests, integration tests, security)

test: test-unit ## Run all tests

test-unit: ## Run unit tests across snapshot and examples
	go test -v -race -count=1 -coverprofile=coverage.out ./...
	@for mod in $(SUBMODULES); do \
		go test -C "$$mod" -v -race -count=1 ./... || exit 1; \
	done

test-integration: ## Run integration tests across snapshot and examples (requires Docker daemon for testcontainers)
	go test -p 1 -v -race -count=1 -tags=integration ./...
	@for mod in $(SUBMODULES); do \
		go test -C "$$mod" -p 1 -v -race -count=1 -tags=integration ./... || exit 1; \
	done

vet: ## Run go vet across snapshot and examples
	go vet ./...
	@for mod in $(SUBMODULES); do \
		go vet -C "$$mod" ./... || exit 1; \
	done

lint: ## Run linter across snapshot and examples
	golangci-lint run --config="$(ROOT_CONFIG)" --timeout=5m ./...
	@for mod in $(SUBMODULES); do \
		(cd "$$mod" && golangci-lint run --config="$(ROOT_CONFIG)" --timeout=5m ./...) || exit 1; \
	done

govulncheck: ## Run vulnerability checker (published module only)
	govulncheck ./...

gosec: ## Run gosec security scanner (published module only)
	@tmp=$$(mktemp --suffix=.sarif); \
	gosec -exclude-dir=examples -fmt sarif -out "$$tmp" ./... || { rm -f "$$tmp"; exit 1; }; \
	rm -f "$$tmp"

fmt: ## Format code
	gofmt -w -s .
	goimports -w -local eventsalsa.dev .

fmt-check: ## Check code formatting
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "run make fmt to fix"; exit 1; }

build: ## Build all packages across snapshot and examples
	go build -v ./...
	@for mod in $(SUBMODULES); do \
		go build -C "$$mod" -v -o /dev/null ./... || exit 1; \
	done
