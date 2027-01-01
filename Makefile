# SPDX-License-Identifier: AGPL-3.0-only
# Common development tasks. Run `make help` for the list.

SHELL := /bin/bash
.DEFAULT_GOAL := help

# Go toolchain from go.mod; downloaded automatically if the local Go is older.
export GOTOOLCHAIN := go1.27.5
export CGO_ENABLED := 0

MODULE  := github.com/yacineoualid/innkeeper
VERSION ?= $(shell scripts/version.sh)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
# Builds are reproducible (ADR-0015): times come from the last commit, not the
# clock. nFPM reads SOURCE_DATE_EPOCH for the times inside the packages.
SOURCE_DATE_EPOCH ?= $(or $(shell git log -1 --format=%ct 2>/dev/null),$(shell date +%s))
export SOURCE_DATE_EPOCH
BUILD_TIME ?= $(shell TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/version.Version=$(VERSION) \
	-X $(MODULE)/internal/version.Commit=$(COMMIT) \
	-X $(MODULE)/internal/version.BuildTime=$(BUILD_TIME)

ARCH    ?= $(shell go env GOARCH)
DIST    := dist
BIN_DIR := $(DIST)/linux_$(ARCH)
TOOLS   := $(CURDIR)/.bin
# The web targets call workspace commands directly, never the root package.json
# scripts, which run a nested bare `pnpm` that is not on PATH with Corepack alone.
PNPM    ?= corepack pnpm
export COREPACK_ENABLE_DOWNLOAD_PROMPT := 0

# Pinned tool versions, installed into .bin/ by `make tools`.
BUF_VERSION                  := v1.76.0
PROTOC_GEN_GO_VERSION        := v1.36.12
PROTOC_GEN_CONNECT_GO_VERSION := v2.0.2
GOLANGCI_LINT_VERSION        := v2.15.0
GOVULNCHECK_VERSION          := v1.10.0
NFPM_VERSION                 := v2.49.0
SQLC_VERSION                 := v1.31.1
SYFT_VERSION                 := v1.57.2
COSIGN_VERSION               := v3.1.6

# Local development database; see CONTRIBUTING.md to create it.
DEV_DATABASE_URL ?= postgres://innkeeper_dev:innkeeper_dev@localhost:5432/innkeeper_dev?sslmode=disable

GEN_TOOLS := \
	github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION) \
	google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION) \
	connectrpc.com/connect/v2/cmd/protoc-gen-connect-go@$(PROTOC_GEN_CONNECT_GO_VERSION)
LINT_TOOLS := \
	github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) \
	golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
PKG_TOOLS := \
	github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION)

