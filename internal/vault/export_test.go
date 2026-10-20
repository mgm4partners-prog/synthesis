package vault

import (
	"archive/tar"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExportContainsOnlyAuthoritativeFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"schema.md": "# Schema\n", "notes/example.md": "# Example\n", "synthesis.db": "derived",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := Export(root)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	reader := tar.NewReader(snapshot.File)
	names := []string{}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
	}
	want := []string{"notes/example.md", "schema.md", "vault.json"}
	if !reflect.DeepEqual(names, want) || snapshot.FileCount != 3 {
		t.Fatalf("export contains %v, want %v", names, want)
	}
}

func TestExportRejectsSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "secret.txt"), filepath.Join(root, "notes", "outside.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(root); err == nil {
		t.Fatal("export followed a symbolic link")
	}
}
