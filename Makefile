GO ?= go

.PHONY: verify lint test test-race vet vuln build helm-lint

verify:
	bash hack/verify-layout.sh
	bash -n scripts/ci/test-guard.sh
	bash hack/check-file-size.sh
	bash hack/test-check-file-size.sh

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

lint: vet
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not installed locally; running gofmt check + go vet"; \
		test -z "$$(gofmt -l cmd internal test)"; \
	fi

vuln:
	@if command -v govulncheck >/dev/null 2>&1; then \
		govulncheck ./...; \
	else \
		$(GO) run golang.org/x/vuln/cmd/govulncheck@latest ./...; \
	fi

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w -X main.version=$$(git describe --tags --always --dirty)" -o bin/yui-memory ./cmd/yui-memory

helm-lint:
	helm lint --strict charts/yui-memory
