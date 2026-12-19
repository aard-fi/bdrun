# Configuration File Locations

This document describes where bdrun searches for configuration files before falling back to built-in defaults.

## Daemon Mode (`bdrun-socket daemon`)

Search order (first match wins):

1. **`-c/--config` flag** - Explicit path specified on command line
2. **Attached config** - Config embedded in the binary with `attach-config`
3. **`./daemon.yaml`** - Current working directory
4. **`~/.bdrun/daemon.yaml`** - User's home directory (simple layout)
5. **`~/.config/bdrun/daemon.yaml`** - XDG config home (or `$XDG_CONFIG_HOME/bdrun/daemon.yaml`)
6. **`/etc/bdrun/daemon.yaml`** - System-wide configuration
7. **Built-in embedded config** - Fallback if no file found

### Example

```bash
# Uses explicit config
bdrun-socket daemon -c /path/to/my-daemon.yaml

# Searches default locations
bdrun-socket daemon
# Will check in order:
#   ./daemon.yaml
#   ~/.bdrun/daemon.yaml
#   ~/.config/bdrun/daemon.yaml
#   /etc/bdrun/daemon.yaml
#   (embedded config)
```

## Client Mode (`bdrun-socket <command>`)

Search order (first match wins):

1. **`$BDRUN_CONFIG`** (legacy: **`$BDRUN_CLIENT_CONFIG`**) - Environment variable with explicit path. If it is set but cannot be loaded, the client fails instead of silently falling back.
2. **Attached config** - Config embedded in the binary with `attach-config`
3. **`./client.yaml`** - Current working directory
4. **`~/.bdrun/client.yaml`** - User's home directory (simple layout)
5. **`~/.config/bdrun/client.yaml`** - XDG config home (or `$XDG_CONFIG_HOME/bdrun/client.yaml`)
6. **`/etc/bdrun/client.yaml`** - System-wide configuration
7. **Built-in embedded config** - Minimal defaults

Default values when no config found:
- Socket: `~/.bdrun/bdrun.sock`
- Transport: Unix socket

### Example

```bash
# Uses explicit config via environment
export BDRUN_CONFIG=~/my-client.yaml
bdrun-socket podman ps

# Searches default locations
bdrun-socket podman ps
# Will check in order:
#   attached config (if present)
#   ./client.yaml
#   ~/.bdrun/client.yaml
#   ~/.config/bdrun/client.yaml
#   /etc/bdrun/client.yaml
#   (built-in embedded config)
```

## Multi-Call Mode (symlinked, e.g., `./podman`)

When invoked via symlink, normal mode is used only for the exact names `bdrun-socket`, `bdrun-relay`, and `bdrun-research`. Everything else searches for **command-specific config** first:

### Command-Specific Config

For command `podman`, searches (first match wins):

1. **`~/.bdrun/podman.yaml`** - User's home directory
2. **`~/.config/bdrun/podman.yaml`** - XDG config home
3. **`/etc/bdrun/podman.yaml`** - System-wide

If no command-specific config found, falls back to the **client config search** (above); the same priority applies (command-specific file, then attached config, then default client locations, then embedded config).

### Example

```bash
# Create symlink
ln -s bdrun-socket podman

# Searches for podman-specific config, then falls back to client config
./podman ps
# Will check in order:
#   ~/.bdrun/podman.yaml
#   ~/.config/bdrun/podman.yaml
#   /etc/bdrun/podman.yaml
#   (then client config search)
#   ./client.yaml
#   ~/.bdrun/client.yaml
#   ~/.config/bdrun/client.yaml
#   /etc/bdrun/client.yaml
#   (built-in defaults)
```

## Relay Mode (`bdrun-relay` - future, not implemented)

The relay binary/config loader are reserved for future work. When it exists, search order will be (first match wins):

1. **`-c/--config` flag** - Explicit path specified on command line
2. **`./relay.yaml`** - Current working directory
3. **`~/.bdrun/relay.yaml`** - User's home directory (simple layout)
4. **`~/.config/bdrun/relay.yaml`** - XDG config home (or `$XDG_CONFIG_HOME/bdrun/relay.yaml`)
5. **`/etc/bdrun/relay.yaml`** - System-wide configuration
6. **Built-in embedded config** - Fallback if no file found

## Environment Variable Overrides

These environment variables override config file settings:

