BINARY  := wpfleet-exporter
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test lint run fixture clean

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/$(BINARY)

test:
	go test -race -cover ./...

# Requires promtool: part of the prometheus tarball, or `brew install prometheus`
lint:
	go vet ./...
	curl -s localhost:9684/metrics | promtool check metrics

run: fixture
	go run ./cmd/$(BINARY) -wp.base ./testdata/fleet -wp.refresh-interval 30s

fixture:
	@./scripts/make-fixture.sh

clean:
	rm -rf bin testdata/fleet
