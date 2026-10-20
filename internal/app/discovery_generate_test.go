package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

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
