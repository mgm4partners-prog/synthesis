package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type Note struct {
	ID         int64
	Title      string
	FilePath   string
	SourceURL  *string
	SourceType *string
	CreatedAt  string
}

type Source struct {
	ID          int64
	ContentHash string
	Title       string
	SourceURL   *string
	SourceType  string
	FilePath    string
	Summary     string
	CreatedAt   string
	Action      string
}

type SearchHit struct {
	ID    int64
	Title string
	Rank  float64
}

type IntegrationCandidate struct {
	ID    int64
	Title string
	Body  string
}

type SourceNote struct {
	ID        int64
	Title     string
	FilePath  string
	SourceURL *string
	Action    string
}

type Link struct {
	Source     int64   `json:"source"`
	Target     int64   `json:"target"`
	Similarity float64 `json:"similarity"`
}

func nullable(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func (db *DB) readNote(rows interface{ Scan(...any) error }) (Note, error) {
	var note Note
	var path string
	var sourceURL, sourceType sql.NullString
	if err := rows.Scan(&note.ID, &note.Title, &path, &sourceURL, &sourceType, &note.CreatedAt); err != nil {
		return Note{}, err
	}
	resolved, err := db.ResolvePath(path)
	if err != nil {
		return Note{}, err
	}
	note.FilePath = resolved
	note.SourceURL = nullable(sourceURL)
	note.SourceType = nullable(sourceType)
	return note, nil
}

const noteColumns = "id, title, file_path, source_url, source_type, created_at"

func (db *DB) ListNotes(ctx context.Context) ([]Note, error) {
	rows, err := db.conn.QueryContext(ctx, "SELECT "+noteColumns+" FROM notes ORDER BY created_at DESC")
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

func (db *DB) GetNote(ctx context.Context, id int64) (Note, error) {
	if id < 1 {
		return Note{}, sql.ErrNoRows
	}
	return db.readNote(db.conn.QueryRowContext(ctx, "SELECT "+noteColumns+" FROM notes WHERE id = ?", id))
}

func (db *DB) GetNoteByExactTitle(ctx context.Context, title string) (Note, error) {
	return db.readNote(db.conn.QueryRowContext(ctx, "SELECT "+noteColumns+" FROM notes WHERE title = ? COLLATE NOCASE ORDER BY id LIMIT 1", title))
}

func (db *DB) GetNoteByPath(ctx context.Context, path string) (Note, error) {
	stored, err := db.StorePath(path)
	if err != nil {
		return Note{}, err
	}
	return db.readNote(db.conn.QueryRowContext(ctx, "SELECT "+noteColumns+" FROM notes WHERE file_path = ?", stored))
}

func (db *DB) IndexNote(ctx context.Context, id int64, title, content string) error {
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "DELETE FROM notes_fts WHERE rowid = ?", id); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, "INSERT INTO notes_fts(rowid, title, content) VALUES(?, ?, ?)", id, title, content)
		return err
	})
}

func (db *DB) readSource(rows interface{ Scan(...any) error }, withAction bool) (Source, error) {
	var source Source
	var path string
	var sourceURL sql.NullString
	targets := []any{&source.ID, &source.ContentHash, &source.Title, &sourceURL, &source.SourceType, &path, &source.Summary, &source.CreatedAt}
	if withAction {
		targets = append(targets, &source.Action)
	}
	if err := rows.Scan(targets...); err != nil {
		return Source{}, err
	}
	resolved, err := db.ResolvePath(path)
	if err != nil {
		return Source{}, err
	}
	source.FilePath = resolved
	source.SourceURL = nullable(sourceURL)
	return source, nil
}

const sourceColumns = "id, content_hash, title, source_url, source_type, file_path, summary, created_at"

func (db *DB) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := db.conn.QueryContext(ctx, "SELECT "+sourceColumns+" FROM sources ORDER BY created_at DESC, id DESC")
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

func (db *DB) GetSource(ctx context.Context, id int64) (Source, error) {
	if id < 1 {
		return Source{}, sql.ErrNoRows
	}
	return db.readSource(db.conn.QueryRowContext(ctx, "SELECT "+sourceColumns+" FROM sources WHERE id = ?", id), false)
}

func (db *DB) GetSourceByHash(ctx context.Context, hash string) (Source, error) {
	return db.readSource(db.conn.QueryRowContext(ctx, "SELECT "+sourceColumns+" FROM sources WHERE content_hash = ?", hash), false)
}

