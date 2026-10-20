package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const (
	maxChunks        = 32
	maxItemsPerChunk = 8
	maxCandidates    = maxChunks * maxItemsPerChunk
	maxFinalNotes    = 8
)

type DistilNote struct {
	wiki.Page
	SourcePages []int `json:"sourcePages,omitempty"`
}

type DistilResult struct {
	Summary string       `json:"summary"`
	Notes   []DistilNote `json:"notes"`
}

func parseDistilNote(raw json.RawMessage, label string) (DistilNote, error) {
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return DistilNote{}, fmt.Errorf("%s must be a JSON object", label)
	}
	var page wiki.Page
	if err := json.Unmarshal(raw, &page); err != nil {
		return DistilNote{}, fmt.Errorf("%s must be a valid wiki page", label)
	}
	if len(page.Tags) > 3 {
		page.Tags = page.Tags[:3]
	}
	if page.Links == nil {
		page.Links = []string{}
	}
	page, err := wiki.ValidatePage(page)
	if err != nil {
		return DistilNote{}, err
	}
	if utf16Length(page.Body) > 4_000 {
		return DistilNote{}, fmt.Errorf("%s.body exceeds 4000 characters", label)
	}
	if len(page.Tags) == 0 {
		return DistilNote{}, fmt.Errorf("%s.tags must contain at least one item", label)
	}
	if len(page.Links) > 8 {
		return DistilNote{}, fmt.Errorf("%s.links must contain at most 8 items", label)
	}
	note := DistilNote{Page: page}
	if rawPages, found := value["source_pages"]; found {
		var pages []int
		if len(rawPages) == 0 || rawPages[0] != '[' || json.Unmarshal(rawPages, &pages) != nil || len(pages) > 50 {
			return DistilNote{}, fmt.Errorf("%s.source_pages must contain at most 50 positive integers", label)
		}
		seen := map[int]bool{}
		for _, number := range pages {
			if number < 1 || number > 9_007_199_254_740_991 {
				return DistilNote{}, fmt.Errorf("%s.source_pages must contain at most 50 positive integers", label)
			}
			if !seen[number] {
				note.SourcePages = append(note.SourcePages, number)
				seen[number] = true
			}
		}
		sort.Ints(note.SourcePages)
	}
	return note, nil
}

func parseDistilArray(raw json.RawMessage, label string, maxItems, minItems int, resolveLinks bool) ([]DistilNote, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return nil, fmt.Errorf("%s must be an array", label)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%s must be an array", label)
	}
	if len(items) < minItems || len(items) > maxItems {
		return nil, fmt.Errorf("%s must contain %d-%d notes; received %d", label, minItems, maxItems, len(items))
	}
	notes := make([]DistilNote, 0, len(items))
	titles := map[string]string{}
	for index, item := range items {
		note, err := parseDistilNote(item, fmt.Sprintf("%s[%d]", label, index))
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(note.Title)
		if titles[key] != "" {
			return nil, fmt.Errorf("%s contains duplicate page title %s", label, note.Title)
		}
		titles[key] = note.Title
		notes = append(notes, note)
	}
	if resolveLinks {
		for index := range notes {
			links := []string{}
			for _, link := range notes[index].Links {
				if title := titles[strings.ToLower(link)]; title != "" {
					links = append(links, title)
				}
			}
			notes[index].Links = links
		}
	}
	return notes, nil
}

var (
	markdownImage = regexp.MustCompile(`!\[([^]]*)\]\([^)]*\)`)
	markdownLink  = regexp.MustCompile(`\[([^]]+)\]\([^)]*\)`)
	wikiLink      = regexp.MustCompile(`\[\[([^]]+)\]\]`)
	htmlTag       = regexp.MustCompile(`</?[A-Za-z][^>]*>`)
	blockMarker   = regexp.MustCompile(`(?m)^[\s]*[#>*+-]+[\s]+`)
)

