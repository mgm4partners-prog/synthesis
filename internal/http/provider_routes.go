package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

func (h Handler) providerUsage(w http.ResponseWriter) error {
	store := h.Usage
	if store == nil {
		store = provider.NewUsageStore(filepath.Join(h.Config.AppDataDir, "provider-usage.json"))
	}
	summary, err := store.Summary(time.Now())
	if err != nil {
		return failure(500, "PROVIDER_USAGE_UNAVAILABLE", "Remote AI usage is temporarily unavailable")
	}
	writeJSON(w, 200, map[string]any{"usage": summary})
	return nil
}

func settingsOptionalKey(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, errors.New("provider key must be a string")
	}
	return &value, nil
}

func (h Handler) configureProvider(w http.ResponseWriter, r *http.Request, requestID string) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	if len(body["profile"]) == 0 || body["profile"][0] != '{' {
		return failure(400, "INVALID_INPUT", "Provider settings are invalid")
	}
	var profile provider.Profile
	if err := json.Unmarshal(body["profile"], &profile); err != nil {
		return failure(400, "INVALID_INPUT", "Provider settings are invalid")
	}
	chatKey, err := settingsOptionalKey(body["llmApiKey"])
	if err != nil {
		return failure(400, "INVALID_INPUT", "Provider settings are invalid")
	}
	embeddingKey, err := settingsOptionalKey(body["embeddingApiKey"])
	if err != nil {
		return failure(400, "INVALID_INPUT", "Provider settings are invalid")
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	profilePath := filepath.Join(h.Config.AppDataDir, "provider-profile.json")
	status, err := provider.ConfigureProviders(r.Context(), profilePath, h.Config.EmbedDimensions, h.secretWriter(), h.ProviderClient, provider.SettingsInput{Profile: profile, ChatKey: chatKey, EmbeddingKey: embeddingKey})
	if errors.Is(err, provider.ErrInvalidSettings) {
		return failure(400, "INVALID_INPUT", "Provider settings are invalid")
	}
	if err != nil {
		log.Printf("[%s] Provider configuration failed", requestID)
		if errors.Is(err, provider.ErrConfigurationFailed) {
			return failure(502, "PROVIDER_CONFIGURATION_FAILED", err.Error())
		}
		return failure(502, "PROVIDER_CONFIGURATION_FAILED", "Provider configuration failed")
	}
	identity, err := provider.EmbeddingIdentity(status.Profile.Embedding.APIBase, status.Profile.Embedding.Model, h.Config.EmbedDimensions)
	if err != nil {
		return failure(502, "PROVIDER_CONFIGURATION_FAILED", "Provider configuration failed")
	}
	semantic, err := h.DB.ActivateSemanticIndex(r.Context(), identity)
	if err != nil {
		return failure(502, "PROVIDER_CONFIGURATION_FAILED", "Provider configuration failed")
	}
	writeJSON(w, 200, map[string]any{
		"configured": status.Configured, "profile": status.Profile, "llmKeyStored": status.LLMKeyStored,
		"embeddingKeyStored": status.EmbeddingKeyStored, "source": "profile",
		"semanticIndex": map[string]any{"compatible": semantic.Compatible, "embedded": semantic.Embedded, "total": semantic.Total, "remaining": semantic.Remaining, "complete": semantic.Complete},
	})
	return nil
}

func (h Handler) providerStatus(w http.ResponseWriter) error {
	profile, err := provider.LoadProfile(filepath.Join(h.Config.AppDataDir, "provider-profile.json"))
	if err != nil {
		return err
	}
	if profile == nil {
		environment := h.environmentProviders()
		active := provider.ActiveProviders{Source: "environment", Chat: environment.Chat, Embedding: environment.Embedding}
		writeJSON(w, 200, map[string]any{
			"configured": true, "source": "environment", "mode": provider.Mode(active),
			"profile": nil, "llmKeyStored": true, "embeddingKeyStored": true,
			"embeddingDimensions": h.Config.EmbedDimensions,
		})
		return nil
	}
	chatKey, err := h.secretReader().Get(provider.ChatSecret)
	if err != nil {
		return err
	}
	embeddingKey, err := h.secretReader().Get(provider.EmbeddingSecret)
	if err != nil {
		return err
	}
	active := provider.ActiveProviders{Source: "profile", Chat: provider.ChatProvider{APIBase: profile.LLM.APIBase}, Embedding: provider.EmbeddingProvider{APIBase: profile.Embedding.APIBase}}
	writeJSON(w, 200, map[string]any{
		"configured": chatKey != "" && embeddingKey != "", "source": "profile", "mode": provider.Mode(active),
		"profile": profile, "llmKeyStored": chatKey != "", "embeddingKeyStored": embeddingKey != "",
		"embeddingDimensions": h.Config.EmbedDimensions,
	})
	return nil
}

func (h Handler) providerReadiness(w http.ResponseWriter, r *http.Request) error {
	active, err := h.activeProviders()
	mode := "local"
	if err == nil {
		mode = provider.Mode(active)
	} else {
		environment := h.environmentProviders()
		mode = provider.Mode(provider.ActiveProviders{Chat: environment.Chat, Embedding: environment.Embedding})
	}
	message := "Local AI is unavailable. Existing wiki knowledge and keyword search remain available."
	if mode == "remote" {
		message = "Remote AI is unavailable. Existing wiki knowledge and keyword search remain available."
	}
	if err != nil {
		return failure(503, "PROVIDER_UNAVAILABLE", message)
	}
	readiness, err := h.ProviderClient.CheckReadiness(r.Context(), active)
	if err != nil {
		return failure(503, "PROVIDER_UNAVAILABLE", message)
	}
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, h.Config.EmbedDimensions)
	if err != nil {
		return failure(503, "PROVIDER_UNAVAILABLE", message)
	}
	semantic, err := h.DB.SemanticStatus(r.Context(), &identity)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{
		"readiness": readiness,
		"semanticIndex": map[string]any{
			"compatible": semantic.Compatible, "embedded": semantic.Embedded, "total": semantic.Total,
			"remaining": semantic.Remaining, "complete": semantic.Complete,
		},
	})
	return nil
}

func (h Handler) diagnoseProvider(w http.ResponseWriter, r *http.Request) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	active, err := h.activeProviders()
	mode := "local"
	if err == nil {
		mode = provider.Mode(active)
	} else {
		environment := h.environmentProviders()
		mode = provider.Mode(provider.ActiveProviders{Chat: environment.Chat, Embedding: environment.Embedding})
	}
	message := "Local provider unavailable. Start Ollama, then run the suggested ollama pull commands."
	if mode == "remote" {
		message = "Remote provider unavailable. Check its endpoint, credentials, and model access."
	}
	if err != nil {
		return failure(502, "PROVIDER_UNAVAILABLE", message)
	}
	diagnostics, err := h.ProviderClient.Diagnose(r.Context(), active, h.Config.EmbedDimensions)
	if err != nil {
		return failure(502, "PROVIDER_UNAVAILABLE", message)
	}
	writeJSON(w, 200, map[string]any{"diagnostics": diagnostics})
	return nil
}
