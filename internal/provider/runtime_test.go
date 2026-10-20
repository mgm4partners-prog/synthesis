package provider

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
)

type secretsStub map[SecretKind]string

func (stub secretsStub) Get(kind SecretKind) (string, error) { return stub[kind], nil }

func TestResolveActiveProvidersAndCheckReadiness(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.json")
	env := EnvironmentProviders{
		Chat:       ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "ollama", ExtractModel: "env-chat", ConsolidateModel: "env-chat", IntegrateModel: "env-chat", RewriteModel: "env-chat"},
		Embedding:  EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "ollama", Model: "env-embed"},
		Dimensions: 64,
	}
	active, err := ResolveActive(path, env, secretsStub{})
	if err != nil || active.Source != "environment" {
		t.Fatalf("environment active=%+v err=%v", active, err)
	}
	_, err = SaveProfile(path, Profile{DisplayName: "Remote", LLM: Endpoint{"https://example.com/v1", "chat"}, Embedding: EmbeddingEndpoint{"https://example.com/v1", "embed", 64}})
	if err != nil {
		t.Fatal(err)
	}
	active, err = ResolveActive(path, env, secretsStub{ChatSecret: "key", EmbeddingSecret: "key"})
	if err != nil || active.Source != "profile" || Mode(active) != "remote" {
		t.Fatalf("profile active=%+v err=%v", active, err)
	}
	requests := 0
	client := clientWithHandler(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("unexpected readiness request: %+v", r)
		}
		fmt.Fprint(w, `{"data":[{"id":"chat"},{"id":"embed"}]}`)
	})
	readiness, err := client.CheckReadiness(context.Background(), active)
	if err != nil || !readiness.Ready || requests != 1 || len(readiness.Chat.MissingModels) != 0 {
		t.Fatalf("readiness=%+v requests=%d err=%v", readiness, requests, err)
	}
}
