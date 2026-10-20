package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

type ingestTransport func(*http.Request) (*http.Response, error)

func (transport ingestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestTextIngestStagesReviewWithoutChangingWiki(t *testing.T) {
	h := readerFixture(t)
	h.ResolveProviders = func() (provider.ActiveProviders, error) {
		return provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://127.0.0.1:11434/v1", APIKey: "local", ExtractModel: "extract", ConsolidateModel: "consolidate"}}, nil
	}
	calls := 0
	h.ProviderClient = provider.Client{HTTP: &http.Client{Transport: ingestTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		var body map[string]json.RawMessage
		_ = json.NewDecoder(request.Body).Decode(&body)
		var model string
		_ = json.Unmarshal(body["model"], &model)
		content := `{"items":[{"title":"Novel topic","type":"concept","body":"Distinct evidence from the new source.","tags":["topic"],"links":[]}]}`
		if model == "consolidate" {
			content = `{"notes":[{"title":"Novel topic","type":"concept","body":"Distinct evidence from the new source.","tags":["topic"],"links":[]}]}`
		}
		encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": content}}}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(encoded)))}, nil
	})}}
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest", strings.NewReader(`{"text":"A source with a novel durable topic.","title":"New source"}`))
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req)
		return recorder
	}
	first := request()
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"stage":"proposal"`) || !strings.Contains(first.Body.String(), `"stage":"done"`) {
		t.Fatalf("staging status=%d stream=%s", first.Code, first.Body.String())
	}
	if calls != 2 {
		t.Fatalf("provider calls=%d; expected extract and consolidate", calls)
	}
	notes, err := h.DB.ListNotes(t.Context())
	if err != nil || len(notes) != 1 {
		t.Fatalf("staging changed wiki: notes=%v err=%v", notes, err)
	}
	second := request()
	if second.Code != 200 || !strings.Contains(second.Body.String(), `"stage":"proposal"`) || calls != 2 {
		t.Fatalf("repeat staging status=%d stream=%s calls=%d", second.Code, second.Body.String(), calls)
	}
	reprocess := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/proposals/1/reprocess", strings.NewReader(`{}`))
	reprocess.Header.Set("Origin", "http://127.0.0.1:8000")
	reprocess.Header.Set("Content-Type", "application/json")
	reprocessed := httptest.NewRecorder()
	h.ServeHTTP(reprocessed, reprocess)
	if reprocessed.Code != 200 || !strings.Contains(reprocessed.Body.String(), `"reprocessed":true`) || calls != 4 {
		t.Fatalf("reprocess status=%d stream=%s calls=%d", reprocessed.Code, reprocessed.Body.String(), calls)
	}
	approval := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/proposals/1/approve", strings.NewReader(`{"changes":[{"index":0}]}`))
	approval.Header.Set("Origin", "http://127.0.0.1:8000")
	approval.Header.Set("Content-Type", "application/json")
	approved := httptest.NewRecorder()
	h.ServeHTTP(approved, approval)
	if approved.Code != 200 || !strings.Contains(approved.Body.String(), `"stage":"done"`) {
		t.Fatalf("approval status=%d stream=%s", approved.Code, approved.Body.String())
	}
	created, err := h.DB.GetNoteByExactTitle(t.Context(), "Novel topic")
	if err != nil {
		t.Fatalf("approved page missing: %v", err)
	}
	provenance, err := h.DB.SourcesForNote(t.Context(), created.ID)
	if err != nil || len(provenance) != 1 || provenance[0].Title != "New source" {
		t.Fatalf("approved provenance=%v err=%v", provenance, err)
	}
}

func TestIngestRejectsUnsafeYouTubeURLBeforeLaunchingTool(t *testing.T) {
	h := readerFixture(t)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest", strings.NewReader(`{"url":"https://youtube.com.evil.test/watch?v=dQw4w9WgXcQ"}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 400 || !strings.Contains(recorder.Body.String(), "INVALID_YOUTUBE_INPUT") {
		t.Fatalf("unsafe URL status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
