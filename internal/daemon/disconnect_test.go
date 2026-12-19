package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
)

func TestIsNormalDisconnect(t *testing.T) {
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()

	if !isNormalDisconnect(io.EOF, ctx) {
		t.Fatal("plain EOF should be normal disconnect")
	}
	if !isNormalDisconnect(fmt.Errorf("failed to read header: %w", io.EOF), ctx) {
		t.Fatal("wrapped EOF should be normal disconnect")
	}
	if !isNormalDisconnect(net.ErrClosed, ctx) {
		t.Fatal("closed connection should be normal disconnect")
	}
	if !isNormalDisconnect(errors.New("blocked"), canceled) {
		t.Fatal("receive error after session cancellation should be normal disconnect")
	}
	if isNormalDisconnect(errors.New("boom"), ctx) {
		t.Fatal("real receive error should not be considered normal disconnect")
	}
	if isNormalDisconnect(nil, ctx) {
		t.Fatal("nil error should not be reported as a disconnect")
	}
}
