//go:build !windows

package socket

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/aard-fi/bdrun/internal/transport"
)

// maxMessageSize bounds a single framed message to avoid huge allocations
// from a corrupt or malicious length prefix.
const maxMessageSize = 16 * 1024 * 1024

// umaskMu serializes the short umask window used while creating a socket.
var umaskMu sync.Mutex

// socketTransport implements Transport for Unix sockets
type socketTransport struct {
	conn   net.Conn
	sendMu sync.Mutex
}

func (st *socketTransport) Send(ctx context.Context, data []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) > maxMessageSize {
		return fmt.Errorf("message too large: %d bytes (max %d)", len(data), maxMessageSize)
	}

	// Frame: 4-byte length prefix + data, written as one buffer so concurrent
	// callers cannot interleave header and payload fragments.
	frame := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(data)))
	copy(frame[4:], data)

	st.sendMu.Lock()
	defer st.sendMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = st.conn.SetWriteDeadline(deadline)
		defer st.conn.SetWriteDeadline(time.Time{})
	}
	stop := context.AfterFunc(ctx, func() {
		_ = st.conn.SetWriteDeadline(time.Now())
	})
	defer stop()

	if _, err := st.conn.Write(frame); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("failed to write frame: %w", err)
	}
	return nil
}

func (st *socketTransport) Receive(ctx context.Context) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = st.conn.SetReadDeadline(deadline)
	}
	defer st.conn.SetReadDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() {
		_ = st.conn.SetReadDeadline(time.Now())
	})
	defer stop()

	// Read 4-byte length prefix
	header := make([]byte, 4)
	if _, err := io.ReadFull(st.conn, header); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("failed to read header: %w", err)
	}

	length := binary.BigEndian.Uint32(header)
	if length > maxMessageSize {
		return nil, fmt.Errorf("message too large: %d bytes (max %d)", length, maxMessageSize)
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(st.conn, data); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("failed to read data: %w", err)
	}
	return data, nil
}

func (st *socketTransport) Close() error {
	return st.conn.Close()
}

func (st *socketTransport) LocalAddr() string {
	return st.conn.LocalAddr().String()
}

func (st *socketTransport) RemoteAddr() string {
	return st.conn.RemoteAddr().String()
}

// socketListener implements Listener for Unix sockets
type socketListener struct {
	listener net.Listener
	path     string // set only for unix sockets
	network  string
}

func (sl *socketListener) Accept(ctx context.Context) (transport.Transport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// UnixListener supports deadlines, which lets us honor context deadlines
	// and cancellation without permanently closing the listener.
	deadlineSetter, hasDeadline := sl.listener.(interface{ SetDeadline(time.Time) error })
	if hasDeadline {
		if deadline, ok := ctx.Deadline(); ok {
			_ = deadlineSetter.SetDeadline(deadline)
		}
		defer deadlineSetter.SetDeadline(time.Time{})
		stop := context.AfterFunc(ctx, func() {
			_ = deadlineSetter.SetDeadline(time.Now())
		})
		defer stop()
	}

	conn, err := sl.listener.Accept()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("failed to accept connection: %w", err)
	}
	return &socketTransport{conn: conn}, nil
}

func (sl *socketListener) Close() error {
	err := sl.listener.Close()
	if sl.path != "" {
		os.Remove(sl.path)
	}
	return err
}

func (sl *socketListener) Addr() string {
	return sl.listener.Addr().String()
}

// socketDialer implements Dialer for Unix or TCP sockets depending on the
// configured network option.
type socketDialer struct {
	network string
}

func (sd *socketDialer) Dial(ctx context.Context, address string) (transport.Transport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	network := sd.network
	if network == "" {
		network = "unix"
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("failed to dial %s socket: %w", network, err)
	}
	return &socketTransport{conn: conn}, nil
}

// socketFactory implements TransportFactory for Unix sockets
type socketFactory struct{}

func (sf *socketFactory) Name() string {
	return "socket"
}

// prepareSocketPath removes a stale socket at address, but refuses to touch
// non-socket paths or sockets that still have a live listener.
func prepareSocketPath(address string) error {
	info, err := os.Lstat(address)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to inspect existing socket path: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("refusing to remove non-socket path: %s", address)
	}

	conn, err := net.DialTimeout("unix", address, 200*time.Millisecond)
	if err == nil {
		conn.Close()
		return fmt.Errorf("socket already in use: %s", address)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("refusing to remove socket %s: probe failed: %w", address, err)
	}
	if err := os.Remove(address); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove stale socket: %w", err)
	}
	return nil
}

