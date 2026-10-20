package wiki

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSchemaValidationAndInitialisation(t *testing.T) {
	root := t.TempDir()
	defaultSchema, err := EnsureSchema(root)
	if err != nil || defaultSchema != DefaultSchema || len(defaultSchema) < 200 {
		t.Fatalf("default schema: %d bytes, %v", len(defaultSchema), err)
	}
	loaded, err := LoadSchema(root)
	if err != nil || loaded != defaultSchema {
		t.Fatalf("loaded schema: %d bytes, %v", len(loaded), err)
	}
	if _, err := ValidateSchema("# Too short\n"); err == nil {
		t.Fatal("short schema accepted")
	}
	if _, err := ValidateSchema("# Title\n" + string(make([]byte, 200))); err == nil {
		t.Fatal("control characters accepted")
	}
	if err := os.Remove(filepath.Join(root, "schema.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "schema.md")); err == nil {
		if _, err := LoadSchema(root); err == nil {
			t.Fatal("symlinked schema accepted")
		}
	}
}
