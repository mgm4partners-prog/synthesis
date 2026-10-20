package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type ExistingTitleError struct {
	ID    int64
	Title string
}

func (e ExistingTitleError) Error() string {
	return fmt.Sprintf("A wiki page named %q already exists", e.Title)
}

func (db *DB) SourcesForNotes(ctx context.Context, noteIDs []int64) ([]Source, error) {
	seen := map[int64]bool{}
	ids := []int64{}
	for _, id := range noteIDs {
		if id < 1 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return []Source{}, nil
	}
	if len(ids) > 12 {
		return nil, errors.New("too many cited notes")
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	query := `SELECT DISTINCT s.` + strings.ReplaceAll(sourceColumns, ", ", ", s.") + `
		FROM sources s JOIN note_sources ns ON ns.source_id = s.id
		WHERE ns.note_id IN (` + placeholders + `) ORDER BY s.created_at, s.id`
	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := []Source{}
	for rows.Next() {
		source, err := db.readSource(rows, false)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

func (db *DB) AddSynthesis(ctx context.Context, title, filePath, body string, embedding []float32, sourceIDs []int64) (int64, error) {
	path, err := db.StorePath(filePath)
	if err != nil {
		return 0, err
	}
	vector, err := VectorBytes(embedding)
	if err != nil {
		return 0, err
	}
	if len(sourceIDs) == 0 {
		return 0, errors.New("synthesis must have source provenance")
	}
	var noteID int64
	err = db.Immediate(ctx, func(conn *sql.Conn) error {
		var existing int64
		err := conn.QueryRowContext(ctx, `SELECT id FROM notes WHERE title = ? COLLATE NOCASE ORDER BY id LIMIT 1`, title).Scan(&existing)
		if err == nil {
			return ExistingTitleError{existing, title}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		result, err := conn.ExecContext(ctx, `INSERT INTO notes(title,file_path,source_url,source_type) VALUES(?,?,NULL,'query')`, title, path)
		if err != nil {
			return err
		}
		noteID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO notes_fts(rowid,title,content) VALUES(?,?,?)`, noteID, title, body); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO embeddings(note_id,vector) VALUES(?,?)`, noteID, vector); err != nil {
			return err
		}
		seen := map[int64]bool{}
		for _, id := range sourceIDs {
			if id < 1 {
				return errors.New("synthesis source ID is invalid")
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			if _, err := conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,?,'query')`, noteID, id); err != nil {
				return err
			}
		}
		return nil
	})
	return noteID, err
}
