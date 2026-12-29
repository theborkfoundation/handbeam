GO ?= go
HOST_GOARCH := $(shell $(GO) env GOARCH)
BUILD_FLAGS := -trimpath -ldflags "-s -w"

.PHONY: agent agent-arm64 web

agent:
	mkdir -p dist
	cd agent && CGO_ENABLED=0 GOOS=linux $(GO) build $(BUILD_FLAGS) -o ../dist/handbeam-agent-$(HOST_GOARCH) ./cmd/handbeam-agent

agent-arm64:
	mkdir -p dist
	cd agent && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(BUILD_FLAGS) -o ../dist/handbeam-agent-arm64 ./cmd/handbeam-agent

web:
	cd web && bun install --frozen-lockfile && bun run build
