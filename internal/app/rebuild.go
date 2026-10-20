package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type RebuildResult struct {
	SourceCount     int      `json:"sourceCount"`
	NoteCount       int      `json:"noteCount"`
	ProvenanceCount int      `json:"provenanceCount"`
	Reset           []string `json:"reset"`
}

func wikiIndex(prepared vault.PreparedCatalogue) (string, error) {
	entries := make([]wiki.IndexEntry, len(prepared.Notes))
	for i, note := range prepared.Notes {
		summary := note.Body
		if split := strings.Index(summary, "\n\n"); split >= 0 {
			summary = summary[:split]
		}
		entries[i] = wiki.IndexEntry{Title: note.Title, Type: note.Page.Type, Summary: summary}
	}
	return wiki.RenderIndex(entries)
}

func replaceIndex(root, content string) (func() error, error) {
	notesDir := filepath.Join(root, "notes")
	if err := os.MkdirAll(notesDir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(notesDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Vault notes must be a regular directory")
	}
	indexPath := filepath.Join(notesDir, "index.md")
	var before []byte
	before, err = os.ReadFile(indexPath)
	hadIndex := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if hadIndex {
		info, err := os.Lstat(indexPath)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("Wiki index must be a regular file")
		}
	}
	temporary, err := os.CreateTemp(notesDir, ".synthesis-index-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.WriteString(content); err != nil {
		temporary.Close()
		return nil, err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return nil, err
	}
	if err := temporary.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary.Name(), indexPath); err != nil {
		return nil, err
	}
	rollback := func() error {
		if !hadIndex {
			return os.Remove(indexPath)
		}
		return os.WriteFile(indexPath, before, 0600)
	}
	return rollback, nil
}

// RebuildCatalogue changes only derived files and SQLite after all
// authoritative files have passed preflight.
func RebuildCatalogue(ctx context.Context, db *catalogue.DB, root string) (RebuildResult, error) {
	if _, err := vault.EnsureManifest(root); err != nil {
		return RebuildResult{}, err
	}
	if _, err := wiki.EnsureSchema(root); err != nil {
		return RebuildResult{}, err
	}
	prepared, err := vault.Preflight(root)
	if err != nil {
		return RebuildResult{}, err
	}
	index, err := wikiIndex(prepared)
	if err != nil {
		return RebuildResult{}, err
	}
	rollback, err := replaceIndex(root, index)
	if err != nil {
		return RebuildResult{}, err
	}
	if err := db.ReplaceCatalogue(ctx, prepared); err != nil {
		if restoreErr := rollback(); restoreErr != nil {
			return RebuildResult{}, errors.Join(err, restoreErr)
		}
		return RebuildResult{}, err
	}
	provenance := 0
	for _, note := range prepared.Notes {
		provenance += len(note.SourceHashes)
	}
	return RebuildResult{
		SourceCount: len(prepared.Sources), NoteCount: len(prepared.Notes), ProvenanceCount: provenance,
		Reset: []string{"embeddings", "semantic_links", "proposals", "discovery_candidates", "discoveries"},
	}, nil
}
