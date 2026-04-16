package txlog

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNewCreatesDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub", "logs")
	l, err := New(dir, "single")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer l.Close()

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Fatalf("directory %q was not created", dir)
	}
	if !strings.HasPrefix(filepath.Base(l.Path()), "single_") {
		t.Errorf("path = %q, want prefix 'single_'", l.Path())
	}
	if !strings.HasSuffix(l.Path(), ".jsonl") {
		t.Errorf("path = %q, want suffix '.jsonl'", l.Path())
	}
}

func TestRecordWritesNDJSON(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir, "test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	records := []TxRecord{
		{Timestamp: time.Now(), Wallet: "0xaaaa..bbbb", TxHash: "0x1111", Status: "ok", LatencyMs: 120, Nonce: 1},
		{Timestamp: time.Now(), Wallet: "0xaaaa..bbbb", TxHash: "0x2222", Status: "fail", Nonce: 2, Error: "nonce too low"},
		{Timestamp: time.Now(), Wallet: "0xcccc..dddd", TxHash: "0x3333", Status: "timeout", Nonce: 3},
	}
	for _, r := range records {
		if err := l.Record(r); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	l.Close()

	f, err := os.Open(l.Path())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	var count int
	for scanner.Scan() {
		var rec TxRecord
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("line %d: json unmarshal: %v", count, err)
		}
		count++
	}
	if count != 3 {
		t.Errorf("line count = %d, want 3", count)
	}
}

func TestRecordThreadSafe(t *testing.T) {
	dir := t.TempDir()
	l, err := New(dir, "race")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer l.Close()

	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				_ = l.Record(TxRecord{Timestamp: time.Now(), Status: "ok"})
			}
		}()
	}
	wg.Wait()
}
