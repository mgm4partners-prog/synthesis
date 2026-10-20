package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
)

func TestPlaylistRejectsUnsafeInputBeforeRetrieval(t *testing.T) {
	h := readerFixture(t)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/playlist", strings.NewReader(`{"url":"https://youtube.com.evil.test/playlist?list=ABCD"}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 400 || !strings.Contains(recorder.Body.String(), "INVALID_YOUTUBE_INPUT") {
		t.Fatalf("playlist status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestPlaylistReportsAllSourceFailures(t *testing.T) {
	h := readerFixture(t)
	h.LoadPlaylist = func(context.Context, string) ([]string, error) {
		return []string{"https://www.youtube.com/watch?v=dQw4w9WgXcQ"}, nil
	}
	h.LoadYouTube = func(context.Context, string) (ingest.Source, error) {
		return ingest.Source{}, errors.New("unavailable")
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/playlist", strings.NewReader(`{"url":"ABCD"}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"code":"PLAYLIST_INGEST_FAILED"`) {
		t.Fatalf("playlist status=%d stream=%s", recorder.Code, recorder.Body.String())
	}
}