- **`BDRUN_SOCKET`** - Overrides socket path in ANY mode (daemon, client, multi-call)
- **`BDRUN_CONFIG`** - Overrides client config file path (legacy: **`BDRUN_CLIENT_CONFIG`**)
- **`XDG_CONFIG_HOME`** - Changes base directory for XDG-compliant configs (default: `~/.config`)

### Example

```bash
# Override socket path without changing config
export BDRUN_SOCKET=/tmp/my-custom.sock

# Start daemon (will listen on /tmp/my-custom.sock)
bdrun-socket daemon

# Run client (will connect to /tmp/my-custom.sock)
bdrun-socket podman ps
```

## Directory Layouts

### Simple Layout (Non-XDG)

```
~/
  .bdrun/
    daemon.yaml       # Daemon config
    client.yaml       # Client config
    podman.yaml       # Command-specific: podman
    docker.yaml       # Command-specific: docker
    bdrun.sock        # Default socket location
```

### XDG Layout (Standard)

```
~/.config/
  bdrun/
    daemon.yaml       # Daemon config
    client.yaml       # Client config
    podman.yaml       # Command-specific: podman
    docker.yaml       # Command-specific: docker

~/.bdrun/
  bdrun.sock          # Default socket location (data, not config)
```

### System-Wide

```
/etc/
  bdrun/
    daemon.yaml       # System daemon config
    client.yaml       # System client config
    podman.yaml       # System command-specific
```

## Recommendations

### For Regular Users

Use XDG-compliant locations:
- **Daemon**: `~/.config/bdrun/daemon.yaml`
- **Client**: `~/.config/bdrun/client.yaml`
- **Command-specific**: `~/.config/bdrun/<command>.yaml`
- **Socket**: `~/.bdrun/bdrun.sock` (or `$XDG_RUNTIME_DIR/bdrun/bdrun.sock`)

### For System Administrators

Use system-wide locations:
- **Daemon**: `/etc/bdrun/daemon.yaml`
- **Client**: `/etc/bdrun/client.yaml` (defaults for all users)
- **Socket**: `/var/run/bdrun.sock` (requires root or proper permissions)

### For Developers/Testing

Use current directory:
- **Daemon**: `./daemon.yaml`
- **Client**: `./client.yaml`
- **Socket**: `/tmp/bdrun-dev.sock`

## Checking Which Config Was Loaded

### Daemon

The daemon logs which config it's using:

```bash
bdrun-socket daemon
# Output will show:
# Starting bdrun daemon (version ...)
# Listening on: /path/to/socket
```

Use verbose logging or check with strace:

```bash
strace -e openat bdrun-socket daemon 2>&1 | grep '\.yaml'
```

### Client

Set verbose logging in config or use strace:

```bash
strace -e openat bdrun-socket podman ps 2>&1 | grep '\.yaml'
```

## Priority Summary

**Highest Priority (always wins)**:
1. Command-line flags (`-c/--config` for daemon; env var for client)
2. Environment variables (`$BDRUN_SOCKET`, `$BDRUN_CONFIG` / legacy `$BDRUN_CLIENT_CONFIG`)

**Medium Priority (searched in order)**:
3. Attached config embedded in the binary
4. Current directory (`./daemon.yaml` or `./client.yaml`)
5. User home simple (`~/.bdrun/<daemon|client>.yaml`)
6. User home XDG (`~/.config/bdrun/<daemon|client>.yaml`)
7. System-wide (`/etc/bdrun/<daemon|client>.yaml`)

**Lowest Priority (fallback)**:
8. Built-in embedded config

## Testing Config Search

Search order is covered by the Go tests in `internal/config/config_test.go` (`TestLoadDaemonConfig_DefaultSearch`) and `cmd/bdrun-socket/main_test.go`; run `go test ./...` from the repository root.

## Path Expansion

All config files support path expansion:
- `~` → User's home directory
- `$HOME` → User's home directory
- `$XDG_CONFIG_HOME` → XDG config home
- `$XDG_RUNTIME_DIR` → XDG runtime directory
- Any environment variable → Its value

Example in config file:

```yaml
transport:
  address: ~/.bdrun/bdrun.sock  # Expands to /home/user/.bdrun/bdrun.sock

execution:
  working_dir: $HOME/workspace  # Expands to /home/user/workspace
```
