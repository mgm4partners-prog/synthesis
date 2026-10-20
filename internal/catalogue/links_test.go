package catalogue

import (
	"context"
	"testing"
)

func TestSemanticLinksStayMutualPositiveAndCrossSource(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, note := range []struct {
		id          int
		title, hash string
	}{
		{1, "First", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{2, "Second", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{3, "Third", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
	} {
		if _, err := db.conn.ExecContext(ctx, "INSERT INTO notes(id,title,file_path) VALUES(?,?,?)", note.id, note.title, "notes/"+note.title+".md"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.conn.ExecContext(ctx, `INSERT OR IGNORE INTO sources(content_hash,title,source_type,file_path,summary) VALUES(?,?,'text',?,'Summary')`, note.hash, note.title, "sources/"+note.hash+"/source.txt"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,(SELECT id FROM sources WHERE content_hash=?),'new')`, note.id, note.hash); err != nil {
			t.Fatal(err)
		}
	}
	vector := func(first, second float32) []float32 {
		values := make([]float32, 64)
		values[0], values[1] = first, second
		return values
	}
	for id, values := range map[int64][]float32{1: vector(1, 0), 2: vector(.99, .1), 3: vector(.8, .6)} {
		if err := db.UpsertEmbedding(ctx, id, values); err != nil {
			t.Fatal(err)
		}
	}
	count, err := db.ComputeLinks(ctx, 1)
	if err != nil || count != 1 {
		t.Fatalf("link count=%d err=%v", count, err)
	}
	links, err := db.Links(ctx)
	if err != nil || len(links) != 1 || links[0].Source == 1 && links[0].Target == 2 || links[0].Similarity <= 0 {
		t.Fatalf("links=%+v err=%v", links, err)
	}
}
