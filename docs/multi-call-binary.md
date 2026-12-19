# Multi-Call Binary Support

bdrun-socket supports multi-call binary mode, similar to BusyBox. When invoked under any name other than the three main binaries (`bdrun-socket`, and the reserved future names `bdrun-relay` and `bdrun-research`), it automatically executes that command remotely without parsing any arguments. Only `bdrun-socket` is implemented in this build; the other two names are reserved so they are not treated as remote commands.

## Overview

Multi-call mode allows you to create symlinks to `bdrun-socket` for transparent command proxying:

```bash
# Create symlinks
ln -s bdrun-socket podman
ln -s bdrun-socket docker
ln -s bdrun-socket ls

# Use them directly - all execution happens on the host
./podman ps
./docker images
./ls -la /
```

All arguments are passed directly to the remote command without any processing by bdrun.

## How It Works

1. **Binary Name Detection**: When executed, bdrun checks `argv[0]` (the binary name)
2. **Mode Selection**:
   - Exact name `bdrun-socket`, `bdrun-relay`, or `bdrun-research`: Normal bdrun behavior (parse subcommands)
   - Everything else (including names like `bdrun-ssh`): Multi-call mode (execute that command remotely)
3. **Config Lookup**: Searches for command-specific config in:
   - `~/.bdrun/<command>.yaml`
   - `~/.config/bdrun/<command>.yaml` (or `$XDG_CONFIG_HOME/bdrun/<command>.yaml`)
   - `/etc/bdrun/<command>.yaml`
4. **Fallback**: If no command-specific config exists, uses default client config
5. **Execution**: Connects to daemon and executes the command with all arguments

## Setup

### Basic Setup

```bash
# 1. Build/install bdrun-socket
go build -tags socket -o ~/bin/bdrun-socket ./cmd/bdrun-socket

# 2. Start the daemon
bdrun-socket daemon --config daemon.yaml

# 3. Create symlinks for commands you want to proxy
cd ~/bin
ln -s bdrun-socket podman
ln -s bdrun-socket docker
ln -s bdrun-socket kubectl

# 4. Use them!
podman ps
docker images
kubectl get pods
```

### Container Setup

For use inside containers to execute commands on the host:

```bash
# In your Dockerfile:
FROM alpine:latest

# Copy bdrun-socket binary
COPY bdrun-socket /usr/local/bin/

# Create symlinks for commands
RUN cd /usr/local/bin && \
    ln -s bdrun-socket podman && \
    ln -s bdrun-socket docker && \
    ln -s bdrun-socket ls

# Set socket path
ENV BDRUN_SOCKET=/var/run/bdrun.sock

# Now 'podman ps' inside the container executes on the host
```

## Command-Specific Configuration

You can create different configs for different commands:

### Example: `~/.config/bdrun/podman.yaml`

```yaml
transport:
  type: socket
  address: ~/.bdrun/podman.sock  # Dedicated socket for podman

logging:
  level: warn
  output: stderr
```

### Example: `~/.config/bdrun/docker.yaml`

```yaml
transport:
  type: socket
  address: ~/.bdrun/docker.sock  # Different socket for docker

logging:
  level: error
  output: stderr
```

### Example: `~/.config/bdrun/kubectl.yaml`

```yaml
transport:
  type: socket
  address: ~/.bdrun/k8s.sock  # Different socket for k8s tools

logging:
  level: info
  output: /var/log/kubectl.log
```

## Use Cases

### 1. Rootless Podman from Container

```bash
# On host: Start daemon that can run podman
bdrun-socket daemon --config daemon-podman.yaml

# In container: Create symlink
ln -s /usr/local/bin/bdrun-socket /usr/local/bin/podman

# In container: Use podman as normal
podman ps
podman run -it alpine sh
```

### 2. Development vs Production

```bash
# Different symlinks for different environments
ln -s bdrun-socket podman-dev   # Uses ~/.config/bdrun/podman-dev.yaml
ln -s bdrun-socket podman-prod  # Uses ~/.config/bdrun/podman-prod.yaml

# Connect to different daemons
./podman-dev ps       # Development containers
./podman-prod ps      # Production containers
```

