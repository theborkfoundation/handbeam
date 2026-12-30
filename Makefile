GO ?= go
HOST_GOARCH := $(shell $(GO) env GOARCH)
BUILD_FLAGS := -trimpath -ldflags "-s -w"

.PHONY: agent agent-arm64 session session-arm64 web test-agent test-session

agent:
	mkdir -p dist
	cd agent && CGO_ENABLED=0 GOOS=linux $(GO) build $(BUILD_FLAGS) -o ../dist/handbeam-agent-$(HOST_GOARCH) ./cmd/handbeam-agent

agent-arm64:
	mkdir -p dist
	cd agent && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(BUILD_FLAGS) -o ../dist/handbeam-agent-arm64 ./cmd/handbeam-agent

session:
	mkdir -p dist
	cd session && CGO_ENABLED=0 GOOS=linux $(GO) build $(BUILD_FLAGS) -o ../dist/handbeam-session-$(HOST_GOARCH) ./cmd/handbeam-session

session-arm64:
	mkdir -p dist
	cd session && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(BUILD_FLAGS) -o ../dist/handbeam-session-arm64 ./cmd/handbeam-session

test-agent:
	cd agent && $(GO) test ./...

test-session:
	cd session && $(GO) test ./...

web:
	cd web && bun install --frozen-lockfile && bun run build
