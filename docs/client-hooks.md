# Client-Side Hooks

Client-side hooks allow you to run commands before the client connects to the daemon. This is primarily useful for:

- Starting socket proxies (e.g., socat) to connect to remote daemons
- Setting up SSH tunnels
- Creating temporary connections
- Pre-flight checks

## Configuration

Add hooks to your client config (`~/.config/bdrun/client.yaml` or via `$BDRUN_CONFIG`):

```yaml
hooks:
  pre_start:
    - command: socat
      args: ["UNIX-LISTEN:/path/to/socket,fork", "TCP-CONNECT:host:port"]
      description: "Proxy to remote daemon"
      creates_socket: true  # Important!
      socket_timeout: 60s   # Optional; default is 10s
```

## Hook Fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `command` | string | Yes | Command to execute (supports `~` and `$VAR` expansion) |
| `args` | list | No | Command arguments |
| `env` | list | No | Additional environment variables |
| `working_dir` | string | No | Working directory for command |
| `description` | string | No | Human-readable description for logging |
| `creates_socket` | bool | No | Mark as socket-creating (see below) |
| `cleanup_on_exit` | bool | No | Kill the socket-creating hook (and remove its socket) when the client exits; default `false` |
| `socket_timeout` | duration | No | How long to wait for the socket to appear; default `10s` |

## Socket-Creating Hooks (`creates_socket: true`)

### Problem

Multiple clients want to connect to the same remote daemon:

```bash
# Terminal 1
./bdrun-socket podman ps    # Starts socat, creates socket

# Terminal 2 (simultaneously)
./bdrun-socket podman images  # Also tries to start socat - CONFLICT!
```

Both try to create the same socket, causing errors.

### Solution

Mark the hook with `creates_socket: true`:

```yaml
hooks:
  pre_start:
    - command: socat
      args: ["UNIX-LISTEN:~/.bdrun/bdrun.sock,fork", "TCP-CONNECT:host:12345"]
      creates_socket: true  # Only run if socket doesn't exist
```

### Behavior

When `creates_socket: true`:

1. **Before running hook**: Check if socket exists
2. **If socket exists**: Skip hook, proceed to connect
3. **If socket doesn't exist**:
   - Start command in background and track its PID
   - Wait for socket to appear (up to `socket_timeout`, default 10 seconds)
   - Once socket exists, proceed to connect
4. **Timeout**: If socket doesn't appear in time, terminate the hook process group and fail
5. **Cleanup**: If `cleanup_on_exit: true`, kill the hook and remove the socket when the client closes

### Example Flow

**First Client**:
```bash
$ ./bdrun-socket podman ps
# Checks: ~/.bdrun/bdrun.sock exists? No
# Runs: socat UNIX-LISTEN:~/.bdrun/bdrun.sock,fork TCP-CONNECT:host:12345
# Waits: ... socket appears!
# Connects: successfully connects to socket
# Output: (podman ps results)
```

**Second Client** (while first is still running):
```bash
$ ./bdrun-socket podman images
# Checks: ~/.bdrun/bdrun.sock exists? Yes!
# Skips: hook (reuses existing socket)
# Connects: successfully connects to socket
# Output: (podman images results)
```

## Non-Socket-Creating Hooks

Regular hooks (without `creates_socket: true`) run synchronously every time:

```yaml
hooks:
  pre_start:
    - command: /usr/local/bin/preflight-check.sh
      description: "Check prerequisites"
      creates_socket: false  # or omit (default)
```

Use for:
- Pre-flight checks
- Logging/auditing
- Setup that needs to run every time

## Complete Examples

### Remote Daemon via Socat

```yaml
# ~/.config/bdrun/client.yaml
transport:
  type: socket
  address: ~/.bdrun/remote-daemon.sock

hooks:
  pre_start:
    - command: socat
      args:
        - "UNIX-LISTEN:/Users/username/.bdrun/remote-daemon.sock,fork"
        - "TCP-CONNECT:remote-host.example.com:12345"
      description: "Proxy to remote daemon"
      creates_socket: true
      env:
        - "SOCAT_DEBUG=1"  # Optional: enable debugging
```

### SSH Tunnel

```yaml
hooks:
  pre_start:
    - command: ssh
      args:
        - "-N"  # No command
        - "-L"  # Local forward
        - "/Users/username/.bdrun/bdrun.sock:localhost:/var/run/bdrun.sock"
        - "user@remote-host"
      description: "SSH tunnel to remote daemon"
      creates_socket: true
```

### Multiple Pre-Checks + Socket Creation

