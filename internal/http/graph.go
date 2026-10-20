package server

import (
	"context"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func (h Handler) loadGraph(ctx context.Context) (wiki.Graph, error) {
	notes, err := h.DB.ListNotes(ctx)
	if err != nil {
		return wiki.Graph{}, err
	}
	links, err := h.DB.Links(ctx)
	if err != nil {
		return wiki.Graph{}, err
	}
	graphNotes := make([]wiki.GraphSourceNote, len(notes))
	for i, note := range notes {
		graphNotes[i] = wiki.GraphSourceNote{ID: note.ID, Title: note.Title, FilePath: note.FilePath}
	}
	graphLinks := make([]wiki.GraphSemanticLink, len(links))
	for i, link := range links {
		graphLinks[i] = wiki.GraphSemanticLink{Source: link.Source, Target: link.Target, Similarity: link.Similarity}
	}
	return wiki.BuildGraph(graphNotes, graphLinks), nil
}
