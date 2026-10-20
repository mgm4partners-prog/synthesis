package vault

import (
	"path/filepath"
	"testing"
)

func TestPublishedDemoVaultRemainsReadable(t *testing.T) {
	root := filepath.Join("..", "..", "demos", "haca-2025-vault")
	result, err := Verify(root)
	if err != nil {
		t.Fatalf("published demo vault is incompatible: %v", err)
	}
	if result.Status != "healthy" || result.SourceCount != 66 || result.NoteCount != 344 {
		t.Fatalf("unexpected published demo catalogue: %+v", result)
	}
}
