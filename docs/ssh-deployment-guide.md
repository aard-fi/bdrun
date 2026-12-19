# SSH Remote Deployment Guide

This guide explains how to use bdrun-socket to execute commands on remote hosts via SSH, automatically deploying and managing the daemon remotely.

## Overview

bdrun-socket can automatically:
1. Detect remote OS and architecture (macOS ↔ Linux, arm64 ↔ amd64)
2. Select the correct binary for the remote platform
3. Copy the binary to the remote host via SCP
4. Start the daemon on the remote host
5. Forward the remote Unix socket back to your local machine
6. Execute commands transparently as if running locally

This happens automatically when you run a command - no manual setup required!

## Cross-Platform Support

The SSH deployment automatically handles platform mismatches:

| Your Machine | Remote Server | Result |
|--------------|---------------|--------|
| macOS M1 | Linux x86_64 | ✅ Uses `bdrun-socket-linux-amd64` |
| macOS Intel | Linux ARM | ✅ Uses `bdrun-socket-linux-arm64` |
| Linux x86_64 | macOS M1 | ✅ Uses `bdrun-socket-darwin-arm64` |
| Linux ARM | Linux ARM | ✅ Uses current binary (same platform) |

**Requirement:** Run `make build-all` first to build binaries for all platforms.

This happens automatically when you run a command - no manual setup required!

## Example Configurations

We provide five different approaches, each optimized for different scenarios:

### 0. Cross-Platform Deployment (Recommended for Mixed Environments)
**File:** `configs/client-ssh-crossplatform.yaml`

**Best for:**
- Deploying from macOS to Linux servers
- Deploying from x86_64 to ARM servers (or vice versa)
- Environments with mixed architectures
- Development on local machine, deployment to different server types

**How it works:**
```
1. Detects remote OS (darwin/linux) and arch (amd64/arm64)
2. Compares with local platform
3. If different, finds the matching pre-built binary
4. Uses correct binary for deployment
```

**Pros:**
- Works across any platform combination
- Automatic platform detection
- No manual binary selection needed
- Single config for all scenarios

**Cons:**
- Requires pre-built binaries (`make build-all`)
- Slightly more complex setup

**Usage:**
```bash
# Build for all platforms first
make build-all

# Deploy from any platform to any platform
bdrun-socket --config client-ssh-crossplatform.yaml ls -la
```

---

## Example Configurations (Single-Platform)

We also provide four single-platform approaches:

### 1. Native SSH Socket Forwarding (Recommended for Modern Systems)
**File:** `configs/client-ssh-forward-example.yaml`

**Best for:**
- OpenSSH 6.7+ (most modern Linux/macOS systems)
- Production deployments
- Maximum security (Unix sockets end-to-end)

**How it works:**
```
[Local Client] -> [Local Unix Socket]
                       |
                  [SSH Tunnel with -L socket forwarding]
                       |
                  [Remote Unix Socket] -> [Remote Daemon]
```

**Pros:**
- Simplest architecture (one SSH connection)
- Native SSH socket forwarding (no extra tools)
- Unix sockets on both ends (best security)
- Lowest overhead

**Cons:**
- Requires OpenSSH 6.7+
- Some SSH servers may disable socket forwarding

**Usage:**
```yaml
# Edit config:
REMOTE_HOST="user@server.example.com"

# Run command:
bdrun-socket --config client-ssh-forward-example.yaml podman ps
```

---

### 2. Socat-Based Forwarding (Maximum Compatibility)
**File:** `configs/client-ssh-socat-example.yaml`

**Best for:**
- Older SSH versions
- Systems where SSH socket forwarding is disabled
- Complex networking scenarios requiring intermediate processing

**How it works:**
```
[Local Client] -> [Local Unix Socket] -> [Local socat]
                                              |
                                         [Local TCP Port]
                                              |
                                         [SSH Tunnel]
                                              |
                                      [Remote TCP Port]
                                              |
                                       [Remote socat] -> [Remote Unix Socket] -> [Remote Daemon]
```

