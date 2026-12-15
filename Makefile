
GO ?= go

TAG ?= $(shell git describe --tags --always --dirty)
DATE_FMT = %Y-%m-%dT%H:%M:%SZ
BUILD_DATE ?= $(shell date -u +$(DATE_FMT))

VERSION_LDFLAGS=\
  -X go.szostok.io/version.version=$(TAG) \
  -X go.szostok.io/version.buildDate=$(BUILD_DATE) \
  -X go.szostok.io/version.commit=$(shell git rev-parse --short HEAD) \
  -X go.szostok.io/version.commitDate=$(shell TZ=UTC git log -1 --date=format-local:$(DATE_FMT) --format=%cd) \
  -X go.szostok.io/version.dirtyBuild=$(if $(shell git status --porcelain),true,false)

COBRA_CLI_PACKAGE ?= github.com/spf13/cobra-cli@v1.3.0
GOLANGCI_LINT_PACKAGE ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
MISSPELL_PACKAGE ?= github.com/client9/misspell/cmd/misspell@v0.3.4
GOVULNCHECK_PACKAGE ?= golang.org/x/vuln/cmd/govulncheck@v1.11.0

TEST_TAGS ?=
GOTESTFLAGS ?=

# Stable releases checked 2026-12-16. The node digest comes from the kind release notes.
KIND_VERSION := v0.33.0
KUBECTL_VERSION := v1.37.4
HELM_VERSION := v4.3.3
KIND_NODE_IMAGE := kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5

GO_DIRS := build cmd pkg tests

ifeq ($(IS_WINDOWS),yes)
	GOFLAGS := -v -buildmode=exe
	EXECUTABLE ?= teachart.exe
else
	GOFLAGS := -v
	EXECUTABLE ?= teachart
endif

.PHONY: help
help:
	@echo "Make Help:"
	@echo " - \"\"                               equivalent to \"build\""
	@echo " - build                            build everything"
	@echo " - checks                           checks go files"
	@echo " - deps                             install dependencies"
	@echo " - deps-mod                         install go mod dependencies"
	@echo " - deps-tools                       install tool dependencies"
	@echo " - lint                             check lint"
	@echo " - lint-fix                         check lint and fix"
	@echo " - test                             run go test"
	@echo " - kind-tools                       install kind, kubectl and Helm into bin on Linux"
	@echo " - kind-up                          create or reuse the teachart cluster with RWX storage"
	@echo " - kind-down                        delete the teachart cluster"
	@echo " - test-e2e-kind                    test converted charts on kind"
	@echo " - test-e2e-samples                 run Compose and kind samples (SAMPLES=name,...)"
	@echo " - test-samples-roundtrip           convert samples both ways and lint without containers"
	@echo " - tidy                             run go tidy"

.PHONY: build
build:
	$(GO) build -ldflags="$(VERSION_LDFLAGS)"

.PHONY: deps
deps: deps-mod deps-tools

.PHONY: deps-mod
deps:
	$(GO) mod download

.PHONY: deps-tools
deps-tools:
	$(GO) install $(COBRA_CLI_PACKAGE)
	$(GO) install $(GOLANGCI_LINT_PACKAGE)
	$(GO) install $(GOVULNCHECK_PACKAGE)
	$(GO) install $(MISSPELL_PACKAGE)

.PHONY: lint
lint:
	$(GO) run $(GOLANGCI_LINT_PACKAGE) run --timeout=5m

.PHONY: lint-fix
lint-fix:
	$(GO) run $(GOLANGCI_LINT_PACKAGE) run --fix

.PHONY: test
test:
	@echo "Running go test with -tags '$(TEST_TAGS)'"
	@$(GO) test $(GOTESTFLAGS) -tags='$(TEST_TAGS)' ./... .

.PHONY: checks
checks: tidy-check misspell-check security-check

.PHONY: kind-tools kind-up kind-down
kind-tools:
	bash tests/kind/tools.sh $(KIND_VERSION) $(KUBECTL_VERSION) $(HELM_VERSION)

kind-up kind-down:
	@bash tests/kind/cluster.sh $@ $(KIND_NODE_IMAGE)

.PHONY: test-e2e-kind test-e2e-samples test-samples-roundtrip
test-e2e-kind:
	$(GO) test $(GOTESTFLAGS) -tags=kind -count=1 -timeout 45m -v ./tests/e2e/...

test-e2e-samples test-samples-roundtrip: export SAMPLES := $(SAMPLES)
test-e2e-samples:
	@for tool in kind kubectl helm docker; do \
		command -v $$tool >/dev/null || { echo "SKIP: install $$tool and run make kind-up"; exit 0; }; \
	done; \
	$(GO) test $(GOTESTFLAGS) -tags=samples -count=1 -timeout 180m -v ./tests/samples/...

test-samples-roundtrip: export SAMPLES_MODE=roundtrip
test-samples-roundtrip:
	$(GO) test $(GOTESTFLAGS) -tags=samples -count=1 -timeout 180m -v ./tests/samples/...

.PHONY: tidy
tidy:
	$(eval MIN_GO_VERSION := $(shell grep -Eo '^go\s+[0-9]+\.[0-9.]+' go.mod | cut -d' ' -f2))
	$(GO) mod tidy -compat=$(MIN_GO_VERSION)

.PHONY: tidy-check
tidy-check: tidy
	@diff=$$(git diff --color=always go.mod go.sum); \
	if [ -n "$$diff" ]; then \
		echo "Please run 'make tidy' and commit the result:"; \
		echo "$${diff}"; \
		exit 1; \
	fi

.PHONY: misspell-check
misspell-check:
	go run $(MISSPELL_PACKAGE) -error $(GO_DIRS)

.PHONY: security-check
security-check:
	go run $(GOVULNCHECK_PACKAGE) ./...
