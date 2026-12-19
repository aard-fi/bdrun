package daemon

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/transport"
)

type blockingTransport struct {
	started chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func newBlockingTransport() *blockingTransport {
	return &blockingTransport{
		started: make(chan struct{}, 1),
		closed:  make(chan struct{}),
	}
}

func (t *blockingTransport) Send(ctx context.Context, data []byte) error { return nil }

func (t *blockingTransport) Receive(ctx context.Context) ([]byte, error) {
	select {
	case t.started <- struct{}{}:
	default:
	}
	<-t.closed
	return nil, net.ErrClosed
}

func (t *blockingTransport) Close() error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func (t *blockingTransport) LocalAddr() string  { return "local" }
func (t *blockingTransport) RemoteAddr() string { return "remote" }

var _ transport.Transport = (*blockingTransport)(nil)

func TestCloseConnectionsUnblocksBlockedReceive(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &Daemon{
		ctx:         ctx,
		cancel:      cancel,
		sessions:    make(map[string]*Session),
		executions:  make(map[string]*CommandExecution),
		connections: make(map[*Session]struct{}),
	}

	bt := newBlockingTransport()
	done := make(chan struct{})
	go func() {
		d.handleConnection(bt)
		close(done)
	}()

	select {
	case <-bt.started:
	case <-time.After(2 * time.Second):
		t.Fatal("connection never reached Receive")
	}

	d.closeConnections()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleConnection did not exit after closeConnections")
	}

	d.connMu.Lock()
	remaining := len(d.connections)
	d.connMu.Unlock()
	if remaining != 0 {
		t.Fatalf("%d connection(s) still tracked after shutdown", remaining)
	}

	// New connections arriving after shutdown starts must be rejected and closed.
	bt2 := newBlockingTransport()
	d.handleConnection(bt2)
	select {
	case <-bt2.closed:
	default:
		t.Fatal("late connection was not closed")
	}
	d.connMu.Lock()
	remaining = len(d.connections)
	d.connMu.Unlock()
	if remaining != 0 {
		t.Fatalf("late connection was tracked")
	}
}
