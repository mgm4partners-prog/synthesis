package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"golang.org/x/text/unicode/norm"
)

type searchResult struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	Score     float64 `json:"score"`
	MatchType string  `json:"matchType"`
}

func sortSearchResults(values []searchResult) {
	slices.SortStableFunc(values, func(left, right searchResult) int {
		if left.Score != right.Score {
			if left.Score > right.Score {
				return -1
			}
			if left.Score < right.Score {
				return 1
			}
			return 0
		}
		return strings.Compare(strings.ToLower(left.Title), strings.ToLower(right.Title))
	})
}

func (h Handler) semanticSearch(ctx context.Context, query string, active provider.ActiveProviders) ([]catalogue.NearestNote, error) {
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, h.Config.EmbedDimensions)
	if err != nil {
		return nil, err
	}
	status, err := h.DB.SemanticStatus(ctx, &identity)
	if err != nil {
		return nil, err
	}
	if !status.Complete {
		return nil, failure(409, "SEMANTIC_INDEX_INCOMPLETE", fmt.Sprintf("Semantic index is incomplete (%d/%d pages). Rebuild or resume it, or use keyword search.", status.Embedded, status.Total))
	}
	vector, err := h.ProviderClient.Embed(ctx, active.Embedding.APIBase, active.Embedding.APIKey, active.Embedding.Model, query, "query", h.Config.EmbedDimensions)
	if err != nil {
		return nil, err
	}
	return h.DB.FindNearest(ctx, 0, vector, 20)
}

func keywordResults(hits []catalogue.SearchHit) []searchResult {
	results := make([]searchResult, 0, len(hits))
	for _, hit := range hits {
		results = append(results, searchResult{hit.ID, hit.Title, -hit.Rank, "keyword"})
	}
	sortSearchResults(results)
	return results
}

func normalisedSearchText(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(norm.NFKC.String(value)))), " ")
}

func titleMatchBoost(query, title string) float64 {
	q, t := normalisedSearchText(query), normalisedSearchText(title)
	if t == q {
		return 1
	}
	if strings.HasPrefix(t, q) {
		return .25
	}
	if strings.Contains(t, q) {
		return .1
	}
	return 0
}

func fuseSearch(query string, keywords []catalogue.SearchHit, semantic []catalogue.NearestNote) []searchResult {
	type fused struct {
		searchResult
		keyword, semantic bool
	}
	byID := map[int64]*fused{}
	add := func(id int64, title string, rank int, kind string) {
		item, found := byID[id]
		if !found {
			item = &fused{searchResult: searchResult{ID: id, Title: title, Score: titleMatchBoost(query, title)}}
			byID[id] = item
		}
		item.Score += 1 / float64(60+rank+1)
		if kind == "keyword" {
			item.keyword = true
		} else {
			item.semantic = true
		}
	}
	for rank, hit := range keywords {
		add(hit.ID, hit.Title, rank, "keyword")
	}
	for rank, hit := range semantic {
		add(hit.ID, hit.Title, rank, "semantic")
	}
	results := make([]searchResult, 0, len(byID))
	for _, item := range byID {
		item.MatchType = "semantic"
		if item.keyword && item.semantic {
			item.MatchType = "both"
		} else if item.keyword {
			item.MatchType = "keyword"
		}
		results = append(results, item.searchResult)
	}
	sortSearchResults(results)
	if len(results) > 20 {
		results = results[:20]
	}
	return results
}

func (h Handler) search(w http.ResponseWriter, r *http.Request) error {
	query := r.URL.Query().Get("q")
	if len(utf16.Encode([]rune(query))) > 500 {
		return failure(400, "INVALID_INPUT", "Search query is too long")
	}
	if query == "" {
		writeJSON(w, 200, map[string]any{"results": []searchResult{}, "query": ""})
		return nil
	}
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "hybrid"
	}
	if mode != "keyword" && mode != "hybrid" && mode != "semantic" {
		return failure(400, "INVALID_INPUT", "Invalid search mode")
	}
	ctx := r.Context()
	if mode == "semantic" {
		active, err := h.activeProviders()
		if err != nil {
			return failure(500, "SEARCH_FAILED", "Search failed")
		}
		hits, err := h.semanticSearch(ctx, query, active)
		if err != nil {
			return err
		}
		results := make([]searchResult, 0, len(hits))
		for _, hit := range hits {
			results = append(results, searchResult{hit.ID, hit.Title, hit.Similarity, "semantic"})
		}
		sortSearchResults(results)
		writeJSON(w, 200, map[string]any{"results": results, "query": query})
		return nil
	}
	keywords, err := h.DB.SearchKeyword(ctx, query, 20)
	if err != nil {
		return err
	}
	results := keywordResults(keywords)
	if mode == "hybrid" {
		active, err := h.activeProviders()
		if err == nil {
			identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, h.Config.EmbedDimensions)
			if err == nil {
				status, err := h.DB.SemanticStatus(ctx, &identity)
				if err == nil && status.Complete {
					// The existing hybrid route still ranks keyword matches when the
					// embedding service is temporarily unavailable.
					semantic, _ := h.semanticSearch(ctx, query, active)
					results = fuseSearch(query, keywords, semantic)
				}
			}
		}
	}
	writeJSON(w, 200, map[string]any{"results": results, "query": query})
	return nil
}
