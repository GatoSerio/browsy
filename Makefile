# The newest release in CHANGELOG.md, plus the commit: 1.0.0+4944b61.
VERSION ?= $(shell sed -n 's/^\#\# \[\([0-9][0-9.]*\)\].*/\1/p' CHANGELOG.md | head -1)+$(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

.PHONY: build web server test lint dev-server dev-web docker

build: web server

web:
	cd web && npm ci && npm run build

server:
	go build -ldflags "-s -w -X main.version=$(VERSION) -X main.built=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)" -o bin/browsy ./cmd/browsy

test:
	go test ./...

lint:
	go vet ./...
	cd web && npm run lint

# Run the API on :8080 with a local disks folder; run `make dev-web` alongside for hot reload on :5173.
dev-server:
	mkdir -p data dev-disks
	BROWSY_DATA=./data BROWSY_DISKS_ROOT=./dev-disks BROWSY_REQUIRE_MOUNT=false go run ./cmd/browsy

dev-web:
	cd web && npm run dev

docker:
	docker build --build-arg VERSION=$(VERSION) -t browsy:$(subst +,-,$(VERSION)) .