```yaml
hooks:
  pre_start:
    # Pre-flight check (runs every time)
    - command: /usr/local/bin/check-network.sh
      description: "Verify network connectivity"
      creates_socket: false

    # Socket proxy (runs once, reused)
    - command: socat
      args:
        - "UNIX-LISTEN:~/.bdrun/bdrun.sock,fork"
        - "TCP-CONNECT:host:12345"
      description: "Create socket proxy"
      creates_socket: true

    # Post-socket check (runs every time after socket exists)
    - command: /usr/local/bin/verify-socket.sh
      args: ["~/.bdrun/bdrun.sock"]
      description: "Verify socket is responsive"
      creates_socket: false
```

## Process Management

### Socket-Creating Hooks

- Run in **background** (forked)
- **Process group** created for clean termination
- Tracked in `~/.bdrun/hooks/` (PID and socket metadata)
- **Not monitored** after socket appears
- By default **not killed** when the client disconnects; continues running for reuse by other clients
- Set `cleanup_on_exit: true` to kill the hook and remove its socket when the client closes

### Non-Socket-Creating Hooks

- Run in **foreground** (blocking)
- Client waits for completion
- Fail-fast: if hook fails, client doesn't connect

## Socket Wait Timeout

Socket-creating hooks wait up to `socket_timeout` for the socket to appear. The
default is 10 seconds; set it per hook when remote setup takes longer (for
example SSH deployment):

```yaml
hooks:
  pre_start:
    - command: ssh
      args: ["-N", "-L", "socket:localhost:/tmp/daemon.sock", "user@remote"]
      creates_socket: true
      socket_timeout: 60s
```

If the socket doesn't appear in time:
```
Error: timeout waiting for socket /path/to/socket from hook 'description'
```

Troubleshooting:
- Check if command is running: `ps aux | grep socat`
- Check for errors: Look at stderr output
- Check socket path: Ensure path is correct and writable
- Increase timeout: set `socket_timeout` on the hook

## Environment Variables

Hooks inherit the client's environment, plus any additional `env` entries:

```yaml
hooks:
  pre_start:
    - command: my-script.sh
      env:
        - "DEBUG=1"
        - "CUSTOM_VAR=value"
```

The hook receives:
- All current environment variables
- `BDRUN_EXECUTABLE` set to the absolute path of the running bdrun binary
  (useful for deploying the same binary to a remote host)
- Plus: `DEBUG=1`
- Plus: `CUSTOM_VAR=value`

## Path Expansion

Paths in hooks support expansion:

```yaml
hooks:
  pre_start:
    - command: ~/bin/my-script.sh          # ~ expands to home
      working_dir: ~/projects               # ~ expands here too
      args:
        - "$HOME/.bdrun/bdrun.sock"         # $VAR expands
        - "$XDG_RUNTIME_DIR/bdrun/socket"   # Any env var
```

## Security Considerations

**Client hooks run with your user privileges** - they can do anything you can do:
- Read your files
- Make network connections
- Execute arbitrary commands

Only use trusted hooks from trusted sources.

### Risks

1. **Malicious config**: Someone adds a hook to your config that runs malware
2. **Credential exposure**: Hook with hardcoded credentials in config file
3. **Network exposure**: Hook creates socket with insecure permissions

### Best Practices

1. **Review configs**: Check any config file before using it
2. **File permissions**: Keep configs readable only by you (`chmod 600`)
3. **No hardcoded secrets**: Use environment variables or credential stores
4. **Minimal hooks**: Only add hooks you actually need

## Troubleshooting

### Hook not running

Check:
- Config file location: `$BDRUN_CONFIG` or default search paths
- Hook syntax: Valid YAML
- Command exists: `which socat`
- Executable: `chmod +x /path/to/script`

Enable logging:
```yaml
logging:
  level: info  # or debug
  output: stderr
```

### Socket not created

Check logs for:
- "Socket-creating hook started (PID ...)"
- "Waiting for socket ... to be created"
- Error messages from the hook command

Check process:
```bash
ps aux | grep socat  # or your hook command
```

Check socket:
```bash
ls -la ~/.bdrun/bdrun.sock
```

### Multiple clients conflict

Ensure `creates_socket: true` is set:
```yaml
hooks:
  pre_start:
    - command: socat
      args: [...]
      creates_socket: true  # Must be true!
```

### Socat process won't die

Socket-creating hooks run in background and aren't killed by clients.

To stop manually:
```bash
# Find PID
ps aux | grep socat

# Kill
kill <PID>

# Or kill all
pkill socat
```

To clean up socket:
```bash
rm ~/.bdrun/bdrun.sock
```

## Future Enhancements

Potential improvements (not yet implemented):

- **Health checks**: Verify socket is responsive before connecting
- **Reference counting**: Kill socat when last client disconnects
- **Post-start client hooks**: Run hooks after successful connection

## See Also

- [Configuration File Locations](config-file-locations.md)
- [Daemon Hooks](../configs/daemon-example.yaml) - Server-side hooks
- Example configs:
  - `configs/client-socat-example.yaml`
  - `configs/command-specific-example.yaml`
