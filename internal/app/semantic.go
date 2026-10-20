package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type SemanticRebuildResult struct {
	Compatible bool `json:"compatible"`
	Embedded   int  `json:"embedded"`
	Total      int  `json:"total"`
	Remaining  int  `json:"remaining"`
	Complete   bool `json:"complete"`
	Processed  int  `json:"processed"`
	Links      int  `json:"links"`
}

func RebuildSemanticIndex(ctx context.Context, db *catalogue.DB, active provider.ActiveProviders, client provider.Client, dimensions, limit int) (SemanticRebuildResult, error) {
	if limit < 1 || limit > 100 {
		return SemanticRebuildResult{}, errors.New("Semantic rebuild limit must be between 1 and 100")
	}
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, dimensions)
	if err != nil {
		return SemanticRebuildResult{}, err
	}
	status, err := db.ActivateSemanticIndex(ctx, identity)
	if err != nil {
		return SemanticRebuildResult{}, err
	}
	if !status.Complete {
		if err := db.ClearLinks(ctx); err != nil {
			return SemanticRebuildResult{}, err
		}
	}
	notes, err := db.NotesWithoutEmbeddings(ctx, limit)
	if err != nil {
		return SemanticRebuildResult{}, err
	}
	processed := 0
	for _, note := range notes {
		before, err := os.ReadFile(note.FilePath)
		if err != nil {
			return SemanticRebuildResult{}, err
		}
		page, err := wiki.ParsePage(string(before))
		if err != nil {
			return SemanticRebuildResult{}, err
		}
		vector, err := client.Embed(ctx, active.Embedding.APIBase, active.Embedding.APIKey, active.Embedding.Model, page.Title+"\n"+page.Body, "document", dimensions)
		if err != nil {
			return SemanticRebuildResult{}, err
		}
		after, err := os.ReadFile(note.FilePath)
		if err != nil {
			return SemanticRebuildResult{}, err
		}
		if string(after) != string(before) {
			return SemanticRebuildResult{}, fmt.Errorf("Wiki page %q changed during semantic indexing", note.Title)
		}
		if err := db.UpsertEmbedding(ctx, note.ID, vector); err != nil {
			return SemanticRebuildResult{}, err
		}
		processed++
	}
	status, err = db.SemanticStatus(ctx, &identity)
	if err != nil {
		return SemanticRebuildResult{}, err
	}
	links := 0
	if status.Complete {
		links, err = db.ComputeLinks(ctx, 8)
		if err != nil {
			return SemanticRebuildResult{}, err
		}
	}
	return SemanticRebuildResult{status.Compatible, status.Embedded, status.Total, status.Remaining, status.Complete, processed, links}, nil
}
