SHELL := /bin/sh
.DEFAULT_GOAL := help
GO ?= go
NPM ?= npm
BIN := $(CURDIR)/bin/piclib
BUILD_TAGS := purego,production
NATIVE_DIR := $(CURDIR)/bin/native/$(shell $(GO) env GOOS)-$(shell $(GO) env GOARCH)
export CGO_ENABLED := 0

.PHONY: help setup frontend build check typecheck test test-unit test-native test-gui test-performance fmt-check contracts-check generate dev run setup-native setup-fixtures test-imaging test-grid test-browsing test-statistics-browser test-usability-performance test-apple test-catalog test-operations test-preservation test-drive-live package-native target-check lint-setup lint lint-report

help:
	@printf '%s\n' \
	  'make setup             Restore locked Go/npm dependencies' \
	  'make build             Type-check, bundle assets, build native desktop binary' \
	  'make check             Formatting, type checks, unit tests, vet, native build' \
	  'make test              Go and Svelte unit tests (no GUI)' \
	  'make test-native       CGO-free artifact, HTTP assets and server process (no GUI)' \
	  'make test-gui          Real rendered-frontend smoke (GUI session required)' \
	  'make test-performance  Bootstrap asset benchmark, not photo-grid certification' \
	  'make dev               Frontend-only Vite development server' \
	  'make run               Build and open the desktop bootstrap'
	@printf '%s\n' 'make generate          Regenerate the typed HTTP API contract' \
	  'make lint-setup        Build custom golangci-lint binary with nilaway into bin/' \
	  'make lint              Run golangci-lint (.golangci.yml) using the custom binary' \
	  'make lint-report       Run golangci-lint (.golangci-report.yml) full report'
	@printf '%s\n' 	'make setup-native      Stage verified Go RAW source/licenses (macOS ARM64)' \
	  'make setup-fixtures    Download checksum-pinned CC0 Olympus test samples' \
	  'make setup-ai-fixtures Download licensed CPU models and consented research pairs' \
	  'make test-ai           Offline calibration and real isolated CPU face inference' \
	  'make test-imaging      Real native imaging/metadata fixture gate (macOS)' \
	  'make test-grid         Real WebKit 20k/100k prototype-grid decision gate (macOS)' \
	  'make test-browsing     Real native production library/viewer/pair/drop gate (macOS)' \
	  'make test-statistics-browser Real Chrome three-role workflows, accessibility and session revocation' \
	  'make test-usability-performance Physical production 20k/100k Chrome and authenticated HTTP budgets' \
	  'make test-apple        Read-only packaged Apple inspection/safety gate (synthetic)' \
	  'make test-catalog      Durable catalog, migrations, IDs and date/provenance tests' \
	  'make test-operations   Restart/undo matrix and owned APFS cross-device/full-disk tests' \
	  'make test-preservation Same-executable offline backup/portable restore gate' \
	  'make test-drive-live   Explicit generated-only Drive Service/native acceptance (requires protected grant)' \
	  'make package-native    Stage standalone host and rebuild sources/licenses'

setup:
	$(GO) mod download
	$(NPM) --prefix frontend ci

lint-setup:
	golangci-lint custom

lint:
	@test -x "$(CURDIR)/bin/golangci-lint-report" || $(MAKE) lint-setup
	"$(CURDIR)/bin/golangci-lint-report" run ./...

lint-report:
	@test -x "$(CURDIR)/bin/golangci-lint-report" || $(MAKE) lint-setup
	"$(CURDIR)/bin/golangci-lint-report" run -c .golangci-report.yml ./...

target-check:
	@test "$(shell $(GO) env GOOS)/$(shell $(GO) env GOARCH)" = darwin/arm64 || \
	  { printf '%s\n' 'Only macOS ARM64 builds are currently enabled (Intel/Linux deferred).' >&2; exit 1; }

setup-native: target-check
	GOOS= GOARCH= $(GO) run ./internal/nativebuild -target="$(shell $(GO) env GOOS)/$(shell $(GO) env GOARCH)"

setup-fixtures:
	GOOS= GOARCH= $(GO) run ./internal/nativebuild -fixtures

.PHONY: setup-ai-fixtures test-ai
AI_ASSETS := $(CURDIR)/.native-cache/ai-test-assets
AI_FIXTURES := $(CURDIR)/.native-cache/ai-consented-v5
setup-ai-fixtures: target-check
	GOOS= GOARCH= $(GO) run ./internal/facefixture -assets "$(AI_ASSETS)" -download -fixtures "$(AI_FIXTURES)" -download-fixtures -calibrate

test-ai: build
	GOOS= GOARCH= $(GO) run ./internal/facefixture -assets "$(AI_ASSETS)" -fixtures "$(AI_FIXTURES)" -calibrate
	PICLIB_TEST_BINARY="$(BIN)" PICLIB_AI_TEST_ASSETS="$(AI_ASSETS)" PICLIB_AI_TEST_FIXTURES="$(AI_FIXTURES)" $(GO) test -tags="$(BUILD_TAGS),ai" -count=1 -timeout=180s -v ./internal/faceai

test-imaging: package-native
	PICLIB_TEST_BINARY="$(NATIVE_DIR)/piclib" PICLIB_NATIVE_DIR="$(NATIVE_DIR)" PICLIB_NATIVE_FIXTURES="$(CURDIR)/.native-cache/fixtures" $(GO) test -tags="$(BUILD_TAGS),imaging" -count=1 -timeout=180s -v ./tests/imaging

