package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

type embeddingTransport func(*http.Request) (*http.Response, error)

func (transport embeddingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func semanticTestClient(t *testing.T, mutate func()) provider.Client {
	t.Helper()
	return provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/embeddings" {
			t.Errorf("wrong embedding path: %s", request.URL.Path)
		}
		if mutate != nil {
			mutate()
		}
		vector := make([]float32, 64)
		vector[0] = 1
		content, err := json.Marshal(map[string]any{"data": []any{map[string]any{"embedding": vector}}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(content)))}, nil
	})}}
}

func TestSemanticRebuildResumesAndChecksPageHash(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	if _, err := RebuildCatalogue(context.Background(), db, root); err != nil {
		t.Fatal(err)
	}
	active := provider.ActiveProviders{Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed-model"}}
	client := semanticTestClient(t, nil)
	first, err := RebuildSemanticIndex(context.Background(), db, active, client, 64, 20)
	if err != nil || !first.Complete || first.Processed != 1 || first.Embedded != 1 {
		t.Fatalf("first rebuild=%+v err=%v", first, err)
	}
	second, err := RebuildSemanticIndex(context.Background(), db, active, client, 64, 20)
	if err != nil || second.Processed != 0 || !second.Complete {
		t.Fatalf("resumed rebuild=%+v err=%v", second, err)
	}
	if err := db.ClearSemanticIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(root, "notes", "example.md")
	mutated := false
	staleClient := semanticTestClient(t, func() {
		if mutated {
			return
		}
		mutated = true
		file, err := os.OpenFile(pagePath, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = file.WriteString("\nchanged")
		_ = file.Close()
	})
	if _, err := RebuildSemanticIndex(context.Background(), db, active, staleClient, 64, 20); err == nil || !strings.Contains(err.Error(), "changed during semantic indexing") {
		t.Fatalf("stale page error=%v", err)
	}
	status, err := db.SemanticStatus(context.Background(), nil)
	if err != nil || status.Embedded != 0 {
		t.Fatalf("stale page was embedded: %+v %v", status, err)
	}
}
