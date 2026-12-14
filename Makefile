# Builds static baton binaries into mod/bin for every platform the mod ships.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/progamesigner/maestro/internal/cli.Version=$(VERSION)
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
HOST := $(shell go env GOOS)-$(shell go env GOARCH)

.PHONY: all dist test install link clean

all: dist

dist: $(foreach p,$(PLATFORMS),mod/bin/baton-$(subst /,-,$(p)))

mod/bin/baton-%: FORCE
	CGO_ENABLED=0 GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) \
		go build -trimpath -ldflags '$(LDFLAGS)' -o $@ ./cmd/baton

test:
	go vet ./...
	go test -race ./...
	node --test 'mod/test/*.test.js'

install: mod/bin/baton-$(HOST)
	mod/bin/baton-$(HOST) mod install

link: mod/bin/baton-$(HOST)
	mod/bin/baton-$(HOST) mod install --link

clean:
	rm -f mod/bin/baton-* mod/bin/baton

FORCE:
