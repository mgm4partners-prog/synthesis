package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

func TestManualQueueReportsPerSourceFailureAndCompletes(t *testing.T) {
	h := readerFixture(t)
	h.ResolveProviders = func() (provider.ActiveProviders, error) {
		return provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://127.0.0.1:11434/v1"}, Embedding: provider.EmbeddingProvider{APIBase: "http://127.0.0.1:11434/v1"}}, nil
	}
	h.LoadYouTube = func(context.Context, string) (ingest.Source, error) {
		return ingest.Source{}, errors.New("source unavailable")
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/queue", strings.NewReader(`{"reviewMode":"manual","urls":["dQw4w9WgXcQ"]}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	stream := recorder.Body.String()
	if recorder.Code != 200 || !strings.Contains(stream, `"stage":"queue_started"`) || !strings.Contains(stream, `"stage":"queue_failed"`) || !strings.Contains(stream, `"failed":1`) || !strings.Contains(stream, `"stage":"done"`) {
		t.Fatalf("queue status=%d stream=%s", recorder.Code, stream)
	}
	if strings.Contains(stream, "source unavailable") {
		t.Fatal("internal source failure leaked into queue stream")
	}
}

func TestManualQueueRejectsMissingReviewModeBeforeStarting(t *testing.T) {
	h := readerFixture(t)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/queue", strings.NewReader(`{"urls":["dQw4w9WgXcQ"]}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 400 || !strings.Contains(recorder.Body.String(), "INVALID_SOURCE_QUEUE") {
		t.Fatalf("queue status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
