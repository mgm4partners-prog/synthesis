package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
)

var ErrDiscoveryNotFound = errors.New("discovery not found")
var ErrDiscoveryState = errors.New("discovery is no longer reviewable")

var discoveryHash = regexp.MustCompile(`^[a-f0-9]{64}$`)
var discoveryTypes = map[string]bool{
	"consolidation_candidate": true, "supports": true, "contradicts": true,
	"mechanistic": true, "causal_hypothesis": true, "temporal": true,
	"depends_on": true, "analogous": true, "shared_constraint": true, "research_gap": true,
}

type DiscoveryPageView struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

type DiscoverySourceView struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	SourceURL *string `json:"sourceUrl"`
}

type DiscoveryView struct {
	ID               int64                 `json:"id"`
	Status           string                `json:"status"`
	RelationshipType string                `json:"relationshipType"`
	Explanation      string                `json:"explanation"`
	Significance     string                `json:"significance"`
	Pages            []DiscoveryPageView   `json:"pages"`
	PageHashes       []string              `json:"pageHashes"`
	Sources          []DiscoverySourceView `json:"sources"`
	ProductionMethod string                `json:"productionMethod"`
	Model            string                `json:"model"`
	Confidence       float64               `json:"confidence"`
	CreatedAt        string                `json:"createdAt"`
	ReviewedAt       *string               `json:"reviewedAt"`
	ProposalKind     string                `json:"proposalKind"`
}

func storedDiscoveryIDs(value, label string, minCount, maxCount int) ([]int64, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(value), &ids); err != nil {
		return nil, fmt.Errorf("%s is invalid JSON", label)
	}
	if len(ids) < minCount || len(ids) > maxCount {
		return nil, fmt.Errorf("%s must contain %d-%d IDs", label, minCount, maxCount)
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id < 1 || id > 9_007_199_254_740_991 || seen[id] {
			return nil, fmt.Errorf("%s contains duplicate or invalid IDs", label)
		}
		seen[id] = true
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func discoveryText(value, label string, limit int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" || len(utf16.Encode([]rune(text))) > limit {
		return "", fmt.Errorf("%s must contain 1-%d characters", label, limit)
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%s must not contain control characters", label)
		}
	}
	return text, nil
}

func discoveryView(record catalogue.DiscoveryRecord, notes map[int64]catalogue.Note, sources map[int64]catalogue.Source) (DiscoveryView, error) {
	pageIDs, err := storedDiscoveryIDs(record.PageIDsJSON, "Discovery page IDs", 2, 4)
	if err != nil {
		return DiscoveryView{}, err
	}
	sourceIDs, err := storedDiscoveryIDs(record.SourceIDsJSON, "Discovery source IDs", 1, 4096)
	if err != nil {
		return DiscoveryView{}, err
	}
	view := DiscoveryView{ID: record.ID, Status: record.Status, RelationshipType: record.RelationshipType, Pages: []DiscoveryPageView{}, PageHashes: []string{}, Sources: []DiscoverySourceView{}, Confidence: record.Confidence, CreatedAt: record.CreatedAt, ReviewedAt: record.ReviewedAt, ProposalKind: "relationship"}
	for _, id := range pageIDs {
		note, found := notes[id]
		if !found {
			return DiscoveryView{}, fmt.Errorf("Discovery %d page %d is missing", record.ID, id)
		}
		view.Pages = append(view.Pages, DiscoveryPageView{note.ID, note.Title})
	}
	var hashes []string
	if json.Unmarshal([]byte(record.PageHashesJSON), &hashes) == nil && len(hashes) == len(pageIDs) {
		valid := true
		for _, hash := range hashes {
			valid = valid && discoveryHash.MatchString(hash)
		}
		if valid {
			view.PageHashes = hashes
		}
	}
	for _, id := range sourceIDs {
		source, found := sources[id]
		if !found {
			return DiscoveryView{}, fmt.Errorf("Discovery %d source %d is missing", record.ID, id)
		}
		view.Sources = append(view.Sources, DiscoverySourceView{source.ID, source.Title, source.SourceURL})
	}
	if !discoveryTypes[record.RelationshipType] {
		return DiscoveryView{}, fmt.Errorf("Discovery %d relationship type is invalid", record.ID)
	}
	if math.IsNaN(record.Confidence) || math.IsInf(record.Confidence, 0) || record.Confidence < 0 || record.Confidence > 1 {
		return DiscoveryView{}, fmt.Errorf("Discovery %d confidence is invalid", record.ID)
	}
	if view.Explanation, err = discoveryText(record.Explanation, "Discovery explanation", 1000); err != nil {
		return DiscoveryView{}, err
	}
	if view.Significance, err = discoveryText(record.Significance, "Discovery significance", 1000); err != nil {
		return DiscoveryView{}, err
	}
	if view.ProductionMethod, err = discoveryText(record.ProductionMethod, "Discovery production method", 100); err != nil {
		return DiscoveryView{}, err
	}
	if view.Model, err = discoveryText(record.Model, "Discovery model", 200); err != nil {
		return DiscoveryView{}, err
	}
	if record.RelationshipType == "consolidation_candidate" {
		view.ProposalKind = "consolidation"
	}
	return view, nil
}

