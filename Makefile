# Agent Farm. Run `make` to see every target.
SHELL := /bin/bash
.DEFAULT_GOAL := help

VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
GOENV    := CGO_ENABLED=0
# name, version and publisher of farm-llm.exe; made for the build and removed after it
LLM_SYSO := cmd/farm-llm/rsrc_windows_amd64.syso
NODE_TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
DEV_PG_PORT ?= 55432

need = @command -v $(1) >/dev/null 2>&1 || { echo "Missing tool: $(1). $(2)"; exit 1; }

##@ Help
.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "Usage: make \033[36m<target>\033[0m\n"} \
	  /^[a-zA-Z0-9_-]+:.*##/ { printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2 } \
	  /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)

##@ Build
.PHONY: web build node-dist
web: ## Build the dashboard (web-ui/dist) and copy it into the server
	$(call need,npm,Install Node 24 from https://nodejs.org)
	npm --prefix web-ui ci
	npm --prefix web-ui run build
	find backend/internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R web-ui/dist/. backend/internal/webui/dist/

build: web ## Build bin/server (with the dashboard) and bin/farm-node
	$(call need,go,Install Go 1.26 from https://go.dev/dl)
	mkdir -p bin
	cd backend && $(GOENV) go build -trimpath -ldflags "$(LDFLAGS)" -o ../bin/server ./cmd/server
	cd backend && $(GOENV) go build -trimpath -ldflags "$(LDFLAGS)" -o ../bin/farm-node ./cmd/farm-node

node-dist: ## Cross-compile farm-node and farm-llm (Linux/macOS, amd64 and arm64) and farm-llm.exe (Windows) into dist/downloads
	$(call need,go,Install Go 1.26 from https://go.dev/dl)
	mkdir -p dist/downloads
	find dist/downloads -mindepth 1 -delete
	@set -e; for t in $(NODE_TARGETS); do \
	  os=$${t%/*}; arch=$${t#*/}; echo "farm-node-$$os-$$arch"; \
	  (cd backend && GOOS=$$os GOARCH=$$arch $(GOENV) go build -trimpath -ldflags "$(LDFLAGS)" \
	    -o ../dist/downloads/farm-node-$$os-$$arch ./cmd/farm-node); \
	  echo "farm-llm-$$os-$$arch"; \
	  (cd backend && GOOS=$$os GOARCH=$$arch $(GOENV) go build -trimpath -ldflags "$(LDFLAGS)" \
	    -o ../dist/downloads/farm-llm-$$os-$$arch ./cmd/farm-llm); \
	done
	@echo "farm-llm-windows-amd64.exe"
	@cd backend && trap 'rm -f $(LLM_SYSO)' EXIT && go run ./internal/winres/gen -version "$(VERSION)" -o $(LLM_SYSO) && \
	  GOOS=windows GOARCH=amd64 $(GOENV) go build -trimpath -ldflags "$(LDFLAGS)" -o ../dist/downloads/farm-llm-windows-amd64.exe ./cmd/farm-llm
	cd dist/downloads && shasum -a 256 farm-node-* farm-llm-* > SHA256SUMS

##@ Check
.PHONY: lint test test-db test-docker test-browser e2e
lint: ## gofmt, go vet (also the Windows LLM node program for Windows) and the TypeScript type check
	@out=$$(cd backend && gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi
	cd backend && go vet ./...
	cd backend && GOOS=windows GOARCH=amd64 $(GOENV) go vet ./cmd/farm-llm/... ./internal/llmnode/...
	cd backend && GOOS=windows GOARCH=amd64 $(GOENV) go build -o /dev/null ./cmd/farm-llm
	npm --prefix web-ui run typecheck

test: ## Go tests (no database) and dashboard tests
	cd backend && go test -race -count=1 ./...
	npm --prefix web-ui test

test-db: ## Go tests against a throwaway Postgres 17 container (removed afterwards)
	$(call need,docker,Install Docker Desktop or Docker Engine)
	@set -e; name=farm-testdb-$$$$; \
	cleanup() { docker rm -f -v $$name >/dev/null 2>&1 || true; }; trap cleanup EXIT; \
	docker run -d --name $$name -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 postgres:17-alpine >/dev/null; \
	for i in $$(seq 1 60); do docker exec $$name pg_isready -U postgres >/dev/null 2>&1 && break; sleep 1; done; \
	sleep 1; \
	port=$$(docker port $$name 5432/tcp | head -1 | sed 's/.*://'); \
	echo "Postgres 17 on port $$port"; \
	cd backend && TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:$$port/postgres?sslmode=disable" \
	  go test -race -count=1 ./...

test-docker: ## Worker tests that run real containers (FARM_DOCKER_TESTS=1; needs Docker)
	$(call need,docker,Install Docker Desktop or Docker Engine)
	cd backend && FARM_DOCKER_TESTS=1 go test -race -count=1 ./internal/node/...

test-browser: ## Browser image test: builds the optional Chromium layer and opens a page (FARM_BROWSER_TESTS=1; needs Docker, downloads about 1 GB)
	$(call need,docker,Install Docker Desktop or Docker Engine)
	cd backend && FARM_BROWSER_TESTS=1 FARM_DOCKER_TESTS=1 go test -race -count=1 -run TestBrowserImage ./internal/node/runner

e2e: ## End-to-end run: real server + Postgres in Docker, two workers, scripted agent (32 scenarios, 10 to 20 min)
	scripts/e2e.sh

##@ Run
.PHONY: dev up down
dev: ## Dev loop: Postgres in Docker, Go server on :8080, Vite on :5173 (Ctrl-C stops)
	$(call need,docker,Install Docker Desktop or Docker Engine)
	@set -e; \
	DEV_PG_PORT=$(DEV_PG_PORT) docker compose -p farm-dev -f deploy/docker-compose.dev.yml up -d --wait; \
	trap 'kill 0' EXIT INT TERM; \
	(cd backend && PUBLIC_URL=http://localhost:5173 LISTEN_ADDR=:8080 DATA_DIR=$(CURDIR)/.dev-data \
	  DATABASE_URL="postgres://farm:farm@127.0.0.1:$(DEV_PG_PORT)/farm?sslmode=disable" \
	  MASTER_KEY=$$(printf 'dev-only-master-key-0123456789ab' | base64) ADMIN_SETUP_TOKEN=dev \
	  go run ./cmd/server) & \
	npm --prefix web-ui run dev & \
	wait

up: ## Build and start the farm with Docker Compose (needs .env, see .env.example)
	docker compose up -d --build

down: ## Stop the farm (data volumes are kept)
	docker compose down
