# Static, stripped build. Override PREFIX to install somewhere else:
#   make install PREFIX=/usr/local/bin
PREFIX ?= $(HOME)/.agents/mcp/freedcamp
BIN := freedcamp-mcp
GOFLAGS_BUILD := -trimpath -ldflags "-s -w"

.PHONY: build install test

build:
	CGO_ENABLED=0 go build $(GOFLAGS_BUILD) -o $(BIN) ./cmd/freedcamp-mcp

# Build next to the target, then rename, so a running server isn't hit by
# "text file busy".
install:
	mkdir -p $(PREFIX)
	CGO_ENABLED=0 go build $(GOFLAGS_BUILD) -o $(PREFIX)/$(BIN).new ./cmd/freedcamp-mcp
	mv $(PREFIX)/$(BIN).new $(PREFIX)/$(BIN)

test:
	go test -race ./...
