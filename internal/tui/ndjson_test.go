package tui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/danal/evm-hive/internal/metrics"
)

func newTestNDJSON(refreshMs int) (*ndjsonOutput, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	metrics := metrics.New()
	out := NewForNDJSON(Header{
		ChainID:  "1",
		Endpoint: "http://localhost:8545",
		TxType:   "eip1559",
		TxKind:   "eth_transfer",
		RateKind: "duration",
		WalletN:  3,
	}, metrics, refreshMs, buf)
	return out.(*ndjsonOutput), buf
}

// TestNDJSON_EmitsValidLines runs the emitter for 250ms at refreshMs=50
// and verifies at least 3 JSON lines with required keys are emitted.
func TestNDJSON_EmitsValidLines(t *testing.T) {
	out, buf := newTestNDJSON(50)

	ctx := context.Background()
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	time.Sleep(250 * time.Millisecond)
	out.Stop()
	out.Wait()

	lines := nonEmptyLines(buf.String())
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 lines, got %d", len(lines))
	}

	for i, l := range lines {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %d: invalid JSON: %v\nline: %s", i, err, l)
		}
		for _, key := range []string{"ts", "sent", "ok", "fail", "rpsNow", "read"} {
			if _, ok := m[key]; !ok {
				t.Errorf("line %d: missing key %q", i, key)
			}
		}
	}
}

// TestNDJSON_FinalSummaryAfterStop verifies that after Wait(), calling FinalSummary
// appends a JSON summary line with event="summary" to the writer, and that
// the human-readable line goes to the injected outW writer.
func TestNDJSON_FinalSummaryAfterStop(t *testing.T) {
	out, buf := newTestNDJSON(50)

	// Redirect the human-readable line to a separate buffer.
	humanBuf := &bytes.Buffer{}
	out.withOutputWriter(humanBuf)

	ctx := context.Background()
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	out.Stop()
	out.Wait()

	metrics := metrics.New()
	metrics.RecordSent()
	metrics.RecordOk()
	snap := metrics.Snapshot()
	out.FinalSummary(snap)

	lines := nonEmptyLines(buf.String())
	if len(lines) == 0 {
		t.Fatal("no lines emitted")
	}

	// The last line must be the summary line.
	last := lines[len(lines)-1]
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(last), &m); err != nil {
		t.Fatalf("last line not valid JSON: %v\nline: %s", err, last)
	}
	if m["event"] != "summary" {
		t.Errorf("last line event: want %q, got %v", "summary", m["event"])
	}

	// Human-readable line must contain "EVM-HIVE DONE".
	if !strings.Contains(humanBuf.String(), "EVM-HIVE DONE") {
		t.Errorf("human-readable output missing EVM-HIVE DONE: %q", humanBuf.String())
	}
}

// TestNDJSON_StopIsIdempotent verifies Stop can be called multiple times without panic.
func TestNDJSON_StopIsIdempotent(t *testing.T) {
	out, _ := newTestNDJSON(50)

	ctx := context.Background()
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	out.Stop()
	out.Stop() // must not panic
	out.Wait()
}

// TestNDJSON_ContextCancelStopsLoop verifies that canceling ctx causes Wait to
// return within 100ms without calling Stop.
func TestNDJSON_ContextCancelStopsLoop(t *testing.T) {
	out, _ := newTestNDJSON(50)

	ctx, cancel := context.WithCancel(context.Background())
	if err := out.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	cancel()

	done := make(chan struct{})
	go func() {
		out.Wait()
		close(done)
	}()

	select {
	case <-done:
		// ok
	case <-time.After(100 * time.Millisecond):
		t.Fatal("Wait() did not return within 100ms after context cancel")
	}
}

func nonEmptyLines(s string) []string {
	scanner := bufio.NewScanner(strings.NewReader(s))
	var result []string
	for scanner.Scan() {
		l := strings.TrimSpace(scanner.Text())
		if l != "" {
			result = append(result, l)
		}
	}
	return result
}