test-grid: build
	PICLIB_TEST_BINARY="$(BIN)" PICLIB_NATIVE_DIR="$(NATIVE_DIR)" PICLIB_NATIVE_FIXTURES="$(CURDIR)/.native-cache/fixtures" $(GO) test -tags="$(BUILD_TAGS),grid" -count=1 -timeout=180s -v ./tests/grid

test-browsing: package-native
	PICLIB_TEST_BINARY="$(NATIVE_DIR)/piclib" PICLIB_NATIVE_FIXTURES="$(CURDIR)/.native-cache/fixtures" $(GO) test -tags="$(BUILD_TAGS),browsing" -count=1 -timeout=120s -v ./tests/browsing

test-statistics-browser: package-native
	PICLIB_TEST_BINARY="$(NATIVE_DIR)/piclib" PICLIB_NATIVE_FIXTURES="$(CURDIR)/.native-cache/fixtures" $(GO) test -tags="$(BUILD_TAGS),statisticsbrowser" -count=1 -timeout=180s -v ./tests/statistics

test-usability-performance: package-native
	PICLIB_BROWSE_PERF=1 PICLIB_STATISTICS_PERF=1 $(GO) test -tags="$(BUILD_TAGS)" -run='^Test(Browse|Statistics)AuthorizedHTTPReferenceP95$$' -count=1 -timeout=360s -v ./internal/runtimehost
	PICLIB_SCALE_BROWSER=1 PICLIB_TEST_BINARY="$(NATIVE_DIR)/piclib" PICLIB_NATIVE_FIXTURES="$(CURDIR)/.native-cache/fixtures" $(GO) test -tags="$(BUILD_TAGS),statisticsbrowser" -run='^TestRealBrowserProductionScale$$' -count=1 -timeout=600s -v ./tests/statistics

test-apple: build
	PICLIB_TEST_BINARY="$(BIN)" $(GO) test -tags="$(BUILD_TAGS),apple" -count=1 -timeout=120s -v ./tests/apple

test-preservation: package-native
	PICLIB_TEST_BINARY="$(NATIVE_DIR)/piclib" $(GO) test -tags="$(BUILD_TAGS),preservation" -count=1 -timeout=120s -v ./tests/preservation

test-drive-live: target-check
	@test "$${PICLIB_DRIVE_SERVICE_LIVE}" = generated-only && \
	  test -n "$${PICLIB_DRIVE_OAUTH_CONFIG}" && test -n "$${PICLIB_DRIVE_LIVE_CACHE}" && \
	  test -n "$${PICLIB_DRIVE_LIVE_ROOT}" || \
	  { printf '%s\n' 'Explicit generated-only consent, OAuth config, protected live grant and its generated root are required.' >&2; exit 1; }
	mkdir -p "$(CURDIR)/.build/drive-tests"
	chmod 700 "$(CURDIR)/.build/drive-tests"
	TMPDIR="$(CURDIR)/.build/drive-tests" $(GO) test -tags="$(BUILD_TAGS),drivelive" -run='^TestLiveGeneratedServiceNative$$' -count=1 -timeout=25m -v ./internal/drivesync

test-catalog: target-check
	$(GO) test -tags="$(BUILD_TAGS)" -count=1 -timeout=120s -v ./internal/catalog ./internal/storage

package-native: build
	GOOS= GOARCH= $(GO) run ./internal/nativebuild -target="$(shell $(GO) env GOOS)/$(shell $(GO) env GOARCH)" -source
	install -S -m 755 "$(BIN)" "$(NATIVE_DIR)/piclib"

frontend: contracts-check
	$(NPM) --prefix frontend run build

build: target-check frontend
	mkdir -p bin
	$(GO) build -tags="$(BUILD_TAGS)" -trimpath -o "$(BIN)" ./cmd/piclib

typecheck: contracts-check
	$(NPM) --prefix frontend run check

generate:
	GOOS= GOARCH= $(GO) generate ./internal/runtimehost

contracts-check:
	cd internal/runtimehost && GOOS= GOARCH= $(GO) run ./gentypes -check

fmt-check:
	@files=$$(gofmt -l assets.go assets_test.go cmd internal tests) || exit 1; \
	  test -z "$$files" || { printf '%s\n' "$$files"; exit 1; }

test-unit: frontend
	$(GO) test -tags="$(BUILD_TAGS)" -count=1 ./...
	$(NPM) --prefix frontend test

test: test-unit

test-native: build
	PICLIB_TEST_BINARY="$(BIN)" $(GO) test -tags="$(BUILD_TAGS),integration" -count=1 -v ./tests/native

test-gui: build
	PICLIB_TEST_BINARY="$(BIN)" $(GO) test -tags="$(BUILD_TAGS),gui" -count=1 -timeout=180s -v ./tests/gui

test-performance: frontend
	$(GO) test -tags="$(BUILD_TAGS),performance" -run='^$$' -bench=. -benchmem -count=1 ./tests/performance

test-operations:
	CGO_ENABLED=0 $(GO) test -tags="$(BUILD_TAGS),operationvolume" -count=1 -timeout=120s -v ./internal/operations

check: fmt-check test-unit build
	$(GO) vet -tags="$(BUILD_TAGS)" ./...

dev:
	$(NPM) --prefix frontend run dev

run: build
	"$(BIN)"
