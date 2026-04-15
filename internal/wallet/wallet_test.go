package wallet

import (
	"context"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

// The canonical hardhat/anvil test mnemonic.
const testMnemonic = "test test test test test test test test test test test junk"

// knownAddress0 is the well-known first derived address for testMnemonic.
const knownAddress0 = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"

func TestDeterministicDerivation(t *testing.T) {
	ws1, err := Generate(testMnemonic, 5)
	if err != nil {
		t.Fatalf("first Generate: %v", err)
	}
	ws2, err := Generate(testMnemonic, 5)
	if err != nil {
		t.Fatalf("second Generate: %v", err)
	}
	if len(ws1) != 5 || len(ws2) != 5 {
		t.Fatalf("expected 5 wallets each, got %d and %d", len(ws1), len(ws2))
	}

	// Golden assertion on index 0.
	want := common.HexToAddress(knownAddress0)
	if ws1[0].Address() != want {
		t.Errorf("index 0 address = %s, want %s", ws1[0].Address().Hex(), want.Hex())
	}

	// All addresses must be identical between the two calls.
	for i := range ws1 {
		if ws1[i].Address() != ws2[i].Address() {
			t.Errorf("index %d: %s != %s", i, ws1[i].Address().Hex(), ws2[i].Address().Hex())
		}
	}
}

func TestGenerateSize(t *testing.T) {
	ws, err := Generate(testMnemonic, 2000)
	if err != nil {
		t.Fatalf("Generate(2000): %v", err)
	}
	if len(ws) != 2000 {
		t.Fatalf("expected 2000 wallets, got %d", len(ws))
	}

	if _, err := Generate(testMnemonic, 0); err == nil {
		t.Error("Generate(0) should have returned an error")
	}
	if _, err := Generate(testMnemonic, -1); err == nil {
		t.Error("Generate(-1) should have returned an error")
	}
}

// mockClient is a fake Ethereum client that always returns a fixed nonce.
type mockClient struct {
	nonce uint64
}

func (m *mockClient) PendingNonceAt(_ context.Context, _ common.Address) (uint64, error) {
	return m.nonce, nil
}

func TestNonceTrackerMonotonic(t *testing.T) {
	const total = 1000
	const goroutines = 10

	var nt NonceTracker
	// Seed at 0.
	if err := nt.Init(context.Background(), &mockClient{nonce: 0}, common.Address{}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	seen := make([]bool, total)
	var mu sync.Mutex
	var wg sync.WaitGroup

	perGoroutine := total / goroutines
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				v := nt.Next()
				mu.Lock()
				if v >= uint64(total) {
					t.Errorf("nonce %d out of range [0, %d)", v, total)
				} else if seen[v] {
					t.Errorf("duplicate nonce %d", v)
				} else {
					seen[v] = true
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if got := nt.Current(); got != uint64(total) {
		t.Errorf("Current() = %d, want %d", got, total)
	}

	// Verify all values 0..999 were produced exactly once.
	for i, s := range seen {
		if !s {
			t.Errorf("nonce %d was never produced", i)
		}
	}
}

func TestNonceTrackerRollback(t *testing.T) {
	var nt NonceTracker
	if err := nt.Init(context.Background(), &mockClient{nonce: 5}, common.Address{}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	n0 := nt.Next() // 5
	if n0 != 5 {
		t.Fatalf("Next() = %d, want 5", n0)
	}
	n1 := nt.Next() // 6
	if n1 != 6 {
		t.Fatalf("Next() = %d, want 6", n1)
	}

	nt.Rollback() // decrement: current becomes 6 again

	n2 := nt.Next() // should return 6, not 7
	if n2 != 6 {
		t.Errorf("after Rollback, Next() = %d, want 6", n2)
	}
}

func TestNonceTrackerRollbackNoOpAtInit(t *testing.T) {
	var nt NonceTracker
	if err := nt.Init(context.Background(), &mockClient{nonce: 5}, common.Address{}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Rollback immediately — must be a no-op because Next() was never called.
	nt.Rollback()

	n := nt.Next()
	if n != 5 {
		t.Errorf("after Rollback at init, Next() = %d, want 5", n)
	}
}

func TestNonceTrackerRollbackRace(t *testing.T) {
	var nt NonceTracker
	if err := nt.Init(context.Background(), &mockClient{nonce: 0}, common.Address{}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	const goroutines = 10
	const ops = 100
	var wg sync.WaitGroup
	wg.Add(goroutines * 2)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < ops; j++ {
				nt.Next()
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < ops; j++ {
				nt.Rollback()
			}
		}()
	}
	wg.Wait()
	// Just verify no race — no assertion on final value needed.
}

func TestNonceTrackerInitOverwrites(t *testing.T) {
	var nt NonceTracker

	if err := nt.Init(context.Background(), &mockClient{nonce: 42}, common.Address{}); err != nil {
		t.Fatalf("first Init: %v", err)
	}
	if got := nt.Current(); got != 42 {
		t.Fatalf("after first Init: Current() = %d, want 42", got)
	}

	if err := nt.Init(context.Background(), &mockClient{nonce: 100}, common.Address{}); err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if got := nt.Current(); got != 100 {
		t.Fatalf("after second Init: Current() = %d, want 100", got)
	}
}

func TestGenerateFromRawSeed(t *testing.T) {
	const seed = "mydeterministicseed123"

	ws1, err := Generate(seed, 3)
	if err != nil {
		t.Fatalf("first Generate: %v", err)
	}
	ws2, err := Generate(seed, 3)
	if err != nil {
		t.Fatalf("second Generate: %v", err)
	}

	// Same seed → same addresses.
	for i := range ws1 {
		if ws1[i].Address() != ws2[i].Address() {
			t.Errorf("index %d: addresses differ across calls", i)
		}
	}

	// Different seed → different addresses.
	wsDiff, err := Generate("anotherseed_xyz", 3)
	if err != nil {
		t.Fatalf("different seed Generate: %v", err)
	}
	anyDiff := false
	for i := range ws1 {
		if ws1[i].Address() != wsDiff[i].Address() {
			anyDiff = true
			break
		}
	}
	if !anyDiff {
		t.Error("different seeds produced identical addresses")
	}
}
