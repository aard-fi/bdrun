.PHONY: all build build-all clean proto socket test deps

# Variables
PROTO_DIR := proto
PROTO_FILES := $(wildcard $(PROTO_DIR)/*.proto)
PROTO_GO := $(patsubst $(PROTO_DIR)/%.proto,internal/protocol/%.pb.go,$(PROTO_FILES))
GOPATH_BIN := $(shell go env GOPATH)/bin
export PATH := $(PATH):$(GOPATH_BIN)

# Build static binaries by default; required for cross-compilation.
CGO_ENABLED ?= 0
export CGO_ENABLED

# Version information
VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_TIME := $(shell date -u '+%Y-%m-%d_%H:%M:%S')
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildTime=$(BUILD_TIME)

# Build targets for different platforms
PLATFORMS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64
BINARIES := bdrun-socket

# Default target - build for current platform
all: proto socket

# Install dependencies
deps:
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go mod download

# Generate protobuf code
proto: $(PROTO_GO)

internal/protocol/%.pb.go: proto/%.proto
	protoc --go_out=. --go_opt=paths=source_relative $<
	mv proto/*.pb.go internal/protocol/ || true

# Build for current platform (native)
socket: proto
	go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket ./cmd/bdrun-socket

# Alias kept for convenience / README compatibility
build: socket

# Build for all platforms (currently only socket is implemented)
build-all: proto
	@echo "Building for all platforms..."
	@$(MAKE) build-socket-all
	@echo "Build complete! Binaries in bin/"

# Build socket binary for all platforms
build-socket-all: proto
	@echo "Building bdrun-socket for all platforms..."
	GOOS=linux GOARCH=amd64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-linux-amd64 ./cmd/bdrun-socket
	GOOS=linux GOARCH=arm64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-linux-arm64 ./cmd/bdrun-socket
	GOOS=darwin GOARCH=amd64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-darwin-amd64 ./cmd/bdrun-socket
	GOOS=darwin GOARCH=arm64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-darwin-arm64 ./cmd/bdrun-socket

# Build specific platform combinations
build-linux-amd64: proto
	GOOS=linux GOARCH=amd64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-linux-amd64 ./cmd/bdrun-socket

build-linux-arm64: proto
	GOOS=linux GOARCH=arm64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-linux-arm64 ./cmd/bdrun-socket

build-darwin-amd64: proto
	GOOS=darwin GOARCH=amd64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-darwin-amd64 ./cmd/bdrun-socket

build-darwin-arm64: proto
	GOOS=darwin GOARCH=arm64 go build -tags socket -ldflags "$(LDFLAGS)" -o bin/bdrun-socket-darwin-arm64 ./cmd/bdrun-socket

# Run tests (native platform only)
test:
	@echo "Running tests on native platform..."
	go test -v ./...

# Run tests with coverage (native platform only)
test-coverage:
	@echo "Running tests with coverage on native platform..."
	go test -v -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

# Run short tests only (skip integration tests)
test-short:
	go test -v -short ./...

# Clean build artifacts
clean:
	rm -rf bin/
	rm -f coverage.out coverage.html

# Format code
fmt:
	go fmt ./...

# Run linter
lint:
	golangci-lint run ./...

# Show build information
info:
	@echo "Build Information:"
	@echo "  Version:    $(VERSION)"
	@echo "  Commit:     $(COMMIT)"
	@echo "  Build Time: $(BUILD_TIME)"
	@echo "  Go Version: $(shell go version)"
	@echo ""
	@echo "Target Platforms:"
	@echo "  - linux/amd64 (x86_64)"
	@echo "  - linux/arm64 (aarch64)"
	@echo "  - darwin/amd64 (Intel Mac)"
	@echo "  - darwin/arm64 (Apple Silicon)"

# Show help
help:
	@echo "Available targets:"
	@echo ""
	@echo "Build Targets:"
	@echo "  all              - Build default binaries for current platform"
	@echo "  build-all        - Build all binaries for all platforms"
	@echo "  build            - Alias for socket"
	@echo "  socket           - Build bdrun-socket for current platform"
	@echo ""
	@echo "Cross-Platform Builds:"
	@echo "  build-socket-all    - Build bdrun-socket for all platforms"
	@echo "  build-linux-amd64   - Build for Linux x86_64"
	@echo "  build-linux-arm64   - Build for Linux ARM64"
	@echo "  build-darwin-amd64  - Build for macOS Intel"
	@echo "  build-darwin-arm64  - Build for macOS Apple Silicon"
	@echo ""
	@echo "Testing:"
	@echo "  test             - Run all tests (native platform only)"
	@echo "  test-coverage    - Run tests with coverage report"
	@echo "  test-short       - Run short tests (skip integration tests)"
	@echo ""
	@echo "Development:"
	@echo "  deps             - Install development dependencies"
	@echo "  proto            - Generate protobuf code"
	@echo "  fmt              - Format code"
	@echo "  lint             - Run linter"
	@echo "  clean            - Remove build artifacts"
	@echo "  info             - Show build information"
	@echo "  help             - Show this help message"