install-tools = @mkdir -p $(TOOLS) && for t in $(1); do echo "go install $$t"; GOBIN=$(TOOLS) go install $$t || exit 1; done

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  \033[1m%-16s\033[0m %s\n", $$1, $$2}'

.PHONY: tools tools-gen tools-lint tools-pkg tools-sbom tools-sign
tools: tools-gen tools-lint tools-pkg ## Install all pinned Go tools into .bin/
tools-gen: ## Install the code generators (buf and plugins, sqlc)
	$(call install-tools,$(GEN_TOOLS))
	@# sqlc parses SQL with the PostgreSQL parser, a C library: it needs cgo.
	GOBIN=$(TOOLS) CGO_ENABLED=1 go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
tools-lint: ## Install golangci-lint and govulncheck
	$(call install-tools,$(LINT_TOOLS))
tools-pkg: ## Install nFPM
	$(call install-tools,$(PKG_TOOLS))
tools-sbom: ## Install syft, which writes the release SBOM
	@mkdir -p $(TOOLS)
	@# syft names itself and its version in every SBOM it writes.
	GOBIN=$(TOOLS) go install -ldflags '-X main.version=$(SYFT_VERSION:v%=%)' github.com/anchore/syft/cmd/syft@$(SYFT_VERSION)
tools-sign: ## Install cosign, which signs and checks releases
	$(call install-tools,github.com/sigstore/cosign/v3/cmd/cosign@$(COSIGN_VERSION))

.PHONY: web-deps
web-deps: ## Install the web dependencies
	cd web && $(PNPM) install --frozen-lockfile

.PHONY: generate
generate: ## Regenerate API code (Go and TypeScript), database queries and design token CSS
	$(TOOLS)/buf generate
	$(TOOLS)/buf build -o - | go run ./internal/rest/describe > gen/openapi/innkeeper.json.new
	mv gen/openapi/innkeeper.json.new gen/openapi/innkeeper.json
	$(TOOLS)/sqlc generate
	cd web && $(PNPM) --filter @innkeeper/tokens generate

.PHONY: check-generated
check-generated: generate ## Fail if generated files are out of date
	@git diff --exit-code -- gen internal/store/db web/packages/api/src/gen web/packages/tokens || \
		{ echo "Generated files are out of date: run 'make generate' and commit the result."; exit 1; }

.PHONY: tax-rates
tax-rates: ## Take the EU's rates of VAT from the Commission's database
	go run ./internal/tax/tedb

.PHONY: check-tax-rates
check-tax-rates: ## Fail if the Commission's database says something else than the code
	go run ./internal/tax/tedb -check

.PHONY: check-papers
check-papers: ## Have the papers of bills judged by Mustang and veraPDF (needs Java)
	scripts/check-papers.sh

.PHONY: build
build: ## Build the binaries without the web app into dist/linux_<arch>/
	GOOS=linux GOARCH=$(ARCH) go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/ ./cmd/...

.PHONY: web
web: ## Build the web app into web/app/dist/
	cd web && $(PNPM) --filter @innkeeper/app build

.PHONY: storybook
storybook: ## Run Storybook, the component catalogue, on 127.0.0.1:6006
	cd web && $(PNPM) --filter @innkeeper/ui storybook

# 0.0.0.0 lets a phone in the same network see it (docs/trying-the-interface.md).
SHOW_HOST ?= 127.0.0.1

.PHONY: show
show: ## Run the show house, all pages with made-up answers, on 127.0.0.1:5175 (docs/testing.md)
	cd web && $(PNPM) --filter @innkeeper/app show-house --host $(SHOW_HOST)

.PHONY: show-check
show-check: ## Check every page of the show house in a browser, and count what people have to do
	cd web && $(PNPM) --filter @innkeeper/app build-show-house && $(PNPM) --filter @innkeeper/e2e show-house

.PHONY: storybook-build
storybook-build: ## Build Storybook as static files into web/packages/ui/dist/storybook/
	cd web && $(PNPM) --filter @innkeeper/ui build-storybook

.PHONY: build-webui
build-webui: web ## Build the binaries with the web app embedded
	GOOS=linux GOARCH=$(ARCH) go build -tags webui -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/ ./cmd/...

.PHONY: test
test: test-go test-web ## Run all unit tests

.PHONY: test-go
test-go: ## Run the Go tests (database tests need INNKEEPER_TEST_DATABASE_URL)
	go test ./...

.PHONY: test-web
test-web: ## Run the web tests
	cd web && $(PNPM) -r test

.PHONY: e2e
e2e: ## Run the browser test against an installed Innkeeper (IK_SETUP_URL; see docs/testing.md)
	cd web && $(PNPM) --filter @innkeeper/e2e e2e

.PHONY: exit-check
exit-check: ## Run the exit check against a new server (IK_SETUP_URL; see docs/testing.md)
	cd web && $(PNPM) --filter @innkeeper/e2e exit

.PHONY: host-check
host-check: ## Run P2's exit check against a new server: a customer, and 200 projects (IK_SETUP_URL; see docs/testing.md)
	cd web && $(PNPM) --filter @innkeeper/e2e host

.PHONY: sale-check
sale-check: ## Run P3's exit check against a new server: it sells hosting to a stranger (IK_SETUP_URL; see docs/testing.md)
	cd web && $(PNPM) --filter @innkeeper/e2e sale

.PHONY: move-check
move-check: ## Run P4's exit check against a new server: a host moves there with everything (IK_SETUP_URL; see docs/testing.md)
	cd web && $(PNPM) --filter @innkeeper/e2e move

.PHONY: try-ai
try-ai: ## Have a real model draft answers to made-up tickets, with your key (IK_AI_*; see test/ai/README.md)
	@mkdir -p dist
	IK_AI_REPORT=$(CURDIR)/dist/ai-tickets.md go test ./internal/ai -run '^TestTryAI$$' -count=1 -timeout 60m -v

.PHONY: lint
lint: ## Run all linters and format checks
	$(TOOLS)/golangci-lint run ./...
	$(TOOLS)/golangci-lint fmt --diff ./...
	$(TOOLS)/buf lint
	$(TOOLS)/buf format --diff --exit-code
	cd web && $(PNPM) lint && $(PNPM) -r typecheck
	scripts/check-spdx.sh
	@if command -v shellcheck >/dev/null 2>&1; then \
		shellcheck packaging/install/install.sh packaging/scripts/*.sh packaging/release/*.sh spikes/*/*.sh test/server/*.sh internal/agent/*.sh internal/agent/*/*.sh examples/*/*.sh; \
	else echo "shellcheck is not installed: skipped the shell scripts (CI checks them)"; fi

.PHONY: fmt
fmt: ## Format Go, Protobuf and web code
	$(TOOLS)/golangci-lint fmt ./...
	$(TOOLS)/buf format --write
	cd web && $(PNPM) format

.PHONY: vuln
vuln: ## Check the binaries for known vulnerabilities
	@# Binary mode, because source mode cannot type-check Go 1.27 code yet
	@# (govulncheck v1.10.0). Switch back to `govulncheck ./...` when it can.
	@# Own output folder, unstripped so symbols make the scan more precise.
	GOOS=linux GOARCH=$(ARCH) go build -trimpath -o $(DIST)/vulncheck/ ./cmd/...
	@for b in $(DIST)/vulncheck/*; do echo "$$b"; $(TOOLS)/govulncheck -mode=binary $$b || exit 1; done

.PHONY: package
package: build-webui ## Build deb and rpm packages, and ik as a file, into dist/
	@# nFPM expands VERSION and ARCH itself, but not variables in file paths.
	@for pkg in innkeeper-agent innkeeper-edge innkeeper; do \
		sed 's|$${BIN_DIR}|$(BIN_DIR)|g' packaging/nfpm/$$pkg.yaml > $(DIST)/$$pkg-$(ARCH).nfpm.yaml; \
		for fmt in deb rpm; do \
			VERSION=$(VERSION) ARCH=$(ARCH) $(TOOLS)/nfpm package \
				--config $(DIST)/$$pkg-$(ARCH).nfpm.yaml --packager $$fmt --target $(DIST)/ || exit 1; \
		done; \
	done
	@# The command-line program by itself, for a server without Innkeeper.
	install -m 0755 $(BIN_DIR)/ik $(DIST)/ik-$(VERSION)-linux-$(ARCH)

.PHONY: version
version: ## Print the version that builds get
	@echo $(VERSION)

.PHONY: sbom
sbom: ## Write the SBOM of the source tree into dist/ (needs make tools-sbom)
	@test -x $(TOOLS)/syft || { echo "syft is not installed: run make tools-sbom"; exit 1; }
	@mkdir -p $(DIST)
	@# Every Go module in go.sum and npm package in the pnpm lockfile, build-only
	@# ones included; installed copies and build output are left out.
	$(TOOLS)/syft scan dir:. --quiet --source-name innkeeper --source-version $(VERSION) \
		--exclude './**/node_modules/**' --exclude './dist/**' --exclude './.bin/**' --exclude './.dev/**' \
		--output spdx-json=$(DIST)/innkeeper-$(VERSION).spdx.json

.PHONY: release-files
release-files: ## Build every file of a release into dist/release, as the release workflow does
	$(MAKE) package ARCH=amd64 VERSION=$(VERSION)
	$(MAKE) package ARCH=arm64 VERSION=$(VERSION)
	$(MAKE) sbom VERSION=$(VERSION)
	go run ./packaging/release/describe v$(VERSION) HEAD > $(DIST)/release.json
	packaging/release/assemble.sh $(VERSION) $(DIST)/release $(DIST)

# In development, people use the web app through `make dev-web` on port 5173.
# Keys and agent state live in .dev/, which git ignores.
DEV_CORE_FLAGS := --env-file= --public-url http://localhost:5173 --extra-origins http://localhost:8443 \
	--key-file .dev/core/kek --agent-listen 127.0.0.1:8444

.PHONY: dev-core
dev-core: ## Run the control plane on 127.0.0.1:8443 (API only) with the dev database
	INNKEEPER_DATABASE_URL='$(DEV_DATABASE_URL)' go run ./cmd/innkeeper-core $(DEV_CORE_FLAGS) --log-level debug

.PHONY: dev-setup-url
dev-setup-url: ## Print a new setup URL for the dev web app
	@INNKEEPER_DATABASE_URL='$(DEV_DATABASE_URL)' go run ./cmd/innkeeper-core setup-url $(DEV_CORE_FLAGS) --log-level warn

.PHONY: dev-agent-join
dev-agent-join: ## Join a dev agent (state in .dev/agent) to dev-core with the web role
	@INNKEEPER_DATABASE_URL='$(DEV_DATABASE_URL)' go run ./cmd/innkeeper-core join-token --roles web $(DEV_CORE_FLAGS) --log-level warn \
		| go run ./cmd/innkeeperd join --force --state-dir .dev/agent -

.PHONY: dev-agent
dev-agent: ## Run a dev agent against dev-core; join it first with make dev-agent-join
	go run ./cmd/innkeeperd run --state-dir .dev/agent --log-level debug

.PHONY: dev-web
dev-web: ## Run the web app with hot reload (proxies the API to dev-core)
	cd web && $(PNPM) --filter @innkeeper/app dev

.PHONY: clean
clean: ## Remove build output
	rm -rf $(DIST) web/app/dist web/packages/ui/dist
