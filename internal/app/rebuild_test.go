package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func rebuildFixture(t *testing.T) (string, *catalogue.DB, string) {
	t.Helper()
	root := t.TempDir()
	if _, err := vault.EnsureManifest(root); err != nil {
		t.Fatal(err)
	}
	if _, err := wiki.EnsureSchema(root); err != nil {
		t.Fatal(err)
	}
	transcript := "Evidence source text"
	digest := sha256.Sum256([]byte(transcript))
	hash := hex.EncodeToString(digest[:])
	archive := filepath.Join(root, "sources", hash)
	if err := os.MkdirAll(archive, 0700); err != nil {
		t.Fatal(err)
	}
	metadata, err := json.Marshal(map[string]any{"contentHash": hash, "title": "Source", "sourceUrl": nil, "sourceType": "text"})
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"meta.json": metadata, "source.txt": []byte(transcript), "summary.md": []byte("Evidence summary")} {
		if err := os.WriteFile(filepath.Join(archive, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	page, err := wiki.RenderPage(wiki.Page{Title: "Example", Type: "concept", Body: "Durable finding.", Tags: []string{}, Links: []string{}}, []wiki.SourceReference{{Title: "Source", ContentHash: hash}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "example.md"), []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := catalogue.Open(context.Background(), root, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return root, db, hash
}

func TestRebuildCatalogueUsesAuthoritativeFilesAndResetsDerivedState(t *testing.T) {
	root, db, hash := rebuildFixture(t)
	result, err := RebuildCatalogue(context.Background(), db, root)
	if err != nil || result.SourceCount != 1 || result.NoteCount != 1 || result.ProvenanceCount != 1 {
		t.Fatalf("rebuild=%+v err=%v", result, err)
	}
	notes, err := db.ListNotes(context.Background())
	if err != nil || len(notes) != 1 || notes[0].Title != "Example" {
		t.Fatalf("notes=%+v err=%v", notes, err)
	}
	sources, err := db.SourcesForNote(context.Background(), notes[0].ID)
	if err != nil || len(sources) != 1 || sources[0].ContentHash != hash {
		t.Fatalf("provenance=%+v err=%v", sources, err)
	}
	hits, err := db.SearchKeyword(context.Background(), "Durable", 20)
	if err != nil || len(hits) != 1 || hits[0].ID != notes[0].ID {
		t.Fatalf("FTS=%+v err=%v", hits, err)
	}
	index, err := os.ReadFile(filepath.Join(root, "notes", "index.md"))
	if err != nil || !strings.Contains(string(index), "[[Example]]") {
		t.Fatalf("index=%q err=%v", index, err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "example.md"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RebuildCatalogue(context.Background(), db, root); err == nil {
		t.Fatal("invalid page rebuilt")
	}
	notes, err = db.ListNotes(context.Background())
	if err != nil || len(notes) != 1 {
		t.Fatalf("preflight changed catalogue: %+v %v", notes, err)
	}
}

func TestRebuildRestoresIndexWhenCatalogueTransactionFails(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	indexPath := filepath.Join(root, "notes", "index.md")
	if err := os.WriteFile(indexPath, []byte("previous index"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RebuildCatalogue(ctx, db, root); err == nil {
		t.Fatal("cancelled rebuild succeeded")
	}
	index, err := os.ReadFile(indexPath)
	if err != nil || string(index) != "previous index" {
		t.Fatalf("index after rollback=%q err=%v", index, err)
	}
}
