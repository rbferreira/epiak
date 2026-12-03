# Epiak build and quality gates. CI runs the same targets (ADR-0002, ADR-0004, ADR-0006).

VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
REVISION ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS  := -s -w \
	-X github.com/rbferreira/epiak/internal/version.Version=$(VERSION) \
	-X github.com/rbferreira/epiak/internal/version.Revision=$(REVISION)
ARCHES   := amd64 arm64

# Licenses allowed for code linked into Epiak's binaries (ADR-0006, ADR-0012).
ALLOWED_LICENSES := Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,0BSD,MPL-2.0

.PHONY: all build release ui ui-check ui-e2e plugin-agent headers checklab lint test pluginkit plugins vuln licenses size check bench-small bench-standard bench-standard-agents bench-agent clean

all: check

build:
	@for arch in $(ARCHES); do \
		echo "build linux/$$arch"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" \
			-o bin/epiak-linux-$$arch ./cmd/epiak || exit 1; \
		echo "build epiak-agent linux/$$arch"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" \
			-o bin/epiak-agent-linux-$$arch ./cmd/epiak-agent || exit 1; \
	done

# A release: the agents first, their checksums embedded in the server, then the server, so a
# server only ever serves the agents of its own version (spec 003, research R6).
release:
	@for arch in $(ARCHES); do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" \
			-o bin/epiak-agent-linux-$$arch ./cmd/epiak-agent || exit 1; \
	done
	cd bin && sha256sum epiak-agent-linux-* > ../internal/agentdist/checksums.txt
	@for arch in $(ARCHES); do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" \
			-o bin/epiak-linux-$$arch ./cmd/epiak || exit 1; \
	done
	$(MAKE) plugins
	@for p in $(PLUGINS); do cp bin/plugins/$$p.wasm bin/epiak-plugin-$$p.wasm || exit 1; done
	cd bin && sha256sum epiak-* > SHA256SUMS

# The UI (ADR-0009, spec 004): built into internal/webui/dist and embedded by the next Go build.
# Node.js is needed for these two targets only; a Go build without them serves a "not built" page.
ui:
	cd web/app && npm ci --no-fund --no-audit && npm run build
	find internal/webui/dist -mindepth 1 ! -name README.md -delete
	cp -R web/app/dist/. internal/webui/dist/

ui-check:
	cd web/app && npm ci --no-fund --no-audit && npm run lint && npm test && npm run build && npm run check

# Browser tests (spec 004, research R14) against a fresh Epiak with the UI built in, on amd64.
# The agent plugin that some browser tests install and turn on (spec 109): built alone, without the
# plugins' own tests, which `make plugins` runs.
plugin-agent:
	mkdir -p bin/plugins
	cd plugins && GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -buildmode=c-shared -o ../bin/plugins/epibot.wasm ./epibot

ui-e2e: build plugin-agent
	cd web/app && npx playwright install --with-deps chromium && EPIAK_BIN=$(CURDIR)/bin/epiak-linux-amd64 npx playwright test

headers:
	go run ./tools/checkheaders .

# No private data (lab addresses, personal domain, real host names) in a published file.
checklab:
	go run ./tools/checklab .

lint:
	golangci-lint run ./...

# -race needs cgo for the race runtime only; release builds stay CGO_ENABLED=0 (ADR-0002). The race
# detector makes the largest package take over twenty minutes on a hosted CI runner, past go test's
# default limit of ten: give it room.
test:
	CGO_ENABLED=1 go test -race -count=1 -timeout 45m ./...

# The plugin kit is a Go module of its own (pluginkit/, ADR-0017), so ./... of the root module never sees
# it: vet and test it here. The template and the example build to WebAssembly inside their tests.
pluginkit:
	cd pluginkit && go vet ./... && go test -count=1 ./...
	cd pluginkit/template && go vet ./... && go test -count=1 ./...

# The official plugins (spec 071, ADR-0017): plugins/ is a Go module of its own too. They are built from
# source to bin/plugins/*.wasm, never committed; their tests build them again, and need no real
# Proxmox VE or Coolify (the proof against the simulators is in cmd/epiak/officialplugins_test.go).
PLUGINS := proxmox coolify unifi epibot
plugins:
	cd plugins && go vet ./... && go test -count=1 ./...
	mkdir -p bin/plugins
	@for p in $(PLUGINS); do 		echo "build plugin $$p"; 		(cd plugins && GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -buildmode=c-shared 			-o ../bin/plugins/$$p.wasm ./$$p) || exit 1; 	done
	@ls -l bin/plugins

vuln:
	govulncheck ./...

# Every MPL-2.0 library linked into a binary must be listed in NOTICE (ADR-0012).
licenses:
	go-licenses check ./cmd/... --allowed_licenses=$(ALLOWED_LICENSES)
	@missing=$$(go-licenses report ./cmd/... 2>/dev/null | awk -F, '$$3 == "MPL-2.0" {print $$1}' 		| while read -r lib; do grep -qF -- "$$lib" NOTICE || echo "$$lib"; done); 	if [ -n "$$missing" ]; then echo "MPL-2.0 libraries missing from NOTICE (ADR-0012):" $$missing; exit 1; fi

size: build
	go run ./tools/checksize -max-mb 50 $(addprefix bin/epiak-linux-,$(ARCHES))

# Everything CI checks, in the same order.
check: headers checklab lint test pluginkit plugins vuln licenses size $(if $(shell command -v node),ui-check)

# Resource benchmark of ADR-0011 (needs root and systemd; see bench/run/run.sh).
bench-small:
	bench/run/run.sh small 20

bench-standard:
	bench/run/run.sh standard 20

bench-standard-agents:
	bench/run/run.sh standard-agents 20

# The agent against the stock node_exporter, on a host where the agent runs (bench/agent/compare.sh).
bench-agent:
	bench/agent/compare.sh 10

clean:
	rm -rf bin
