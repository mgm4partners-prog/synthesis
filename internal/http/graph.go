package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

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
	return wiki.BuildGraphContext(ctx, graphNotes, graphLinks)
}

const (
	defaultGraphBreadth = 3
	maxGraphBreadth     = 8
	maxGraphMatches     = 20
)

func graphViewOptions(r *http.Request) (wiki.GraphViewOptions, bool, error) {
	options := wiki.GraphViewOptions{Breadth: defaultGraphBreadth}
	invalid := func() (wiki.GraphViewOptions, bool, error) {
		return options, false, failure(400, "INVALID_INPUT", "Invalid graph view options")
	}
	if len(r.URL.RawQuery) > 16*1024 {
		return invalid()
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return invalid()
	}
	if !values.Has("view") {
		return options, false, nil
	}
	allowed := map[string]bool{"view": true, "breadth": true, "matches": true, "focus": true, "pageQuery": true, "connectionQuery": true}
	for key, entries := range values {
		if !allowed[key] || len(entries) != 1 {
			return invalid()
		}
	}
	if values.Get("view") != "1" {
		return invalid()
	}
	if values.Has("breadth") {
		raw := values.Get("breadth")
		if raw == "" || strings.IndexFunc(raw, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return invalid()
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value > maxGraphBreadth {
			return invalid()
		}
		options.Breadth = value
	}
	parseID := func(raw string) (int64, bool) {
		if raw == "" || strings.IndexFunc(raw, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return 0, false
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		return id, err == nil && id > 0 && id <= 9_007_199_254_740_991
	}
	if values.Has("focus") {
		id, valid := parseID(values.Get("focus"))
		if !valid {
			return invalid()
		}
		options.FocusID = id
	}
	if values.Has("matches") {
		options.Search = true
		raw := values.Get("matches")
		if raw != "" {
			ids := strings.Split(raw, ",")
			if len(ids) > maxGraphMatches {
				return invalid()
			}
			seen := make(map[int64]bool, len(ids))
			for _, item := range ids {
				id, valid := parseID(item)
				if !valid || seen[id] {
					return invalid()
				}
				seen[id] = true
				options.MatchIDs = append(options.MatchIDs, id)
			}
		}
	}
	for _, key := range []string{"pageQuery", "connectionQuery"} {
		value := values.Get(key)
		if !utf8.ValidString(value) || len(utf16.Encode([]rune(value))) > 500 {
			return invalid()
		}
	}
	options.PageQuery, options.ConnectionQuery = values.Get("pageQuery"), values.Get("connectionQuery")
	return options, true, nil
}

func (h Handler) graph(w http.ResponseWriter, r *http.Request) error {
	options, view, err := graphViewOptions(r)
	if err != nil {
		return err
	}
	graph, err := h.loadGraph(r.Context())
	if err != nil {
		return err
	}
	if view {
		writeJSON(w, 200, graph.View(options))
	} else {
		writeJSON(w, 200, graph)
	}
	return nil
}
