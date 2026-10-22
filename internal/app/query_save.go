package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var slugSeparator = regexp.MustCompile(`[^a-z0-9]+`)

func pageSlug(title string) string {
	value := strings.Trim(slugSeparator.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(value) > 80 {
		value = strings.Trim(value[:80], "-")
	}
	if value == "" {
		return "wiki-page"
	}
	return value
}

func createSynthesisFile(ctx context.Context, db *catalogue.DB, root, title, markdown string) (string, error) {
	directory := filepath.Join(root, "notes")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Vault notes must be a regular directory")
	}
	base := pageSlug(title)
	for suffix := 1; suffix <= 1000; suffix++ {
		filename := base + ".md"
		if suffix > 1 {
			filename = fmt.Sprintf("%s-%d.md", base, suffix)
		}
		path := filepath.Join(directory, filename)
		if _, err := db.GetNoteByPath(ctx, path); err == nil {
			continue
		} else if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := file.WriteString(markdown); err != nil {
			file.Close()
			_ = os.Remove(path)
			return "", err
		}
		if err := file.Sync(); err != nil {
			file.Close()
			_ = os.Remove(path)
			return "", err
		}
		if err := file.Close(); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("Could not allocate a unique filename for page: %s", title)
}

type SavedSynthesis struct {
	ID       int64    `json:"id"`
	Title    string   `json:"title"`
	Warnings []string `json:"warnings,omitempty"`
}

func SaveQuery(ctx context.Context, db *catalogue.DB, root string, pageValue wiki.Page, citedNoteIDs []int64, active provider.ActiveProviders, client provider.Client, question string, dimensions int) (SavedSynthesis, error) {
	page, err := wiki.ValidatePage(pageValue)
	if err != nil {
		return SavedSynthesis{}, err
	}
	if page.Type != "synthesis" {
		return SavedSynthesis{}, errors.New("Only synthesis pages can be saved from a wiki query")
	}
	if existing, err := db.GetNoteByExactTitle(ctx, page.Title); err == nil {
		return SavedSynthesis{}, catalogue.ExistingTitleError{ID: existing.ID, Title: page.Title}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SavedSynthesis{}, err
	}
	citedTitles := map[string]bool{}
	for _, id := range citedNoteIDs {
		note, err := db.GetNote(ctx, id)
		if err != nil {
			return SavedSynthesis{}, fmt.Errorf("Cited wiki page %d does not exist", id)
		}
		citedTitles[strings.ToLower(note.Title)] = true
	}
	linkedTitles := map[string]bool{}
	for _, title := range page.Links {
		linkedTitles[strings.ToLower(title)] = true
	}
	if len(citedTitles) != len(linkedTitles) {
		return SavedSynthesis{}, errors.New("Synthesis page links must match its cited wiki pages")
	}
	for title := range citedTitles {
		if !linkedTitles[title] {
			return SavedSynthesis{}, errors.New("Synthesis page links must match its cited wiki pages")
		}
	}
	sources, err := db.SourcesForNotes(ctx, citedNoteIDs)
	if err != nil {
		return SavedSynthesis{}, err
	}
	if len(sources) == 0 {
		return SavedSynthesis{}, errors.New("Cited wiki pages have no immutable source provenance")
	}
	references := make([]wiki.SourceReference, len(sources))
	sourceIDs := make([]int64, len(sources))
	for i, source := range sources {
		references[i] = wiki.SourceReference{Title: source.Title, ContentHash: source.ContentHash}
		if source.SourceURL != nil {
			references[i].URL = *source.SourceURL
		}
		sourceIDs[i] = source.ID
	}
	markdown, err := wiki.RenderPage(page, references, nil)
	if err != nil {
		return SavedSynthesis{}, err
	}
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, dimensions)
	if err != nil {
		return SavedSynthesis{}, err
	}
	if _, err := db.ActivateSemanticIndex(ctx, identity); err != nil {
		return SavedSynthesis{}, err
	}
	embedding, err := client.Embed(ctx, active.Embedding.APIBase, active.Embedding.APIKey, active.Embedding.Model, page.Title+"\n"+page.Body, "document", dimensions)
	if err != nil {
		return SavedSynthesis{}, err
	}
	path, err := createSynthesisFile(ctx, db, root, page.Title, markdown)
	if err != nil {
		return SavedSynthesis{}, err
	}
	id, err := db.AddSynthesis(ctx, page.Title, path, page.Body, embedding, sourceIDs)
	if err != nil {
		if cleanupErr := os.Remove(path); cleanupErr != nil {
			return SavedSynthesis{}, errors.Join(err, cleanupErr)
		}
		return SavedSynthesis{}, err
	}
	saved := SavedSynthesis{ID: id, Title: page.Title}
	// The page is committed. Report maintenance failures as warnings so callers
	// never retry a successful save as if it had failed.
	ctx = context.WithoutCancel(ctx)
	status, statusErr := db.SemanticStatus(ctx, nil)
	if statusErr != nil {
		saved.Warnings = append(saved.Warnings, "Semantic connections could not be refreshed; rebuild the semantic index")
	} else {
		if status.Complete {
			_, statusErr = db.ComputeLinks(ctx, 8)
		} else {
			statusErr = db.ClearLinks(ctx)
		}
		if statusErr != nil {
			saved.Warnings = append(saved.Warnings, "Semantic connections could not be refreshed; rebuild the semantic index")
		}
	}
	if err := RebuildWikiIndex(ctx, db, root); err != nil {
		saved.Warnings = append(saved.Warnings, "The wiki index could not be refreshed; rebuild the catalogue")
	}
	if err := AppendWikiLog(root, wiki.LogEntry{Operation: "query", Subject: question, Changes: []wiki.LogChange{{Action: "create", PageTitle: page.Title, PageType: "synthesis"}}}); err != nil {
		saved.Warnings = append(saved.Warnings, "The wiki log could not be updated")
	}
	return saved, nil
}
