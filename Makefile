# Builds static baton binaries into mod/bin for every platform the mod ships.
VERSION := v$(shell cat VERSION)
LDFLAGS := -s -w -X github.com/progamesigner/maestro/internal/cli.Version=$(VERSION)
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
HOST := $(shell go env GOOS)-$(shell go env GOARCH)
# The release archive's timestamps come from the last commit, so a rebuild gives the same bytes.
EPOCH := $(shell git log -1 --format=%ct 2>/dev/null || echo 0)

.PHONY: all dist test package install link clean

all: dist

dist: $(foreach p,$(PLATFORMS),mod/bin/baton-$(subst /,-,$(p)))

mod/bin/baton-%: FORCE
	CGO_ENABLED=0 GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) \
		go build -trimpath -ldflags '$(LDFLAGS)' -o $@ ./cmd/baton

test:
	go vet ./...
	go test -race ./...
	node --test 'mod/test/*.test.js'

# package puts mod/ (without its tests, dev tools and editor files) and every build in dist/maestro-VERSION.tar.gz,
# with dist/SHA256SUMS. It needs GNU tar.
package: dist
	rm -rf dist && mkdir -p dist/maestro-$(VERSION)
	tar -C mod --exclude=./test --exclude=./dev --exclude=./bin/baton --exclude=./.gitignore \
		--exclude=./gpui-kit.d.ts --exclude=./jsconfig.json -cf - . | tar -C dist/maestro-$(VERSION) -xf -
	cp LICENSE dist/maestro-$(VERSION)/
	mkdir -p dist/maestro-$(VERSION)/licenses/go
	cp $(addprefix $(shell go env GOROOT)/,LICENSE PATENTS) dist/maestro-$(VERSION)/licenses/go/
	mkdir -p dist/maestro-$(VERSION)/licenses/yaml
	yaml=$$(go list -m -f '{{.Dir}}' go.yaml.in/yaml/v3) && cp "$$yaml/LICENSE" "$$yaml/NOTICE" dist/maestro-$(VERSION)/licenses/yaml/
	mkdir -p dist/maestro-$(VERSION)/licenses/toml
	toml=$$(go list -m -f '{{.Dir}}' github.com/pelletier/go-toml/v2) && cp "$$toml/LICENSE" dist/maestro-$(VERSION)/licenses/toml/
	cd dist && tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@$(EPOCH) -cf - maestro-$(VERSION) \
		| gzip -n > maestro-$(VERSION).tar.gz
	cd dist && sha256sum maestro-$(VERSION).tar.gz > SHA256SUMS

install: mod/bin/baton-$(HOST)
	mod/bin/baton-$(HOST) mod install

link: mod/bin/baton-$(HOST)
	mod/bin/baton-$(HOST) mod install --link

clean:
	rm -f mod/bin/baton-* mod/bin/baton
	rm -rf dist

FORCE:
