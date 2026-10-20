package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var ErrNothingToUndo = errors.New("there is no accepted ingest to undo")
var ErrUndoConflict = errors.New("ingest undo conflict")

type UndoResult struct {
	HistoryID     string   `json:"historyId"`
	SourceTitle   string   `json:"sourceTitle"`
	RestoredCount int      `json:"restoredCount"`
	RemovedCount  int      `json:"removedCount"`
	IndexUpdated  bool     `json:"indexUpdated"`
	Reset         []string `json:"reset"`
}

type undoEntry struct {
	Directory string
	Manifest  vault.HistoryManifest
}

type undoChange struct {
	Action       string
	Title        string
	FilePath     string
	StoredPath   string
	AfterContent string
	Before       *string
	RestoredBody string
	AfterPath    string
	NoteID       int64
}

func regularUndoFile(path, label string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s is missing", ErrUndoConflict, label)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %s must be a regular file", ErrUndoConflict, label)
	}
	return os.ReadFile(path)
}

func undoReceiptPresent(entry undoEntry) (bool, error) {
	path := filepath.Join(entry.Directory, "undo.json")
	content, err := regularUndoFile(path, "Ingest undo receipt", 32*1024)
	if errors.Is(err, ErrUndoConflict) && strings.Contains(err.Error(), "is missing") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var receipt struct {
		HistoryID string `json:"historyId"`
		UndoneAt  string `json:"undoneAt"`
	}
	if json.Unmarshal(content, &receipt) != nil || receipt.HistoryID != entry.Manifest.HistoryID {
		return false, fmt.Errorf("%w: Ingest undo receipt is invalid", ErrUndoConflict)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", receipt.UndoneAt); err != nil {
		return false, fmt.Errorf("%w: Ingest undo receipt is invalid", ErrUndoConflict)
	}
	return true, nil
}