**Pros:**
- Works with any SSH version
- Very flexible (can add encryption, logging, rate limiting)
- Portable across all systems
- Easy to debug (can inspect at each hop)

**Cons:**
- Requires socat on both local and remote
- More complex setup (5 processes instead of 2)
- Higher overhead

**Usage:**
```bash
# Ensure socat is installed locally and remotely:
which socat
ssh user@server "which socat"

# Run command:
bdrun-socket --config client-ssh-socat-example.yaml ls -la
```

---

### 3. TCP Daemon with SSH Tunnel (Simplest Setup)
**File:** `configs/client-ssh-tcp-example.yaml`

**Best for:**
- Quick setup
- Testing and development
- Remote hosts where you control all access

**How it works:**
```
[Local Client] -> [Local Unix Socket] -> [Local socat]
                                              |
                                         [Local TCP Port]
                                              |
                                         [SSH Tunnel]
                                              |
                                   [Remote Daemon on TCP]
```

**Pros:**
- Only needs socat locally (not on remote)
- Works with any SSH version
- Easiest to troubleshoot
- Remote daemon uses standard TCP (can test with nc/telnet)

**Cons:**
- Remote daemon listens on TCP instead of Unix socket
  (mitigated by binding to localhost only)
- Slightly less secure than Unix socket on remote

**Usage:**
```bash
# Only need socat locally:
which socat

# Run command:
bdrun-socket --config client-ssh-tcp-example.yaml hostname
```

**Recommended** for most users - best balance of simplicity and functionality!

---

### 4. Ephemeral Deployment (Auto-Cleanup)
**File:** `configs/client-ssh-ephemeral-example.yaml`

**Best for:**
- CI/CD pipelines
- Testing environments
- Security-sensitive scenarios
- One-off tasks

**How it works:**
- Same as TCP approach, but with `cleanup_on_exit: true`
- Automatically kills remote daemon when client exits
- Cleans up all remote files and processes

**Pros:**
- No lingering processes on remote
- Each session fully isolated
- Automatic cleanup (no manual maintenance)
- Reduced attack surface
- Perfect for CI/CD

**Cons:**
- Can't share daemon between multiple clients
- Overhead of deployment for each session

**Usage:**
```bash
# Set remote host via env var:
export BDRUN_REMOTE_HOST=build-server.example.com

# Run commands - auto-deploys and auto-cleans:
bdrun-socket --config client-ssh-ephemeral-example.yaml make build
bdrun-socket --config client-ssh-ephemeral-example.yaml make test

# Everything cleaned up automatically when done!
```

---

## Comparison Table

| Feature | Native SSH | Socat | TCP Daemon | Ephemeral |
|---------|-----------|-------|------------|-----------|
| OpenSSH version | 6.7+ | Any | Any | Any |
| Local dependencies | None | socat | socat | socat |
| Remote dependencies | None | socat | None | None |
| Security (remote) | Unix socket | Unix socket | TCP (localhost) | TCP (localhost) |
| Complexity | Low | High | Medium | Medium |
| Performance | Best | Good | Good | Good |
| Auto-cleanup | Optional | Optional | Optional | Yes |
| Shared daemon | Yes | Yes | Yes | No |
| Best for | Production | Old systems | Development | CI/CD |

---

## Adding Cross-Platform Support to Existing Configs

To add automatic platform detection to any existing SSH config:

**1. Add the detection snippet after your configuration variables:**

