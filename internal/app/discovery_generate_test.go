package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func TestDiscoverySweepValidatesModelSuggestionAndResumes(t *testing.T) {
	ctx := context.Background()
	db, left, _ := discoveryFixture(t)
	if err := db.Immediate(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, "DELETE FROM discoveries")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	active := provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "test-key", ConsolidateModel: "test-model"}}
	requests := 0
	client := provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		content := `{"discoveries":[{"candidate_index":9,"relationship_type":"supports","explanation":"Alpha supports Beta.","significance":"Useful comparison.","confidence":0.7}]}`
		if requests == 2 {
			content = `{"discoveries":[{"candidate_index":0,"relationship_type":"supports","explanation":"Alpha supports Beta.","significance":"Useful comparison.","confidence":0.7}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"choices":[{"message":{"content":%q}}]}`, content)))}, nil
	})}}
	result, err := GenerateDiscoveries(ctx, db, []int64{1}, "seeded", nil, active, client, wiki.DefaultSchema, 2000, 8)
	if err != nil || requests != 2 || len(result.Discoveries) != 1 || result.Discoveries[0].Status != "pending" || result.Coverage.Generation == nil || !result.Coverage.Complete || result.Coverage.Proposed != 1 {
		t.Fatalf("generation=%+v requests=%d err=%v", result, requests, err)
	}
	resumed, err := GenerateDiscoveries(ctx, db, []int64{1}, "seeded", result.Coverage.Generation, active, client, wiki.DefaultSchema, 2000, 8)
	if err != nil || len(resumed.Discoveries) != 0 || !resumed.Coverage.Complete || requests != 2 {
		t.Fatalf("resume=%+v requests=%d err=%v", resumed, requests, err)
	}
	content, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(left, []byte(strings.Replace(string(content), "Alpha finding.", "Changed finding.", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateDiscoveries(ctx, db, []int64{1}, "seeded", result.Coverage.Generation, active, client, wiki.DefaultSchema, 2000, 8); !errors.Is(err, ErrDiscoveryState) {
		t.Fatalf("stale resume should fail: %v", err)
	}
}

func TestDiscoveryMalformedBatchFallsBackToSinglePairs(t *testing.T) {
	ctx := context.Background()
	db, _, _ := discoveryFixture(t)
	pages, err := discoveryPages(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	const generation = "malformed-batch-test"
	records := []catalogue.DiscoveryCandidate{}
	batch := []discoveryBatchItem{}
	for _, fingerprint := range []string{strings.Repeat("e", 64), strings.Repeat("f", 64)} {
		record := catalogue.DiscoveryCandidate{
			Fingerprint: fingerprint, Generation: generation, LeftNoteID: 1, RightNoteID: 2,
			LeftHash: pages[1].Hash, RightHash: pages[2].Hash,
			PromptVersion: discoveryPromptVersion, Model: "test-model",
		}
		pair, ok := storedPair(record, pages)
		if !ok {
			t.Fatal("fixture pair is invalid")
		}
		records = append(records, record)
		batch = append(batch, discoveryBatchItem{record, pair})
	}
	if err := db.StageDiscoveryGeneration(ctx, catalogue.DiscoveryGeneration{
		Generation: generation, Scope: "seeded", SeedIDsJSON: "[1]",
		PageSnapshotHash: discoverySnapshot(pages), PromptVersion: discoveryPromptVersion, Model: "test-model",
	}, records); err != nil {
		t.Fatal(err)
	}
	requestSizes := []int{}
	client := provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(request *http.Request) (*http.Response, error) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		var input struct {
			Candidates []json.RawMessage `json:"candidates"`
		}
		if len(body.Messages) != 2 || json.Unmarshal([]byte(body.Messages[1].Content), &input) != nil {
			t.Fatal("invalid discovery request")
		}
		requestSizes = append(requestSizes, len(input.Candidates))
		content := `{"discoveries":[]}`
		if len(input.Candidates) > 1 {
			content = `{"discoveries":[`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, content)))}, nil
	})}}
	active := provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "test-key", ConsolidateModel: "test-model"}}
	ids, err := evaluateDiscoveryCandidateBatch(ctx, db, generation, batch, discoveryPrompt, active, client, 2000)
	if err != nil || len(ids) != 0 || fmt.Sprint(requestSizes) != "[2 2 1 1]" {
		t.Fatalf("ids=%v requests=%v err=%v", ids, requestSizes, err)
	}
	coverage, err := db.DiscoveryCoverage(ctx, generation)
	if err != nil || coverage.Queued != 0 || coverage.Reviewed != 2 {
		t.Fatalf("coverage=%+v err=%v", coverage, err)
	}
}

func TestDiscoveryMalformedSinglePairRemainsQueued(t *testing.T) {
	ctx := context.Background()
	db, _, _ := discoveryFixture(t)
	pages, err := discoveryPages(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	const generation = "malformed-single-test"
	record := catalogue.DiscoveryCandidate{
		Fingerprint: strings.Repeat("e", 64), Generation: generation, LeftNoteID: 1, RightNoteID: 2,
		LeftHash: pages[1].Hash, RightHash: pages[2].Hash,
		PromptVersion: discoveryPromptVersion, Model: "test-model",
	}
	pair, ok := storedPair(record, pages)
	if !ok {
		t.Fatal("fixture pair is invalid")
	}
	if err := db.StageDiscoveryGeneration(ctx, catalogue.DiscoveryGeneration{
		Generation: generation, Scope: "seeded", SeedIDsJSON: "[1]",
		PageSnapshotHash: discoverySnapshot(pages), PromptVersion: discoveryPromptVersion, Model: "test-model",
	}, []catalogue.DiscoveryCandidate{record}); err != nil {
		t.Fatal(err)
	}
	requests := 0
	client := provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"discoveries\":["}}]}`))}, nil
	})}}
	active := provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "test-key", ConsolidateModel: "test-model"}}
	_, err = evaluateDiscoveryCandidateBatch(ctx, db, generation, []discoveryBatchItem{{record, pair}}, discoveryPrompt, active, client, 2000)
	var service provider.ServiceError
	if !errors.As(err, &service) || requests != 2 {
		t.Fatalf("requests=%d err=%v", requests, err)
	}
	coverage, err := db.DiscoveryCoverage(ctx, generation)
	if err != nil || coverage.Queued != 1 || coverage.Reviewed != 0 || coverage.Proposed != 0 {
		t.Fatalf("coverage=%+v err=%v", coverage, err)
	}
}
