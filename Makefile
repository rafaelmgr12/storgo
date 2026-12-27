.DEFAULT_GOAL := help

# API, DATA, HTTP and P2P override config.yaml only when set.
API ?= $(STORGO_API_URL)
BENCHTIME ?= 1s
SQLC ?= sqlc
SQLC_VERSION := v1.31.1
GOLANGCI_LINT ?= golangci-lint
GOLANGCI_LINT_VERSION := 2.16.0
GOVULNCHECK_VERSION := v1.11.0
export API DATA HTTP P2P FILE ID PEER BODY

.PHONY: help deps build daemon serve put get replicate fetch reconcile health ready metrics
.PHONY: sqlc-version sqlc-generate sqlc-check
.PHONY: fmt vet lint vuln test race check coverage bench bench-store bench-node agents-check clean
.PHONY: local-data docker-build docker-e2e docker-e2e-replication docker-e2e-folder up up-replication down logs ps

help: ## List commands
	@awk -F ':.*## ' '/^[a-z0-9-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' Makefile

deps: ## Download Go modules
	go mod download

build: daemon ## Build bin/storgod

daemon: ## Build the node and CLI
	@go build -o bin/storgod ./cmd/storgod

config.yaml:
	cp config.yaml.example $@

serve: daemon config.yaml ## Start a node from config.yaml (or DATA, HTTP, P2P)
	@STORGO_DATA_DIR="$${DATA:-$$STORGO_DATA_DIR}" STORGO_HTTP_ADDR="$${HTTP:-$$STORGO_HTTP_ADDR}" \
		STORGO_P2P_ADDR="$${P2P:-$$STORGO_P2P_ADDR}" ./bin/storgod serve

put: daemon ## Upload FILE to API
	@./bin/storgod put $${API:+-api "$$API"} -- "$${FILE:?set FILE=path}"

get: daemon ## Stream ID from API to stdout
	@./bin/storgod get $${API:+-api "$$API"} -- "$${ID:?set ID=digest}"

replicate: daemon ## Push ID from API to PEER
fetch: daemon ## Pull ID from PEER into API
replicate fetch:
	@./bin/storgod $@ $${API:+-api "$$API"} -peer "$${PEER:?set PEER=host:port}" -- "$${ID:?set ID=digest}"

health: ## Check liveness
ready: ## Check readiness
metrics: ## Print Prometheus counters
health ready metrics:
	@api="$${API:-http://127.0.0.1:8080}"; curl -fsS "$${api%/}/$@"

reconcile: ## Send ID to the peers in BODY (JSON)
	@api="$${API:-http://127.0.0.1:8080}"; curl -fsS -H 'Content-Type: application/json' --data-raw "$${BODY:?set BODY to a JSON object with a peers array}" "$${api%/}/reconcile/$${ID:?set ID=digest}"

sqlc-version:
	@test "$$($(SQLC) version)" = "$(SQLC_VERSION)" || { echo "Install sqlc $(SQLC_VERSION)" >&2; exit 1; }

sqlc-generate: sqlc-version ## Generate Go catalog queries from SQL
	$(SQLC) generate

sqlc-check: sqlc-version ## Validate SQL and check generated catalog queries
	$(SQLC) vet
	$(SQLC) diff

fmt: ## Format Go sources in place
	go fmt ./...

vet: ## Run static checks
	go vet ./...

lint: ## Run golangci-lint with the version used in CI
	@$(GOLANGCI_LINT) version | grep -qF "version $(GOLANGCI_LINT_VERSION) " || { echo "Install golangci-lint v$(GOLANGCI_LINT_VERSION)" >&2; exit 1; }
	$(GOLANGCI_LINT) run ./...

vuln: ## Report known vulnerabilities that the code can reach
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

test: ## Run all tests
	go test -v ./...

race: ## Run tests with the race detector
	go test -race ./...

check: vet test race build ## Vet, test, run race checks and build

coverage: ## Write coverage.out and show coverage by function
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

bench: bench-store bench-node ## Run all benchmarks with allocation counts

bench-store: ## Benchmark local object operations
	go test ./internal/store -run '^$$' -bench . -benchmem -benchtime=$(BENCHTIME)

bench-node: ## Benchmark replica reconciliation
	go test ./internal/node -run '^$$' -bench . -benchmem -benchtime=$(BENCHTIME)

agents-check: ## Check agent skills and their links
	@bash scripts/check-agents.sh

docker-build: ## Build the storgo:local image
	docker build -t storgo:local .

docker-e2e: ## Test the two-node flow in an isolated Compose project
	@bash scripts/docker-e2e.sh
	@echo "Docker E2E passed"

docker-e2e-replication: ## Test automatic pull and recovery in an isolated Compose project
	@bash scripts/docker-e2e-replication.sh
	@echo "Docker replication E2E passed"

docker-e2e-folder: ## Test one-way folder sync in an isolated Compose project
	@bash scripts/docker-e2e-folder.sh
	@echo "Docker folder E2E passed"

local-data:
	@umask 077 && mkdir -p .local-data/node-a .local-data/node-b

up up-replication: export STORGO_COMPOSE_USER ?= $(shell id -u):$(shell id -g)
up up-replication: local-data

up: config.yaml ## Build and start both Compose nodes in the background
	docker compose up --build -d

up-replication: config.yaml ## Start A as publisher and B as automatic puller
	@bash scripts/up-replication.sh

down: ## Stop Compose nodes and keep local data
	docker compose down

logs: ## Follow Compose logs
	docker compose logs -f

ps: ## Show Compose status
	docker compose ps

clean: ## Remove the built binary and coverage report only
	rm -f bin/storgod coverage.out
