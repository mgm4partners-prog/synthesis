package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileStoreRedactsUnexpectedSecretsAndKeepsProfilePortable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "provider-profile.json")
	profile, err := LoadProfile(path)
	if err != nil || profile != nil {
		t.Fatalf("missing profile: %+v %v", profile, err)
	}
	value := Profile{DisplayName: "Local", LLM: Endpoint{"http://localhost:11434/v1/", "chat-model"}, Embedding: EmbeddingEndpoint{"http://localhost:11434/v1", "embed-model", 768}}
	saved, err := SaveProfile(path, value)
	if err != nil || saved.ID != "default" || saved.LLM.APIBase != "http://localhost:11434/v1" {
		t.Fatalf("saved profile: %+v %v", saved, err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "apiKey") {
		t.Fatal("profile contains a secret field")
	}
	loaded, err := LoadProfile(path)
	if err != nil || loaded == nil || loaded.Embedding.Dimensions != 768 {
		t.Fatalf("loaded profile: %+v %v", loaded, err)
	}
	if err := os.WriteFile(path, []byte(`{"displayName":"Local","llm":{"apiBase":"https://example.com/v1","model":"chat","apiKey":"secret"},"embedding":{"apiBase":"https://example.com/v1","model":"embed","dimensions":768}}`), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = LoadProfile(path)
	if err != nil || loaded == nil {
		t.Fatalf("load untrusted profile: %+v %v", loaded, err)
	}
	if _, err := SaveProfile(path, *loaded); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "secret") || strings.Contains(string(content), "apiKey") {
		t.Fatal("unexpected profile field survived persistence")
	}
}

func TestProfileStoreRejectsInvalidOrSymlinkedProfile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "provider-profile.json")
	if err := os.WriteFile(path, []byte(`{"displayName":"Missing endpoints"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProfile(path); err == nil {
		t.Fatal("invalid profile loaded")
	}
	link := filepath.Join(root, "profile-link.json")
	if err := os.Symlink(path, link); err == nil {
		if _, err := LoadProfile(link); err == nil {
			t.Fatal("symlinked profile loaded")
		}
	}
}
