package socket

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/transport"
)

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bdrun-sock-")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestCreateListenerAppliesPermissions(t *testing.T) {
	tests := []struct {
		name  string
		perms interface{}
	}{
		{"int from viper", int(0600)},
		{"os.FileMode", os.FileMode(0600)},
		{"octal string", "0600"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			address := filepath.Join(shortTempDir(t), "t.sock")
			sf := &socketFactory{}
			listener, err := sf.CreateListener(map[string]interface{}{
				"address":     address,
				"permissions": tt.perms,
			})
			if err != nil {
				t.Fatalf("CreateListener failed: %v", err)
			}
			defer listener.Close()

			info, err := os.Stat(address)
			if err != nil {
				t.Fatalf("Failed to stat socket: %v", err)
			}
			if info.Mode().Perm() != 0600 {
				t.Errorf("Expected permissions 0600, got %04o", info.Mode().Perm())
			}
			if err := CheckSocketPermissions(address, 0600); err != nil {
				t.Errorf("CheckSocketPermissions rejected secure socket: %v", err)
			}
		})
	}
}

func TestCreateListenerRejectsInvalidPermissions(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "t.sock")
	sf := &socketFactory{}
	if _, err := sf.CreateListener(map[string]interface{}{
		"address":     address,
		"permissions": true,
	}); err == nil {
		t.Fatal("Expected error for invalid permissions type")
	}
	if _, err := os.Stat(address); !os.IsNotExist(err) {
		t.Errorf("Socket file should not remain after listener failure, stat err: %v", err)
	}
}

func TestCheckSocketPermissions(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "t.sock")
	sf := &socketFactory{}
	listener, err := sf.CreateListener(map[string]interface{}{
		"address": address,
	})
	if err != nil {
		t.Fatalf("CreateListener failed: %v", err)
	}
	defer listener.Close()

	if err := os.Chmod(address, 0666); err != nil {
		t.Fatalf("Failed to chmod socket: %v", err)
	}
	if err := CheckSocketPermissions(address, 0600); err == nil {
		t.Error("Expected insecure mode 0666 to be rejected")
	}
	if err := os.Chmod(address, 0600); err != nil {
		t.Fatalf("Failed to chmod socket: %v", err)
	}
	if err := CheckSocketPermissions(address, 0600); err != nil {
		t.Errorf("Expected mode 0600 to be accepted: %v", err)
	}
}

func TestReceiveRejectsOversizedMessage(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	header := make([]byte, 4)
	binary.BigEndian.PutUint32(header, maxMessageSize+1)
	go func() {
		_, _ = serverConn.Write(header)
	}()

	st := &socketTransport{conn: clientConn}
	if _, err := st.Receive(context.Background()); err == nil {
		t.Fatal("expected oversized message to be rejected")
	}
}

func TestReceiveHonorsContextCancellation(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	st := &socketTransport{conn: clientConn}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := st.Receive(ctx); err == nil {
		t.Fatal("expected receive to fail on context cancellation")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Receive took too long to honor context: %v", elapsed)
	}
}

func TestSendSerializesConcurrentFrames(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	sender := &socketTransport{conn: clientConn}
	receiver := &socketTransport{conn: serverConn}

	payloads := [][]byte{
		bytes.Repeat([]byte("a"), 8192),
		bytes.Repeat([]byte("b"), 8192),
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for _, payload := range payloads {
		wg.Add(1)
		go func(data []byte) {
			defer wg.Done()
			if err := sender.Send(context.Background(), data); err != nil {
				errCh <- err
			}
		}(payload)
	}

	received := make([][]byte, 0, 2)
	for i := 0; i < 2; i++ {
		data, err := receiver.Receive(context.Background())
		if err != nil {
			t.Fatalf("Receive %d failed: %v", i, err)
		}
		received = append(received, data)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("Send failed: %v", err)
	}

	for _, data := range received {
		if !bytes.Equal(data, payloads[0]) && !bytes.Equal(data, payloads[1]) {
			t.Fatalf("received corrupted frame of length %d", len(data))
		}
	}
}

func TestCreateListenerRefusesNonSocketPath(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "not-a-socket")
	if err := os.WriteFile(address, []byte("keep me"), 0600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	sf := &socketFactory{}
	if _, err := sf.CreateListener(map[string]interface{}{"address": address}); err == nil {
		t.Fatal("expected CreateListener to refuse a non-socket path")
	}
	data, err := os.ReadFile(address)
	if err != nil || string(data) != "keep me" {
		t.Fatalf("existing file was modified or removed: data=%q err=%v", data, err)
	}
}

func TestCreateListenerRefusesLiveSocket(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "live.sock")
	sf := &socketFactory{}
	first, err := sf.CreateListener(map[string]interface{}{"address": address})
	if err != nil {
		t.Fatalf("first CreateListener failed: %v", err)
	}
	defer first.Close()

	if _, err := sf.CreateListener(map[string]interface{}{"address": address}); err == nil {
		t.Fatal("expected CreateListener to refuse a live socket")
	}

	conn, err := net.Dial("unix", address)
	if err != nil {
		t.Fatalf("live socket was disturbed: %v", err)
	}
	conn.Close()
}

func TestCreateListenerReplacesStaleSocket(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "stale.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: address, Net: "unix"})
	if err != nil {
		t.Fatalf("net.ListenUnix: %v", err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatalf("close stale listener: %v", err)
	}

	sf := &socketFactory{}
	listener, err := sf.CreateListener(map[string]interface{}{"address": address})
	if err != nil {
		t.Fatalf("CreateListener failed to replace stale socket: %v", err)
	}
	defer listener.Close()
}

func TestTCPTransportRoundTrip(t *testing.T) {
	factory := &socketFactory{}
	listener, err := factory.CreateListener(map[string]interface{}{
		"address": "127.0.0.1:0",
		"network": "tcp",
	})
	if err != nil {
		t.Fatalf("CreateListener tcp: %v", err)
	}
	defer listener.Close()

	dialer, err := factory.CreateDialer(map[string]interface{}{"network": "tcp"})
	if err != nil {
		t.Fatalf("CreateDialer tcp: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	accepted := make(chan transport.Transport, 1)
	go func() {
		tr, err := listener.Accept(ctx)
		if err == nil {
			accepted <- tr
		}
	}()

	clientTr, err := dialer.Dial(ctx, listener.Addr())
	if err != nil {
		t.Fatalf("Dial tcp: %v", err)
	}
	defer clientTr.Close()

	var serverTr transport.Transport
	select {
	case serverTr = <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("tcp accept timed out")
	}
	defer serverTr.Close()

	if err := clientTr.Send(ctx, []byte("hello tcp")); err != nil {
		t.Fatalf("Send: %v", err)
	}
	got, err := serverTr.Receive(ctx)
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if string(got) != "hello tcp" {
		t.Fatalf("got %q", got)
	}
}

func TestUnsupportedNetworkRejected(t *testing.T) {
	factory := &socketFactory{}
	if _, err := factory.CreateListener(map[string]interface{}{
		"address": "127.0.0.1:0",
		"network": "udp",
	}); err == nil {
		t.Fatal("expected unsupported network error for listener")
	}
	if _, err := factory.CreateDialer(map[string]interface{}{"network": "udp"}); err == nil {
		t.Fatal("expected unsupported network error for dialer")
	}
}
