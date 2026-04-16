// Package txlog writes per-transaction NDJSON logs to disk when the --logs
// CLI flag is enabled.
package txlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// TxRecord is one NDJSON line in the log file.
type TxRecord struct {
	Timestamp time.Time `json:"ts"`
	Wallet    string    `json:"wallet"`
	TxHash    string    `json:"txHash"`
	Status    string    `json:"status"` // "ok" | "fail" | "timeout"
	LatencyMs int64     `json:"latencyMs"`
	Nonce     uint64    `json:"nonce"`
	Error     string    `json:"error,omitempty"`
}

// Logger writes TxRecords as NDJSON to a file. Thread-safe.
type Logger struct {
	mu   sync.Mutex
	file *os.File
	enc  *json.Encoder
	path string
}

// New creates a Logger that writes to <dir>/<mode>_<YYYYMMDDTHHmmss>.jsonl.
// The directory is created if it doesn't exist.
func New(dir, mode string) (*Logger, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("txlog: mkdir %q: %w", dir, err)
	}
	ts := time.Now().Format("20060102T150405")
	name := fmt.Sprintf("%s_%s.jsonl", mode, ts)
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("txlog: create %q: %w", path, err)
	}
	return &Logger{file: f, enc: json.NewEncoder(f), path: path}, nil
}

// Record writes one TxRecord as a JSON line. Safe for concurrent use.
func (l *Logger) Record(r TxRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.enc.Encode(r)
}

// Close flushes and closes the underlying file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}

// Path returns the absolute or relative file path of the log file.
func (l *Logger) Path() string {
	return l.path
}
