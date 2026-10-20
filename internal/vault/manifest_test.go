package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestManifestRoundTripAndProcessOwnership(t *testing.T) {
	root := t.TempDir()
	created, err := EnsureManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	again, err := EnsureManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if created != again {
		t.Fatalf("existing vault identity changed: %+v != %+v", created, again)
	}
	first, err := AcquireProcessLock(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	if _, err := AcquireProcessLock(context.Background(), root); !errors.Is(err, ErrAlreadyOpen) {
		t.Fatalf("second owner: got %v; want ErrAlreadyOpen", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireProcessLock(context.Background(), root)
	if err != nil {
		t.Fatalf("reacquire released lock: %v", err)
	}
	defer second.Release()
}

func TestManifestRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte(`{"formatVersion":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "vault.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(root); err == nil {
		t.Fatal("symlinked manifest accepted")
	}
}
