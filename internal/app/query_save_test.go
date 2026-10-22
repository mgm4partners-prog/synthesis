package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func synthesisClient(t *testing.T, beforeResponse func()) provider.Client {
	t.Helper()
	return provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/embeddings" {
			t.Errorf("unexpected provider request %s", request.URL.Path)
		}
		if beforeResponse != nil {
			beforeResponse()
		}
		values := make([]float32, 64)
		values[0] = 1
		content, err := json.Marshal(map[string]any{"data": []any{map[string]any{"embedding": values}}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(content)))}, nil
	})}}
}

func TestQuerySaveKeepsSourceProvenanceAndCatalogueIndex(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	if _, err := RebuildCatalogue(context.Background(), db, root); err != nil {
		t.Fatal(err)
	}
	page := wiki.Page{Title: "Synthesised evidence", Type: "synthesis", Body: "A supported synthesis.", Tags: []string{}, Links: []string{"Example"}}
	active := provider.ActiveProviders{Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed"}}
	saved, err := SaveQuery(context.Background(), db, root, page, []int64{1}, active, synthesisClient(t, nil), "What is durable?", 64)
	if err != nil || saved.ID < 2 || saved.Title != page.Title {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	note, err := db.GetNote(context.Background(), saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(note.FilePath)
	if err != nil || !strings.Contains(string(content), "synthesis-source:") {
		t.Fatalf("saved Markdown=%q err=%v", content, err)
	}
	sources, err := db.SourcesForNote(context.Background(), saved.ID)
	if err != nil || len(sources) != 1 || sources[0].Action != "query" {
		t.Fatalf("saved provenance=%+v err=%v", sources, err)
	}
	index, err := os.ReadFile(filepath.Join(root, "notes", "index.md"))
	if err != nil || !strings.Contains(string(index), "[[Synthesised evidence]]") {
		t.Fatalf("index=%q err=%v", index, err)
	}
	log, err := os.ReadFile(filepath.Join(root, "notes", "log.md"))
	if err != nil || !strings.Contains(string(log), "query | What is durable?") {
		t.Fatalf("log=%q err=%v", log, err)
	}
	if _, err := SaveQuery(context.Background(), db, root, page, []int64{1}, active, synthesisClient(t, nil), "What is durable?", 64); err == nil {
		t.Fatal("duplicate title saved")
	}
}

func TestQuerySaveRemovesNewFileIfCatalogueRejectsStaleTitle(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	if _, err := RebuildCatalogue(context.Background(), db, root); err != nil {
		t.Fatal(err)
	}
	page := wiki.Page{Title: "Concurrent synthesis", Type: "synthesis", Body: "A supported synthesis.", Tags: []string{}, Links: []string{"Example"}}
	active := provider.ActiveProviders{Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed"}}
	inserted := false
	client := synthesisClient(t, func() {
		if inserted {
			return
		}
		inserted = true
		if err := db.Immediate(context.Background(), func(conn *sql.Conn) error {
			_, err := conn.ExecContext(context.Background(), `INSERT INTO notes(title,file_path) VALUES('Concurrent synthesis','notes/already-registered.md')`)
			return err
		}); err != nil {
			t.Error(err)
		}
	})
	_, err := SaveQuery(context.Background(), db, root, page, []int64{1}, active, client, "Question", 64)
	var exists catalogue.ExistingTitleError
	if !errors.As(err, &exists) {
		t.Fatalf("expected duplicate title, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "notes", "concurrent-synthesis.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan page file remains: %v", err)
	}
}

func TestQuerySaveReportsIndexFailureAfterPageWasCommitted(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	if _, err := RebuildCatalogue(context.Background(), db, root); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, "notes", "index.md")
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(indexPath, 0700); err != nil {
		t.Fatal(err)
	}
	page := wiki.Page{Title: "Saved despite index failure", Type: "synthesis", Body: "Supported by the cited page.", Links: []string{"Example"}}
	active := provider.ActiveProviders{Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed"}}
	saved, err := SaveQuery(context.Background(), db, root, page, []int64{1}, active, synthesisClient(t, nil), "What is supported?", 64)
	if err != nil || len(saved.Warnings) != 1 || !strings.Contains(saved.Warnings[0], "index") {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	if _, err := db.GetNote(context.Background(), saved.ID); err != nil {
		t.Fatalf("committed page missing after warning: %v", err)
	}
	if _, err := os.ReadFile(filepath.Join(root, "notes", "saved-despite-index-failure.md")); err != nil {
		t.Fatalf("committed Markdown missing after warning: %v", err)
	}
}
