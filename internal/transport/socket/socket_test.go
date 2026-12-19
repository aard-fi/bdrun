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
