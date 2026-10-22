package catalogue

import (
	"context"
	"database/sql"
	"fmt"
	"math"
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

func TestSemanticLinksFindCrossSourceNeighbourBeyondFirstBatch(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	const sameSource = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const otherSource = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	for _, hash := range []string{sameSource, otherSource} {
		if _, err := db.conn.ExecContext(ctx, `INSERT INTO sources(content_hash,title,source_type,file_path,summary) VALUES(?,'Source','text',?,'Summary')`, hash, "sources/"+hash+"/source.txt"); err != nil {
			t.Fatal(err)
		}
	}
	for id := 1; id <= 41; id++ {
		title := fmt.Sprintf("Page %d", id)
		hash := sameSource
		values := unitVector(64, 0)
		if id == 41 {
			hash = otherSource
			values[0], values[1] = .99, .1
		}
		if _, err := db.conn.ExecContext(ctx, "INSERT INTO notes(id,title,file_path) VALUES(?,?,?)", id, title, "notes/"+title+".md"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,(SELECT id FROM sources WHERE content_hash=?),'new')`, id, hash); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertEmbedding(ctx, int64(id), values); err != nil {
			t.Fatal(err)
		}
	}
	count, err := db.ComputeLinks(ctx, 1)
	if err != nil || count != 1 {
		t.Fatalf("link count=%d err=%v", count, err)
	}
	links, err := db.Links(ctx)
	if err != nil || len(links) != 1 || links[0].Target != 41 || links[0].Source >= 41 {
		t.Fatalf("links=%+v err=%v", links, err)
	}
}

func BenchmarkComputeLinks(b *testing.B) {
	ctx := context.Background()
	db, err := Open(ctx, b.TempDir(), 64)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	const notes = 128
	if err := db.Immediate(ctx, func(conn *sql.Conn) error {
		for id := 1; id <= notes; id++ {
			title := fmt.Sprintf("Page %d", id)
			hash := fmt.Sprintf("%064x", id)
			if _, err := conn.ExecContext(ctx, "INSERT INTO notes(id,title,file_path) VALUES(?,?,?)", id, title, "notes/"+title+".md"); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO sources(content_hash,title,source_type,file_path,summary) VALUES(?,?,'text',?,'Summary')`, hash, title, "sources/"+hash+"/source.txt"); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,(SELECT id FROM sources WHERE content_hash=?),'new')`, id, hash); err != nil {
				return err
			}
			values := make([]float32, 64)
			for dimension := range values {
				values[dimension] = float32(math.Sin(float64(id * (dimension + 1))))
			}
			vector, err := VectorBytes(values)
			if err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, "INSERT INTO embeddings(note_id,vector) VALUES(?,?)", id, vector); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := db.ComputeLinks(ctx, 8); err != nil {
			b.Fatal(err)
		}
	}
}
