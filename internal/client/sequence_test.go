package client

import (
	"context"
	"testing"

	"github.com/aard-fi/bdrun/internal/protocol"
	"google.golang.org/protobuf/proto"
)

func TestSendMessageAssignsMonotonicSequences(t *testing.T) {
	trans := &recordingTransport{sent: make(chan *protocol.Message, 4)}
	c := &Client{
		ctx:       context.Background(),
		transport: trans,
	}
	for i := 0; i < 3; i++ {
		if err := c.sendMessage(&protocol.Message{Type: protocol.MessageType_HEARTBEAT}); err != nil {
			t.Fatalf("sendMessage: %v", err)
		}
	}
	for want := uint64(1); want <= 3; want++ {
		msg := <-trans.sent
		if msg.Sequence != want {
			t.Fatalf("sequence = %d, want %d", msg.Sequence, want)
		}
	}
}

type scriptedTransport struct {
	responses [][]byte
	index     int
}

func (t *scriptedTransport) Send(ctx context.Context, data []byte) error { return nil }
func (t *scriptedTransport) Receive(ctx context.Context) ([]byte, error) {
	if t.index >= len(t.responses) {
		return nil, context.Canceled
	}
	data := t.responses[t.index]
	t.index++
	return data, nil
}
func (t *scriptedTransport) Close() error       { return nil }
func (t *scriptedTransport) LocalAddr() string  { return "" }
func (t *scriptedTransport) RemoteAddr() string { return "" }

func marshalMessage(t *testing.T, seq uint64) []byte {
	t.Helper()
	data, err := proto.Marshal(&protocol.Message{
		Sequence: seq,
		Type:     protocol.MessageType_HEARTBEAT,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func TestReceiveMessageValidatesSequence(t *testing.T) {
	trans := &scriptedTransport{responses: [][]byte{
		marshalMessage(t, 1),
		marshalMessage(t, 2),
		marshalMessage(t, 4),
	}}
	c := &Client{ctx: context.Background(), transport: trans}

	if _, err := c.receiveMessage(); err != nil {
		t.Fatalf("unexpected error for sequence 1: %v", err)
	}
	if _, err := c.receiveMessage(); err != nil {
		t.Fatalf("unexpected error for sequence 2: %v", err)
	}
	if _, err := c.receiveMessage(); err == nil {
		t.Fatal("expected out-of-order sequence 4 to be rejected")
	}
}

func TestReceiveMessageAcceptsLegacyZeroSequences(t *testing.T) {
	trans := &scriptedTransport{responses: [][]byte{
		marshalMessage(t, 0),
		marshalMessage(t, 0),
		marshalMessage(t, 1),
		marshalMessage(t, 0),
	}}
	c := &Client{ctx: context.Background(), transport: trans}

	for i := 0; i < 3; i++ {
		if _, err := c.receiveMessage(); err != nil {
			t.Fatalf("receive %d failed: %v", i, err)
		}
	}
	if _, err := c.receiveMessage(); err == nil {
		t.Fatal("expected legacy sequence 0 after sequenced response to be rejected")
	}
}
