SHELL := /bin/sh
.DEFAULT_GOAL := help
GO ?= go
NPM ?= npm
BIN := $(CURDIR)/bin/piclib
BUILD_TAGS := purego,production
export CGO_ENABLED := 0

.PHONY: help setup frontend build check typecheck test test-unit test-native test-gui test-performance fmt-check contracts-check generate dev run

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
	@printf '%s\n' 'make generate          Regenerate the typed HTTP API contract'

setup:
	$(GO) mod download
	$(NPM) --prefix frontend ci

frontend: contracts-check
	$(NPM) --prefix frontend run build

build: frontend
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

check: fmt-check test-unit build
	$(GO) vet -tags="$(BUILD_TAGS)" ./...

dev:
	$(NPM) --prefix frontend run dev

run: build
	"$(BIN)"
