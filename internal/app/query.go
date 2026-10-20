package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const queryPrompt = `You answer questions using only the supplied compiled wiki pages.

Rules:
- Do not use outside knowledge or make unsupported claims.
- If the pages do not support an answer, say so clearly.
- Cite every material claim using the numeric page IDs supplied in the context.
- citations must contain every page ID used and no page ID that was not supplied.
- Suggest a concise durable synthesis page title and tags.
- The server derives the synthesis body and links from the validated answer and citations.
- Keep uncertainty, disagreement, and contradictory evidence explicit.

Respond with ONLY JSON:
{"answer":"...","citations":[1,2],"suggested_page":{"title":"...","tags":["..."]}}`

var ErrNoWikiContext = errors.New("no relevant wiki pages were found")

func truncateContext(value string, max int) string {
	units := utf16.Encode([]rune(value))
	if len(units) <= max {
		return value
	}
	return string(utf16.Decode(units[:max]))
}

func LoadQueryPages(ctx context.Context, db *catalogue.DB, ids []int64) ([]wiki.QueryPage, error) {
	pages := make([]wiki.QueryPage, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		if len(pages) == 12 {
			return nil, errors.New("Wiki query context must contain 1-12 pages")
		}
		seen[id] = true
		note, err := db.GetNote(ctx, id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("Cited wiki page %d not found", id)
			}
			return nil, err
		}
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			return nil, err
		}
		pages = append(pages, wiki.QueryPage{ID: id, Title: note.Title, Content: truncateContext(string(content), 12000)})
	}
	return pages, nil
}

func retrieveQueryContext(ctx context.Context, db *catalogue.DB, active provider.ActiveProviders, client provider.Client, question string, dimensions int) ([]wiki.QueryPage, error) {
	keywordIDs, err := db.FindIntegrationCandidates(ctx, question, 6)
	if err != nil {
		return nil, err
	}
	semanticIDs := []int64{}
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, dimensions)
	if err == nil {
		status, statusErr := db.SemanticStatus(ctx, &identity)
		if statusErr == nil && status.Complete {
			vector, embedErr := client.Embed(ctx, active.Embedding.APIBase, active.Embedding.APIKey, active.Embedding.Model, question, "query", dimensions)
			if embedErr == nil {
				nearest, searchErr := db.FindNearest(ctx, 0, vector, 8)
				if searchErr == nil {
					for _, note := range nearest {
						semanticIDs = append(semanticIDs, note.ID)
					}
				}
			}
		}
	}
	seedIDs := []int64{}
	seen := map[int64]bool{}
	for _, id := range append(keywordIDs, semanticIDs...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		seedIDs = append(seedIDs, id)
		if len(seedIDs) == 8 {
			break
		}
	}
	if len(seedIDs) == 0 {
		return nil, ErrNoWikiContext
	}
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	graphNotes := make([]wiki.GraphSourceNote, len(notes))
	for i, note := range notes {
		graphNotes[i] = wiki.GraphSourceNote{ID: note.ID, Title: note.Title, FilePath: note.FilePath}
	}
	graph := wiki.BuildGraph(graphNotes, nil)
	neighbours := map[int64][]int64{}
	for _, link := range graph.Links {
		neighbours[link.Source] = append(neighbours[link.Source], link.Target)
		neighbours[link.Target] = append(neighbours[link.Target], link.Source)
	}
	ids := append([]int64{}, seedIDs...)
	for _, id := range seedIDs {
		ids = append(ids, neighbours[id]...)
	}
	unique := []int64{}
	seen = map[int64]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
		if len(unique) == 12 {
			break
		}
	}
	return LoadQueryPages(ctx, db, unique)
}

func AnswerWiki(ctx context.Context, db *catalogue.DB, vaultRoot string, active provider.ActiveProviders, client provider.Client, question string, dimensions int) (wiki.Answer, []wiki.QueryPage, error) {
	question = strings.TrimSpace(question)
	if question == "" || len(utf16.Encode([]rune(question))) > 2000 {
		return wiki.Answer{}, nil, errors.New("Wiki question must contain 1-2000 characters")
	}
	pages, err := retrieveQueryContext(ctx, db, active, client, question, dimensions)
	if err != nil {
		return wiki.Answer{}, nil, err
	}
	validated, err := wiki.ValidateQueryContext(pages)
	if err != nil {
		return wiki.Answer{}, nil, err
	}
	schema, err := wiki.LoadSchema(vaultRoot)
	if err != nil {
		return wiki.Answer{}, nil, err
	}
	system, err := wiki.PromptWithSchema(queryPrompt, schema)
	if err != nil {
		return wiki.Answer{}, nil, err
	}
	user, err := json.Marshal(map[string]any{"question": question, "pages": validated})
	if err != nil {
		return wiki.Answer{}, nil, err
	}
	parse := func(content string) (wiki.Answer, error) {
		var draft wiki.AnswerDraft
		if err := provider.ParseJSONResponse(content, "Wiki answer", &draft); err != nil {
			return wiki.Answer{}, err
		}
		return wiki.ValidateAnswer(draft, validated)
	}
	answer, err := provider.StructuredChatCompletion(ctx, client, "Wiki answer", active.Chat.APIBase, active.Chat.APIKey, active.Chat.ConsolidateModel, system, string(user), provider.ChatOptions{Temperature: .1, MaxTokens: 2000, JSONMode: true}, parse)
	return answer, validated, err
}
