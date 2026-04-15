package tui

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/danal/evm-hive/internal/metrics"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type ttyOutput struct {
	header    Header
	metrics   *metrics.Metrics
	refreshMs int

	app         *tview.Application
	counterText *tview.TextView
	readTable   *tview.Table
	screen      tcell.Screen // non-nil only when set via setScreenForTest

	stopCh   chan struct{}
	appWg    sync.WaitGroup
	tickerWg sync.WaitGroup
	stopOnce sync.Once

	// drawCount is incremented each time a snapshot render is scheduled; used in tests.
	drawCount int
	drawMu    sync.Mutex
}

func newTTYOutput(header Header, metrics *metrics.Metrics, refreshMs int) *ttyOutput {
	app := tview.NewApplication()

	headerText := tview.NewTextView().
		SetText(fmt.Sprintf(
			"chainID=%s  endpoint=%s  txType=%s  txKind=%s  rateKind=%s  wallets=%d",
			header.ChainID, header.Endpoint, header.TxType,
			header.TxKind, header.RateKind, header.WalletN,
		)).
		SetDynamicColors(false).
		SetScrollable(false)

	counterText := tview.NewTextView().
		SetDynamicColors(false).
		SetScrollable(false)

	readTable := tview.NewTable().
		SetBorders(false)

	// Set table headers
	readTable.SetCell(0, 0, tview.NewTableCell("method").SetSelectable(false))
	readTable.SetCell(0, 1, tview.NewTableCell("ok").SetSelectable(false))
	readTable.SetCell(0, 2, tview.NewTableCell("fail").SetSelectable(false))

	layout := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(headerText, 1, 0, false).
		AddItem(counterText, 3, 0, false).
		AddItem(readTable, 0, 1, false)

	app.SetRoot(layout, true)

	return &ttyOutput{
		header:      header,
		metrics:     metrics,
		refreshMs:   refreshMs,
		app:         app,
		counterText: counterText,
		readTable:   readTable,
		stopCh:      make(chan struct{}),
	}
}

// setScreenForTest injects a simulation screen so tests don't need a real terminal.
func (t *ttyOutput) setScreenForTest(scr tcell.Screen) {
	t.screen = scr
}

// DrawCount returns the number of times QueueUpdateDraw was called (test hook).
func (t *ttyOutput) DrawCount() int {
	t.drawMu.Lock()
	defer t.drawMu.Unlock()
	return t.drawCount
}

func (t *ttyOutput) Start(ctx context.Context) error {
	if t.screen != nil {
		t.app.SetScreen(t.screen)
	}

	// goroutine 1: run tview event loop
	t.appWg.Add(1)
	go func() {
		defer t.appWg.Done()
		_ = t.app.Run()
	}()

	// goroutine 2: ticker that refreshes the view.
	// IMPORTANT: this goroutine calls app.Stop() as its very last action so
	// that we are guaranteed no QueueUpdateDraw is in-flight when the event
	// loop terminates. Stop() -> close(stopCh) -> ticker exits -> app.Stop().
	t.tickerWg.Add(1)
	go func() {
		defer t.tickerWg.Done()
		ticker := time.NewTicker(time.Duration(t.refreshMs) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				t.renderSnapshot()
			case <-t.stopCh:
				// stopCh is closed by Stop(); call app.Stop() now that no
				// more QueueUpdateDraw calls will be made.
				t.app.Stop()
				return
			case <-ctx.Done():
				t.stopOnce.Do(func() { close(t.stopCh) })
				t.app.Stop()
				return
			}
		}
	}()

	return nil
}

// renderSnapshot takes a metrics snapshot and synchronously queues a tview
// draw. It is only called from the ticker goroutine, so stopCh has not been
// closed yet at call time, meaning the event loop is still running.
func (t *ttyOutput) renderSnapshot() {
	snap := t.metrics.Snapshot()

	// Increment draw count before queuing (counts scheduled renders).
	t.drawMu.Lock()
	t.drawCount++
	t.drawMu.Unlock()

	t.app.QueueUpdateDraw(func() {
		t.counterText.SetText(fmt.Sprintf(
			"sent=%-8d  ok=%-8d  fail=%-8d  rps=%.1f",
			snap.SentTotal, snap.OkTotal, snap.FailTotal, snap.RpsNow,
		))

		// collect and sort method names for stable order
		methods := make([]string, 0, len(snap.ReadCalls)+len(snap.ReadFails))
		seen := make(map[string]bool)
		for k := range snap.ReadCalls {
			if !seen[k] {
				seen[k] = true
				methods = append(methods, k)
			}
		}
		for k := range snap.ReadFails {
			if !seen[k] {
				seen[k] = true
				methods = append(methods, k)
			}
		}
		sort.Strings(methods)

		// clear rows beyond header
		for t.readTable.GetRowCount() > 1 {
			t.readTable.RemoveRow(t.readTable.GetRowCount() - 1)
		}
		for i, m := range methods {
			row := i + 1
			t.readTable.SetCell(row, 0, tview.NewTableCell(m).SetSelectable(false))
			t.readTable.SetCell(row, 1, tview.NewTableCell(fmt.Sprintf("%d", snap.ReadCalls[m])).SetSelectable(false))
			t.readTable.SetCell(row, 2, tview.NewTableCell(fmt.Sprintf("%d", snap.ReadFails[m])).SetSelectable(false))
		}
	})
}

// Stop signals the ticker goroutine to exit. The ticker goroutine then calls
// app.Stop() itself, ensuring no QueueUpdateDraw is in flight at that point.
func (t *ttyOutput) Stop() {
	t.stopOnce.Do(func() {
		close(t.stopCh)
	})
}

func (t *ttyOutput) Wait() {
	t.tickerWg.Wait()
	t.appWg.Wait()
}

func (t *ttyOutput) FinalSummary(snap metrics.Snapshot) {
	fmt.Fprintf(os.Stdout,
		"EVM-HIVE DONE: sent=%d ok=%d fail=%d rps=%.1f",
		snap.SentTotal, snap.OkTotal, snap.FailTotal, snap.RpsNow,
	)
	if len(snap.ReadCalls) > 0 {
		methods := make([]string, 0, len(snap.ReadCalls))
		for k := range snap.ReadCalls {
			methods = append(methods, k)
		}
		sort.Strings(methods)
		for _, m := range methods {
			fmt.Fprintf(os.Stdout, "  %s:ok=%d,fail=%d", m, snap.ReadCalls[m], snap.ReadFails[m])
		}
	}
	fmt.Fprintln(os.Stdout)
}
