package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (transport stubTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func clientWithHandler(handler http.HandlerFunc) Client {
	return Client{HTTP: &http.Client{Transport: stubTransport(func(request *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler(recorder, request)
		return &http.Response{StatusCode: recorder.Code, Header: recorder.Header(), Body: io.NopCloser(strings.NewReader(recorder.Body.String()))}, nil
	})}}
}

func TestProviderTransportKeepsModelAndEmbeddingIdentity(t *testing.T) {
	requests := []map[string]any{}
	client := clientWithHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer example-secret" {
			t.Errorf("missing bearer key")
		}
		body := map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		requests = append(requests, body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/chat/completions":
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":true}"}}]}`)
		case "/v1/embeddings":
			values := make([]int, 64)
			values[0] = 1
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": values}}})
		default:
			t.Errorf("wrong path: %s", r.URL.Path)
		}
	})
	base := "http://127.0.0.1:11434/v1"
	chat, err := client.Chat(context.Background(), base, "example-secret", "example-model", "System", "Question", ChatOptions{Temperature: .1, MaxTokens: 800, JSONMode: true})
	if err != nil || chat != `{"ok":true}` {
		t.Fatalf("chat=%q err=%v", chat, err)
	}
	vector, err := client.Embed(context.Background(), base, "example-secret", "nomic-embed-text-v2-moe:latest", "search", "query", 64)
	if err != nil || len(vector) != 64 || vector[0] != 1 {
		t.Fatalf("vector=%v err=%v", vector, err)
	}
	if requests[0]["model"] != "example-model" || requests[1]["input"] != "search_query: search" {
		t.Fatalf("requests=%v", requests)
	}
	identity, err := EmbeddingIdentity(base, "nomic-embed-text-v2-moe:latest", 64)
	if err != nil || !strings.Contains(identity, `"inputFormat":"nomic-v2-task-prefixes-v1"`) {
		t.Fatalf("identity=%q err=%v", identity, err)
	}
}

func TestProviderTransportRejectsInvalidResponseAndDoesNotLeakKey(t *testing.T) {
	client := clientWithHandler(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"embedding":[1]}]}`)
	})
	_, err := client.Embed(context.Background(), "http://localhost:11434/v1", "private-key", "model", "text", "document", 64)
	if err == nil || strings.Contains(err.Error(), "private-key") || err.Error() != "Embedding service returned an invalid embedding" {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = client.Chat(context.Background(), "http://example.com/v1", "private-key", "model", "system", "user", ChatOptions{})
	if err == nil || strings.Contains(err.Error(), "private-key") {
		t.Fatalf("invalid provider URL: %v", err)
	}
}