func summaryExcerpt(value string, maxLength int) string {
	value = markdownImage.ReplaceAllString(value, "$1")
	value = markdownLink.ReplaceAllString(value, "$1")
	value = wikiLink.ReplaceAllString(value, "$1")
	value = htmlTag.ReplaceAllString(value, " ")
	value = blockMarker.ReplaceAllString(value, "")
	value = strings.Map(func(r rune) rune {
		if strings.ContainsRune("*_~`", r) {
			return -1
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if utf16Length(value) <= maxLength {
		return value
	}
	runes := []rune(value)
	end := 0
	units := 0
	for end < len(runes) && units < maxLength-1 {
		width := 1
		if runes[end] > 0xffff {
			width = 2
		}
		if units+width > maxLength-1 {
			break
		}
		units += width
		end++
	}
	lastSpace := strings.LastIndex(string(runes[:end]), " ")
	if lastSpace >= int(float64(maxLength)*0.7) {
		end = utf8.RuneCountInString(string(runes[:end])[:lastSpace])
	}
	return strings.TrimRight(string(runes[:end]), " ") + "…"
}

func distilSummary(notes []DistilNote) (string, error) {
	findings := []string{}
	for _, note := range notes[:min(len(notes), 3)] {
		findings = append(findings, summaryExcerpt(note.Title, 120)+" — "+summaryExcerpt(note.Body, 260))
	}
	result := "Key findings: " + strings.Join(findings, " ")
	if remaining := len(notes) - len(findings); remaining > 0 {
		result += fmt.Sprintf(" %d additional finding", remaining)
		if remaining != 1 {
			result += "s"
		}
		result += " captured."
	}
	if utf16Length(result) > 2_000 {
		return "", errors.New("Source summary exceeds 2000 characters")
	}
	return result, nil
}

func Distil(ctx context.Context, client provider.Client, active provider.ActiveProviders, transcript, schema string, sourcePageCount int) (DistilResult, error) {
	validatedSchema, err := wiki.ValidateSchema(schema)
	if err != nil {
		return DistilResult{}, err
	}
	chunks, err := SplitTranscript(transcript, 12_000, 500)
	if err != nil {
		return DistilResult{}, err
	}
	extractSystem, err := wiki.PromptWithSchema(extractPrompt, validatedSchema)
	if err != nil {
		return DistilResult{}, err
	}
	consolidateSystem, err := wiki.PromptWithSchema(consolidatePrompt, validatedSchema)
	if err != nil {
		return DistilResult{}, err
	}
	results := make([][]DistilNote, len(chunks))
	work := make(chan int)
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var workers sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	for range min(3, len(chunks)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range work {
				parsed, requestErr := provider.StructuredChatCompletion(workerCtx, client, "Extraction response", active.Chat.APIBase, active.Chat.APIKey, active.Chat.ExtractModel, extractSystem, chunks[index], provider.ChatOptions{Temperature: 0, MaxTokens: 2_000, JSONMode: true}, func(content string) ([]DistilNote, error) {
					var object map[string]json.RawMessage
					if err := provider.ParseJSONResponse(content, "Extraction response", &object); err != nil {
						return nil, err
					}
					return parseDistilArray(object["items"], "Extraction response.items", maxItemsPerChunk, 0, false)
				})
				if requestErr != nil {
					errOnce.Do(func() { firstErr = requestErr; cancel() })
					continue
				}
				results[index] = parsed
			}
		}()
	}
	for index := range chunks {
		select {
		case work <- index:
		case <-workerCtx.Done():
			break
		}
	}
	close(work)
	workers.Wait()
	if firstErr != nil {
		return DistilResult{}, firstErr
	}
	if err := ctx.Err(); err != nil {
		return DistilResult{}, err
	}
	candidates := []DistilNote{}
	for _, group := range results {
		candidates = append(candidates, group...)
	}
	if len(candidates) == 0 || len(candidates) > maxCandidates {
		return DistilResult{}, fmt.Errorf("Extraction produced %d candidates; expected 1-%d", len(candidates), maxCandidates)
	}
	providerCandidates := make([]map[string]any, 0, len(candidates))
	for _, candidate := range candidates {
		value := map[string]any{"title": candidate.Title, "type": candidate.Type, "body": candidate.Body, "tags": candidate.Tags, "links": candidate.Links}
		if len(candidate.SourcePages) > 0 {
			value["source_pages"] = candidate.SourcePages
		}
		providerCandidates = append(providerCandidates, value)
	}
	input, err := json.Marshal(map[string]any{"candidates": providerCandidates})
	if err != nil {
		return DistilResult{}, err
	}
	notes, err := provider.StructuredChatCompletion(ctx, client, "Consolidation response", active.Chat.APIBase, active.Chat.APIKey, active.Chat.ConsolidateModel, consolidateSystem, string(input), provider.ChatOptions{Temperature: 0.1, MaxTokens: 4_000, JSONMode: true}, func(content string) ([]DistilNote, error) {
		var object map[string]json.RawMessage
		if err := provider.ParseJSONResponse(content, "Consolidation response", &object); err != nil {
			return nil, err
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(object["notes"], &entries); err != nil {
			return nil, errors.New("Consolidation response.notes must be an array")
		}
		if len(entries) > maxCandidates {
			return nil, fmt.Errorf("Consolidation response.notes exceeds the safe limit of %d; received %d", maxCandidates, len(entries))
		}
		if len(entries) > maxFinalNotes {
			entries = entries[:maxFinalNotes]
		}
		limited, err := json.Marshal(entries)
		if err != nil {
			return nil, err
		}
		return parseDistilArray(limited, "Consolidation response.notes", maxFinalNotes, 1, true)
	})
	if err != nil {
		return DistilResult{}, err
	}
	if sourcePageCount > 0 {
		for _, note := range notes {
			if len(note.SourcePages) == 0 {
				return DistilResult{}, fmt.Errorf("PDF page provenance for %q is missing or out of range", note.Title)
			}
			for _, page := range note.SourcePages {
				if page > sourcePageCount {
					return DistilResult{}, fmt.Errorf("PDF page provenance for %q is missing or out of range", note.Title)
				}
			}
		}
	} else {
		for index := range notes {
			notes[index].SourcePages = nil
		}
	}
	summary, err := distilSummary(notes)
	if err != nil {
		return DistilResult{}, err
	}
	return DistilResult{Summary: summary, Notes: notes}, nil
}
