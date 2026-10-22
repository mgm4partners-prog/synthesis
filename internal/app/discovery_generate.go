package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const discoveryPrompt = `You review preselected pairs of compiled wiki pages from different sources and propose worthwhile cross-source synthesis.

Rules:
- Candidate pairs were selected by lexical or embedding similarity. Similarity is not evidence.
- Suggest only relationships supported by the supplied page text and source metadata.
- Every suggestion is a hypothesis for human review, not an established fact.
- Use "consolidation_candidate" only when both pages cover substantially the same durable concept and could be consolidated without erasing meaningful differences. Related pages are not necessarily duplicates.
- For other useful connections, relationship_type must be one of: supports, contradicts, mechanistic, causal_hypothesis, temporal, depends_on, analogous, shared_constraint, research_gap.
- Do not conflate similarly worded events, teams, organisations, populations, methods, or measures. Respect each source's identity and scope.
- Identify what each page actually states. Do not infer causality unless the supplied text supports it.
- Prefer useful, evidence-backed surprise over graph density.
- Preserve uncertainty and disagreement. Never turn confidence into evidential certainty.
- Copy the exact candidate_index for each suggestion. Never combine pages from different candidate pairs.
- Return at most one suggestion per candidate. Omit weak or merely topical similarities.
- explanation and significance must each be 1-1000 characters; keep them concise and evidence-specific.

Respond with ONLY JSON:
{"discoveries":[{"candidate_index":0,"relationship_type":"mechanistic","explanation":"...","significance":"...","confidence":0.72}]}`

type DiscoveryCoverage struct {
	Generation              *string `json:"generation"`
	EligiblePages           int     `json:"eligiblePages"`
	Candidates              int     `json:"candidates"`
	Evaluated               int     `json:"evaluated"`
	Proposed                int     `json:"proposed"`
	ReviewedWithoutProposal int     `json:"reviewedWithoutProposal"`
	Remaining               int     `json:"remaining"`
	Complete                bool    `json:"complete"`
}

type DiscoveryGenerationResult struct {
	Discoveries []DiscoveryView   `json:"discoveries"`
	Coverage    DiscoveryCoverage `json:"coverage"`
}

type discoverySuggestion struct {
	CandidateIndex                              int
	RelationshipType, Explanation, Significance string
	Confidence                                  float64
}

type discoveryBatchItem struct {
	Record catalogue.DiscoveryCandidate
	Pair   discoveryPairCandidate
}

func discoveryCoverage(ctx context.Context, db *catalogue.DB, generation *string, eligiblePages int) (DiscoveryCoverage, error) {
	result := DiscoveryCoverage{Generation: generation, EligiblePages: eligiblePages, Complete: true}
	if generation == nil {
		return result, nil
	}
	stored, err := db.DiscoveryCoverage(ctx, *generation)
	if err != nil {
		return DiscoveryCoverage{}, err
	}
	result.Candidates = stored.Total
	result.Evaluated = stored.Reviewed + stored.Proposed
	result.Proposed = stored.Proposed
	result.ReviewedWithoutProposal = stored.Reviewed
	result.Remaining = stored.Queued
	result.Complete = stored.Queued == 0
	return result, nil
}