### 3. Multi-Host Setup

```bash
# Different configs connect to different hosts (when relay is available)
ln -s bdrun-socket podman-host1
ln -s bdrun-socket podman-host2

# Each connects to a different daemon/host
./podman-host1 ps
./podman-host2 ps
```

### 4. Tool Wrapper

```bash
# Create wrappers for multiple tools
for cmd in podman docker kubectl helm terraform; do
    ln -s bdrun-socket $cmd
done

# All tools now execute remotely
podman ps
docker images
kubectl get pods
helm list
terraform plan
```

## Environment Variables

Multi-call mode respects the same environment variables as normal client mode:

- `BDRUN_SOCKET`: Override socket path
- `BDRUN_CONFIG`: Override default client config path (legacy alias: `BDRUN_CLIENT_CONFIG`)

These take precedence over command-specific configs.

```bash
# Use different socket for this execution
BDRUN_SOCKET=/tmp/other.sock ./podman ps

# Use specific config
BDRUN_CONFIG=~/prod.yaml ./kubectl get pods
```

## Config Search Order

When invoked as a multi-call binary (e.g., `./podman`), bdrun searches for config in this order:

1. **Explicit environment override**:
   - `$BDRUN_CONFIG` (legacy: `$BDRUN_CLIENT_CONFIG`)
   - If set, it takes precedence over command-specific configs

2. **Command-specific config**:
   - `~/.bdrun/podman.yaml`
   - `$XDG_CONFIG_HOME/bdrun/podman.yaml` (or `~/.config/bdrun/podman.yaml`)
   - `/etc/bdrun/podman.yaml`

3. **Default client config** (if no command-specific config was found):
   - attached config (if present)
   - `./client.yaml`
   - `~/.bdrun/client.yaml`
   - `$XDG_CONFIG_HOME/bdrun/client.yaml`
   - `/etc/bdrun/client.yaml`

4. **Built-in embedded defaults** (if no config found):
   - Socket: `~/.bdrun/bdrun.sock`
   - Transport: Unix socket

`BDRUN_SOCKET` overrides the socket address regardless of which config is used.

## Advantages

1. **Transparent**: Commands work exactly as if they were local
2. **No wrapper scripts**: Direct symlinks, no bash wrappers needed
3. **Per-command config**: Different settings for different commands
4. **Clean integration**: Works with shell completion, IDE integrations, etc.
5. **Low overhead**: Direct binary execution, no script parsing

## Security Notes

- The daemon still enforces all security policies (command validation, argument checking)
- Command-specific configs don't bypass daemon restrictions
- Socket permissions still apply
- All the same security considerations as normal client mode apply

## Troubleshooting

### Symlink not recognized

```bash
# Check the symlink
ls -l ./podman
# Should point to bdrun-socket

# Check the binary name
./podman 2>&1 | grep -i "multi-call"
# Should attempt to connect to daemon
```

### Config not found

```bash
# Check which config would be used
strace -e openat ./podman 2>&1 | grep "\.yaml"

# Or create a debug wrapper
#!/bin/bash
echo "Looking for config: ~/.config/bdrun/$(basename $0).yaml"
exec bdrun-socket "$@"
```

### Wrong command executed

```bash
# Verify the symlink name
readlink -f ./podman

# The command executed is always the basename of argv[0]
# So if symlinked as 'podman', it executes 'podman' on the remote
```

## Future Enhancements

When Phase 3 (Relay) and Phase 4 (Advanced Transports) are implemented:

- Multi-call binaries could connect to remote hosts via relay
- Different symlinks could target different hosts/daemons
- Network-based transparent command execution
- Load balancing across multiple daemons

## Examples

See `configs/command-specific-example.yaml` for a complete command-specific config example.

For a working end-to-end demo, follow the Basic Setup above and invoke the symlink; the Go test suite (`go test ./...`) covers the client/daemon protocol and multi-client behavior, and `TestIsMainBinaryName` covers the main-binary name dispatch.
