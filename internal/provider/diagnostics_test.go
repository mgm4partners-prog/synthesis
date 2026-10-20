package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestDiagnosticsProbesBothModelsAndReportsActualVectorWidth(t *testing.T) {
	client := clientWithHandler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"chat"},{"id":"embed"}]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":true}"}}]}`))
		case "/v1/embeddings":
			values := make([]float64, 63)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": values}}})
		default:
			t.Errorf("unexpected provider request %s", r.URL.Path)
		}
	})
	base := "http://127.0.0.1:11434/v1"
	active := ActiveProviders{Source: "profile", Chat: ChatProvider{APIBase: base, APIKey: "local", ExtractModel: "chat", ConsolidateModel: "chat", IntegrateModel: "chat", RewriteModel: "chat"}, Embedding: EmbeddingProvider{APIBase: base, APIKey: "local", Model: "embed"}}
	diagnostics, err := client.Diagnose(context.Background(), active, 64)
	if err != nil || diagnostics.Ready || !diagnostics.Chat.Probe.OK || diagnostics.Embedding.ActualDimensions == nil || *diagnostics.Embedding.ActualDimensions != 63 || diagnostics.Embedding.Probe.OK {
		t.Fatalf("diagnostics=%v err=%v", diagnostics, err)
	}
}