func storedPair(record catalogue.DiscoveryCandidate, pages map[int64]discoveryPage) (discoveryPairCandidate, bool) {
	left, leftOK := pages[record.LeftNoteID]
	right, rightOK := pages[record.RightNoteID]
	if !leftOK || !rightOK || left.Hash != record.LeftHash || right.Hash != record.RightHash || record.PromptVersion != discoveryPromptVersion || sourceIDsOverlap(left.SourceIDs, right.SourceIDs) {
		return discoveryPairCandidate{}, false
	}
	ids := append(append([]int64{}, left.SourceIDs...), right.SourceIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	unique := ids[:0]
	for _, id := range ids {
		if len(unique) == 0 || unique[len(unique)-1] != id {
			unique = append(unique, id)
		}
	}
	return discoveryPairCandidate{discoveryPair(left.ID, right.ID), left, right, unique, record.Score, record.LexicalSimilarity, record.SemanticSimilarity}, true
}

func truncateUTF16(value string, max int) string {
	runes := []rune(value)
	units := 0
	for i, r := range runes {
		step := 1
		if r > 0xffff {
			step = 2
		}
		if units+step > max {
			return string(runes[:i])
		}
		units += step
	}
	return value
}

func roundDiscoverySignal(value float64) float64 { return math.Round(value*10000) / 10000 }

func discoveryPromptInput(ctx context.Context, db *catalogue.DB, batch []discoveryBatchItem) (string, error) {
	type sourceInput struct {
		ID      int64  `json:"id"`
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	sourceIDs := []int64{}
	seen := map[int64]bool{}
	for _, item := range batch {
		for _, page := range []discoveryPage{item.Pair.Left, item.Pair.Right} {
			limit := len(page.SourceIDs)
			if limit > 4 {
				limit = 4
			}
			for _, id := range page.SourceIDs[:limit] {
				if !seen[id] {
					sourceIDs = append(sourceIDs, id)
					seen[id] = true
				}
			}
		}
	}
	sources := make([]sourceInput, len(sourceIDs))
	for i, id := range sourceIDs {
		source, err := db.GetSource(ctx, id)
		if err != nil {
			return "", fmt.Errorf("Synthesis source %d is missing: %w", id, err)
		}
		sources[i] = sourceInput{id, source.Title, truncateUTF16(source.Summary, 600)}
	}
	type promptPage struct {
		ID        int64   `json:"id"`
		Title     string  `json:"title"`
		Type      string  `json:"type"`
		Body      string  `json:"body"`
		SourceIDs []int64 `json:"source_ids"`
	}
	type signals struct {
		Lexical   float64  `json:"lexical_similarity"`
		Embedding *float64 `json:"embedding_similarity,omitempty"`
	}
	type candidateInput struct {
		CandidateIndex int        `json:"candidate_index"`
		Left           promptPage `json:"left"`
		Right          promptPage `json:"right"`
		Signals        signals    `json:"candidate_signals"`
	}
	candidates := make([]candidateInput, len(batch))
	for i, item := range batch {
		pageInput := func(page discoveryPage) promptPage {
			limit := len(page.SourceIDs)
			if limit > 4 {
				limit = 4
			}
			return promptPage{page.ID, page.Title, page.Type, truncateUTF16(page.Body, 1400), append([]int64{}, page.SourceIDs[:limit]...)}
		}
		var semantic *float64
		if item.Pair.Semantic != nil {
			rounded := roundDiscoverySignal(*item.Pair.Semantic)
			semantic = &rounded
		}
		candidates[i] = candidateInput{i, pageInput(item.Pair.Left), pageInput(item.Pair.Right), signals{roundDiscoverySignal(item.Pair.Lexical), semantic}}
	}
	encoded, err := json.Marshal(struct {
		Candidates []candidateInput `json:"candidates"`
		Sources    []sourceInput    `json:"sources"`
	}{candidates, sources})
	return string(encoded), err
}

func parseDiscoverySuggestions(content string, batchSize int) ([]discoverySuggestion, error) {
	var envelope struct {
		Discoveries []json.RawMessage `json:"discoveries"`
	}
	if err := provider.ParseJSONResponse(content, "Discovery response", &envelope); err != nil {
		return nil, err
	}
	if envelope.Discoveries == nil || len(envelope.Discoveries) > batchSize {
		return nil, fmt.Errorf("Discovery response.discoveries must contain at most %d items", batchSize)
	}
	result := make([]discoverySuggestion, 0, len(envelope.Discoveries))
	seen := map[int]bool{}
	for i, raw := range envelope.Discoveries {
		var item struct {
			CandidateIndex   json.Number `json:"candidate_index"`
			RelationshipType string      `json:"relationship_type"`
			Explanation      string      `json:"explanation"`
			Significance     string      `json:"significance"`
			Confidence       *float64    `json:"confidence"`
		}
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&item); err != nil {
			return nil, fmt.Errorf("Discovery response.discoveries[%d] must be an object", i)
		}
		index, err := item.CandidateIndex.Int64()
		if err != nil || index < 0 || index >= int64(batchSize) {
			return nil, fmt.Errorf("Discovery response.discoveries[%d].candidate_index is invalid", i)
		}
		if seen[int(index)] {
			return nil, fmt.Errorf("Discovery response contains duplicate candidate_index %d", index)
		}
		seen[int(index)] = true
		if !discoveryTypes[item.RelationshipType] {
			return nil, fmt.Errorf("Discovery %d relationship type is not supported", i)
		}
		if item.Confidence == nil || math.IsNaN(*item.Confidence) || math.IsInf(*item.Confidence, 0) || *item.Confidence < 0 || *item.Confidence > 1 {
			return nil, fmt.Errorf("Discovery %d confidence must be between 0 and 1", i)
		}
		explanation, err := discoveryText(item.Explanation, fmt.Sprintf("Discovery response.discoveries[%d].explanation", i), 1000)
		if err != nil {
			return nil, err
		}
		significance, err := discoveryText(item.Significance, fmt.Sprintf("Discovery response.discoveries[%d].significance", i), 1000)
		if err != nil {
			return nil, err
		}
		result = append(result, discoverySuggestion{int(index), item.RelationshipType, explanation, significance, *item.Confidence})
	}
	return result, nil
}

func discoverySuggestionFingerprint(suggestion catalogue.DiscoverySuggestion, ids []int64, hashes []string) string {
	parts := []string{suggestion.RelationshipType}
	for i, id := range ids {
		parts = append(parts, fmt.Sprintf("%d:%s", id, hashes[i]))
	}
	return strings.Join(parts, "|")
}

func evaluateDiscoveryCandidateBatch(ctx context.Context, db *catalogue.DB, generation string, batch []discoveryBatchItem, prompt string, active provider.ActiveProviders, client provider.Client, tokens int) ([]int64, error) {
	input, err := discoveryPromptInput(ctx, db, batch)
	if err != nil {
		return nil, err
	}
	suggestions, err := provider.StructuredChatCompletion(ctx, client, "Discovery response", active.Chat.APIBase, active.Chat.APIKey, active.Chat.ConsolidateModel, prompt, input, provider.ChatOptions{Temperature: 0.1, MaxTokens: tokens, JSONMode: true}, func(content string) ([]discoverySuggestion, error) {
		return parseDiscoverySuggestions(content, len(batch))
	})
	if err != nil {
		if len(batch) > 1 && provider.IsRecoverableStructuredOutput(err) {
			middle := len(batch) / 2
			left, leftErr := evaluateDiscoveryCandidateBatch(ctx, db, generation, batch[:middle], prompt, active, client, tokens)
			if leftErr != nil {
				return nil, leftErr
			}
			right, rightErr := evaluateDiscoveryCandidateBatch(ctx, db, generation, batch[middle:], prompt, active, client, tokens)
			return append(left, right...), rightErr
		}
		return nil, err
	}
	byCandidate := map[string]catalogue.DiscoverySuggestion{}
	records := make([]catalogue.DiscoveryCandidate, len(batch))
	for i, item := range batch {
		records[i] = item.Record
	}
	for _, suggestion := range suggestions {
		item := batch[suggestion.CandidateIndex]
		ids := []int64{item.Pair.Left.ID, item.Pair.Right.ID}
		hashes := []string{item.Pair.Left.Hash, item.Pair.Right.Hash}
		pageJSON, _ := json.Marshal(ids)
		hashJSON, _ := json.Marshal(hashes)
		sourceJSON, _ := json.Marshal(item.Pair.SourceIDs)
		value := catalogue.DiscoverySuggestion{CandidateFingerprint: item.Record.Fingerprint, RelationshipType: suggestion.RelationshipType, Explanation: suggestion.Explanation, Significance: suggestion.Significance, PageIDsJSON: string(pageJSON), PageHashesJSON: string(hashJSON), SourceIDsJSON: string(sourceJSON), Model: active.Chat.ConsolidateModel, Confidence: suggestion.Confidence}
		value.Fingerprint = discoverySuggestionFingerprint(value, ids, hashes)
		byCandidate[item.Record.Fingerprint] = value
	}
	return db.ReviewDiscoveryCandidateBatch(ctx, generation, records, byCandidate)
}

func GenerateDiscoveries(ctx context.Context, db *catalogue.DB, seedIDs []int64, scope string, resume *string, active provider.ActiveProviders, client provider.Client, schema string, maxTokens, linkK int) (DiscoveryGenerationResult, error) {
	if scope != "seeded" && scope != "vault" {
		return DiscoveryGenerationResult{}, errors.New("invalid discovery scope")
	}
	pages, err := discoveryPages(ctx, db)
	if err != nil {
		return DiscoveryGenerationResult{}, err
	}
	normalisedSeeds := []int64{}
	seen := map[int64]bool{}
	if scope == "seeded" {
		for _, id := range seedIDs {
			if _, found := pages[id]; found && !seen[id] {
				normalisedSeeds = append(normalisedSeeds, id)
				seen[id] = true
			}
		}
		sort.Slice(normalisedSeeds, func(i, j int) bool { return normalisedSeeds[i] < normalisedSeeds[j] })
	}
	snapshot := discoverySnapshot(pages)
	var generation *string
	if resume != nil {
		manifest, err := db.GetDiscoveryGeneration(ctx, *resume)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return DiscoveryGenerationResult{}, fmt.Errorf("%w: Discovery sweep scope or wiki evidence changed; start a new comparison", ErrDiscoveryState)
			}
			return DiscoveryGenerationResult{}, err
		}
		stored, err := db.DiscoveryCandidates(ctx, *resume, "", 0)
		if err != nil {
			return DiscoveryGenerationResult{}, err
		}
		seedJSON, _ := json.Marshal(normalisedSeeds)
		valid := manifest.Scope == scope && manifest.Model == active.Chat.ConsolidateModel && manifest.PromptVersion == discoveryPromptVersion && manifest.PageSnapshotHash == snapshot && manifest.SeedIDsJSON == string(seedJSON) && len(stored) > 0
		for _, candidate := range stored {
			if _, ok := storedPair(candidate, pages); !ok || candidate.Model != active.Chat.ConsolidateModel {
				valid = false
				break
			}
		}
		if !valid {
			return DiscoveryGenerationResult{}, fmt.Errorf("%w: Discovery sweep scope or wiki evidence changed; start a new comparison", ErrDiscoveryState)
		}
		generation = resume
	} else {
		candidates, err := crossSourceCandidates(ctx, db, seedIDs, scope, pages, linkK)
		if err != nil {
			return DiscoveryGenerationResult{}, err
		}
		if len(candidates) > 0 {
			id, err := discoveryUUID()
			if err != nil {
				return DiscoveryGenerationResult{}, err
			}
			generation = &id
			stored := make([]catalogue.DiscoveryCandidate, len(candidates))
			for i, pair := range candidates {
				stored[i] = catalogue.DiscoveryCandidate{Fingerprint: discoveryFingerprint(pair, active.Chat.ConsolidateModel), Generation: id, LeftNoteID: pair.Left.ID, RightNoteID: pair.Right.ID, LeftHash: pair.Left.Hash, RightHash: pair.Right.Hash, PromptVersion: discoveryPromptVersion, Model: active.Chat.ConsolidateModel, Score: pair.Score, LexicalSimilarity: pair.Lexical, SemanticSimilarity: pair.Semantic}
			}
			seedJSON, _ := json.Marshal(normalisedSeeds)
			if err := db.StageDiscoveryGeneration(ctx, catalogue.DiscoveryGeneration{Generation: id, Scope: scope, SeedIDsJSON: string(seedJSON), PageSnapshotHash: snapshot, PromptVersion: discoveryPromptVersion, Model: active.Chat.ConsolidateModel}, stored); err != nil {
				return DiscoveryGenerationResult{}, err
			}
		}
	}
	if generation == nil {
		coverage, _ := discoveryCoverage(ctx, db, nil, len(pages))
		return DiscoveryGenerationResult{Discoveries: []DiscoveryView{}, Coverage: coverage}, nil
	}
	limit := 5
	if scope == "vault" {
		limit = 20
	}
	queued, err := db.DiscoveryCandidates(ctx, *generation, "queued", limit)
	if err != nil {
		return DiscoveryGenerationResult{}, err
	}
	if len(queued) == 0 {
		coverage, err := discoveryCoverage(ctx, db, generation, len(pages))
		return DiscoveryGenerationResult{Discoveries: []DiscoveryView{}, Coverage: coverage}, err
	}
	prompt, err := wiki.PromptWithSchema(discoveryPrompt, schema)
	if err != nil {
		return DiscoveryGenerationResult{}, err
	}
	inserted := []int64{}
	for start := 0; start < len(queued); start += 5 {
		end := start + 5
		if end > len(queued) {
			end = len(queued)
		}
		records := queued[start:end]
		batch := make([]discoveryBatchItem, len(records))
		for i, record := range records {
			pair, ok := storedPair(record, pages)
			if !ok || record.Model != active.Chat.ConsolidateModel {
				return DiscoveryGenerationResult{}, errors.New("Discovery sweep is stale; start a new comparison")
			}
			batch[i] = discoveryBatchItem{record, pair}
		}
		tokens := maxTokens
		if tokens < 2000 {
			tokens = 2000
		}
		newIDs, err := evaluateDiscoveryCandidateBatch(ctx, db, *generation, batch, prompt, active, client, tokens)
		if err != nil {
			return DiscoveryGenerationResult{}, err
		}
		inserted = append(inserted, newIDs...)
	}
	views := make([]DiscoveryView, len(inserted))
	for i, id := range inserted {
		view, err := GetDiscoveryView(ctx, db, id)
		if err != nil {
			return DiscoveryGenerationResult{}, err
		}
		views[i] = view
	}
	coverage, err := discoveryCoverage(ctx, db, generation, len(pages))
	if err != nil {
		return DiscoveryGenerationResult{}, err
	}
	return DiscoveryGenerationResult{views, coverage}, nil
}
