# offboarding-mcp Makefile

.DEFAULT_GOAL := help
BINARY := offboarding-mcp

## help: Show this help message
.PHONY: help
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## //'

## build: Build MCP server to bin/
.PHONY: build
build:
	go build -o bin/$(BINARY) ./cmd/$(BINARY)

## serve: Run MCP server (for testing)
.PHONY: serve
serve: build
	./bin/$(BINARY)

## test: Run all tests
.PHONY: test
test:
	go test -v ./...

## coverage: Generate coverage report
.PHONY: coverage
coverage:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

## tools: Install development tools (golangci-lint)
.PHONY: tools
tools:
	@echo "Installing golangci-lint..."
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.64.5

## lint: Run linter
.PHONY: lint
lint:
	@which golangci-lint > /dev/null || (echo "golangci-lint not found. Run 'make tools' first." && exit 1)
	golangci-lint run ./...

## fmt: Format code
.PHONY: fmt
fmt:
	go fmt ./...

## clean: Remove build artifacts
.PHONY: clean
clean:
	rm -rf bin/ tmp/ coverage.out coverage.html
