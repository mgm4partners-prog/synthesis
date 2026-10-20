package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const lintAnalysisPrompt = `You perform a read-only health review of a compiled knowledge wiki.

Use only the supplied wiki pages and deterministic lint report. Identify meaningful contradictions, claims that appear superseded or stale, missing cross-page connections, and important evidence gaps. Preserve uncertainty. Do not propose factual corrections from outside knowledge.

Every finding must cite one or more supplied numeric page IDs. Return at most 20 high-value findings. Return an empty findings array when the supplied evidence does not support a finding.

Respond with ONLY JSON:
{"findings":[{"kind":"contradiction|stale_claim|missing_connection|data_gap","severity":"warning|info","summary":"...","page_ids":[1,2],"recommendation":"..."}]}`

var ErrNoReadableWikiContext = errors.New("No readable wiki pages were found")

type LintAnalysisFinding struct {
	Kind           string  `json:"kind"`
	Severity       string  `json:"severity"`
	Summary        string  `json:"summary"`
	PageIDs        []int64 `json:"pageIds"`
	Recommendation string  `json:"recommendation"`
}

type LintAnalysis struct {
	Findings []LintAnalysisFinding `json:"findings"`
}

type lintContextPage struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

func lintContext(ctx context.Context, db *catalogue.DB, report LintReport) ([]lintContextPage, error) {
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]catalogue.Note{}
	for _, note := range notes {
		byID[note.ID] = note
	}
	ids := []int64{}
	seen := map[int64]bool{}
	for _, issue := range report.Issues {
		if !seen[issue.PageID] {
			ids = append(ids, issue.PageID)
			seen[issue.PageID] = true
		}
	}
	for _, note := range notes {
		if !seen[note.ID] {
			ids = append(ids, note.ID)
			seen[note.ID] = true
		}
	}
	if len(ids) > 12 {
		ids = ids[:12]
	}
	pages := []lintContextPage{}
	for _, id := range ids {
		note, found := byID[id]
		if !found {
			continue
		}
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			continue
		}
		text := string(content)
		if len(utf16.Encode([]rune(text))) > 12_000 {
			runes := []rune(text)
			limit := 0
			units := 0
			for limit < len(runes) {
				step := 1
				if runes[limit] > 0xffff {
					step = 2
				}
				if units+step > 12_000 {
					break
				}
				units += step
				limit++
			}
			text = string(runes[:limit])
		}
		pages = append(pages, lintContextPage{id, note.Title, text})
	}
	return pages, nil
}

func HasReadableWikiLintContext(ctx context.Context, db *catalogue.DB) (bool, error) {
	report, err := LintWiki(ctx, db, time.Now().UTC())
	if err != nil {
		return false, err
	}
	pages, err := lintContext(ctx, db, report)
	return len(pages) > 0, err
}

func lintText(value, label string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(utf16.Encode([]rune(value))) > 1000 {
		return "", fmt.Errorf("%s must contain 1-1000 characters", label)
	}
	return value, nil
}

func parseLintAnalysis(content string, allowed map[int64]bool) (LintAnalysis, error) {
	var envelope struct {
		Findings []json.RawMessage `json:"findings"`
	}
	if err := provider.ParseJSONResponse(content, "Wiki lint analysis", &envelope); err != nil {
		return LintAnalysis{}, err
	}
	if envelope.Findings == nil || len(envelope.Findings) > 20 {
		return LintAnalysis{}, errors.New("Wiki lint analysis.findings must contain at most 20 items")
	}
	result := LintAnalysis{Findings: make([]LintAnalysisFinding, 0, len(envelope.Findings))}
	for index, raw := range envelope.Findings {
		var value struct {
			Kind           string  `json:"kind"`
			Severity       string  `json:"severity"`
			Summary        string  `json:"summary"`
			PageIDs        []int64 `json:"page_ids"`
			Recommendation string  `json:"recommendation"`
		}
		if err := json.Unmarshal(raw, &value); err != nil {
			return LintAnalysis{}, fmt.Errorf("Wiki lint analysis.findings[%d] must be an object", index)
		}
		if value.Kind != "contradiction" && value.Kind != "stale_claim" && value.Kind != "missing_connection" && value.Kind != "data_gap" {
			return LintAnalysis{}, fmt.Errorf("Wiki lint analysis.findings[%d].kind is invalid", index)
		}
		if value.Severity != "warning" && value.Severity != "info" {
			return LintAnalysis{}, fmt.Errorf("Wiki lint analysis.findings[%d].severity is invalid", index)
		}
		if len(value.PageIDs) == 0 {
			return LintAnalysis{}, fmt.Errorf("Wiki lint analysis.findings[%d].page_ids must be non-empty", index)
		}
		unique := []int64{}
		seen := map[int64]bool{}
		for _, id := range value.PageIDs {
			if !allowed[id] {
				return LintAnalysis{}, fmt.Errorf("Wiki lint analysis.findings[%d] cites an unknown page", index)
			}
			if !seen[id] {
				unique = append(unique, id)
				seen[id] = true
			}
		}
		summary, err := lintText(value.Summary, fmt.Sprintf("Wiki lint analysis.findings[%d].summary", index))
		if err != nil {
			return LintAnalysis{}, err
		}
		recommendation, err := lintText(value.Recommendation, fmt.Sprintf("Wiki lint analysis.findings[%d].recommendation", index))
		if err != nil {
			return LintAnalysis{}, err
		}
		result.Findings = append(result.Findings, LintAnalysisFinding{value.Kind, value.Severity, summary, unique, recommendation})
	}
	return result, nil
}

func AnalyseWikiHealth(ctx context.Context, db *catalogue.DB, root string, active provider.ActiveProviders, client provider.Client, maxTokens int) (LintAnalysis, error) {
	report, err := LintWiki(ctx, db, time.Now().UTC())
	if err != nil {
		return LintAnalysis{}, err
	}
	pages, err := lintContext(ctx, db, report)
	if err != nil {
		return LintAnalysis{}, err
	}
	if len(pages) == 0 {
		return LintAnalysis{}, ErrNoReadableWikiContext
	}
	schema, err := wiki.LoadSchema(root)
	if err != nil {
		return LintAnalysis{}, err
	}
	prompt, err := wiki.PromptWithSchema(lintAnalysisPrompt, schema)
	if err != nil {
		return LintAnalysis{}, err
	}
	issues := report.Issues
	if len(issues) > 100 {
		issues = issues[:100]
	}
	report.Issues = issues
	input, err := json.Marshal(map[string]any{"report": report, "pages": pages})
	if err != nil {
		return LintAnalysis{}, err
	}
	allowed := map[int64]bool{}
	for _, page := range pages {
		allowed[page.ID] = true
	}
	if maxTokens < 2000 {
		maxTokens = 2000
	}
	return provider.StructuredChatCompletion(ctx, client, "Wiki lint analysis", active.Chat.APIBase, active.Chat.APIKey, active.Chat.ConsolidateModel, prompt, string(input), provider.ChatOptions{Temperature: 0.1, MaxTokens: maxTokens, JSONMode: true}, func(content string) (LintAnalysis, error) { return parseLintAnalysis(content, allowed) })
}
