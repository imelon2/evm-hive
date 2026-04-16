package teatui

import (
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/danal/evm-hive/internal/events"
	"github.com/danal/evm-hive/internal/latency"
	"github.com/danal/evm-hive/internal/metrics"
)

// fakeSingle implements SingleSource.
type fakeSingle struct {
	mu           sync.Mutex
	snap         metrics.Snapshot
	sent         uint64
	taskElapsed  time.Duration
	snapshotHits int
}

func (f *fakeSingle) Sent() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent
}

func (f *fakeSingle) CurrentTaskElapsed() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.taskElapsed
}

func (f *fakeSingle) Snapshot() metrics.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshotHits++
	return f.snap
}

func (f *fakeSingle) set(snap metrics.Snapshot, sent uint64) {
	f.mu.Lock()
	f.snap = snap
	f.sent = sent
	f.mu.Unlock()
}

// fakeMulti implements MultiSource.
type fakeMulti struct {
	mu      sync.Mutex
	snap    metrics.Snapshot
	labels  []string
	sents   []uint64
	oks     []uint64
	fails   []uint64
	taskEl  []time.Duration
	maxTask time.Duration
}

func (f *fakeMulti) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.labels)
}

func (f *fakeMulti) Snapshot() metrics.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}

func (f *fakeMulti) Aggregate() (sent, ok, fail uint64, maxTaskElapsed time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sents {
		sent += s
	}
	for _, o := range f.oks {
		ok += o
	}
	for _, x := range f.fails {
		fail += x
	}
	return sent, ok, fail, f.maxTask
}

func (f *fakeMulti) WalletView(i int) (label string, sent, ok, fail uint64, taskElapsed time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.labels[i], f.sents[i], f.oks[i], f.fails[i], f.taskEl[i]
}

// fakeChain implements ChainSource.
type fakeChain struct {
	head *types.Header
	tip  *big.Int
	gp   *big.Int
	age  time.Duration
}

func (c *fakeChain) Head() *types.Header         { return c.head }
func (c *fakeChain) GasTipCap() *big.Int         { return c.tip }
func (c *fakeChain) GasPrice() *big.Int          { return c.gp }
func (c *fakeChain) LastFetchAge() time.Duration { return c.age }

// ── tests ────────────────────────────────────────────────────────────────────

func TestModelUpdate_TickRefreshesSnapshot(t *testing.T) {
	src := &fakeSingle{}
	src.set(metrics.Snapshot{SentTotal: 10, OkTotal: 10, RpsNow: 5}, 10)
	m := newModel(Config{Mode: ModeSingle, Label: "w", Total: 100, RefreshMs: 50, Single: src})

	out, cmd := m.Update(tickMsg(time.Now()))
	m = out.(Model)

	if m.snap.SentTotal != 10 {
		t.Errorf("snap not refreshed: SentTotal=%d, want 10", m.snap.SentTotal)
	}
	if src.snapshotHits == 0 {
		t.Error("Snapshot() not called during tick refresh")
	}
	if cmd == nil {
		t.Error("tick cmd should be returned to schedule next refresh")
	}
}

func TestModelUpdate_KeyCtrlCQuits(t *testing.T) {
	m := newModel(Config{Mode: ModeSingle, Label: "w", Single: &fakeSingle{}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("ctrl+c should return tea.Quit cmd, got nil")
	}
	// Can't easily assert tea.Quit identity; calling the cmd returns tea.QuitMsg.
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Errorf("ctrl+c cmd returned %T, want tea.QuitMsg", msg)
	}
}

func TestModelView_SingleMode_RendersAllSections(t *testing.T) {
	src := &fakeSingle{}
	src.set(metrics.Snapshot{
		SentTotal: 50, OkTotal: 45, FailTotal: 5,
		RpsNow: 12.5, RpsAvg: 10.0, RpsPeak: 15.0,
	}, 50)
	chain := &fakeChain{
		head: &types.Header{Number: big.NewInt(777), BaseFee: big.NewInt(1_000_000_000)},
		tip:  big.NewInt(500_000_000),
		gp:   big.NewInt(2_000_000_000),
		age:  2 * time.Second,
	}
	m := newModel(Config{
		Mode: ModeSingle, Label: "0xabcd..1234", Total: 100,
		RefreshMs: 50, Single: src, Chain: chain,
	})
	out, _ := m.Update(tickMsg(time.Now()))
	m = out.(Model)

	v := m.View()
	for _, want := range []string{
		"0xabcd..1234",
		"RPS",
		"now 12.5",
		"90.00%",
		"Chain",
		"#777",
		"BaseFee",
		"1.00 gwei",
		"Elapsed",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("View missing %q; got:\n%s", want, v)
		}
	}
}

func TestModelView_MultiMode_Truncation(t *testing.T) {
	const k = 10
	labels := make([]string, k)
	sents := make([]uint64, k)
	oks := make([]uint64, k)
	fails := make([]uint64, k)
	taskEl := make([]time.Duration, k)
	for i := 0; i < k; i++ {
		labels[i] = "wallet_" + string(rune('0'+i))
	}
	src := &fakeMulti{
		labels: labels, sents: sents, oks: oks, fails: fails, taskEl: taskEl,
		snap: metrics.Snapshot{SentTotal: 100, OkTotal: 98, FailTotal: 2, RpsAvg: 20, RpsPeak: 25},
	}
	m := newModel(Config{
		Mode: ModeMulti, Labels: labels, Total: 100,
		RefreshMs: 50, Multi: src,
	})
	out, _ := m.Update(tickMsg(time.Now()))
	m = out.(Model)
	v := m.View()

	// Top 3 and bottom 3 present.
	for _, i := range []int{0, 1, 2, 7, 8, 9} {
		if !strings.Contains(v, labels[i]) {
			t.Errorf("View missing label %q", labels[i])
		}
	}
	// Middle 4 absent.
	for _, i := range []int{3, 4, 5, 6} {
		if strings.Contains(v, labels[i]) {
			t.Errorf("View should NOT contain label %q", labels[i])
		}
	}
	if !strings.Contains(v, "...") {
		t.Error("View missing ellipsis row")
	}
}

