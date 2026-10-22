package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilterDiscoveriesHonoursCancellation(t *testing.T) {
	db, err := Open(context.Background(), t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for i := range 2 {
		_, err := db.conn.ExecContext(context.Background(), `INSERT INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,?,?,?,?,?,?,?,?,?)`, strings.Repeat(string(rune('a'+i)), 64), "supports", "Finding", "Useful", `[1,2]`, `[]`, `[1]`, "test", "test", 0.5)
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, _, _, err = db.FilterDiscoveries(ctx, DiscoverySearch{Status: "open", Limit: 1}, func(DiscoveryRecord) (bool, error) {
		cancel()
		return true, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan error = %v", err)
	}
}

func TestExistingCatalogueLayoutAndVectorQuery(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, root, 64)
	if err != nil {
		t.Fatal(err)
	}
	vector, err := VectorBytes(unitVector(64, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `INSERT INTO notes(id, title, file_path) VALUES(1, 'Example', 'notes/example.md')`); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO notes_fts(rowid, title, content) VALUES(1, 'Example', 'Example body')`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO embeddings(note_id, vector) VALUES(1, ?)`, vector)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var id int
	if err := db.conn.QueryRowContext(ctx, `SELECT note_id FROM embeddings WHERE vector MATCH ? AND k = 1`, vector).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != 1 {
		t.Fatalf("vector result ID = %d; want 1", id)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, root, 64)
	if err != nil {
		t.Fatalf("reopen existing catalogue: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.conn.QueryRowContext(ctx, `SELECT rowid FROM notes_fts WHERE notes_fts MATCH 'Example'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != 1 {
		t.Fatalf("FTS row ID = %d; want 1", id)
	}
}

func TestImmediateRollsBackOnError(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Immediate(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `INSERT INTO notes(id, title, file_path) VALUES(1, 'Example', 'notes/example.md')`)
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO notes(id, title, file_path) VALUES(1, 'Duplicate', 'notes/duplicate.md')`)
		return err
	}); err == nil {
		t.Fatal("duplicate insert should fail")
	}
	var count int
	if err := db.conn.QueryRowContext(ctx, `SELECT count(*) FROM notes`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("rolled back count = %d; want 0", count)
	}
}

func TestCataloguePathsStayVaultRelative(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, root, 64)
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "notes", "example.md")
	stored, err := db.StorePath(inside)
	if err != nil || stored != "notes/example.md" {
		t.Fatalf("stored path = %q, %v", stored, err)
	}
	resolved, err := db.ResolvePath(stored)
	if err != nil || resolved != inside {
		t.Fatalf("resolved path = %q, %v", resolved, err)
	}
	if _, err := db.ResolvePath("notes/../outside.md"); err == nil {
		t.Fatal("accepted traversal")
	}
	if _, err := db.StorePath(filepath.Join(t.TempDir(), "outside.md")); err == nil {
		t.Fatal("accepted external path")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTrackedDemoCatalogueOpensWithoutSchemaConversion(t *testing.T) {
	content, err := os.ReadFile("../../demos/haca-2025-vault/synthesis.db")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "synthesis.db"), content, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), root, 768)
	if err != nil {
		t.Fatalf("open copied existing catalogue: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var count int
	if err := db.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM notes").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 344 {
		t.Fatalf("existing catalogue notes = %d; want 344", count)
	}
}

func TestKeywordSearchMatchesLegacyFTSRows(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.conn.ExecContext(ctx, "INSERT INTO notes(id, title, file_path) VALUES(1, 'Evidence Map', 'notes/evidence.md')"); err != nil {
		t.Fatal(err)
	}
	if err := db.IndexNote(ctx, 1, "Evidence Map", "Evidence about research findings"); err != nil {
		t.Fatal(err)
	}
	queries := KeywordSearchQueries("What are the research findings?")
	if len(queries) != 2 || queries[0] != `"research" AND "findings"` {
		t.Fatalf("queries = %v", queries)
	}
	hits, err := db.SearchKeyword(ctx, "What are the research findings?", 20)
	if err != nil || len(hits) != 1 || hits[0].ID != 1 {
		t.Fatalf("keyword hits = %v, %v", hits, err)
	}
}

func TestSemanticIdentityInvalidatesVectorsAndFindsNeighbours(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for id, title := range map[int]string{1: "First", 2: "Second"} {
		if _, err := db.conn.ExecContext(ctx, "INSERT INTO notes(id, title, file_path) VALUES(?, ?, ?)", id, title, "notes/"+title+".md"); err != nil {
			t.Fatal(err)
		}
	}
	status, err := db.ActivateSemanticIndex(ctx, "provider/model/3")
	if err != nil || status.Complete || status.Remaining != 2 {
		t.Fatalf("initial status = %+v, %v", status, err)
	}
	for id, vector := range map[int64][]float32{1: unitVector(64, 0), 2: unitVector(64, 1)} {
		if err := db.UpsertEmbedding(ctx, id, vector); err != nil {
			t.Fatal(err)
		}
	}
	status, err = db.SemanticStatus(ctx, nil)
	if err != nil || !status.Complete {
		t.Fatalf("complete status = %+v, %v", status, err)
	}
	neighbours, err := db.FindNearest(ctx, 1, unitVector(64, 0), 2)
	if err != nil || len(neighbours) != 1 || neighbours[0].ID != 2 {
		t.Fatalf("nearest = %+v, %v", neighbours, err)
	}
	status, err = db.ActivateSemanticIndex(ctx, "another-provider/model/3")
	if err != nil || status.Embedded != 0 || status.Complete {
		t.Fatalf("changed identity retained vectors: %+v, %v", status, err)
	}
}

func unitVector(dimensions, offset int) []float32 {
	values := make([]float32, dimensions)
	values[offset] = 1
	return values
}
