package catalogue

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path/filepath"

	_ "modernc.org/sqlite"
	_ "modernc.org/sqlite/vec"
)

// DB owns the derived catalogue. The vault files remain authoritative.
type DB struct {
	conn *sql.DB
	root string
}

// Open retains the existing SQLite schema and sqlite-vec 0.1.9 format.
func Open(ctx context.Context, vaultDir string, dimensions int) (*DB, error) {
	if dimensions < 64 || dimensions > 32768 {
		return nil, fmt.Errorf("invalid embedding dimensions: %d", dimensions)
	}
	conn, err := sql.Open("sqlite", filepath.Join(vaultDir, "synthesis.db"))
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	if err := initialise(ctx, conn, dimensions); err != nil {
		conn.Close()
		return nil, err
	}
	result := &DB{conn: conn, root: vaultDir}
	if err := result.normaliseCataloguePaths(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return result, nil
}

func (db *DB) Close() error { return db.conn.Close() }

func initialise(ctx context.Context, db *sql.DB, dimensions int) error {
	statements := []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA foreign_keys = ON",
		`CREATE TABLE IF NOT EXISTS notes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			file_path TEXT NOT NULL UNIQUE,
			source_url TEXT,
			source_type TEXT,
			created_at TEXT DEFAULT (datetime('now'))
		)`,
		fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS embeddings USING vec0(
			note_id INTEGER PRIMARY KEY,
			vector FLOAT[%d] distance_metric=cosine
		)`, dimensions),
		`CREATE TABLE IF NOT EXISTS catalog_metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS links (
			source_note_id INTEGER NOT NULL,
			target_note_id INTEGER NOT NULL,
			similarity REAL NOT NULL,
			FOREIGN KEY (source_note_id) REFERENCES notes(id) ON DELETE CASCADE,
			FOREIGN KEY (target_note_id) REFERENCES notes(id) ON DELETE CASCADE,
			UNIQUE(source_note_id, target_note_id)
		)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(title, content)`,
		`CREATE TABLE IF NOT EXISTS sources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			content_hash TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL,
			source_url TEXT,
			source_type TEXT NOT NULL,
			file_path TEXT NOT NULL UNIQUE,
			summary TEXT NOT NULL,
			created_at TEXT DEFAULT (datetime('now'))
		)`,
		`CREATE TABLE IF NOT EXISTS note_sources (
			note_id INTEGER NOT NULL,
			source_id INTEGER NOT NULL,
			action TEXT NOT NULL,
			PRIMARY KEY (note_id, source_id),
			FOREIGN KEY (note_id) REFERENCES notes(id) ON DELETE CASCADE,
			FOREIGN KEY (source_id) REFERENCES sources(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS ingest_proposals (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_id INTEGER NOT NULL UNIQUE,
			status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
			proposal_json TEXT NOT NULL,
			draft_json TEXT,
			draft_updated_at TEXT,
			created_at TEXT DEFAULT (datetime('now')),
			reviewed_at TEXT,
			FOREIGN KEY (source_id) REFERENCES sources(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS discoveries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			fingerprint TEXT NOT NULL UNIQUE,
			status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'investigating', 'confirmed', 'rejected')),
			relationship_type TEXT NOT NULL,
			explanation TEXT NOT NULL,
			significance TEXT NOT NULL,
			page_ids_json TEXT NOT NULL,
			page_hashes_json TEXT NOT NULL,
			source_ids_json TEXT NOT NULL,
			production_method TEXT NOT NULL,
			model TEXT NOT NULL,
			confidence REAL NOT NULL CHECK (confidence >= 0 AND confidence <= 1),
			created_at TEXT DEFAULT (datetime('now')),
			reviewed_at TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS discovery_generations (
			generation TEXT PRIMARY KEY,
			scope TEXT NOT NULL CHECK (scope IN ('seeded', 'vault')),
			seed_ids_json TEXT NOT NULL,
			page_snapshot_hash TEXT NOT NULL,
			prompt_version TEXT NOT NULL,
			model TEXT NOT NULL,
			created_at TEXT DEFAULT (datetime('now'))
		)`,
		`CREATE TABLE IF NOT EXISTS discovery_candidates (
			fingerprint TEXT PRIMARY KEY,
			generation TEXT NOT NULL,
			left_note_id INTEGER NOT NULL,
			right_note_id INTEGER NOT NULL,
			left_hash TEXT NOT NULL,
			right_hash TEXT NOT NULL,
			prompt_version TEXT NOT NULL,
			model TEXT NOT NULL,
			score REAL NOT NULL CHECK (score >= 0 AND score <= 1),
			lexical_similarity REAL NOT NULL CHECK (lexical_similarity >= 0 AND lexical_similarity <= 1),
			semantic_similarity REAL CHECK (semantic_similarity IS NULL OR (semantic_similarity >= -1 AND semantic_similarity <= 1)),
			status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'reviewed', 'proposed')),
			discovery_id INTEGER,
			created_at TEXT DEFAULT (datetime('now')),
			reviewed_at TEXT,
			CHECK (left_note_id < right_note_id),
			FOREIGN KEY (left_note_id) REFERENCES notes(id) ON DELETE CASCADE,
			FOREIGN KEY (right_note_id) REFERENCES notes(id) ON DELETE CASCADE,
			FOREIGN KEY (discovery_id) REFERENCES discoveries(id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS discovery_candidates_generation_status
			ON discovery_candidates(generation, status, score DESC, fingerprint)`,
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialise catalogue: %w", err)
		}
	}
	for _, migration := range []struct{ table, column, sql string }{
		{"discoveries", "page_hashes_json", "ALTER TABLE discoveries ADD COLUMN page_hashes_json TEXT NOT NULL DEFAULT '[]'"},
		{"ingest_proposals", "draft_json", "ALTER TABLE ingest_proposals ADD COLUMN draft_json TEXT"},
		{"ingest_proposals", "draft_updated_at", "ALTER TABLE ingest_proposals ADD COLUMN draft_updated_at TEXT"},
	} {
		var found bool
		rows, err := db.QueryContext(ctx, "PRAGMA table_info("+migration.table+")")
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid, notNull, primaryKey int
			var name, columnType string
			var defaultValue sql.NullString
			if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
				rows.Close()
				return err
			}
			found = found || name == migration.column
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if !found {
			if _, err := db.ExecContext(ctx, migration.sql); err != nil {
				return err
			}
		}
	}
	var identity sql.NullString
	err := db.QueryRowContext(ctx, "SELECT value FROM catalog_metadata WHERE key = 'embedding_identity'").Scan(&identity)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !identity.Valid {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM embeddings").Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			if _, err := db.ExecContext(ctx, "DELETE FROM links; DELETE FROM embeddings"); err != nil {
				return err
			}
		}
	}
	return nil
}

// Immediate executes all catalogue changes on one connection and preserves the first error.
func (db *DB) Immediate(ctx context.Context, apply func(*sql.Conn) error) error {
	conn, err := db.conn.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if err := apply(conn); err != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}
	return nil
}

func VectorBytes(values []float32) ([]byte, error) {
	if len(values) == 0 || len(values) > 32768 {
		return nil, errors.New("embedding dimensions are invalid")
	}
	encoded := make([]byte, len(values)*4)
	for index, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return nil, errors.New("embedding must contain finite values")
		}
		binary.LittleEndian.PutUint32(encoded[index*4:], math.Float32bits(value))
	}
	return encoded, nil
}
