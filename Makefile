.DEFAULT_GOAL := help

API ?= $(or $(STORGO_API_URL),http://127.0.0.1:8080)
DATA ?= $(or $(STORGO_DATA_DIR),./storgo-data)
HTTP ?= $(or $(STORGO_HTTP_ADDR),127.0.0.1:8080)
P2P ?= $(or $(STORGO_P2P_ADDR),127.0.0.1:7000)
BENCHTIME ?= 1s
SQLC ?= sqlc
SQLC_VERSION := v1.31.1
GOLANGCI_LINT ?= golangci-lint
GOLANGCI_LINT_VERSION := 2.16.0
GOVULNCHECK_VERSION := v1.11.0
export API DATA HTTP P2P FILE ID PEER BODY

.PHONY: help deps build daemon run serve put get replicate fetch reconcile health ready metrics
.PHONY: sqlc-version sqlc-generate sqlc-check
.PHONY: fmt vet lint vuln test race check coverage bench bench-store bench-node agents-check clean
.PHONY: docker-build docker-e2e docker-e2e-replication up up-replication down logs ps

help: ## List commands
	@awk -F ':.*## ' '/^[a-z0-9-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' Makefile

deps: ## Download Go modules
	go mod download

build: daemon ## Build both binaries in bin/
	@go build -o bin/storgo ./cmd/storgo

daemon: ## Build the node and CLI
	@go build -o bin/storgod ./cmd/storgod

run: build ## Run the original experimental program
	@./bin/storgo

serve: daemon ## Start a node (DATA, HTTP, P2P)
	@./bin/storgod serve -data "$$DATA" -http "$$HTTP" -p2p "$$P2P"

put: daemon ## Upload FILE to API
	@./bin/storgod put -api "$$API" -- "$${FILE:?set FILE=path}"

get: daemon ## Stream ID from API to stdout
	@./bin/storgod get -api "$$API" -- "$${ID:?set ID=digest}"

replicate: daemon ## Push ID from API to PEER
fetch: daemon ## Pull ID from PEER into API
replicate fetch:
	@./bin/storgod $@ -api "$$API" -peer "$${PEER:?set PEER=host:port}" -- "$${ID:?set ID=digest}"

health: ## Check liveness
ready: ## Check readiness
metrics: ## Print Prometheus counters
health ready metrics:
	@curl -fsS "$${API%/}/$@"

reconcile: ## Send ID to the peers in BODY (JSON)
	@curl -fsS -H 'Content-Type: application/json' --data-raw "$${BODY:?set BODY to a JSON object with a peers array}" "$${API%/}/reconcile/$${ID:?set ID=digest}"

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

up: ## Build and start both Compose nodes in the background
	docker compose up --build -d

up-replication: ## Start A as publisher and B as automatic puller
	@bash scripts/up-replication.sh

down: ## Stop Compose nodes and keep volumes
	docker compose down

logs: ## Follow Compose logs
	docker compose logs -f

ps: ## Show Compose status
	docker compose ps

clean: ## Remove built binaries and coverage report only
	rm -f bin/storgo bin/storgod coverage.out