func latestUndoableHistory(root string) (undoEntry, error) {
	historyDir := filepath.Join(root, "history")
	info, err := os.Lstat(historyDir)
	if errors.Is(err, os.ErrNotExist) {
		return undoEntry{}, ErrNothingToUndo
	}
	if err != nil {
		return undoEntry{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return undoEntry{}, fmt.Errorf("%w: Vault history must be a regular directory", ErrUndoConflict)
	}
	items, err := os.ReadDir(historyDir)
	if err != nil {
		return undoEntry{}, err
	}
	if len(items) > 100_000 {
		return undoEntry{}, fmt.Errorf("%w: Vault history contains too many entries", ErrUndoConflict)
	}
	entries := []undoEntry{}
	for _, item := range items {
		if !item.IsDir() || item.Type()&os.ModeSymlink != 0 {
			return undoEntry{}, fmt.Errorf("%w: Vault history entry %s must be a directory", ErrUndoConflict, item.Name())
		}
		directory := filepath.Join(historyDir, item.Name())
		content, err := regularUndoFile(filepath.Join(directory, "manifest.json"), "Ingest history manifest", 2*1024*1024)
		if err != nil {
			return undoEntry{}, err
		}
		var manifest vault.HistoryManifest
		if err := json.Unmarshal(content, &manifest); err != nil {
			return undoEntry{}, fmt.Errorf("%w: Ingest history manifest is invalid", ErrUndoConflict)
		}
		if manifest.Operation != "ingest" {
			continue
		}
		manifest, err = vault.ValidateHistoryManifest(manifest)
		if err != nil {
			return undoEntry{}, fmt.Errorf("%w: %v", ErrUndoConflict, err)
		}
		entry := undoEntry{Directory: directory, Manifest: manifest}
		undone, err := undoReceiptPresent(entry)
		if err != nil {
			return undoEntry{}, err
		}
		if !undone {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return undoEntry{}, ErrNothingToUndo
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Manifest.AppliedAt == entries[j].Manifest.AppliedAt {
			return entries[i].Manifest.HistoryID > entries[j].Manifest.HistoryID
		}
		return entries[i].Manifest.AppliedAt > entries[j].Manifest.AppliedAt
	})
	return entries[0], nil
}

func prepareUndoChanges(ctx context.Context, db *catalogue.DB, root string, entry undoEntry) ([]undoChange, error) {
	prepared := make([]undoChange, 0, len(entry.Manifest.Changes))
	for index, change := range entry.Manifest.Changes {
		path := filepath.Join(root, filepath.FromSlash(change.NotePath))
		content, err := regularUndoFile(path, "Current wiki page "+change.NotePath, 2*1024*1024)
		if err != nil {
			return nil, err
		}
		if shaText(string(content)) != change.AfterHash {
			return nil, fmt.Errorf("%w: Wiki page %s changed after this ingest; undo refused", ErrUndoConflict, change.NotePath)
		}
		page, err := wiki.ParsePage(string(content))
		if err != nil || page.Title != change.PageTitle {
			return nil, fmt.Errorf("%w: Current wiki page %s changed title or content; undo refused", ErrUndoConflict, change.NotePath)
		}
		note, err := db.GetNoteByPath(ctx, path)
		if err != nil || note.Title != change.PageTitle {
			return nil, fmt.Errorf("%w: Undo page %q is not catalogued", ErrUndoConflict, change.PageTitle)
		}
		preparedChange := undoChange{Action: change.Action, Title: change.PageTitle, FilePath: path, StoredPath: change.NotePath, AfterContent: string(content), AfterPath: filepath.Join(entry.Directory, "after", fmt.Sprintf("%03d.md", index)), NoteID: note.ID}
		if change.Action != "new" {
			if change.BeforeRevision == nil || change.BeforeHash == nil {
				return nil, fmt.Errorf("%w: Prior revision for %s is missing", ErrUndoConflict, change.NotePath)
			}
			prior, err := regularUndoFile(filepath.Join(entry.Directory, filepath.FromSlash(*change.BeforeRevision)), "Prior revision for "+change.NotePath, 2*1024*1024)
			if err != nil {
				return nil, err
			}
			if shaText(string(prior)) != *change.BeforeHash {
				return nil, fmt.Errorf("%w: Prior revision for %s failed its hash check", ErrUndoConflict, change.NotePath)
			}
			beforePage, err := wiki.ParsePage(string(prior))
			if err != nil || beforePage.Title != change.PageTitle {
				return nil, fmt.Errorf("%w: Prior revision for %s is invalid", ErrUndoConflict, change.NotePath)
			}
			before := string(prior)
			preparedChange.Before = &before
			preparedChange.RestoredBody = beforePage.Body
		}
		prepared = append(prepared, preparedChange)
	}
	return prepared, nil
}

func createUndoFile(path, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(content); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func restoreUndoChanges(applied []undoChange) error {
	var failures []error
	for index := len(applied) - 1; index >= 0; index-- {
		change := applied[index]
		var err error
		if change.Action == "new" {
			err = os.Rename(change.AfterPath, change.FilePath)
		} else {
			err = replaceTextFile(change.FilePath, change.AfterContent)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func UndoLastIngest(ctx context.Context, db *catalogue.DB, root string) (UndoResult, error) {
	entry, err := latestUndoableHistory(root)
	if err != nil {
		return UndoResult{}, err
	}
	changes, err := prepareUndoChanges(ctx, db, root, entry)
	if err != nil {
		return UndoResult{}, err
	}
	afterDirectory := filepath.Join(entry.Directory, "after")
	if err := os.Mkdir(afterDirectory, 0700); err != nil {
		return UndoResult{}, err
	}
	receiptPath := filepath.Join(entry.Directory, "undo.json")
	applied := []undoChange{}
	rollback := func(cause error) (UndoResult, error) {
		_ = os.Remove(receiptPath)
		restoreErr := restoreUndoChanges(applied)
		if restoreErr == nil {
			_ = os.RemoveAll(afterDirectory)
			return UndoResult{}, cause
		}
		return UndoResult{}, fmt.Errorf("Ingest undo failed and file restoration failed: %v: %w", restoreErr, cause)
	}
	for _, change := range changes {
		if change.Action == "new" {
			if err := os.Rename(change.FilePath, change.AfterPath); err != nil {
				return rollback(err)
			}
		} else {
			if err := createUndoFile(change.AfterPath, change.AfterContent); err != nil {
				return rollback(err)
			}
			if err := replaceTextFile(change.FilePath, *change.Before); err != nil {
				return rollback(err)
			}
		}
		applied = append(applied, change)
	}
	undoneAt := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	receipt, err := json.MarshalIndent(map[string]any{"formatVersion": 1, "historyId": entry.Manifest.HistoryID, "undoneAt": undoneAt}, "", "  ")
	if err != nil {
		return rollback(err)
	}
	if err := createUndoFile(receiptPath, string(receipt)+"\n"); err != nil {
		return rollback(err)
	}
	source, err := db.GetSourceByHash(ctx, entry.Manifest.SourceHash)
	if err != nil {
		return rollback(fmt.Errorf("Undo source %s is not catalogued", entry.Manifest.SourceHash))
	}
	err = db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, change := range changes {
			var title string
			if err := conn.QueryRowContext(ctx, `SELECT title FROM notes WHERE id=? AND file_path=?`, change.NoteID, change.StoredPath).Scan(&title); err != nil || title != change.Title {
				return fmt.Errorf("Undo page %q is not catalogued", change.Title)
			}
			if change.Action == "new" {
				if _, err := conn.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid=?`, change.NoteID); err != nil {
					return err
				}
				if _, err := conn.ExecContext(ctx, `DELETE FROM embeddings WHERE note_id=?`, change.NoteID); err != nil {
					return err
				}
				if _, err := conn.ExecContext(ctx, `DELETE FROM notes WHERE id=?`, change.NoteID); err != nil {
					return err
				}
				continue
			}
			if _, err := conn.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid=?`, change.NoteID); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO notes_fts(rowid,title,content) VALUES(?,?,?)`, change.NoteID, change.Title, change.RestoredBody); err != nil {
				return err
			}
			for _, statement := range []string{`DELETE FROM embeddings WHERE note_id=?`, `DELETE FROM links WHERE source_note_id=? OR target_note_id=?`, `DELETE FROM note_sources WHERE note_id=? AND source_id=?`} {
				var err error
				switch statement {
				case `DELETE FROM links WHERE source_note_id=? OR target_note_id=?`:
					_, err = conn.ExecContext(ctx, statement, change.NoteID, change.NoteID)
				case `DELETE FROM note_sources WHERE note_id=? AND source_id=?`:
					_, err = conn.ExecContext(ctx, statement, change.NoteID, source.ID)
				default:
					_, err = conn.ExecContext(ctx, statement, change.NoteID)
				}
				if err != nil {
					return err
				}
			}
			var remainingURL, remainingType sql.NullString
			err := conn.QueryRowContext(ctx, `SELECT s.source_url, s.source_type FROM note_sources ns JOIN sources s ON s.id=ns.source_id WHERE ns.note_id=? ORDER BY s.created_at,s.id LIMIT 1`, change.NoteID).Scan(&remainingURL, &remainingType)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if _, err := conn.ExecContext(ctx, `UPDATE notes SET source_url=?,source_type=? WHERE id=?`, remainingURL, remainingType, change.NoteID); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, `DELETE FROM ingest_proposals WHERE source_id=?`, source.ID); err != nil {
			return err
		}
		for _, statement := range []string{`DELETE FROM discovery_candidates`, `DELETE FROM discovery_generations`, `DELETE FROM discoveries`} {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return rollback(err)
	}
	result := UndoResult{HistoryID: entry.Manifest.HistoryID, SourceTitle: entry.Manifest.SourceTitle, IndexUpdated: true, Reset: []string{"affected_embeddings", "affected_semantic_links", "discovery_candidates", "discoveries"}}
	for _, change := range changes {
		if change.Action == "new" {
			result.RemovedCount++
		} else {
			result.RestoredCount++
		}
	}
	if err := RebuildWikiIndex(ctx, db, root); err != nil {
		result.IndexUpdated = false
	}
	return result, nil
}
