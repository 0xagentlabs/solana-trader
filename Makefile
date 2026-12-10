SHELL := /bin/sh
VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || printf dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || printf unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
REPO ?= $(GITHUB_REPOSITORY)
export VERSION COMMIT BUILD_DATE REPO

.PHONY: help deps web bundle build run test vet release clean

help:
	@printf '%s\n' 'make deps     Install frontend dependencies' \
	  'make web      Build the frontend' \
	  'make build    Build a self-contained binary in bin/signal-desk' \
	  'make run      Build and run, loading .env if present' \
	  'make test     Run Go tests with the race detector' \
	  'make vet      Run go vet' \
	  'make release  Build Linux/macOS amd64 and arm64 archives and checksums' \
	  'make clean    Remove generated build artifacts'

deps:
	npm --prefix web ci

web/node_modules/.package-lock.json: web/package-lock.json web/package.json
	npm --prefix web ci

web: web/node_modules/.package-lock.json
	npm --prefix web run build

bundle: web
	go run ./cmd/bundle web/dist internal/webui/dist.zip

build: bundle
	mkdir -p bin
	./scripts/build.sh bin/signal-desk

run: build
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; exec ./bin/signal-desk

test:
	go test -race ./...

vet:
	go vet ./...

release: bundle
	mkdir -p bin dist
	@set -eu; for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
		os=$${target%/*}; arch=$${target#*/}; binary="signal-desk_$${os}_$${arch}"; \
		echo "Building $$binary"; \
		GOOS="$$os" GOARCH="$$arch" ./scripts/build.sh "bin/$$binary"; \
		tar -czf "dist/signal-desk_$${VERSION}_$${os}_$${arch}.tar.gz" -C bin "$$binary" -C .. README.md .env.example; \
	done
	@cd dist && if command -v sha256sum >/dev/null 2>&1; then sha256sum signal-desk_$${VERSION}_*.tar.gz > SHA256SUMS; else shasum -a 256 signal-desk_$${VERSION}_*.tar.gz > SHA256SUMS; fi

clean:
	rm -rf bin dist internal/webui/dist.zip
