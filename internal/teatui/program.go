package teatui

import (
	"context"
	"io"
	"os"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"
)

// isTerminal is overridable for tests.
var isTerminal = func(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return isatty.IsTerminal(f.Fd())
	}
	return false
}

// New returns a Reporter. When Writer is not a TTY the reporter is a no-op so
// non-interactive runs (CI, pipes) stay clean.
func New(cfg Config) Reporter {
	if cfg.Writer == nil {
		cfg.Writer = os.Stderr
	}
	if !isTerminal(cfg.Writer) {
		return &noopReporter{}
	}
	return &bubbleReporter{cfg: cfg}
}

// ── noop ─────────────────────────────────────────────────────────────────────

type noopReporter struct{}

func (n *noopReporter) Start(_ context.Context) error { return nil }
func (n *noopReporter) Stop()                         {}
func (n *noopReporter) Wait()                         {}

// ── bubbletea-backed ─────────────────────────────────────────────────────────

type bubbleReporter struct {
	cfg  Config
	prog *tea.Program
	done chan struct{}
	once sync.Once
}

func (r *bubbleReporter) Start(ctx context.Context) error {
	m := newModel(r.cfg)
	r.prog = tea.NewProgram(m,
		tea.WithOutput(r.cfg.Writer),
		tea.WithContext(ctx),
	)
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		_, _ = r.prog.Run()
	}()
	return nil
}

func (r *bubbleReporter) Stop() {
	r.once.Do(func() {
		if r.prog != nil {
			r.prog.Quit()
		}
	})
}

func (r *bubbleReporter) Wait() {
	if r.done != nil {
		<-r.done
	}
}