```bash
# Your existing config variables
REMOTE_HOST="user@remote.example.com"
REMOTE_PATH=".local/bin/bdrun-socket"
LOCAL_BINARY="${BDRUN_EXECUTABLE}"  # Remove or modify this line

# INSERT THIS SNIPPET:
# --- Cross-Platform Detection ---
REMOTE_OS=$(ssh "$REMOTE_HOST" 'uname -s | tr "[:upper:]" "[:lower:]"')
REMOTE_ARCH=$(ssh "$REMOTE_HOST" 'uname -m')
case "$REMOTE_ARCH" in
  x86_64) REMOTE_ARCH="amd64" ;;
  aarch64|arm64) REMOTE_ARCH="arm64" ;;
esac
case "$REMOTE_OS" in
  darwin) REMOTE_OS="darwin" ;;
  linux) REMOTE_OS="linux" ;;
esac

LOCAL_OS=$(uname -s | tr "[:upper:]" "[:lower:]")
LOCAL_ARCH=$(uname -m)
case "$LOCAL_ARCH" in
  x86_64) LOCAL_ARCH="amd64" ;;
  aarch64|arm64) LOCAL_ARCH="arm64" ;;
esac

if [ "$LOCAL_OS" = "$REMOTE_OS" ] && [ "$LOCAL_ARCH" = "$REMOTE_ARCH" ]; then
  LOCAL_BINARY="${BDRUN_EXECUTABLE}"
else
  BINARY_NAME="bdrun-socket-${REMOTE_OS}-${REMOTE_ARCH}"
  for dir in "$(dirname "$BDRUN_EXECUTABLE")/../bin" "./bin" "."; do
    [ -f "$dir/$BINARY_NAME" ] && LOCAL_BINARY="$dir/$BINARY_NAME" && break
  done
  [ -z "$LOCAL_BINARY" ] && echo "ERROR: Need $BINARY_NAME" && exit 1
fi
# --- End Detection ---

# Continue with your deployment...
```

**2. Or use the prepared snippet:**

```bash
# In your hook script:
. docs/ssh-crossplatform-snippet.sh

# Then use $LOCAL_BINARY as normal
```

**3. Build all platform binaries:**

```bash
make build-all
# Creates bin/bdrun-socket-{linux,darwin}-{amd64,arm64}
```

---

## Common Customizations

### Change Remote Host
All configs use `REMOTE_HOST` variable:
```bash
# In the bash script section, change:
REMOTE_HOST="user@remote.example.com"

# Or set via environment:
REMOTE_HOST="admin@10.0.0.5"  # In the script
```

### Use SSH Key
Add SSH options to all `ssh` and `scp` commands:
```bash
ssh -i ~/.ssh/my-key "$REMOTE_HOST" ...
scp -i ~/.ssh/my-key ...
```

### Custom SSH Port
```bash
ssh -p 2222 "$REMOTE_HOST" ...
scp -P 2222 ...  # Note: -P for scp, -p for ssh
```

### Change Permissions on Remote
Modify the daemon config's `execution.allowed_commands` section:
```yaml
execution:
  allowed_commands:
    - command: "podman"
      regex: false
      allowed_args: ["ps", "images", "run"]  # Only allow specific args
      allow_pty: true

    - command: "ls"
      regex: false
      allowed_args: [".*"]  # Allow all args
      allow_pty: false
```

### Add Authentication
Token authentication is not implemented in this build; the `security.auth` fields are reserved for future work and configurations with `type` other than `none` are rejected. For production, rely on SSH key authentication plus a localhost-only tunnel and socket permissions (or terminate TLS in a separate proxy such as `socat` with SSL).

---

## Troubleshooting

### Check if Remote Daemon is Running
```bash
ssh user@remote "ps aux | grep bdrun-socket"
```

### View Remote Daemon Logs
```bash
ssh user@remote "cat /tmp/bdrun-daemon.log"
```

### Test Remote Socket
```bash
ssh user@remote "test -S /tmp/bdrun-daemon.sock && echo exists"
```

### Test TCP Connection
```bash
ssh user@remote "nc -z localhost 19876 && echo listening"
```

### Check Local Tunnel
```bash
# For socat:
ps aux | grep socat

# For SSH tunnel:
ps aux | grep "ssh.*-L"
```

### Manual Cleanup
```bash
# Local:
bdrun-socket cleanup

# Remote:
ssh user@remote "pkill -f 'bdrun-socket daemon'"
ssh user@remote "rm -f /tmp/bdrun-*"
```

### Debug SSH Connection
Add verbose flags:
```bash
ssh -v -v -v ...  # Very verbose
```

