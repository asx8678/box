GO      ?= go
LDFLAGS := -s -w
PREFIX  ?= $(HOME)/.local
export CGO_ENABLED := 0

.PHONY: build build-linux checksums install test test-linux test-wsl vet golden clean

build:
	$(GO) build -trimpath -ldflags='$(LDFLAGS)' -o bin/box .

# box runs on Linux (Ubuntu on WSL2 is the target); these are the release builds.
build-linux:
	GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags='$(LDFLAGS)' -o bin/box-linux-amd64 .
	GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags='$(LDFLAGS)' -o bin/box-linux-arm64 .

# Keep paths relative so the manifest works alongside the downloaded binaries.
checksums: build-linux
	cd bin && sha256sum box-linux-amd64 box-linux-arm64 > SHA256SUMS

# Installs the binary built for this machine; run it on the Linux/WSL machine.
install: build
	install -d "$(PREFIX)/bin"
	install -m 755 bin/box "$(PREFIX)/bin/box"

# The quick checks: -short skips the tests that build box and run it.
test:
	$(GO) test -short ./...

# Everything, uncached; on Linux/WSL that includes the end-to-end tests
# with real bwrap.
test-linux:
	$(GO) test -count=1 ./...

# Run on WSL2 itself. A release artifact can replace the local build.
test-wsl: SHELL := /bin/bash
test-wsl:
	@grep -qi 'microsoft.*wsl2' /proc/sys/kernel/osrelease && test -e /proc/sys/fs/binfmt_misc/WSLInterop || \
		{ echo "test-wsl needs WSL2 with Windows interop enabled" >&2; exit 1; }
	@if [[ -z "$${BOX_E2E_BINARY:-}" ]]; then $(MAKE) build; fi
	@set -eo pipefail; \
		export BOX_E2E_BINARY="$${BOX_E2E_BINARY:-$$PWD/bin/box}" BOX_E2E_REQUIRED=1 BOX_WSL_REQUIRED=1; \
		[[ "$$BOX_E2E_BINARY" = /* ]] || { echo "BOX_E2E_BINARY must be absolute" >&2; exit 1; }; \
		mkdir -p bin; \
		{ date -u; git rev-parse HEAD; git status --short; uname -rm; \
		  printf 'BOX_E2E_BINARY=%s BOX_E2E_REQUIRED=1 BOX_WSL_REQUIRED=1\n' "$$BOX_E2E_BINARY"; \
		  sha256sum "$$BOX_E2E_BINARY"; "$$BOX_E2E_BINARY" --doctor; \
		  $(GO) test -count=1 -v ./test/e2e; \
		} 2>&1 | tee bin/wsl2-check.log; \
		for name in TestWSLInteropIsUnreachable TestVsock; do \
			grep -q "^--- PASS: $$name " bin/wsl2-check.log || { echo "$$name did not pass" >&2; exit 1; }; \
		done

vet:
	$(GO) vet ./...
	@test -z "$$(gofmt -l .)" || { gofmt -d .; exit 1; }

# Rewrite the sandbox golden files after an intended change; review the diff.
golden:
	$(GO) test ./internal/sandbox -run TestGolden -update

clean:
	rm -rf bin