// fakeEvents implements EventSource.
type fakeEvents struct {
	mu   sync.Mutex
	list []events.Event
}

func (f *fakeEvents) Snapshot() []events.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]events.Event, len(f.list))
	copy(out, f.list)
	return out
}

func (f *fakeEvents) set(list []events.Event) {
	f.mu.Lock()
	f.list = list
	f.mu.Unlock()
}

// fakeLatency implements LatencySource.
type fakeLatency struct {
	snap latency.Snapshot
}

func (f *fakeLatency) Snapshot() latency.Snapshot { return f.snap }

func TestModelView_EventsSection(t *testing.T) {
	src := &fakeSingle{}
	src.set(metrics.Snapshot{SentTotal: 5, OkTotal: 5}, 5)
	ev := &fakeEvents{}
	ev.set([]events.Event{
		{Timestamp: time.Now(), Severity: events.SeverityWarn, Source: "w0", Message: "alpha"},
		{Timestamp: time.Now(), Severity: events.SeverityErr, Source: "w0", Message: "beta"},
		{Timestamp: time.Now(), Severity: events.SeverityInfo, Source: "w0", Message: "gamma"},
	})
	m := newModel(Config{Mode: ModeSingle, Label: "w", Total: 10, RefreshMs: 50, Single: src, Events: ev})
	out, _ := m.Update(tickMsg(time.Now()))
	m = out.(Model)

	v := m.View()
	for _, want := range []string{"alpha", "beta", "gamma", "Events"} {
		if !strings.Contains(v, want) {
			t.Errorf("View missing %q; got:\n%s", want, v)
		}
	}
}

func TestModelView_EventsTruncatedTo5(t *testing.T) {
	src := &fakeSingle{}
	src.set(metrics.Snapshot{SentTotal: 5, OkTotal: 5}, 5)
	ev := &fakeEvents{}
	var list []events.Event
	for i := 1; i <= 7; i++ {
		list = append(list, events.Event{Timestamp: time.Now(), Severity: events.SeverityInfo, Source: "w", Message: "msg" + string(rune('0'+i))})
	}
	ev.set(list)
	m := newModel(Config{Mode: ModeSingle, Label: "w", Total: 10, RefreshMs: 50, Single: src, Events: ev})
	out, _ := m.Update(tickMsg(time.Now()))
	m = out.(Model)

	v := m.View()
	// Only the last 5 ("msg3".."msg7") should appear.
	for _, want := range []string{"msg3", "msg4", "msg5", "msg6", "msg7"} {
		if !strings.Contains(v, want) {
			t.Errorf("View missing %q", want)
		}
	}
	for _, notWant := range []string{"msg1", "msg2"} {
		if strings.Contains(v, notWant) {
			t.Errorf("View should NOT contain %q", notWant)
		}
	}
}

func TestModelView_LatencySection(t *testing.T) {
	src := &fakeSingle{}
	src.set(metrics.Snapshot{SentTotal: 5, OkTotal: 5}, 5)

	// With samples.
	lat := &fakeLatency{snap: latency.Snapshot{
		P50: 120 * time.Millisecond, P95: 400 * time.Millisecond, Max: 900 * time.Millisecond, Count: 42,
	}}
	m := newModel(Config{Mode: ModeSingle, Label: "w", Total: 10, RefreshMs: 50, Single: src, Latency: lat})
	out, _ := m.Update(tickMsg(time.Now()))
	m = out.(Model)
	v := m.View()
	for _, want := range []string{"Latency", "p50", "120.0ms", "p95", "400.0ms", "42 samples"} {
		if !strings.Contains(v, want) {
			t.Errorf("View missing %q", want)
		}
	}

	// Zero samples → latency line omitted.
	lat0 := &fakeLatency{snap: latency.Snapshot{Count: 0}}
	m2 := newModel(Config{Mode: ModeSingle, Label: "w", Total: 10, RefreshMs: 50, Single: src, Latency: lat0})
	out2, _ := m2.Update(tickMsg(time.Now()))
	m2 = out2.(Model)
	v2 := m2.View()
	if !strings.Contains(v2, "Latency") {
		t.Error("Latency section should appear even when Count=0 (with placeholder)")
	}
	if !strings.Contains(v2, "waiting...") {
		t.Error("Latency section should show 'waiting...' when Count=0")
	}
}

func TestModelView_ChainAbsent(t *testing.T) {
	src := &fakeSingle{}
	src.set(metrics.Snapshot{SentTotal: 5, OkTotal: 5}, 5)

	// Case 1: no ChainSource.
	m := newModel(Config{Mode: ModeSingle, Label: "w", Total: 10, RefreshMs: 50, Single: src})
	out, _ := m.Update(tickMsg(time.Now()))
	m = out.(Model)
	if strings.Contains(m.View(), "Chain") {
		t.Error("View should not contain chain line when Chain=nil")
	}

	// Case 2: ChainSource but Head()=nil.
	chain := &fakeChain{head: nil}
	m2 := newModel(Config{Mode: ModeSingle, Label: "w", Total: 10, RefreshMs: 50, Single: src, Chain: chain})
	out2, _ := m2.Update(tickMsg(time.Now()))
	m2 = out2.(Model)
	if strings.Contains(m2.View(), "Chain") {
		t.Error("View should not contain chain line when Head()=nil")
	}
}
