package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func mergePageValues(existing, incoming []string, limit int) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range append(append([]string{}, existing...), incoming...) {
		key := strings.ToLower(value)
		if !seen[key] {
			seen[key] = true
			result = append(result, value)
			if len(result) == limit {
				break
			}
		}
	}
	return result
}

func RewritePage(ctx context.Context, client provider.Client, active provider.ActiveProviders, existing wiki.Page, incoming []DistilNote, action, schema string) (wiki.Page, error) {
	existing, err := wiki.ValidatePage(existing)
	if err != nil {
		return wiki.Page{}, err
	}
	if len(incoming) == 0 {
		return wiki.Page{}, errors.New("Wiki page rewrite requires at least one incoming page")
	}
	pages := make([]wiki.Page, 0, len(incoming))
	tags := append([]string{}, existing.Tags...)
	links := append([]string{}, existing.Links...)
	for _, note := range incoming {
		validated, err := wiki.ValidatePage(note.Page)
		if err != nil {
			return wiki.Page{}, err
		}
		pages = append(pages, validated)
		tags = append(tags, validated.Tags...)
		links = append(links, validated.Links...)
	}
	tags = mergePageValues(nil, tags, 12)
	links = mergePageValues(nil, links, 50)
	prompt, err := wiki.PromptWithSchema(rewritePrompt, schema)
	if err != nil {
		return wiki.Page{}, err
	}
	input, err := json.Marshal(map[string]any{"action": action, "existing_page": existing, "new_pages": pages})
	if err != nil {
		return wiki.Page{}, err
	}
	return provider.StructuredChatCompletion(ctx, client, "Wiki page rewrite", active.Chat.APIBase, active.Chat.APIKey, active.Chat.RewriteModel, prompt, string(input), provider.ChatOptions{Temperature: 0.1, MaxTokens: 2_000, JSONMode: true}, func(content string) (wiki.Page, error) {
		var object map[string]json.RawMessage
		if err := provider.ParseJSONResponse(content, "Wiki page rewrite", &object); err != nil {
			return wiki.Page{}, err
		}
		var body string
		if err := json.Unmarshal(object["body"], &body); err != nil {
			return wiki.Page{}, errors.New("Wiki page rewrite.body must be a string")
		}
		return wiki.ValidatePage(wiki.Page{Title: existing.Title, Type: existing.Type, Body: body, Tags: tags, Links: links})
	})
}
