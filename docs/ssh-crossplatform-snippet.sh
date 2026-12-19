#!/bin/sh
# Cross-platform binary detection snippet for SSH deployment
# Insert this after configuration variables in your hook script

# Detect remote OS and architecture
echo "Detecting remote platform..."
REMOTE_OS=$(ssh "$REMOTE_HOST" 'uname -s | tr "[:upper:]" "[:lower:]"')
REMOTE_ARCH=$(ssh "$REMOTE_HOST" 'uname -m')

# Normalize architecture names (uname -m varies by platform)
case "$REMOTE_ARCH" in
  x86_64) REMOTE_ARCH="amd64" ;;
  aarch64|arm64) REMOTE_ARCH="arm64" ;;
  armv7l) REMOTE_ARCH="arm" ;;
  i386|i686) REMOTE_ARCH="386" ;;
esac

# Normalize OS names
case "$REMOTE_OS" in
  darwin) REMOTE_OS="darwin" ;;
  linux) REMOTE_OS="linux" ;;
  *) echo "WARNING: Unknown remote OS: $REMOTE_OS" ;;
esac

echo "  Remote: $REMOTE_OS/$REMOTE_ARCH"

# Get local platform
LOCAL_OS=$(uname -s | tr "[:upper:]" "[:lower:]")
LOCAL_ARCH=$(uname -m)
case "$LOCAL_ARCH" in
  x86_64) LOCAL_ARCH="amd64" ;;
  aarch64|arm64) LOCAL_ARCH="arm64" ;;
  armv7l) LOCAL_ARCH="arm" ;;
  i386|i686) LOCAL_ARCH="386" ;;
esac
case "$LOCAL_OS" in
  darwin) LOCAL_OS="darwin" ;;
  linux) LOCAL_OS="linux" ;;
esac

echo "  Local:  $LOCAL_OS/$LOCAL_ARCH"

# Find the correct binary
if [ "$LOCAL_OS" = "$REMOTE_OS" ] && [ "$LOCAL_ARCH" = "$REMOTE_ARCH" ]; then
  # Same platform, use current binary
  LOCAL_BINARY="${BDRUN_EXECUTABLE}"
  echo "Using current binary (same platform)"
else
  # Different platform, find the matching binary
  echo "Cross-platform deployment: $LOCAL_OS/$LOCAL_ARCH -> $REMOTE_OS/$REMOTE_ARCH"
  BINARY_NAME="bdrun-socket-${REMOTE_OS}-${REMOTE_ARCH}"

  # Search in multiple locations
  BINARY_FOUND=""
  for search_dir in \
    "$(dirname "$BDRUN_EXECUTABLE")" \
    "$(dirname "$BDRUN_EXECUTABLE")/../bin" \
    "$(dirname "$BDRUN_EXECUTABLE")/bin" \
    "./bin" \
    "."; do

    if [ -f "$search_dir/$BINARY_NAME" ]; then
      BINARY_FOUND="$search_dir/$BINARY_NAME"
      break
    fi
  done

  if [ -z "$BINARY_FOUND" ] || [ ! -f "$BINARY_FOUND" ]; then
    echo ""
    echo "ERROR: Cannot find binary for $REMOTE_OS/$REMOTE_ARCH"
    echo "Expected: $BINARY_NAME"
    echo ""
    echo "Build it with:"
    echo "  GOOS=$REMOTE_OS GOARCH=$REMOTE_ARCH go build -o bin/$BINARY_NAME ./cmd/bdrun-socket"
    echo "Or:"
    echo "  make build-all  # Builds for all platforms"
    echo ""
    exit 1
  fi

  LOCAL_BINARY="$BINARY_FOUND"
  echo "Using: $(basename "$LOCAL_BINARY")"
fi
echo ""

# After this snippet, $LOCAL_BINARY contains the correct binary path
# Use it in your SCP command:
#   scp -O "$LOCAL_BINARY" "$REMOTE_HOST:$REMOTE_PATH"
