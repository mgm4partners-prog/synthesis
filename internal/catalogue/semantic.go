package catalogue

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type SemanticIndexStatus struct {
	Identity         *string `json:"identity"`
	ExpectedIdentity *string `json:"expectedIdentity"`
	Compatible       bool    `json:"compatible"`
	Embedded         int     `json:"embedded"`
	Total            int     `json:"total"`
	Remaining        int     `json:"remaining"`
	Complete         bool    `json:"complete"`
}

type NearestNote struct {
	ID         int64
	Title      string
	Similarity float64
}

func (db *DB) SemanticStatus(ctx context.Context, expected *string) (SemanticIndexStatus, error) {
	var identity sql.NullString
	err := db.conn.QueryRowContext(ctx, "SELECT value FROM catalog_metadata WHERE key = 'embedding_identity'").Scan(&identity)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SemanticIndexStatus{}, err
	}
	var embedded, total int
	if err := db.conn.QueryRowContext(ctx, "SELECT count(*) FROM embeddings").Scan(&embedded); err != nil {
		return SemanticIndexStatus{}, err
	}
	if err := db.conn.QueryRowContext(ctx, "SELECT count(*) FROM notes").Scan(&total); err != nil {
		return SemanticIndexStatus{}, err
	}
	remaining := total - embedded
	if remaining < 0 {
		remaining = 0
	}
	compatible := identity.Valid && (expected == nil || identity.String == *expected)
	return SemanticIndexStatus{
		Identity: nullable(identity), ExpectedIdentity: expected, Compatible: compatible,
		Embedded: embedded, Total: total, Remaining: remaining,
		Complete: compatible && identity.Valid && embedded == total,
	}, nil
}

func (db *DB) ActivateSemanticIndex(ctx context.Context, identity string) (SemanticIndexStatus, error) {
	value := strings.TrimSpace(norm.NFKC.String(identity))
	if value == "" || len([]rune(value)) > 1000 {
		return SemanticIndexStatus{}, errors.New("embedding identity is invalid")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return SemanticIndexStatus{}, errors.New("embedding identity is invalid")
		}
	}
	current, err := db.SemanticStatus(ctx, nil)
	if err != nil {
		return SemanticIndexStatus{}, err
	}
	if current.Identity == nil || *current.Identity != value {
		if err := db.Immediate(ctx, func(conn *sql.Conn) error {
			for _, query := range []string{"DELETE FROM links", "DELETE FROM embeddings"} {
				if _, err := conn.ExecContext(ctx, query); err != nil {
					return err
				}
			}
			_, err := conn.ExecContext(ctx, `INSERT INTO catalog_metadata(key, value) VALUES('embedding_identity', ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, value)
			return err
		}); err != nil {
			return SemanticIndexStatus{}, err
		}
	}
	return db.SemanticStatus(ctx, &value)
}

func (db *DB) ClearSemanticIndex(ctx context.Context) error {
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, query := range []string{
			"DELETE FROM links", "DELETE FROM embeddings",
			"DELETE FROM catalog_metadata WHERE key = 'embedding_identity'",
		} {
			if _, err := conn.ExecContext(ctx, query); err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) UpsertEmbedding(ctx context.Context, noteID int64, values []float32) error {
	if noteID < 1 {
		return errors.New("note ID must be positive")
	}
	vector, err := VectorBytes(values)
	if err != nil {
		return err
	}
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "DELETE FROM embeddings WHERE note_id = ?", noteID); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, "INSERT INTO embeddings(note_id, vector) VALUES(?, ?)", noteID, vector)
		return err
	})
}

func (db *DB) NotesWithoutEmbeddings(ctx context.Context, limit int) ([]Note, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("semantic rebuild limit must be between 1 and 100")
	}
	query := `SELECT n.id, n.title, n.file_path, n.source_url, n.source_type, n.created_at
		FROM notes n LEFT JOIN embeddings e ON e.note_id = n.id
		WHERE e.note_id IS NULL ORDER BY n.id LIMIT ?`
	rows, err := db.conn.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := []Note{}
	for rows.Next() {
		note, err := db.readNote(rows)
		if err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func (db *DB) FindNearest(ctx context.Context, excludeID int64, values []float32, k int) ([]NearestNote, error) {
	if k < 1 {
		return nil, errors.New("nearest-neighbour limit must be positive")
	}
	vector, err := VectorBytes(values)
	if err != nil {
		return nil, err
	}
	rows, err := db.conn.QueryContext(ctx, `SELECT n.id, n.title, e.distance
		FROM embeddings e JOIN notes n ON n.id = e.note_id
		WHERE e.vector MATCH ? AND e.k = ? ORDER BY e.distance`, vector, k)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []NearestNote{}
	for rows.Next() {
		var note NearestNote
		var distance float64
		if err := rows.Scan(&note.ID, &note.Title, &distance); err != nil {
			return nil, err
		}
		if note.ID == excludeID {
			continue
		}
		note.Similarity = 1 - distance
		if math.IsNaN(note.Similarity) || math.IsInf(note.Similarity, 0) {
			return nil, errors.New("semantic similarity is invalid")
		}
		results = append(results, note)
	}
	return results, rows.Err()
}

func (db *DB) Embedding(ctx context.Context, noteID int64) ([]float32, error) {
	var bytes []byte
	err := db.conn.QueryRowContext(ctx, "SELECT vector FROM embeddings WHERE note_id = ?", noteID).Scan(&bytes)
	if err != nil {
		return nil, err
	}
	if len(bytes) == 0 || len(bytes)%4 != 0 {
		return nil, errors.New("stored embedding has an invalid width")
	}
	values := make([]float32, len(bytes)/4)
	for index := range values {
		values[index] = math.Float32frombits(binary.LittleEndian.Uint32(bytes[index*4:]))
	}
	return values, nil
}

func (db *DB) ClearLinks(ctx context.Context) error {
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, "DELETE FROM links")
		return err
	})
}
