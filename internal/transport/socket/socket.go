//go:build !windows

package socket

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"

	"github.com/aard-fi/bdrun/internal/transport"
)

// socketTransport implements Transport for Unix sockets
type socketTransport struct {
	conn net.Conn
}

func (st *socketTransport) Send(ctx context.Context, data []byte) error {
	// Frame: 4-byte length prefix + data
	length := uint32(len(data))
	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, length)

	if _, err := st.conn.Write(header); err != nil {
		return fmt.Errorf("failed to write header: %w", err)
	}
	if _, err := st.conn.Write(data); err != nil {
		return fmt.Errorf("failed to write data: %w", err)
	}
	return nil
}

func (st *socketTransport) Receive(ctx context.Context) ([]byte, error) {
	// Read 4-byte length prefix
	header := make([]byte, 4)
	if _, err := io.ReadFull(st.conn, header); err != nil {
		return nil, fmt.Errorf("failed to read header: %w", err)
	}

	length := binary.BigEndian.Uint32(header)
	data := make([]byte, length)
	if _, err := io.ReadFull(st.conn, data); err != nil {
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
	path     string
}

func (sl *socketListener) Accept(ctx context.Context) (transport.Transport, error) {
	conn, err := sl.listener.Accept()
	if err != nil {
		return nil, fmt.Errorf("failed to accept connection: %w", err)
	}
	return &socketTransport{conn: conn}, nil
}

func (sl *socketListener) Close() error {
	err := sl.listener.Close()
	// Clean up socket file
	os.Remove(sl.path)
	return err
}

func (sl *socketListener) Addr() string {
	return sl.listener.Addr().String()
}

// socketDialer implements Dialer for Unix sockets
type socketDialer struct{}

func (sd *socketDialer) Dial(ctx context.Context, address string) (transport.Transport, error) {
	conn, err := net.Dial("unix", address)
	if err != nil {
		return nil, fmt.Errorf("failed to dial socket: %w", err)
	}
	return &socketTransport{conn: conn}, nil
}

// socketFactory implements TransportFactory for Unix sockets
type socketFactory struct{}

func (sf *socketFactory) Name() string {
	return "socket"
}

func (sf *socketFactory) CreateListener(config map[string]interface{}) (transport.Listener, error) {
	address, ok := config["address"].(string)
	if !ok {
		return nil, fmt.Errorf("socket listener requires 'address' config")
	}

	// Remove existing socket file if it exists
	if err := os.Remove(address); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to remove existing socket: %w", err)
	}

	listener, err := net.Listen("unix", address)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on socket: %w", err)
	}

	// Apply socket permissions if specified. Depending on whether the value
	// came from config security.socket_permissions or transport.options it may
	// be an os.FileMode or a plain integer from YAML/Viper.
	if permsInterface, ok := config["permissions"]; ok {
		perms, err := parseFileMode(permsInterface)
		if err != nil {
			listener.Close()
			return nil, fmt.Errorf("invalid socket permissions: %w", err)
		}
		if err := os.Chmod(address, perms); err != nil {
			listener.Close()
			return nil, fmt.Errorf("failed to set socket permissions: %w", err)
		}
	}

	return &socketListener{listener: listener, path: address}, nil
}

func (sf *socketFactory) CreateDialer(config map[string]interface{}) (transport.Dialer, error) {
	return &socketDialer{}, nil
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