func (db *DB) InsertSource(ctx context.Context, hash, title, sourceURL, sourceType, path, summary string) (Source, error) {
	storedPath, err := db.StorePath(path)
	if err != nil {
		return Source{}, err
	}
	var nullableURL any
	if sourceURL != "" {
		nullableURL = sourceURL
	}
	result, err := db.conn.ExecContext(ctx, `INSERT INTO sources(content_hash,title,source_url,source_type,file_path,summary) VALUES(?,?,?,?,?,?)`, hash, title, nullableURL, sourceType, storedPath, summary)
	if err != nil {
		return Source{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Source{}, err
	}
	return db.GetSource(ctx, id)
}

func (db *DB) SourcesForNote(ctx context.Context, noteID int64) ([]Source, error) {
	if noteID < 1 {
		return []Source{}, nil
	}
	query := `SELECT s.` + strings.ReplaceAll(sourceColumns, ", ", ", s.") + `, ns.action
		FROM note_sources ns JOIN sources s ON s.id = ns.source_id
		WHERE ns.note_id = ? ORDER BY s.created_at, s.id`
	rows, err := db.conn.QueryContext(ctx, query, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := []Source{}
	for rows.Next() {
		source, err := db.readSource(rows, true)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

func (db *DB) NotesForSource(ctx context.Context, sourceID int64) ([]SourceNote, error) {
	if sourceID < 1 {
		return []SourceNote{}, nil
	}
	rows, err := db.conn.QueryContext(ctx, `SELECT n.id, n.title, n.file_path, n.source_url, ns.action
		FROM note_sources ns JOIN notes n ON n.id = ns.note_id
		WHERE ns.source_id = ? ORDER BY n.created_at`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := []SourceNote{}
	for rows.Next() {
		var note SourceNote
		var path string
		var sourceURL sql.NullString
		if err := rows.Scan(&note.ID, &note.Title, &path, &sourceURL, &note.Action); err != nil {
			return nil, err
		}
		note.FilePath, err = db.ResolvePath(path)
		if err != nil {
			return nil, err
		}
		note.SourceURL = nullable(sourceURL)
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func (db *DB) Links(ctx context.Context) ([]Link, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT source_note_id, target_note_id, similarity FROM links`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []Link{}
	for rows.Next() {
		var link Link
		if err := rows.Scan(&link.Source, &link.Target, &link.Similarity); err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

var searchWords = regexp.MustCompile(`[\p{L}\p{N}_]+`)

var searchStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"be": true, "by": true, "can": true, "could": true, "do": true,
	"does": true, "for": true, "from": true, "how": true, "in": true,
	"is": true, "it": true, "of": true, "on": true, "or": true,
	"should": true, "that": true, "the": true, "this": true, "to": true,
	"was": true, "were": true, "what": true, "when": true, "where": true,
	"which": true, "who": true, "why": true, "would": true, "with": true,
}

func KeywordSearchQueries(value string) []string {
	tokens := searchWords.FindAllString(strings.ToLower(norm.NFKC.String(value)), -1)
	seen := map[string]bool{}
	unique := []string{}
	for _, token := range tokens {
		if !seen[token] {
			seen[token] = true
			unique = append(unique, token)
			if len(unique) == 16 {
				break
			}
		}
	}
	if len(unique) == 0 {
		return nil
	}
	meaningful := []string{}
	for _, token := range unique {
		if !searchStopWords[token] {
			meaningful = append(meaningful, token)
		}
	}
	if len(meaningful) > 0 {
		unique = meaningful
	}
	for i, token := range unique {
		unique[i] = `"` + strings.ReplaceAll(token, `"`, `""`) + `"`
	}
	precise := strings.Join(unique, " AND ")
	broad := strings.Join(unique, " OR ")
	if broad == precise {
		return []string{precise}
	}
	return []string{precise, broad}
}

func (db *DB) SearchKeyword(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("keyword search limit must be 1-100")
	}
	for _, expression := range KeywordSearchQueries(query) {
		rows, err := db.conn.QueryContext(ctx, "SELECT rowid, title, rank FROM notes_fts WHERE notes_fts MATCH ? ORDER BY rank LIMIT ?", expression, limit)
		if err != nil {
			return nil, fmt.Errorf("keyword search: %w", err)
		}
		hits := []SearchHit{}
		for rows.Next() {
			var hit SearchHit
			if err := rows.Scan(&hit.ID, &hit.Title, &hit.Rank); err != nil {
				rows.Close()
				return nil, err
			}
			hits = append(hits, hit)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		if len(hits) > 0 {
			return hits, nil
		}
	}
	return []SearchHit{}, nil
}

var integrationWords = regexp.MustCompile(`[\p{L}\p{N}]+`)

func (db *DB) FindIntegrationCandidates(ctx context.Context, value string, limit int) ([]int64, error) {
	if limit < 1 {
		return []int64{}, nil
	}
	if limit > 50 {
		limit = 50
	}
	query := integrationQuery(value)
	if query == "" {
		return []int64{}, nil
	}
	rows, err := db.conn.QueryContext(ctx, `SELECT n.id FROM notes_fts JOIN notes n ON n.id = notes_fts.rowid WHERE notes_fts MATCH ? ORDER BY notes_fts.rank LIMIT ?`, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func integrationQuery(value string) string {
	seen := map[string]bool{}
	terms := []string{}
	for _, term := range integrationWords.FindAllString(strings.ToLower(value), -1) {
		if len([]rune(term)) < 2 || searchStopWords[term] || seen[term] {
			continue
		}
		seen[term] = true
		terms = append(terms, term)
		if len(terms) == 16 {
			break
		}
	}
	if len(terms) == 0 {
		return ""
	}
	for index, term := range terms {
		terms[index] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	}
	return strings.Join(terms, " OR ")
}

func (db *DB) FindIntegrationCandidateDetails(ctx context.Context, value string, limit int) ([]IntegrationCandidate, error) {
	if limit < 1 {
		return []IntegrationCandidate{}, nil
	}
	if limit > 50 {
		limit = 50
	}
	query := integrationQuery(value)
	if query == "" {
		return []IntegrationCandidate{}, nil
	}
	rows, err := db.conn.QueryContext(ctx, `SELECT n.id, n.title, notes_fts.content FROM notes_fts JOIN notes n ON n.id = notes_fts.rowid WHERE notes_fts MATCH ? ORDER BY notes_fts.rank LIMIT ?`, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := []IntegrationCandidate{}
	for rows.Next() {
		var candidate IntegrationCandidate
		if err := rows.Scan(&candidate.ID, &candidate.Title, &candidate.Body); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}
