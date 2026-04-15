package readrpc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danal/evm-hive/internal/config"
	"github.com/danal/evm-hive/internal/metrics"
)

// fakeRpcCaller counts calls and optionally returns an error.
type fakeRpcCaller struct {
	callCount atomic.Int64
	err       error
}

func (f *fakeRpcCaller) CallContext(_ context.Context, _ any, _ string, _ ...any) error {
	f.callCount.Add(1)
	return f.err
}

// errFake is a sentinel error for tests.
var errFake = errors.New("fake rpc error")

// callCountingHead tracks how many times LatestBlockNumber is called.
type callCountingHead struct {
	count    *atomic.Int64
	blockNum uint64
}

func (h *callCountingHead) LatestBlockNumber(_ context.Context) (uint64, error) {
	h.count.Add(1)
	return h.blockNum, nil
}

func TestSchedulerFiresAtInterval(t *testing.T) {
	caller := &fakeRpcCaller{}
	metrics := metrics.New()
	head := &fakeHead{blockNum: 100}
	resolver := NewResolver("seed", head, nil)
	tasks := []config.ReadRpcTask{
		{Method: "eth_blockNumber", IntervalMs: 50, Args: map[string]any{"positional": []any{}}},
	}
	s := NewScheduler(caller, resolver, tasks, metrics)

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	wait := s.Start(ctx)
	<-ctx.Done()
	wait()

	count := caller.callCount.Load()
	if count < 4 {
		t.Errorf("expected >= 4 calls, got %d", count)
	}
	if count > 7 {
		t.Errorf("expected <= 7 calls, got %d", count)
	}
}

func TestSchedulerMultipleTasksIndependent(t *testing.T) {
	callerA := &fakeRpcCaller{}
	callerB := &fakeRpcCaller{}

	head := &fakeHead{blockNum: 100}
	resolver := NewResolver("seed", head, nil)

	taskA := config.ReadRpcTask{Method: "method_a", IntervalMs: 50, Args: map[string]any{"positional": []any{}}}
	taskB := config.ReadRpcTask{Method: "method_b", IntervalMs: 100, Args: map[string]any{"positional": []any{}}}

	metricsA := metrics.New()
	metricsB := metrics.New()

	sA := NewScheduler(callerA, resolver, []config.ReadRpcTask{taskA}, metricsA)
	sB := NewScheduler(callerB, resolver, []config.ReadRpcTask{taskB}, metricsB)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	waitA := sA.Start(ctx)
	waitB := sB.Start(ctx)
	<-ctx.Done()
	waitA()
	waitB()

	countA := callerA.callCount.Load()
	countB := callerB.callCount.Load()

	if countA < 8 {
		t.Errorf("expected A >= 8 calls, got %d", countA)
	}
	if countB < 4 {
		t.Errorf("expected B >= 4 calls, got %d", countB)
	}
	if countB >= countA {
		t.Errorf("expected B < A, got A=%d B=%d", countA, countB)
	}
}

func TestSchedulerRecordsFailuresToMetrics(t *testing.T) {
	caller := &fakeRpcCaller{err: errFake}
	metrics := metrics.New()
	head := &fakeHead{blockNum: 100}
	resolver := NewResolver("seed", head, nil)
	method := "eth_getBlockByNumber"
	tasks := []config.ReadRpcTask{
		{Method: method, IntervalMs: 20, Args: map[string]any{"positional": []any{"{{latest}}", false}}},
	}
	s := NewScheduler(caller, resolver, tasks, metrics)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	wait := s.Start(ctx)
	<-ctx.Done()
	wait()

	snap := metrics.Snapshot()
	if snap.ReadFails[method] == 0 {
		t.Errorf("expected ReadFails[%q] > 0, got 0", method)
	}
	if snap.ReadCalls[method] != 0 {
		t.Errorf("expected ReadCalls[%q] == 0, got %d", method, snap.ReadCalls[method])
	}
}

func TestSchedulerExitsOnCtxCancel(t *testing.T) {
	caller := &fakeRpcCaller{}
	metrics := metrics.New()
	head := &fakeHead{blockNum: 100}
	resolver := NewResolver("seed", head, nil)
	tasks := []config.ReadRpcTask{
		{Method: "eth_blockNumber", IntervalMs: 50, Args: map[string]any{"positional": []any{}}},
	}
	s := NewScheduler(caller, resolver, tasks, metrics)

	ctx, cancel := context.WithCancel(context.Background())
	wait := s.Start(ctx)
	cancel()

	done := make(chan struct{})
	go func() {
		wait()
		close(done)
	}()

	select {
	case <-done:
		// good
	case <-time.After(100 * time.Millisecond):
		t.Error("wait() did not return within 100ms after ctx cancel")
	}
}

func TestSchedulerUsesResolver(t *testing.T) {
	// Verify resolver is invoked each tick by using a counting HeadProvider.
	// Each tick causes Resolve -> resolveString("{{latest}}") -> LatestBlockNumber.
	var headCallCount atomic.Int64
	headProvider := &callCountingHead{count: &headCallCount, blockNum: 100}
	resolver := NewResolver("seed", headProvider, nil)

	caller := &fakeRpcCaller{}
	metrics := metrics.New()

	// Use {{latest-0}} which calls LatestBlockNumber on every Resolve invocation.
	tasks := []config.ReadRpcTask{
		{Method: "eth_blockNumber", IntervalMs: 40, Args: map[string]any{"positional": []any{"{{latest-0}}"}}},
	}
	s := NewScheduler(caller, resolver, tasks, metrics)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	wait := s.Start(ctx)
	<-ctx.Done()
	wait()

	resolveCalls := headCallCount.Load()
	if resolveCalls < 3 {
		t.Errorf("expected resolver to be called >= 3 times (once per tick), got %d", resolveCalls)
	}
}
