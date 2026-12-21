package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/protocol"
	"github.com/aard-fi/bdrun/internal/transport"
	"google.golang.org/protobuf/proto"
)

type collectingTransport struct {
	sent chan *protocol.Message
}

func (t *collectingTransport) Send(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var msg protocol.Message
	if err := proto.Unmarshal(data, &msg); err != nil {
		return err
	}
	t.sent <- &msg
	return nil
}

func (t *collectingTransport) Receive(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (t *collectingTransport) Close() error       { return nil }
func (t *collectingTransport) LocalAddr() string  { return "" }
func (t *collectingTransport) RemoteAddr() string { return "" }

var _ transport.Transport = (*collectingTransport)(nil)

func TestSessionSenderAssignsSequentialDaemonSequences(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trans := &collectingTransport{sent: make(chan *protocol.Message, 4)}
	session := &Session{
		Transport: trans,
		SendCh:    make(chan *protocol.Message, 4),
		ctx:       ctx,
		cancel:    cancel,
	}
	d := &Daemon{ctx: ctx}
	done := make(chan struct{})
	go func() {
		d.sessionSender(session)
		close(done)
	}()

	session.SendCh <- &protocol.Message{Type: protocol.MessageType_HEARTBEAT}
	session.SendCh <- &protocol.Message{Type: protocol.MessageType_EXIT_CODE}
	for want := uint64(1); want <= 2; want++ {
		select {
		case msg := <-trans.sent:
			if msg.Sequence != want {
				t.Fatalf("sequence = %d, want %d", msg.Sequence, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for sequence %d", want)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sessionSender did not stop after cancel")
	}
}

func TestSessionValidatesIncomingSequence(t *testing.T) {
	session := &Session{}
	for _, seq := range []uint64{1, 2, 3} {
		if err := session.validateIncomingSequence(&protocol.Message{Sequence: seq}); err != nil {
			t.Fatalf("sequence %d rejected: %v", seq, err)
		}
	}
	if err := session.validateIncomingSequence(&protocol.Message{Sequence: 5}); err == nil {
		t.Fatal("expected out-of-order sequence to be rejected")
	}
	if session.recvSequence != 3 {
		t.Fatalf("recvSequence = %d after rejection, want 3", session.recvSequence)
	}
}

func TestSessionValidatesLegacyZeroSequences(t *testing.T) {
	legacy := &Session{}
	for i := 0; i < 3; i++ {
		if err := legacy.validateIncomingSequence(&protocol.Message{Sequence: 0}); err != nil {
			t.Fatalf("legacy sequence 0 rejected: %v", err)
		}
	}

	modern := &Session{}
	if err := modern.validateIncomingSequence(&protocol.Message{Sequence: 1}); err != nil {
		t.Fatalf("sequence 1 rejected: %v", err)
	}
	if err := modern.validateIncomingSequence(&protocol.Message{Sequence: 0}); err == nil {
		t.Fatal("expected legacy sequence 0 after sequenced request to be rejected")
	}
}