func discoveryViews(ctx context.Context, db *catalogue.DB, records []catalogue.DiscoveryRecord) ([]DiscoveryView, error) {
	noteList, err := db.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	sourceList, err := db.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	notes := map[int64]catalogue.Note{}
	for _, note := range noteList {
		notes[note.ID] = note
	}
	sources := map[int64]catalogue.Source{}
	for _, source := range sourceList {
		sources[source.ID] = source
	}
	views := make([]DiscoveryView, 0, len(records))
	for _, record := range records {
		view, err := discoveryView(record, notes, sources)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func GetDiscoveryView(ctx context.Context, db *catalogue.DB, id int64) (DiscoveryView, error) {
	record, err := db.GetDiscovery(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return DiscoveryView{}, fmt.Errorf("%w: Discovery %d not found", ErrDiscoveryNotFound, id)
	}
	if err != nil {
		return DiscoveryView{}, err
	}
	views, err := discoveryViews(ctx, db, []catalogue.DiscoveryRecord{record})
	if err != nil {
		return DiscoveryView{}, err
	}
	return views[0], nil
}

func ListDiscoveryViews(ctx context.Context, db *catalogue.DB, status string) ([]DiscoveryView, error) {
	records, err := db.ListDiscoveries(ctx, status)
	if err != nil {
		return nil, err
	}
	return discoveryViews(ctx, db, records)
}

func ValidDiscoveryRelationshipType(value string) bool {
	return discoveryTypes[value]
}

type DiscoveryPage struct {
	Discoveries []DiscoveryView `json:"discoveries"`
	Total       int             `json:"total"`
	Limit       int             `json:"limit"`
	Offset      int             `json:"offset"`
	Types       []string        `json:"types"`
}

func SearchDiscoveryViews(ctx context.Context, db *catalogue.DB, search catalogue.DiscoverySearch) (DiscoveryPage, error) {
	if search.Limit < 1 || search.Limit > 100 || search.Offset < 0 || search.Offset > 100_000 ||
		search.Status != "open" && search.Status != "all" && search.Status != "pending" && search.Status != "investigating" && search.Status != "confirmed" && search.Status != "rejected" {
		return DiscoveryPage{}, errors.New("invalid discovery search")
	}
	if search.Text != "" {
		return searchDiscoveryViewsText(ctx, db, search)
	}
	records, total, types, err := db.SearchDiscoveries(ctx, search)
	if err != nil {
		return DiscoveryPage{}, err
	}
	views, err := discoveryViews(ctx, db, records)
	if err != nil {
		return DiscoveryPage{}, err
	}
	return DiscoveryPage{Discoveries: views, Total: total, Limit: search.Limit, Offset: search.Offset, Types: types}, nil
}

// Compare the complete displayed text in Go before paging. SQLite LIKE folds
// ASCII only, and joining the page and source titles is part of this filter.
func searchDiscoveryViewsText(ctx context.Context, db *catalogue.DB, search catalogue.DiscoverySearch) (DiscoveryPage, error) {
	notes, sources, err := db.DiscoveryTitleIndex(ctx)
	if err != nil {
		return DiscoveryPage{}, err
	}
	query := strings.ToLower(search.Text)
	records, total, types, err := db.FilterDiscoveries(ctx, search, func(record catalogue.DiscoveryRecord) (bool, error) {
		pageIDs, err := storedDiscoveryIDs(record.PageIDsJSON, "Discovery page IDs", 2, 4)
		if err != nil {
			return false, err
		}
		sourceIDs, err := storedDiscoveryIDs(record.SourceIDsJSON, "Discovery source IDs", 1, 4096)
		if err != nil {
			return false, err
		}
		text := []string{record.RelationshipType, record.Explanation, record.Significance}
		for _, id := range pageIDs {
			title, found := notes[id]
			if !found {
				return false, fmt.Errorf("Discovery %d page %d is missing", record.ID, id)
			}
			text = append(text, title)
		}
		for _, id := range sourceIDs {
			title, found := sources[id]
			if !found {
				return false, fmt.Errorf("Discovery %d source %d is missing", record.ID, id)
			}
			text = append(text, title)
		}
		return strings.Contains(strings.ToLower(strings.Join(text, " ")), query), nil
	})
	if err != nil {
		return DiscoveryPage{}, err
	}
	views, err := discoveryViews(ctx, db, records)
	if err != nil {
		return DiscoveryPage{}, err
	}
	return DiscoveryPage{Discoveries: views, Total: total, Limit: search.Limit, Offset: search.Offset, Types: types}, nil
}

func ReviewDiscovery(ctx context.Context, db *catalogue.DB, id int64, status string) (DiscoveryView, error) {
	record, err := db.GetDiscovery(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return DiscoveryView{}, fmt.Errorf("%w: Discovery %d not found", ErrDiscoveryNotFound, id)
	}
	if err != nil {
		return DiscoveryView{}, err
	}
	if status == "investigating" {
		if err := assertDiscoveryEvidenceCurrent(ctx, db, record); err != nil {
			return DiscoveryView{}, err
		}
	}
	ok, err := db.ReviewDiscovery(ctx, id, status)
	if err != nil {
		return DiscoveryView{}, err
	}
	if !ok {
		return DiscoveryView{}, fmt.Errorf("%w: Discovery %d is already %s", ErrDiscoveryState, id, record.Status)
	}
	return GetDiscoveryView(ctx, db, id)
}
