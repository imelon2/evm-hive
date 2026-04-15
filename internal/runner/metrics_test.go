package runner

import (
	"sync"
	"testing"
	"time"
)

func TestCountersBasic(t *testing.T) {
	m := NewMetrics()
	for i := 0; i < 1000; i++ {
		m.RecordSent()
	}
	for i := 0; i < 900; i++ {
		m.RecordOk()
	}
	for i := 0; i < 100; i++ {
		m.RecordFail()
	}
	s := m.Snapshot()
	if s.SentTotal != 1000 {
		t.Errorf("SentTotal: want 1000, got %d", s.SentTotal)
	}
	if s.OkTotal != 900 {
		t.Errorf("OkTotal: want 900, got %d", s.OkTotal)
	}
	if s.FailTotal != 100 {
		t.Errorf("FailTotal: want 100, got %d", s.FailTotal)
	}
}

func TestReadCountersPerMethod(t *testing.T) {
	m := NewMetrics()
	m.RecordReadOk("eth_blockNumber")
	m.RecordReadOk("eth_blockNumber")
	m.RecordReadOk("eth_getBalance")
	m.RecordReadFail("eth_blockNumber")
	m.RecordReadFail("eth_getBalance")
	m.RecordReadFail("eth_getBalance")

	s := m.Snapshot()

	if s.ReadCalls["eth_blockNumber"] != 2 {
		t.Errorf("ReadCalls[eth_blockNumber]: want 2, got %d", s.ReadCalls["eth_blockNumber"])
	}
	if s.ReadCalls["eth_getBalance"] != 1 {
		t.Errorf("ReadCalls[eth_getBalance]: want 1, got %d", s.ReadCalls["eth_getBalance"])
	}
	if s.ReadFails["eth_blockNumber"] != 1 {
		t.Errorf("ReadFails[eth_blockNumber]: want 1, got %d", s.ReadFails["eth_blockNumber"])
	}
	if s.ReadFails["eth_getBalance"] != 2 {
		t.Errorf("ReadFails[eth_getBalance]: want 2, got %d", s.ReadFails["eth_getBalance"])
	}
}

func TestReadCountersConcurrent(t *testing.T) {
	m := NewMetrics()
	const goroutines = 10
	const opsEach = 1000
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < opsEach; j++ {
				m.RecordReadOk("eth_call")
			}
		}()
	}
	wg.Wait()
	s := m.Snapshot()
	want := uint64(goroutines * opsEach)
	if s.ReadCalls["eth_call"] != want {
		t.Errorf("ReadCalls[eth_call]: want %d, got %d", want, s.ReadCalls["eth_call"])
	}
}

func TestRpsWindowNoRecentActivity(t *testing.T) {
	m := NewMetrics()
	s := m.Snapshot()
	if s.RpsNow != 0 {
		t.Errorf("RpsNow on fresh Metrics: want 0, got %f", s.RpsNow)
	}
}

func TestRpsWindowBurst(t *testing.T) {
	m := NewMetrics()
	const n = 5000
	for i := 0; i < n; i++ {
		m.RecordSent()
	}
	s := m.Snapshot()
	if s.RpsNow < 1000 {
		t.Errorf("RpsNow after burst of %d in <100ms: want >= 1000, got %f", n, s.RpsNow)
	}
}

func TestRpsWindowDecays(t *testing.T) {
	m := NewMetrics()
	for i := 0; i < 1000; i++ {
		m.RecordSent()
	}
	time.Sleep(1200 * time.Millisecond)
	s := m.Snapshot()
	if s.RpsNow > 10 {
		t.Errorf("RpsNow after 1200ms sleep: want <= 10, got %f", s.RpsNow)
	}
}

func TestSnapshotImmutable(t *testing.T) {
	m := NewMetrics()
	m.RecordReadOk("eth_chainId")
	s1 := m.Snapshot()

	// record more after snapshot
	m.RecordReadOk("eth_chainId")
	m.RecordReadOk("eth_chainId")
	m.RecordReadFail("eth_chainId")

	// s1 must reflect state at snapshot time
	if s1.ReadCalls["eth_chainId"] != 1 {
		t.Errorf("s1.ReadCalls[eth_chainId]: want 1 (snapshot value), got %d", s1.ReadCalls["eth_chainId"])
	}
	if len(s1.ReadFails) != 0 {
		t.Errorf("s1.ReadFails: want empty at snapshot time, got %v", s1.ReadFails)
	}

	// s2 should see the updated values
	s2 := m.Snapshot()
	if s2.ReadCalls["eth_chainId"] != 3 {
		t.Errorf("s2.ReadCalls[eth_chainId]: want 3, got %d", s2.ReadCalls["eth_chainId"])
	}
	if s2.ReadFails["eth_chainId"] != 1 {
		t.Errorf("s2.ReadFails[eth_chainId]: want 1, got %d", s2.ReadFails["eth_chainId"])
	}
}
