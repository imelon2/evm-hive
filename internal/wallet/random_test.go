package wallet

import (
	"bufio"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
)

func TestGenerateRandomDistinct(t *testing.T) {
	batch1, err := GenerateRandom(50)
	if err != nil {
		t.Fatalf("GenerateRandom(50) first: %v", err)
	}
	if len(batch1) != 50 {
		t.Fatalf("expected 50 wallets, got %d", len(batch1))
	}

	addrs1 := make(map[string]struct{}, 50)
	for _, w := range batch1 {
		raw := crypto.FromECDSA(w.PrivateKey())
		if len(raw) != 32 {
			t.Errorf("private key byte length = %d, want 32", len(raw))
		}
		addr := w.Address().Hex()
		if _, dup := addrs1[addr]; dup {
			t.Errorf("duplicate address in batch1: %s", addr)
		}
		addrs1[addr] = struct{}{}
	}

	batch2, err := GenerateRandom(50)
	if err != nil {
		t.Fatalf("GenerateRandom(50) second: %v", err)
	}
	for _, w := range batch2 {
		addr := w.Address().Hex()
		if _, overlap := addrs1[addr]; overlap {
			t.Errorf("address from batch2 overlaps batch1: %s", addr)
		}
	}
}

func TestGenerateRandomRejectsInvalidN(t *testing.T) {
	if _, err := GenerateRandom(0); err == nil {
		t.Error("GenerateRandom(0) should return error")
	}
	if _, err := GenerateRandom(-1); err == nil {
		t.Error("GenerateRandom(-1) should return error")
	}
	if _, err := GenerateRandom(100_001); err == nil {
		t.Error("GenerateRandom(100001) should return error")
	}
}

func TestWritePoolAppendPreservesPrior(t *testing.T) {
	dir := t.TempDir()
	addrPath := filepath.Join(dir, "address")
	keyPath := filepath.Join(dir, "privatekey")

	batch1, err := GenerateRandom(5)
	if err != nil {
		t.Fatalf("GenerateRandom(5): %v", err)
	}
	if err := WritePool(addrPath, keyPath, batch1, true); err != nil {
		t.Fatalf("WritePool batch1: %v", err)
	}

	firstAddrs := make([]string, 5)
	for i, w := range batch1 {
		firstAddrs[i] = w.Address().Hex()
	}

	batch2, err := GenerateRandom(3)
	if err != nil {
		t.Fatalf("GenerateRandom(3): %v", err)
	}
	if err := WritePool(addrPath, keyPath, batch2, false); err != nil {
		t.Fatalf("WritePool batch2 (append): %v", err)
	}

	lines := readLines(t, addrPath)
	if len(lines) != 8 {
		t.Fatalf("expected 8 address lines, got %d", len(lines))
	}
	for i, want := range firstAddrs {
		if lines[i] != want {
			t.Errorf("line %d: got %q, want %q", i, lines[i], want)
		}
	}

	keyLines := readLines(t, keyPath)
	if len(keyLines) != 8 {
		t.Fatalf("expected 8 key lines, got %d", len(keyLines))
	}
	// Verify key format: 0x + 64 hex chars.
	for i, kl := range keyLines {
		if !strings.HasPrefix(kl, "0x") || len(kl) != 66 {
			t.Errorf("key line %d malformed: %q", i, kl)
		}
		if _, err := hex.DecodeString(kl[2:]); err != nil {
			t.Errorf("key line %d not valid hex: %v", i, err)
		}
	}
}

func TestWritePoolOverwriteTruncates(t *testing.T) {
	dir := t.TempDir()
	addrPath := filepath.Join(dir, "address")
	keyPath := filepath.Join(dir, "privatekey")

	batch1, err := GenerateRandom(5)
	if err != nil {
		t.Fatalf("GenerateRandom(5): %v", err)
	}
	if err := WritePool(addrPath, keyPath, batch1, true); err != nil {
		t.Fatalf("WritePool batch1: %v", err)
	}

	batch2, err := GenerateRandom(3)
	if err != nil {
		t.Fatalf("GenerateRandom(3): %v", err)
	}
	if err := WritePool(addrPath, keyPath, batch2, true); err != nil {
		t.Fatalf("WritePool batch2 (overwrite): %v", err)
	}

	addrLines := readLines(t, addrPath)
	keyLines := readLines(t, keyPath)
	if len(addrLines) != 3 {
		t.Fatalf("expected 3 address lines after overwrite, got %d", len(addrLines))
	}
	if len(keyLines) != 3 {
		t.Fatalf("expected 3 key lines after overwrite, got %d", len(keyLines))
	}
	for i, w := range batch2 {
		if addrLines[i] != w.Address().Hex() {
			t.Errorf("addr line %d: got %q, want %q", i, addrLines[i], w.Address().Hex())
		}
	}
}

func TestWritePoolFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file permission check not applicable on Windows")
	}
	dir := t.TempDir()
	addrPath := filepath.Join(dir, "address")
	keyPath := filepath.Join(dir, "privatekey")

	pool, err := GenerateRandom(2)
	if err != nil {
		t.Fatalf("GenerateRandom(2): %v", err)
	}
	if err := WritePool(addrPath, keyPath, pool, true); err != nil {
		t.Fatalf("WritePool: %v", err)
	}

	for _, path := range []string{addrPath, keyPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s: mode = %o, want 600", path, perm)
		}
	}
}

func TestWritePoolAddressAndKeyLineCountsMatch(t *testing.T) {
	dir := t.TempDir()
	addrPath := filepath.Join(dir, "address")
	keyPath := filepath.Join(dir, "privatekey")

	pool, err := GenerateRandom(7)
	if err != nil {
		t.Fatalf("GenerateRandom(7): %v", err)
	}
	if err := WritePool(addrPath, keyPath, pool, true); err != nil {
		t.Fatalf("WritePool: %v", err)
	}

	addrLines := readLines(t, addrPath)
	keyLines := readLines(t, keyPath)
	if len(addrLines) != len(pool) {
		t.Errorf("address lines = %d, want %d", len(addrLines), len(pool))
	}
	if len(keyLines) != len(pool) {
		t.Errorf("key lines = %d, want %d", len(keyLines), len(pool))
	}
	if len(addrLines) != len(keyLines) {
		t.Errorf("address lines %d != key lines %d", len(addrLines), len(keyLines))
	}
}

// readLines returns non-empty lines from a file.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := sc.Text(); line != "" {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return lines
}
