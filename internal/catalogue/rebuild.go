package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/The-Strategy-Unit/synthesis/internal/vault"
)

func nullableText(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// ReplaceCatalogue atomically replaces only derived SQLite state after the
// authoritative vault has passed preflight.
func (db *DB) ReplaceCatalogue(ctx context.Context, prepared vault.PreparedCatalogue) error {
	sourcePaths := make([]string, len(prepared.Sources))
	for index, source := range prepared.Sources {
		path, err := db.StorePath(source.FilePath)
		if err != nil {
			return err
		}
		sourcePaths[index] = path
	}
	notePaths := make([]string, len(prepared.Notes))
	for index, note := range prepared.Notes {
		path, err := db.StorePath(note.FilePath)
		if err != nil {
			return err
		}
		notePaths[index] = path
	}
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, statement := range []string{
			"DELETE FROM discovery_candidates", "DELETE FROM discovery_generations", "DELETE FROM discoveries",
			"DELETE FROM ingest_proposals", "DELETE FROM note_sources", "DELETE FROM links", "DELETE FROM embeddings",
			"DELETE FROM catalog_metadata", "DELETE FROM notes_fts", "DELETE FROM notes", "DELETE FROM sources",
		} {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		idsByHash := map[string]int64{}
		sourcesByHash := map[string]vault.PreparedSource{}
		for index, source := range prepared.Sources {
			result, err := conn.ExecContext(ctx, `INSERT INTO sources(content_hash,title,source_url,source_type,file_path,summary) VALUES(?,?,?,?,?,?)`,
				source.ContentHash, source.Title, nullableText(source.SourceURL), source.SourceType, sourcePaths[index], source.Summary)
			if err != nil {
				return err
			}
			id, err := result.LastInsertId()
			if err != nil {
				return err
			}
			idsByHash[source.ContentHash] = id
			sourcesByHash[source.ContentHash] = source
		}
		for index, note := range prepared.Notes {
			if len(note.SourceHashes) == 0 {
				return errors.New("catalogue note has no source provenance")
			}
			primary, found := sourcesByHash[note.SourceHashes[0]]
			if !found {
				return fmt.Errorf("catalogue note %q references an unknown source", note.Title)
			}
			result, err := conn.ExecContext(ctx, `INSERT INTO notes(title,file_path,source_url,source_type) VALUES(?,?,?,?)`,
				note.Title, notePaths[index], nullableText(primary.SourceURL), primary.SourceType)
			if err != nil {
				return err
			}
			noteID, err := result.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO notes_fts(rowid,title,content) VALUES(?,?,?)`, noteID, note.Title, note.Body); err != nil {
				return err
			}
			for _, hash := range note.SourceHashes {
				sourceID, found := idsByHash[hash]
				if !found {
					return fmt.Errorf("catalogue note %q references an unknown source", note.Title)
				}
				action := note.SourceActions[hash]
				if action == "" {
					action = "reference"
				}
				if _, err := conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,?,?)`, noteID, sourceID, action); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
