package readrpc

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/danal/evm-hive/internal/config"
)

// RpcCaller abstracts rpc.Client for testing.
type RpcCaller interface {
	CallContext(ctx context.Context, result any, method string, args ...any) error
}

// ReadMetrics is the subset of runner.Metrics used by the scheduler.
// Defining it here breaks the import cycle between readrpc and runner.
type ReadMetrics interface {
	RecordReadOk(method string)
	RecordReadFail(method string)
}

// Scheduler owns one goroutine per task. Each goroutine ticks at task.IntervalMs,
// resolves args, calls the RPC method, and records metrics.
type Scheduler struct {
	client   RpcCaller
	resolver *Resolver
	tasks    []config.ReadRpcTask
	metrics  ReadMetrics
}

// NewScheduler constructs a Scheduler.
func NewScheduler(client RpcCaller, resolver *Resolver, tasks []config.ReadRpcTask, metrics ReadMetrics) *Scheduler {
	return &Scheduler{
		client:   client,
		resolver: resolver,
		tasks:    tasks,
		metrics:  metrics,
	}
}

// Start spawns one goroutine per task. Returns a wait-func that blocks until all goroutines exit.
func (s *Scheduler) Start(ctx context.Context) (wait func()) {
	var wg sync.WaitGroup
	for _, task := range s.tasks {
		task := task // capture
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.runTask(ctx, task)
		}()
	}
	return wg.Wait
}

func (s *Scheduler) runTask(ctx context.Context, task config.ReadRpcTask) {
	ticker := time.NewTicker(time.Duration(task.IntervalMs) * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.callOnce(ctx, task)
		}
	}
}

func (s *Scheduler) callOnce(ctx context.Context, task config.ReadRpcTask) {
	args, err := s.resolver.Resolve(ctx, task.Args)
	if err != nil {
		s.metrics.RecordReadFail(task.Method)
		return
	}

	var raw json.RawMessage
	if err := s.client.CallContext(ctx, &raw, task.Method, args...); err != nil {
		s.metrics.RecordReadFail(task.Method)
		return
	}
	s.metrics.RecordReadOk(task.Method)
}