### Test Without bdrun-socket
```bash
# Test SSH:
ssh user@remote echo "connected"

# Test SCP:
echo "test" > /tmp/test
scp /tmp/test user@remote:/tmp/

# Test port forwarding:
ssh -L 9999:localhost:9999 user@remote
```

---

## Advanced Usage

### Multi-Host Setup
Create separate configs for each host:
```bash
configs/
  client-ssh-production.yaml     # REMOTE_HOST=prod.example.com
  client-ssh-staging.yaml        # REMOTE_HOST=staging.example.com
  client-ssh-development.yaml    # REMOTE_HOST=dev.example.com
```

### Use with Multi-Call Binary
Combine with symlinks for seamless remote execution:
```bash
# Create symlinks:
ln -s bdrun-socket podman
ln -s bdrun-socket ls

# Configure default client config to use SSH deployment:
cp configs/client-ssh-tcp-example.yaml ~/.bdrun/client.yaml

# Now these "just work" remotely:
./podman ps              # Executes on remote host
./ls -la /tmp            # Lists remote /tmp
```

### CI/CD Pipeline Example
```yaml
# .gitlab-ci.yml or similar
build:
  script:
    - export BDRUN_REMOTE_HOST=build-server.internal
    - ./bdrun-socket --config client-ssh-ephemeral-example.yaml make build
    - ./bdrun-socket --config client-ssh-ephemeral-example.yaml make test
  # Automatic cleanup when job finishes
```

### Bastion/Jump Host
Add ProxyJump to SSH commands:
```bash
ssh -J bastion.example.com user@internal-host ...
scp -J bastion.example.com ...
```

Or configure in `~/.ssh/config`:
```
Host internal-host
    ProxyJump bastion.example.com
    User myuser
```

Then just use:
```bash
REMOTE_HOST="internal-host"  # Uses jump host automatically
```

---

## Security Considerations

### 1. SSH Key Management
- Use dedicated keys for bdrun-socket
- Consider using ssh-agent for key management
- Use `ssh-add -t 1h` for time-limited key access

### 2. Remote Daemon Security
- Always bind to localhost only (not 0.0.0.0)
- Use restrictive `allowed_commands` rules
- Consider adding authentication tokens
- Use ephemeral mode for untrusted environments

### 3. Network Security
- SSH tunnels are encrypted end-to-end
- Local and remote TCP ports only bind to localhost
- No external exposure by default

### 4. File Permissions
- Remote daemon requires secure socket permissions (0600)
- Remote binary should not be world-writable
- Consider using restricted remote user accounts

### 5. Audit Logging
- Remote daemon logs to `/tmp/bdrun-daemon.log`
- Consider centralized log collection
- Monitor for unusual command patterns

---

## Performance Tips

### 1. Persistent Deployments
For repeated use, use persistent mode (`cleanup_on_exit: false`):
- First client: ~2-3 seconds (deployment time)
- Subsequent clients: ~100ms (connection time only)

### 2. Connection Multiplexing
Add to `~/.ssh/config`:
```
Host *
    ControlMaster auto
    ControlPath ~/.ssh/control-%r@%h:%p
    ControlPersist 10m
```

This reuses SSH connections, making deployment much faster.

### 3. Compression
For slow networks, enable SSH compression:
```bash
ssh -C ...
```

### 4. Keep-Alive
Prevent tunnel timeouts:
```bash
ssh -o ServerAliveInterval=60 ...
```

---

## Requirements Summary

### All Approaches
- SSH key-based authentication (no password prompts)
- Remote host must allow SSH connections
- Bash available on remote host

### Native SSH (client-ssh-forward-example.yaml)
- OpenSSH 6.7+ on client
- OpenSSH 6.7+ on server
- Server must allow socket forwarding

### Socat (client-ssh-socat-example.yaml)
- socat installed on both client and server
- Any SSH version

### TCP Daemon (client-ssh-tcp-example.yaml)
- socat installed on client only
- Any SSH version
- **Recommended for most users**

### Ephemeral (client-ssh-ephemeral-example.yaml)
- Same as TCP Daemon
- Unique session IDs (uses `$$`)
