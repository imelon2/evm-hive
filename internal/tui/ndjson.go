package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/danal/evm-hive/internal/metrics"
)

type readMethodStats struct {
	Ok   uint64 `json:"ok"`
	Fail uint64 `json:"fail"`
}

type line struct {
	Ts     string                     `json:"ts"`
	Header Header                     `json:"header"`
	Sent   uint64                     `json:"sent"`
	Ok     uint64                     `json:"ok"`
	Fail   uint64                     `json:"fail"`
	RpsNow float64                    `json:"rpsNow"`
	Read   map[string]readMethodStats `json:"read"`
}

type summaryLine struct {
	Event string                     `json:"event"`
	Ts    string                     `json:"ts"`
	Sent  uint64                     `json:"sent"`
	Ok    uint64                     `json:"ok"`
	Fail  uint64                     `json:"fail"`
	Read  map[string]readMethodStats `json:"read"`
}

type ndjsonOutput struct {
	header    Header
	metrics   *metrics.Metrics
	refreshMs int
	w         io.Writer // stream writer (JSON lines)
	outW      io.Writer // FinalSummary human-readable line destination (default os.Stdout)

	stopCh   chan struct{}
	wg       sync.WaitGroup
	stopOnce sync.Once
}

func newNDJSONOutput(header Header, metrics *metrics.Metrics, refreshMs int, w io.Writer) *ndjsonOutput {
	return &ndjsonOutput{
		header:    header,
		metrics:   metrics,
		refreshMs: refreshMs,
		w:         w,
		outW:      os.Stdout,
		stopCh:    make(chan struct{}),
	}
}

// withOutputWriter sets an alternative writer for the FinalSummary human-readable line.
// Used in tests to avoid writing to os.Stdout.
func (n *ndjsonOutput) withOutputWriter(w io.Writer) {
	n.outW = w
}

func (n *ndjsonOutput) Start(ctx context.Context) error {
	enc := json.NewEncoder(n.w)

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		ticker := time.NewTicker(time.Duration(n.refreshMs) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				n.emitLine(enc)
			case <-n.stopCh:
				return
			case <-ctx.Done():
				n.Stop()
				return
			}
		}
	}()

	return nil
}

func (n *ndjsonOutput) emitLine(enc *json.Encoder) {
	snap := n.metrics.Snapshot()
	read := make(map[string]readMethodStats, len(snap.ReadCalls))
	for k, v := range snap.ReadCalls {
		read[k] = readMethodStats{Ok: v, Fail: snap.ReadFails[k]}
	}
	for k, v := range snap.ReadFails {
		if _, exists := read[k]; !exists {
			read[k] = readMethodStats{Ok: 0, Fail: v}
		}
	}
	l := line{
		Ts:     time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Header: n.header,
		Sent:   snap.SentTotal,
		Ok:     snap.OkTotal,
		Fail:   snap.FailTotal,
		RpsNow: snap.RpsNow,
		Read:   read,
	}
	_ = enc.Encode(l)
}

func (n *ndjsonOutput) Stop() {
	n.stopOnce.Do(func() {
		close(n.stopCh)
	})
}

func (n *ndjsonOutput) Wait() {
	n.wg.Wait()
}

func (n *ndjsonOutput) FinalSummary(snap metrics.Snapshot) {
	read := make(map[string]readMethodStats, len(snap.ReadCalls))
	for k, v := range snap.ReadCalls {
		read[k] = readMethodStats{Ok: v, Fail: snap.ReadFails[k]}
	}
	for k, v := range snap.ReadFails {
		if _, exists := read[k]; !exists {
			read[k] = readMethodStats{Ok: 0, Fail: v}
		}
	}
	sl := summaryLine{
		Event: "summary",
		Ts:    time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Sent:  snap.SentTotal,
		Ok:    snap.OkTotal,
		Fail:  snap.FailTotal,
		Read:  read,
	}
	enc := json.NewEncoder(n.w)
	_ = enc.Encode(sl)
	fmt.Fprintf(n.outW, "EVM-HIVE DONE: sent=%d ok=%d fail=%d\n", snap.SentTotal, snap.OkTotal, snap.FailTotal)
}