// networkFromConfig returns "unix" (default) or "tcp" from the transport
// options. Other networks are rejected rather than silently treated as Unix.
func networkFromConfig(config map[string]interface{}) (string, error) {
	if config == nil {
		return "unix", nil
	}
	v, ok := config["network"]
	if !ok || v == nil {
		return "unix", nil
	}
	network, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("invalid network option type %T", v)
	}
	switch network {
	case "", "unix":
		return "unix", nil
	case "tcp", "tcp4", "tcp6":
		return network, nil
	default:
		return "", fmt.Errorf("unsupported socket network: %s", network)
	}
}

func (sf *socketFactory) CreateListener(config map[string]interface{}) (transport.Listener, error) {
	address, ok := config["address"].(string)
	if !ok {
		return nil, fmt.Errorf("socket listener requires 'address' config")
	}
	network, err := networkFromConfig(config)
	if err != nil {
		return nil, err
	}

	if network != "unix" {
		listener, err := net.Listen(network, address)
		if err != nil {
			return nil, fmt.Errorf("failed to listen on %s socket: %w", network, err)
		}
		return &socketListener{listener: listener, network: network}, nil
	}

	var perms os.FileMode
	hasPerms := false
	if permsInterface, ok := config["permissions"]; ok {
		parsed, err := parseFileMode(permsInterface)
		if err != nil {
			return nil, fmt.Errorf("invalid socket permissions: %w", err)
		}
		perms = parsed
		hasPerms = true
	}

	if err := prepareSocketPath(address); err != nil {
		return nil, err
	}

	// Create the socket under a restrictive umask so the requested mode is
	// applied at bind time rather than briefly exposing broader permissions.
	umaskMu.Lock()
	oldMask := -1
	if hasPerms {
		oldMask = syscall.Umask(0777 &^ int(perms))
	}
	listener, err := net.Listen("unix", address)
	if oldMask >= 0 {
		syscall.Umask(oldMask)
	}
	umaskMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("failed to listen on socket: %w", err)
	}

	if hasPerms {
		if err := os.Chmod(address, perms); err != nil {
			listener.Close()
			return nil, fmt.Errorf("failed to set socket permissions: %w", err)
		}
	}

	return &socketListener{listener: listener, path: address, network: "unix"}, nil
}

func (sf *socketFactory) CreateDialer(config map[string]interface{}) (transport.Dialer, error) {
	network, err := networkFromConfig(config)
	if err != nil {
		return nil, err
	}
	return &socketDialer{network: network}, nil
}

// parseFileMode converts permission values from YAML/Viper into an os.FileMode.
// Numeric YAML values such as 0600 arrive as integers; quoted values arrive as
// octal strings.
func parseFileMode(v interface{}) (os.FileMode, error) {
	switch m := v.(type) {
	case os.FileMode:
		return m.Perm(), nil
	case int:
		return os.FileMode(m).Perm(), nil
	case int32:
		return os.FileMode(m).Perm(), nil
	case int64:
		return os.FileMode(m).Perm(), nil
	case uint32:
		return os.FileMode(m).Perm(), nil
	case uint64:
		return os.FileMode(m).Perm(), nil
	case string:
		parsed, err := strconv.ParseUint(m, 8, 32)
		if err != nil {
			return 0, fmt.Errorf("cannot parse mode %q as octal: %w", m, err)
		}
		return os.FileMode(parsed).Perm(), nil
	default:
		return 0, fmt.Errorf("unsupported permissions type %T", v)
	}
}

// CheckSocketPermissions checks that the socket does not grant permissions
// beyond requiredMode (for example, requiredMode 0600 rejects any group or
// other access).
func CheckSocketPermissions(path string, requiredMode os.FileMode) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to stat socket: %w", err)
	}

	required := requiredMode.Perm()
	if required == 0 {
		required = 0600
	}
	actual := info.Mode().Perm()
	if actual&^required != 0 {
		return fmt.Errorf("socket %s has insecure permissions %04o (required at most %04o)",
			path, actual, required)
	}
	return nil
}

// Register the socket transport factory
func init() {
	transport.Register(&socketFactory{})
}
