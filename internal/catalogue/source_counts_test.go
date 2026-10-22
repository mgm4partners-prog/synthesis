package catalogue

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"testing"
)

func sourceCountsFixture(t testing.TB, sourceCount int) *DB {
	t.Helper()
	db, err := Open(context.Background(), t.TempDir(), 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Immediate(context.Background(), func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(context.Background(), `INSERT INTO notes(id,title,file_path) VALUES(1,'Shared finding','notes/shared.md')`); err != nil {
			return err
		}
		for id := 1; id <= sourceCount; id++ {
			if _, err := conn.ExecContext(context.Background(), `INSERT INTO sources(id,content_hash,title,source_type,file_path,summary) VALUES(?,?,?,'text',?,'Synthetic source summary.')`, id, fmt.Sprintf("%064x", id), fmt.Sprintf("Source %d", id), fmt.Sprintf("sources/%d/source.txt", id)); err != nil {
				return err
			}
			// Leave the last source staged, with no applied page provenance.
			if id < sourceCount {
				if _, err := conn.ExecContext(context.Background(), `INSERT INTO note_sources(note_id,source_id,action) VALUES(1,?,'merge')`, id); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSourcePageCountsPreserveSharedAndUnappliedSources(t *testing.T) {
	db := sourceCountsFixture(t, 3)
	counts, err := db.SourcePageCounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(counts, map[int64]int{1: 1, 2: 1}) || counts[3] != 0 {
		t.Fatalf("source page counts = %v", counts)
	}
	if _, err := db.conn.ExecContext(t.Context(), `DELETE FROM note_sources WHERE source_id = 1`); err != nil {
		t.Fatal(err)
	}
	counts, err = db.SourcePageCounts(t.Context())
	if err != nil || counts[1] != 0 || counts[2] != 1 {
		t.Fatalf("counts after provenance change = %v, error = %v", counts, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := db.SourcePageCounts(ctx); err == nil {
		t.Fatal("cancelled source count succeeded")
	}
}

func BenchmarkSourcePageCounts(b *testing.B) {
	db := sourceCountsFixture(b, 200)
	ctx := context.Background()
	b.Run("per-source", func(b *testing.B) {
		for b.Loop() {
			for id := int64(1); id <= 200; id++ {
				if _, err := db.NotesForSource(ctx, id); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
	b.Run("aggregate", func(b *testing.B) {
		for b.Loop() {
			if _, err := db.SourcePageCounts(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
}
