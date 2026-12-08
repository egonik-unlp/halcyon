# halcyon — convenience targets. `make` alone lists them.
#
# The binary finds its store from the working directory (nearest ancestor with .halcyon/) or
# $HALCYON_ROOT, so an installed copy works from anywhere inside the repository.

GO      ?= go
BIN     := bin/halcyon
PKG     := ./cmd/halcyon
PREFIX  ?= $(HOME)/.local
BINDIR  := $(PREFIX)/bin
GOFLAGS ?= -trimpath
ARGS    ?=

ICON    := assets/icon/halcyon.svg
ICONDIR := assets/icon

.DEFAULT_GOAL := help
.PHONY: help build install uninstall run mcp dev-mcp test test-race vet fmt fmt-check check tidy clean icons schema companion-check

help: ## list the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  \033[1m%-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## compile bin/halcyon
	$(GO) build $(GOFLAGS) -o $(BIN) $(PKG)

install: build ## install to ~/.local/bin (PREFIX=/usr/local for elsewhere)
	install -d $(BINDIR)
	install -m 0755 $(BIN) $(BINDIR)/halcyon
	@echo "installed $(BINDIR)/halcyon"

uninstall: ## remove the installed binary
	rm -f $(BINDIR)/halcyon

run: build ## run a command: make run ARGS="status"
	./$(BIN) $(ARGS)

mcp: build ## start the MCP server on stdio
	./$(BIN) mcp

dev-mcp: ## register graphify (development tooling) as a local-scope MCP server for this checkout
	-@claude mcp remove --scope local graphify >/dev/null 2>&1
	claude mcp add --scope local graphify -- bash $(CURDIR)/scripts/graphify-mcp.sh $(CURDIR)/graphify-out/graph.json

test: ## run the tests
	$(GO) test ./...

test-race: ## run the tests with the race detector
	$(GO) test -race ./...

vet: ## go vet
	$(GO) vet ./...

fmt: ## gofmt every Go file in place
	gofmt -w cmd internal

fmt-check: ## fail if any Go file needs gofmt
	@out=$$(gofmt -l cmd internal); if [ -n "$$out" ]; then echo "needs gofmt:"; echo "$$out"; exit 1; fi

check: fmt-check vet test ## gofmt check, vet and tests (run before committing)

tidy: ## go mod tidy
	$(GO) mod tidy

clean: ## remove build output (bin/ and a stray ./main or ./halcyon)
	rm -rf bin
	rm -f main halcyon

schema: ## rewrite the companion's schema and samples from the projection and the push, then its TypeScript types
	HALCYON_UPDATE_SCHEMA=1 $(GO) test ./internal/projection -run 'TestDashboardSchemaIsCurrent|TestDashboardMatchesItsSchema' -count=1
	HALCYON_UPDATE_SCHEMA=1 $(GO) test ./internal/push -run TestPushSampleIsCurrent -count=1
	cd companion && npm run types

companion-check: ## the companion's type check and tests (needs `npm install` in companion/)
	cd companion && npm run check

icons: ## re-export the icon PNGs and favicons (assets, site, ui) from the SVG (needs inkscape and ImageMagick)
	for s in 512 120 32 16; do inkscape $(ICON) -o $(ICONDIR)/halcyon-$$s.png -w $$s -h $$s 2>/dev/null; done
	magick $(ICONDIR)/halcyon-16.png $(ICONDIR)/halcyon-32.png $(ICONDIR)/favicon.ico
	cp $(ICON) $(ICONDIR)/favicon.ico site/
	cp $(ICON) ui/favicon.svg && cp $(ICONDIR)/favicon.ico ui/
	inkscape $(ICON) -o ui/apple-touch-icon.png -w 180 -h 180 2>/dev/null
