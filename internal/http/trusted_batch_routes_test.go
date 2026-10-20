package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

func TestTrustedBatchRequiresConfirmationAndAuditsAutomaticApply(t *testing.T) {
	h := readerFixture(t)
	h.Config.EmbedDimensions = 64
	h.LoadYouTube = func(_ context.Context, url string) (ingest.Source, error) {
		return ingest.Source{Title: "Curated video", Transcript: "A source with a novel durable topic.", SourceURL: url, SourceType: "youtube"}, nil
	}
	h.ResolveProviders = func() (provider.ActiveProviders, error) {
		return provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://127.0.0.1:11434/v1", APIKey: "local", ExtractModel: "extract", ConsolidateModel: "consolidate", IntegrateModel: "integrate"}, Embedding: provider.EmbeddingProvider{APIBase: "http://127.0.0.1:11434/v1", APIKey: "local", Model: "embed"}}, nil
	}
	calls := 0
	h.ProviderClient = provider.Client{HTTP: &http.Client{Transport: ingestTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		var body map[string]json.RawMessage
		_ = json.NewDecoder(request.Body).Decode(&body)
		var model string
		_ = json.Unmarshal(body["model"], &model)
		if request.URL.Path == "/v1/embeddings" {
			values := make([]float64, 64)
			values[0] = 1
			data, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"embedding": values}}})
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(data)))}, nil
		}
		content := `{"items":[{"title":"Novel topic","type":"concept","body":"Distinct evidence from the new source.","tags":["topic"],"links":[]}]}`
		if model == "consolidate" {
			var messages []map[string]any
			_ = json.Unmarshal(body["messages"], &messages)
			system, _ := messages[0]["content"].(string)
			if strings.Contains(system, "preselected pairs") {
				content = `{"discoveries":[]}`
			} else {
				content = `{"notes":[{"title":"Novel topic","type":"concept","body":"Distinct evidence from the new source.","tags":["topic"],"links":[]}]}`
			}
		}
		encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": content}}}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(encoded)))}, nil
	})}}
	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/batch", strings.NewReader(body))
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req)
		return recorder
	}
	invalid := post(`{"reviewMode":"automatic","urls":["dQw4w9WgXcQ"],"confirm":"AUTO APPLY 2 TRUSTED SOURCES"}`)
	if invalid.Code != 400 || !strings.Contains(invalid.Body.String(), "CONFIRMATION_REQUIRED") || calls != 0 {
		t.Fatalf("invalid batch: %d %s calls=%d", invalid.Code, invalid.Body.String(), calls)
	}
	first := post(`{"reviewMode":"automatic","urls":["dQw4w9WgXcQ"],"confirm":"AUTO APPLY 1 TRUSTED SOURCES"}`)
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"stage":"automatic_applied"`) || !strings.Contains(first.Body.String(), `"stage":"batch_complete"`) || !strings.Contains(first.Body.String(), `"stage":"done"`) {
		t.Fatalf("batch: %d %s", first.Code, first.Body.String())
	}
	page, err := h.DB.GetNoteByExactTitle(t.Context(), "Novel topic")
	if err != nil {
		t.Fatalf("automatic page missing: %v", err)
	}
	sources, err := h.DB.SourcesForNote(t.Context(), page.ID)
	if err != nil || len(sources) != 1 {
		t.Fatalf("provenance: %+v %v", sources, err)
	}
	paths, err := filepath.Glob(filepath.Join(h.Config.VaultDir, "history", "*", "manifest.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("history files: %+v %v", paths, err)
	}
	manifest, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var audit map[string]any
	if err := json.Unmarshal(manifest, &audit); err != nil {
		t.Fatal(err)
	}
	if audit["reviewMode"] != "automatic" || audit["batchId"] == nil {
		t.Fatalf("automatic audit: %s", manifest)
	}
	log, err := os.ReadFile(filepath.Join(h.Config.VaultDir, "notes", "log.md"))
	if err != nil || !strings.Contains(string(log), "Curated video") {
		t.Fatalf("accepted source was not logged: %q %v", log, err)
	}
	second := post(`{"reviewMode":"automatic","urls":["dQw4w9WgXcQ"],"confirm":"AUTO APPLY 1 TRUSTED SOURCES"}`)
	if second.Code != 200 || !strings.Contains(second.Body.String(), `"stage":"batch_skipped"`) {
		t.Fatalf("retry: %d %s", second.Code, second.Body.String())
	}
}
