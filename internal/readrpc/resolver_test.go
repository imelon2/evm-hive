package readrpc

import (
	"context"
	"strings"
	"testing"
)

// fakeHead is a HeadProvider for tests.
type fakeHead struct {
	blockNum uint64
	err      error
}

func (f *fakeHead) LatestBlockNumber(_ context.Context) (uint64, error) {
	return f.blockNum, f.err
}

func TestResolveLatest(t *testing.T) {
	r := NewResolver("seed", &fakeHead{blockNum: 100}, nil)
	args := map[string]any{
		"positional": []any{"{{latest}}"},
	}
	got, err := r.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 || got[0] != "latest" {
		t.Fatalf("expected [\"latest\"], got %v", got)
	}
}

func TestResolveLatestMinusN(t *testing.T) {
	r := NewResolver("seed", &fakeHead{blockNum: 1000}, nil)
	args := map[string]any{
		"positional": []any{"{{latest-10}}"},
	}
	got, err := r.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 1000 - 10 = 990 = 0x3de
	if len(got) != 1 || got[0] != "0x3de" {
		t.Fatalf("expected [\"0x3de\"], got %v", got)
	}
}

func TestResolveRandomBlockInLastK_Reproducible(t *testing.T) {
	head := &fakeHead{blockNum: 500}
	args := map[string]any{
		"positional": []any{"{{randomBlockInLastK}}", "{{randomBlockInLastK}}", "{{randomBlockInLastK}}"},
		"inLastK":    float64(50),
	}

	r1 := NewResolver("same-seed", head, nil)
	got1, err := r1.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("r1 unexpected error: %v", err)
	}

	r2 := NewResolver("same-seed", head, nil)
	got2, err := r2.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("r2 unexpected error: %v", err)
	}

	if len(got1) != len(got2) {
		t.Fatalf("length mismatch: %d vs %d", len(got1), len(got2))
	}
	for i := range got1 {
		if got1[i] != got2[i] {
			t.Errorf("index %d: %v != %v", i, got1[i], got2[i])
		}
	}
}

func TestResolveRandomBlockInLastK_DifferentSeedDiffers(t *testing.T) {
	head := &fakeHead{blockNum: 10000}
	args := map[string]any{
		"positional": []any{
			"{{randomBlockInLastK}}", "{{randomBlockInLastK}}", "{{randomBlockInLastK}}",
			"{{randomBlockInLastK}}", "{{randomBlockInLastK}}", "{{randomBlockInLastK}}",
			"{{randomBlockInLastK}}", "{{randomBlockInLastK}}", "{{randomBlockInLastK}}",
			"{{randomBlockInLastK}}",
		},
		"inLastK": float64(1000),
	}

	r1 := NewResolver("seed-alpha", head, nil)
	got1, err := r1.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("r1 unexpected error: %v", err)
	}

	r2 := NewResolver("seed-beta", head, nil)
	got2, err := r2.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("r2 unexpected error: %v", err)
	}

	atLeastOneDiffers := false
	for i := range got1 {
		if got1[i] != got2[i] {
			atLeastOneDiffers = true
			break
		}
	}
	if !atLeastOneDiffers {
		t.Error("expected different seeds to produce different random sequences, but all 10 values were identical")
	}
}

func TestResolveFromConfig(t *testing.T) {
	staticConfig := map[string]string{
		"myTopic": "0xaabbcc",
	}
	r := NewResolver("seed", &fakeHead{blockNum: 0}, staticConfig)
	args := map[string]any{
		"positional": []any{"{{fromConfig:myTopic}}"},
	}
	got, err := r.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 || got[0] != "0xaabbcc" {
		t.Fatalf("expected [\"0xaabbcc\"], got %v", got)
	}
}

func TestResolveRecursiveNestedStructure(t *testing.T) {
	r := NewResolver("seed", &fakeHead{blockNum: 100}, nil)
	// getLogs-style: positional: [{fromBlock: "{{latest-10}}", toBlock: "{{latest}}"}]
	args := map[string]any{
		"positional": []any{
			map[string]any{
				"fromBlock": "{{latest-10}}",
				"toBlock":   "{{latest}}",
			},
		},
	}
	got, err := r.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 element, got %d", len(got))
	}
	m, ok := got[0].(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T", got[0])
	}
	// 100 - 10 = 90 = 0x5a
	if m["fromBlock"] != "0x5a" {
		t.Errorf("fromBlock: expected 0x5a, got %v", m["fromBlock"])
	}
	if m["toBlock"] != "latest" {
		t.Errorf("toBlock: expected latest, got %v", m["toBlock"])
	}
}

func TestResolveNonStringPassthrough(t *testing.T) {
	r := NewResolver("seed", &fakeHead{blockNum: 0}, nil)
	args := map[string]any{
		"positional": []any{42, false, 3.14},
	}
	got, err := r.Resolve(context.Background(), args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 elements, got %d", len(got))
	}
	if got[0] != 42 {
		t.Errorf("expected 42, got %v", got[0])
	}
	if got[1] != false {
		t.Errorf("expected false, got %v", got[1])
	}
	if got[2] != 3.14 {
		t.Errorf("expected 3.14, got %v", got[2])
	}
}

func TestResolveMissingFromConfigKey(t *testing.T) {
	r := NewResolver("seed", &fakeHead{blockNum: 0}, map[string]string{})
	args := map[string]any{
		"positional": []any{"{{fromConfig:missingKey}}"},
	}
	_, err := r.Resolve(context.Background(), args)
	if err == nil {
		t.Fatal("expected error for missing fromConfig key, got nil")
	}
	expected := "missingKey"
	if !strings.Contains(err.Error(), expected) {
		t.Errorf("expected error to mention %q, got: %v", expected, err)
	}
}
