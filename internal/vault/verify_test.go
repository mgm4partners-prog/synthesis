package vault

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func TestTrackedDemoVaultVerifiesWithoutCatalogue(t *testing.T) {
	verification, err := Verify("../../demos/haca-2025-vault")
	if err != nil {
		t.Fatal(err)
	}
	if verification.Status != "healthy" || verification.SourceCount != 66 || verification.NoteCount != 344 || verification.ProvenanceCount < verification.NoteCount {
		t.Fatalf("verification = %+v", verification)
	}
}

func TestPreflightFailsBeforeCatalogueMutation(t *testing.T) {
	root := t.TempDir()
	if _, err := EnsureManifest(root); err != nil {
		t.Fatal(err)
	}
	if _, err := wiki.EnsureSchema(root); err != nil {
		t.Fatal(err)
	}
	verification, err := Verify(root)
	if err != nil || verification.Status != "healthy" || verification.NoteCount != 0 {
		t.Fatalf("empty vault: %+v %v", verification, err)
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "broken.md"), []byte("not a wiki page"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(root); err == nil {
		t.Fatal("broken wiki page passed preflight")
	}
}
