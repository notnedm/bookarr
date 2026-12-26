VERSION ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty 2>/dev/null || echo dev))
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null)
GOFLAGS_RELEASE = -trimpath -ldflags "-s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)"
GOBUILD = CGO_ENABLED=0 go build $(GOFLAGS_RELEASE) -o bin/bookarr ./cmd/bookarr
PLATFORMS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

.PHONY: web build build-go test lint run dev demo docker docker-calibre docker-calibre-base release-snapshot clean

# Build the SPA into internal/webui/static/dist (embedded by the Go build).
web:
	cd web && npm ci && npm run build

build: web
	$(GOBUILD)

# Build the binary with whatever frontend is already in internal/webui/static/dist.
build-go:
	$(GOBUILD)

test:
	go test ./cmd/... ./internal/...
	cd web && npm run typecheck

lint:
	@out="$$(gofmt -l cmd internal)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./cmd/... ./internal/...

run: build-go
	BOOKARR__APP__CONFIGDIR=./config ./bin/bookarr

dev:
	@echo 'Run these in two terminals, then open http://localhost:5173'
	@echo
	@echo '  BOOKARR__APP__DEV=true go run ./cmd/bookarr'
	@echo '  cd web && npm ci && npm run dev'

# Throwaway instance with public domain sample data, for screenshots. Builds the
# web UI first only when there is none; see tools/demo/README.md.
demo:
	@test -f internal/webui/static/dist/index.html || $(MAKE) web
	go run ./tools/demo

docker:
	VERSION=$(VERSION) COMMIT=$(COMMIT) docker buildx bake --load alpine

# Image with calibre, for EPUB to Kindle conversion. To use a locally built base:
#   make docker-calibre-base docker-calibre CALIBRE_BASE=bookarr-calibre-base:local
docker-calibre:
	VERSION=$(VERSION) COMMIT=$(COMMIT) docker buildx bake --load calibre

docker-calibre-base:
	docker build -t bookarr-calibre-base:local docker/calibre-base

# Release archives and checksums in dist/. The release workflow runs this too.
release-snapshot: web
	rm -rf dist && mkdir dist
	@set -e; for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; name=bookarr_$(VERSION)_$${os}_$${arch}; \
		bin=bookarr; if [ $$os = windows ]; then bin=bookarr.exe; fi; \
		echo "building $$name"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(GOFLAGS_RELEASE) -o dist/$$name/$$bin ./cmd/bookarr; \
		cp LICENSE README.md dist/$$name/; \
		if [ $$os = windows ]; then (cd dist && zip -qr $$name.zip $$name); else tar -C dist -czf dist/$$name.tar.gz $$name; fi; \
		rm -rf dist/$$name; \
	done
	cd dist && shasum -a 256 bookarr_* > checksums.txt

clean:
	rm -rf bin dist internal/webui/static/dist
