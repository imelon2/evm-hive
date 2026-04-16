package events

import (
	"sync"
	"testing"
	"time"
)

func TestSeverityString(t *testing.T) {
	cases := []struct {
		s    Severity
		want string
	}{
		{SeverityInfo, "INFO"},
		{SeverityWarn, "WARN"},
		{SeverityErr, "ERR"},
	}
	for _, c := range cases {
		if got := c.s.String(); got != c.want {
			t.Errorf("Severity(%d).String() = %q, want %q", c.s, got, c.want)
		}
	}
}

func TestPushOverflow(t *testing.T) {
	r := NewRing(3)
	for i := 1; i <= 5; i++ {
		r.Push(Event{Message: string(rune('0' + i))})
	}
	snap := r.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("Snapshot len = %d, want 3", len(snap))
	}
	want := []string{"3", "4", "5"}
	for i, e := range snap {
		if e.Message != want[i] {
			t.Errorf("snap[%d].Message = %q, want %q", i, e.Message, want[i])
		}
	}
}

func TestPushUnderCap(t *testing.T) {
	r := NewRing(10)
	for i := 1; i <= 3; i++ {
		r.Push(Event{Message: string(rune('0' + i))})
	}
	snap := r.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("Snapshot len = %d, want 3", len(snap))
	}
	if snap[0].Message != "1" || snap[2].Message != "3" {
		t.Errorf("ordering wrong: %+v", snap)
	}
}

func TestPushThreadSafe(t *testing.T) {
	r := NewRing(50)
	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				r.Push(Event{Timestamp: time.Now(), Severity: SeverityInfo, Message: "hi"})
			}
		}()
	}
	wg.Wait()
	snap := r.Snapshot()
	if len(snap) != 50 {
		t.Fatalf("Snapshot len = %d, want 50 (1000 pushes into cap=50)", len(snap))
	}
}

func TestDefaultCap(t *testing.T) {
	r := NewRing(0)
	if r.cap != defaultCap {
		t.Errorf("cap on 0 = %d, want %d", r.cap, defaultCap)
	}
}
