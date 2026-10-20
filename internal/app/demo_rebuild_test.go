package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
)

func TestPublishedDemoRebuildsInTemporaryVault(t *testing.T) {
	copy := filepath.Join(t.TempDir(), "vault")
	if err := os.CopyFS(copy, os.DirFS(filepath.Join("..", "..", "demos", "haca-2025-vault"))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := catalogue.Open(ctx, copy, 768)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := RebuildCatalogue(ctx, db, copy)
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceCount != 66 || result.NoteCount != 344 {
		t.Fatalf("unexpected rebuilt demo catalogue: %+v", result)
	}
	if verified, err := vault.Verify(copy); err != nil || verified.Status != "healthy" {
		t.Fatalf("rebuilt demo vault is invalid: %+v, %v", verified, err)
	}
}
