# Building BDRun

## Overview

BDRun supports cross-compilation for multiple platforms and architectures. The build system automatically names binaries with their target platform and architecture.

## Supported Platforms

| OS     | Architecture | Binary Name                    | Target Use Case          |
|--------|--------------|--------------------------------|--------------------------|
| Linux  | AMD64        | `bdrun-socket-linux-amd64`     | Linux x86_64 servers     |
| Linux  | ARM64        | `bdrun-socket-linux-arm64`     | Linux ARM64 (aarch64)    |
| macOS  | AMD64        | `bdrun-socket-darwin-amd64`    | Intel Macs               |
| macOS  | ARM64        | `bdrun-socket-darwin-arm64`    | Apple Silicon (M1/M2/M3) |

## Quick Reference

### Native Build (Current Platform)

```bash
make socket
# Builds: bin/bdrun-socket (no architecture suffix)
```

### Cross-Platform Build (All Platforms)

```bash
make build-all
# Builds all 4 platform variants
```

### Individual Platform Builds

```bash
# Linux
make build-linux-amd64
make build-linux-arm64

# macOS
make build-darwin-amd64
make build-darwin-arm64
```

## Build Configuration

### Version Information

Version, commit, and build time are embedded during compilation using `-ldflags`:

```bash
# Set version at build time
VERSION=1.0.0 make build-all

# With git commit
make build-all  # Auto-detects git commit hash
```

### Build Variables

The Makefile supports these variables:

- `VERSION` - Software version (default: `dev`)
- `COMMIT` - Git commit hash (auto-detected)
- `BUILD_TIME` - Build timestamp (auto-generated)

Example:
```bash
VERSION=1.0.0 COMMIT=$(git rev-parse HEAD) make build-all
```

## Testing

### Test Execution

**Tests always run on the native platform only** - no cross-compilation for tests.

```bash
# Run all tests
make test

# Run quick tests (skip integration tests)
make test-short

# Run with coverage
make test-coverage
```

### Test Platform

Tests execute using your native platform's Go runtime:
- macOS ARM64 → Tests run on darwin/arm64
- Linux AMD64 → Tests run on linux/amd64
- etc.

## Binary Verification

### Check Binary Format

```bash
file bin/bdrun-socket-*

# Example output:
# bin/bdrun-socket-darwin-amd64: Mach-O 64-bit executable x86_64
# bin/bdrun-socket-darwin-arm64: Mach-O 64-bit executable arm64
# bin/bdrun-socket-linux-amd64:  ELF 64-bit LSB executable, x86-64
# bin/bdrun-socket-linux-arm64:  ELF 64-bit LSB executable, ARM aarch64
```

### Check Binary Version

```bash
./bin/bdrun-socket-darwin-arm64 version

# Output:
# bdrun-socket
#   Version:    dev
#   Commit:     unknown
#   Built:      2026-02-14_14:06:55
#   Go Version: go1.25.2
#   Platform:   darwin/arm64
```

## Static Compilation

Go binaries are statically compiled by default, making them portable:

- **No external dependencies** required
- Can run on minimal container images (scratch, distroless)
- CGo is disabled for all builds (`CGO_ENABLED=0`)
- Suitable for deployment in restricted environments

## Binary Sizes

Approximate sizes (unstripped debug builds):

- Linux AMD64: ~10 MB
- Linux ARM64: ~9.3 MB
- macOS AMD64: ~10 MB
- macOS ARM64: ~9.6 MB

### Size Optimization

For production, strip debug symbols:

```bash
LDFLAGS="-s -w" make build-all
```

This reduces binary size by ~30-40%.

## CI/CD Integration

### GitHub Actions Example

```yaml
name: Build
on: [push]

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v3
      - uses: actions/setup-go@v4
        with:
          go-version: '1.25'

      - name: Install dependencies
        run: make deps

      - name: Run tests
        run: make test

      - name: Build all platforms
        run: VERSION=${{ github.ref_name }} make build-all

      - name: Upload artifacts
        uses: actions/upload-artifact@v3
        with:
          name: binaries
          path: bin/*
```

## Troubleshooting

### Protocol Buffer Generation

If you see protobuf errors:

```bash
make deps  # Install protoc-gen-go
make proto # Regenerate protobuf code
```

### Cross-Compilation Errors

If cross-compilation fails:

1. Ensure Go 1.25.2+ is installed (see `go.mod`)
2. Check `GOOS` and `GOARCH` are valid
3. Verify no CGo dependencies (the Makefile sets `CGO_ENABLED=0`)

### Test Failures

If tests fail:

```bash
# Run verbose tests
go test -v ./...

# Run specific test
go test -v ./internal/daemon -run TestCommandValidator

# Skip integration tests
make test-short
```

## Development Workflow

### Typical workflow:

```bash
# 1. Make code changes
vim internal/daemon/daemon.go

# 2. Run tests (native)
make test

# 3. Build for current platform
make socket

# 4. Test locally
./bin/bdrun-socket version

# 5. Build for all platforms (before release)
VERSION=1.0.0 make build-all

# 6. Verify all binaries
ls -lh bin/
file bin/*
```

## Release Process

1. **Tag version**: `git tag v1.0.0`
2. **Build**: `VERSION=1.0.0 make build-all`
3. **Verify**: Check all 4 binaries
4. **Package**: Create release archive
5. **Publish**: Upload to GitHub Releases

### Automated Releases

Consider using [GoReleaser](https://goreleaser.com/) for automated multi-platform builds and GitHub Releases integration.

## Build Matrix Summary

| Make Target          | Binaries Built | Test Execution   |
|---------------------|----------------|------------------|
| `make build`        | 1 (native)     | Not run          |
| `make socket`       | 1 (native)     | Not run          |
| `make build-all`    | 4 (all)        | Not run          |
| `make test`         | 0              | Native only      |
| `make test-short`   | 0              | Native only      |

Tests and binaries are separate - build binaries, run tests natively.
