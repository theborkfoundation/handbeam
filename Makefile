.PHONY: agent agent-arm64 web

agent:
	mkdir -p dist
	cd agent && CGO_ENABLED=0 go build -trimpath -o ../dist/handbeam-agent ./cmd/handbeam-agent

agent-arm64:
	mkdir -p dist
	cd agent && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o ../dist/handbeam-agent-arm64 ./cmd/handbeam-agent

web:
	cd web && npm ci && npm run build
