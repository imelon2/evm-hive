package teatui

import (
	"bytes"
	"context"
	"testing"
)

func TestNewNonTTY_NoOp(t *testing.T) {
	// bytes.Buffer is not a *os.File → isTerminal returns false → noopReporter.
	buf := &bytes.Buffer{}
	r := New(Config{Mode: ModeSingle, Writer: buf, Single: &fakeSingle{}})
	if err := r.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	r.Stop()
	r.Wait()
	if buf.Len() != 0 {
		t.Errorf("non-TTY writer should receive no output, got %d bytes: %q", buf.Len(), buf.String())
	}
}

func TestStopIdempotent(t *testing.T) {
	r := &bubbleReporter{cfg: Config{Mode: ModeSingle, Single: &fakeSingle{}}}
	r.done = make(chan struct{})
	close(r.done)
	r.Stop()
	r.Stop()
}
