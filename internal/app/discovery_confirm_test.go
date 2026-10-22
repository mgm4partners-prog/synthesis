package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func discoveryFixture(t *testing.T) (*catalogue.DB, string, string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	db, err := catalogue.Open(ctx, root, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for i, title := range []string{"Alpha", "Beta"} {
		path := filepath.Join(root, "notes", strings.ToLower(title)+".md")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		hash := strings.Repeat(string(rune('a'+i)), 64)
		content, err := wiki.RenderPage(wiki.Page{Title: title, Type: "concept", Body: title + " finding.", Tags: []string{}, Links: []string{}}, []wiki.SourceReference{{Title: title + " source", ContentHash: hash}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		id := int64(i + 1)
		if err := db.Immediate(ctx, func(conn *sql.Conn) error {
			if _, err := conn.ExecContext(ctx, `INSERT INTO notes(id,title,file_path) VALUES(?,?,?)`, id, title, filepath.ToSlash(filepath.Join("notes", strings.ToLower(title)+".md"))); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO sources(id,content_hash,title,source_type,file_path,summary) VALUES(?,?,?,'text',?,'summary')`, id, hash, title, filepath.ToSlash(filepath.Join("sources", hash, "source.txt"))); err != nil {
				return err
			}
			_, err := conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,?,'new')`, id, id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	left, err := db.GetNote(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	right, err := db.GetNote(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	leftText, err := os.ReadFile(left.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	rightText, err := os.ReadFile(right.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	leftPage, err := wiki.ParsePage(string(leftText))
	if err != nil {
		t.Fatal(err)
	}
	rightPage, err := wiki.ParsePage(string(rightText))
	if err != nil {
		t.Fatal(err)
	}
	hashes, _ := json.Marshal([]string{discoveryEvidenceHash(leftPage, []int64{1}), discoveryEvidenceHash(rightPage, []int64{2})})
	for i := 0; i < 2; i++ {
		fingerprint := strings.Repeat(string(rune('c'+i)), 64)
		if err := db.Immediate(ctx, func(conn *sql.Conn) error {
			_, err := conn.ExecContext(ctx, `INSERT INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,'supports','Alpha supports Beta.','Useful comparison.','[1,2]',?,'[1,2]','cross-source-v4','test-model',0.7)`, fingerprint, string(hashes))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return db, left.FilePath, right.FilePath
}

func TestDiscoveryConfirmationPreservesSourceReferencesAndRejectsStaleEvidence(t *testing.T) {
	ctx := context.Background()
	db, left, right := discoveryFixture(t)
	root := filepath.Dir(filepath.Dir(left))
	result, err := ConfirmDiscovery(ctx, db, root, 1)
	if err != nil || len(result.Reviewed) != 1 || result.Reviewed[0].Status != "confirmed" {
		t.Fatalf("confirm=%+v err=%v", result, err)
	}
	content, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	page, err := wiki.ParsePage(string(content))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Links) != 1 || page.Links[0] != "Beta" || len(page.Relationships) != 1 || !strings.Contains(string(content), "synthesis-source:") {
		t.Fatalf("confirmed page lost link or source reference: %q", content)
	}
	if _, err := ConfirmDiscovery(ctx, db, root, 2); !errors.Is(err, ErrDiscoveryState) {
		t.Fatalf("already-linked pair should fail: %v", err)
	}
	changed := strings.Replace(string(content), "Alpha finding.", "Changed finding.", 1)
	if err := os.WriteFile(left, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReviewDiscovery(ctx, db, 2, "investigating"); !errors.Is(err, ErrDiscoveryState) {
		t.Fatalf("stale investigation should fail: %v", err)
	}
	if _, err := ReviewDiscoveryBatch(ctx, db, root, "confirm", []int64{2}); !errors.Is(err, ErrDiscoveryState) {
		t.Fatalf("stale batch should fail: %v", err)
	}
	if data, err := os.ReadFile(right); err != nil || strings.Contains(string(data), "relationships:") {
		t.Fatalf("target changed: %q %v", data, err)
	}
}

func TestDiscoveryBatchRestoresPageAfterCatalogueFailure(t *testing.T) {
	ctx := context.Background()
	db, left, _ := discoveryFixture(t)
	root := filepath.Dir(filepath.Dir(left))
	original, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Immediate(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `CREATE TRIGGER prevent_review BEFORE UPDATE OF status ON discoveries BEGIN SELECT RAISE(ABORT,'review failure'); END`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReviewDiscoveryBatch(ctx, db, root, "confirm", []int64{1, 2}); err == nil {
		t.Fatal("expected catalogue failure")
	}
	current, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	if string(current) != string(original) {
		t.Fatal("batch did not restore original page")
	}
	for _, id := range []int64{1, 2} {
		record, err := db.GetDiscovery(ctx, id)
		if err != nil || record.Status != "pending" {
			t.Fatalf("review state %d: %+v %v", id, record, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".synthesis-journal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed confirmation retained journal: %v", err)
	}
}
