package wallet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testKeys are 5 distinct valid private keys (anvil test keys).
var testKeys = []string{
	"ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80",
	"59c6995e998f97a5a0044966f0945389dc9e86dae88c7a8412f4603b6b78690d",
	"5de4111afa1a4b94908f83103eb1f1706367c2e68ca870fc3fb9a804cdab365a",
	"7c852118294e51e653712a81e05800f419141751be58f605c371e15141b007a6",
	"47e179ec197488593b187f80a00eb0da91f1b9d0b13f8733639f19c30a34926a",
}

// duplicateKey is the same as testKeys[0].
const duplicateKey = "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"

func writeKeyFile(t *testing.T, lines []string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "privatekey")
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("writeKeyFile: %v", err)
	}
	return path
}

func TestLoadPrivateKeysFromFile_TopN(t *testing.T) {
	// 5 keys, n=3 → get top 3, warn logged
	path := writeKeyFile(t, testKeys)
	wallets, err := LoadPrivateKeysFromFile(path, 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wallets) != 3 {
		t.Errorf("len(wallets) = %d, want 3", len(wallets))
	}
}

func TestLoadPrivateKeysFromFile_InsufficientKeys(t *testing.T) {
	// 2 keys, n=5 → error mentioning both numbers
	path := writeKeyFile(t, testKeys[:2])
	_, err := LoadPrivateKeysFromFile(path, 5)
	if err == nil {
		t.Fatal("expected error for insufficient keys, got nil")
	}
	if !strings.Contains(err.Error(), "need 5") {
		t.Errorf("error should mention 'need 5': %v", err)
	}
	if !strings.Contains(err.Error(), "has 2") {
		t.Errorf("error should mention 'has 2': %v", err)
	}
}

func TestLoadPrivateKeysFromFile_DetectsDuplicates(t *testing.T) {
	// 3 lines where the first 2 have the same key → error mentioning duplicate address
	lines := []string{
		testKeys[0],
		duplicateKey, // same as testKeys[0]
		testKeys[1],
	}
	path := writeKeyFile(t, lines)
	_, err := LoadPrivateKeysFromFile(path, 0)
	if err == nil {
		t.Fatal("expected error for duplicate key, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		t.Errorf("error should mention 'duplicate': %v", err)
	}
}

func TestLoadPrivateKeysFromFile_SkipsBlanksAndComments(t *testing.T) {
	lines := []string{
		"",
		"# this is a comment",
		testKeys[0],
		"",
		"  # indented comment",
		testKeys[1],
		"",
	}
	path := writeKeyFile(t, lines)
	wallets, err := LoadPrivateKeysFromFile(path, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wallets) != 2 {
		t.Errorf("len(wallets) = %d, want 2 (blanks/comments should be skipped)", len(wallets))
	}
}

func TestLoadPrivateKeysFromFile_AllWhenNZero(t *testing.T) {
	path := writeKeyFile(t, testKeys)
	wallets, err := LoadPrivateKeysFromFile(path, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wallets) != len(testKeys) {
		t.Errorf("len(wallets) = %d, want %d", len(wallets), len(testKeys))
	}
}
