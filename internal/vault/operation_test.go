package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func pointer(value string) *string { return &value }

func TestOperationRecoversPartialApplyAndCompletes(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "notes", "existing.md")
	created := filepath.Join(root, "notes", "created.md")
	if err := os.WriteFile(existing, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareOperation(root, []OperationChange{
		{FilePath: existing, BeforeContent: pointer("before"), AfterContent: pointer("after")},
		{FilePath: created, BeforeContent: nil, AfterContent: pointer("new")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverPendingOperations(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(recovered) != 1 {
		t.Fatalf("recovered operations = %d", len(recovered))
	}
	content, err := os.ReadFile(created)
	if err != nil || string(content) != "new" {
		t.Fatalf("new page = %q, %v", content, err)
	}
	if err := CompleteOperation(prepared); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverPendingOperations(root); err != nil {
		t.Fatal(err)
	}
}

func TestOperationConflictFailsClosed(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "notes", "example.md")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareOperation(root, []OperationChange{{FilePath: path, BeforeContent: pointer("before"), AfterContent: pointer("after")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("external change"), 0600); err != nil {
		t.Fatal(err)
	}
	var conflict *OperationConflictError
	if err := ApplyOperation(prepared); !errors.As(err, &conflict) {
		t.Fatalf("apply conflict = %v", err)
	}
	if _, err := RecoverPendingOperations(root); !errors.As(err, &conflict) {
		t.Fatalf("recovery conflict = %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "external change" {
		t.Fatalf("conflicting page overwritten: %q, %v", content, err)
	}
}

func TestOperationRollbackRestoresOriginal(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "notes", "example.md")
	prepared, err := PrepareOperation(root, []OperationChange{{FilePath: path, BeforeContent: nil, AfterContent: pointer("new")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyOperation(prepared); err != nil {
		t.Fatal(err)
	}
	if err := RollbackOperation(prepared); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback retained new file: %v", err)
	}
	if err := CompleteOperation(prepared); err != nil {
		t.Fatal(err)
	}
}

func TestOperationRecoversInterruptedUndoAndDiscovery(t *testing.T) {
	for _, kind := range []string{"undo", "discovery"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			pagePath := filepath.Join(root, "notes", "example.md")
			if err := os.MkdirAll(filepath.Dir(pagePath), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(pagePath, []byte("before"), 0600); err != nil {
				t.Fatal(err)
			}
			changes := []OperationChange{{FilePath: pagePath, BeforeContent: pointer("before"), AfterContent: pointer("after")}}
			if kind == "undo" {
				changes = append(changes,
					OperationChange{FilePath: filepath.Join(root, "history", "accepted", "after", "000.md"), AfterContent: pointer("before")},
					OperationChange{FilePath: filepath.Join(root, "history", "accepted", "undo.json"), AfterContent: pointer("receipt")},
				)
			}
			operation, err := PrepareOperationKind(root, kind, changes)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(pagePath, []byte("after"), 0600); err != nil {
				t.Fatal(err)
			}
			recovered, err := RecoverPendingOperations(root)
			if err != nil || len(recovered) != 1 {
				t.Fatalf("recovered=%d err=%v", len(recovered), err)
			}
			for _, change := range changes {
				content, err := os.ReadFile(change.FilePath)
				if err != nil || string(content) != *change.AfterContent {
					t.Fatalf("recovered %s = %q, %v", change.FilePath, content, err)
				}
			}
			if err := CompleteOperation(operation); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOperationRejectsPathsOutsideItsKind(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "history", "accepted", "undo.json")
	if _, err := PrepareOperationKind(root, "discovery", []OperationChange{{FilePath: path, AfterContent: pointer("receipt")}}); err == nil {
		t.Fatal("discovery operation accepted history write")
	}
}
