# SSH Deployment Troubleshooting Guide

## Common Errors

### Error: "Permission denied" when starting daemon

**Problem:** `/tmp` is mounted with `noexec` (common security hardening).

**Symptom:**
```
bash: /tmp/bdrun-socket: Permission denied
```

**Fix:** Use `~/.local/bin` instead of `/tmp` for the binary:
```yaml
# Good (executable location):
REMOTE_PATH="$HOME/.local/bin/bdrun-socket"

# Bad (often mounted noexec):
REMOTE_PATH="/tmp/bdrun-socket"

# Also update logs:
LOG_PATH="$HOME/.bdrun/logs/daemon.log"
```

**Create directories first:**
```bash
ssh "$REMOTE_HOST" "mkdir -p ~/.local/bin ~/.bdrun/logs"
```

**Note:** Socket files in `/tmp` are fine (don't need exec permission).

---

### Error: "Sink: \001scp: bash: No such file or directory"

This error typically means one of these issues:

### 1. Remote Shell Producing Output

**Problem:** Your remote `.bashrc`, `.bash_profile`, or `.profile` is printing output even for non-interactive sessions.

**Fix:** Edit `~/.bashrc` on the remote and add at the top:
```bash
# Return early if not interactive
[[ $- != *i* ]] && return

# Or for sh/dash:
case $- in
    *i*) ;;
      *) return;;
esac
```

**Test:**
```bash
ssh user@remote echo hello
# Should print ONLY "hello", nothing else
```

### 2. bash Not Found on Remote

**Problem:** The script uses `bash` but it's not installed or not in PATH on the remote system.

**Fix:** Use `sh` instead (more universal), or install bash:
```yaml
hooks:
  pre_start:
    - command: sh   # Changed from bash
      args:
        - "-c"
        - "your script here"
```

**Test:**
```bash
ssh user@remote which bash
ssh user@remote which sh
```

### 3. Multi-line YAML Script Issues

**Problem:** The YAML multi-line script is being parsed incorrectly.

**Fix:** Use single-line command with semicolons:
```yaml
# Instead of:
- command: bash
  args:
    - "-c"
    - |
      set -e
      echo "line 1"
      echo "line 2"

# Use:
- command: sh
  args:
    - "-c"
    - "set -e; echo line 1; echo line 2"
```

### 4. SCP Protocol Violations

**Problem:** Old SCP version or protocol issues.

**Fix:** Add `-O` flag to force old SCP protocol:
```bash
scp -O file.txt user@remote:/tmp/
```

Or use rsync instead:
```bash
rsync -az file.txt user@remote:/tmp/
```

---

## Debugging Steps

### Step 1: Verify SSH Works
```bash
ssh user@remote.example.com echo "SSH works"
```
Expected: `SSH works`

If this fails, fix SSH first (keys, config, etc.)

### Step 2: Check Remote Shell
```bash
ssh user@remote.example.com 'echo $SHELL; which sh; which bash'
```
Expected:
```
/bin/bash
/bin/sh
/bin/bash
```

### Step 3: Test SCP
```bash
echo "test" > /tmp/test.txt
scp /tmp/test.txt user@remote:/tmp/
ssh user@remote cat /tmp/test.txt
```
Expected: `test`

If this fails with "Sink:" error, check remote shell output.

### Step 4: Test with Minimal Config

Use the simplified config:
```bash
cat > ~/.bdrun/bdrun-ssh.yaml <<'EOF'
transport:
  type: socket
  address: ~/.bdrun/test.sock

hooks:
  pre_start:
    - command: sh
      args: ["-c", "echo Testing hooks; sleep 1; echo Done"]
      description: "Test hook"
EOF

./bdrun-ssh echo hello
```

Expected: Should see "Testing hooks" and "Done" messages.

### Step 5: Add Verbosity

Modify the hook to show what's happening:
```yaml
hooks:
  pre_start:
    - command: sh
      args:
        - "-c"
        - "set -x; ssh -v user@remote echo test"
```

This enables shell debug mode (`set -x`) and SSH verbose mode (`-v`).

---

## Working Minimal Example

Here's a guaranteed-to-work minimal SSH deployment:

```yaml
# ~/.bdrun/bdrun-ssh.yaml
transport:
  type: socket
  address: ~/.bdrun/remote.sock

hooks:
  pre_start:
    # Step 1: Copy binary
    - command: sh
      args: ["-c", "scp -O \"$0\" user@remote:/tmp/bdrun"]
      description: "Copy binary"

    # Step 2: Start daemon
    - command: ssh
      args: ["user@remote", "/tmp/bdrun", "daemon", "&"]
      description: "Start remote daemon"

    # Step 3: Wait for daemon
    - command: sh
      args: ["-c", "sleep 2"]
      description: "Wait for startup"

    # Step 4: Create tunnel
    - command: ssh
      args: ["-f", "-N", "-L", "~/.bdrun/remote.sock:/tmp/bdrun-daemon.sock", "user@remote"]
      description: "Create SSH tunnel"
      creates_socket: true
```

**Note:** This breaks the single script into multiple discrete hooks for easier debugging.

---

## YAML Formatting Tips

### DO: Use single-line strings with semicolons
```yaml
args:
  - "-c"
  - "cmd1; cmd2; cmd3"
```

### DO: Use array notation for simple args
```yaml
args: ["-f", "-N", "-L", "local:remote"]
```

### DON'T: Use unquoted variables in YAML
```yaml
# Wrong:
args: [$HOME/.bdrun/socket]

# Right:
args: ["$HOME/.bdrun/socket"]
```

### DON'T: Mix tabs and spaces
YAML is space-sensitive. Use only spaces, never tabs.

---

## Remote System Requirements

### Minimal Requirements:
- SSH server running
- `sh` or `bash` available
- Unix socket support
- Writable /tmp directory

### Optional but Helpful:
- `socat` for socket bridging
- `nc` (netcat) for testing
- `lsof` for debugging

### Check Remote Capabilities:
```bash
ssh user@remote 'command -v sh bash socat nc lsof'
```

---

## Alternative: Use Script File Instead of Inline

If YAML multi-line is causing issues, use an external script:

**~/.bdrun/ssh-deploy.sh:**
```bash
#!/bin/sh
set -e

REMOTE_HOST="user@remote.example.com"
REMOTE_PATH="/tmp/bdrun-socket"
LOCAL_SOCKET="$HOME/.bdrun/remote.sock"

echo "Copying binary..."
scp -O "$0" "$REMOTE_HOST:$REMOTE_PATH"

echo "Starting daemon..."
ssh "$REMOTE_HOST" "$REMOTE_PATH daemon > /tmp/bdrun.log 2>&1 &"

sleep 2

echo "Creating tunnel..."
ssh -f -N -L "$LOCAL_SOCKET:/tmp/bdrun-daemon.sock" "$REMOTE_HOST"

echo "Done!"
```

**Config:**
```yaml
hooks:
  pre_start:
    - command: ~/.bdrun/ssh-deploy.sh
      args: []
      description: "Deploy via SSH script"
      creates_socket: true
```

---

## Getting More Help

If still stuck, gather this info:

1. **Local system:**
   ```bash
   uname -a
   which bash sh scp ssh
   ssh -V
   ```

2. **Remote system:**
   ```bash
   ssh user@remote 'uname -a; which bash sh; echo $SHELL'
   ```

3. **Test output:**
   ```bash
   ssh user@remote echo hello 2>&1 | cat -A
   # The cat -A shows hidden characters like ^M or ^I
   ```

4. **Your config:**
   ```bash
   cat ~/.bdrun/bdrun-ssh.yaml
   ```

Include all this information when asking for help!
