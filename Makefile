PKG     := ./...
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build run test cover bench fuzz lint fmt vet tidy clean up down k8s load spike web web-check

all: fmt vet test build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

run:
	LOG_FORMAT=text go run ./cmd/server

# The frontend dev server on http://localhost:3000. Start the API first.
web:
	cd web && npm install && npm run dev

web-check:
	cd web && npm ci && npm run check

test:
	go test -race -count=1 $(PKG)

cover:
	go test -race -coverprofile=coverage.out $(PKG)
	go tool cover -func=coverage.out | tail -n 1

bench:
	go test -run '^$$' -bench . -benchmem ./...

fuzz:
	./scripts/fuzz.sh

lint:
	golangci-lint run

fmt:
	gofmt -s -w .

vet:
	go vet $(PKG)

tidy:
	go mod tidy

clean:
	rm -rf bin coverage.out

up:
	docker compose up --build -d

down:
	docker compose down

k8s:
	@for overlay in deploy/k8s/overlays/*/ deploy/argocd/; do \
		echo "==> $$overlay"; \
		kustomize build "$$overlay" | kubeconform -strict -summary -kubernetes-version 1.31.0 -ignore-missing-schemas; \
	done

load:
	k6 run loadtest/load.js

spike:
	k6 run loadtest/spike.js
