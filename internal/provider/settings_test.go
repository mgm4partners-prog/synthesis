package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type settingsSecrets struct {
	values   map[SecretKind]string
	failOnce SecretKind
}

func (store *settingsSecrets) Get(kind SecretKind) (string, error) { return store.values[kind], nil }
func (store *settingsSecrets) Set(kind SecretKind, value string) error {
	if store.failOnce == kind {
		store.failOnce = ""
		return errors.New("credential store unavailable")
	}
	store.values[kind] = value
	return nil
}
func (store *settingsSecrets) Delete(kind SecretKind) error { delete(store.values, kind); return nil }

func settingsClient(width int) Client {
	return clientWithHandler(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"chat"},{"id":"embed"}]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":true}"}}]}`))
		case "/v1/embeddings":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"embedding": make([]float64, width)}}})
		}
	})
}

func TestConfigureProvidersChecksCompatibilityBeforeSavingAndRollsBackSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider-profile.json")
	base := "http://127.0.0.1:11434/v1"
	profile := Profile{DisplayName: "Local", LLM: Endpoint{APIBase: base, Model: "chat"}, Embedding: EmbeddingEndpoint{APIBase: base, Model: "embed", Dimensions: 64}}
	newChat, newEmbedding := "new-chat", "new-embedding"
	store := &settingsSecrets{values: map[SecretKind]string{ChatSecret: "prior-chat", EmbeddingSecret: "prior-embedding"}}
	input := SettingsInput{Profile: profile, ChatKey: &newChat, EmbeddingKey: &newEmbedding}
	if _, err := ConfigureProviders(context.Background(), path, 64, store, settingsClient(63), input); !errors.Is(err, ErrConfigurationFailed) {
		t.Fatalf("wrong-width error=%v", err)
	}
	if store.values[ChatSecret] != "prior-chat" || store.values[EmbeddingSecret] != "prior-embedding" {
		t.Fatal("failed diagnostics changed stored credentials")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed diagnostics wrote a provider profile")
	}
	store.failOnce = EmbeddingSecret
	if _, err := ConfigureProviders(context.Background(), path, 64, store, settingsClient(64), input); !errors.Is(err, ErrConfigurationFailed) {
		t.Fatalf("failed credential write error=%v", err)
	}
	if store.values[ChatSecret] != "prior-chat" || store.values[EmbeddingSecret] != "prior-embedding" {
		t.Fatal("credential write failure was not rolled back")
	}
	status, err := ConfigureProviders(context.Background(), path, 64, store, settingsClient(64), input)
	if err != nil || !status.Configured || store.values[ChatSecret] != newChat || store.values[EmbeddingSecret] != newEmbedding {
		t.Fatalf("configuration status=%v err=%v", status, err)
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(content), newChat) || strings.Contains(string(content), newEmbedding) {
		t.Fatal("provider profile exposed a credential")
	}
}
