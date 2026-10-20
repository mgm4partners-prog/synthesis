package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
)

var ErrInvalidSettings = errors.New("provider settings are invalid")
var ErrConfigurationFailed = errors.New("provider configuration failed")

type SecretWriter interface {
	Get(SecretKind) (string, error)
	Set(SecretKind, string) error
	Delete(SecretKind) error
}

type SettingsInput struct {
	Profile      Profile
	ChatKey      *string
	EmbeddingKey *string
}

type SettingsStatus struct {
	Configured         bool    `json:"configured"`
	Profile            Profile `json:"profile"`
	LLMKeyStored       bool    `json:"llmKeyStored"`
	EmbeddingKeyStored bool    `json:"embeddingKeyStored"`
}

func settingsKey(value *string, label, stored string) (string, error) {
	if value == nil || *value == "" {
		if stored != "" {
			return stored, nil
		}
		return "", fmt.Errorf("%w: %s is required", ErrInvalidSettings, label)
	}
	key := strings.TrimSpace(*value)
	if key == "" || len(utf16.Encode([]rune(key))) > 4096 {
		return "", fmt.Errorf("%w: %s must contain 1-4096 printable characters", ErrInvalidSettings, label)
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: %s must contain 1-4096 printable characters", ErrInvalidSettings, label)
		}
	}
	return key, nil
}

func restoreSettingsSecret(store SecretWriter, kind SecretKind, value string) error {
	if value == "" {
		return store.Delete(kind)
	}
	return store.Set(kind, value)
}

func ConfigureProviders(ctx context.Context, path string, expectedDimensions int, store SecretWriter, client Client, input SettingsInput) (SettingsStatus, error) {
	profile, err := ValidateProfile(input.Profile)
	if err != nil {
		return SettingsStatus{}, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	if profile.Embedding.Dimensions != expectedDimensions {
		return SettingsStatus{}, fmt.Errorf("%w: embedding.dimensions must match this vault (%d)", ErrInvalidSettings, expectedDimensions)
	}
	priorChat, err := store.Get(ChatSecret)
	if err != nil {
		return SettingsStatus{}, fmt.Errorf("%w: credential storage is unavailable", ErrConfigurationFailed)
	}
	priorEmbedding, err := store.Get(EmbeddingSecret)
	if err != nil {
		return SettingsStatus{}, fmt.Errorf("%w: credential storage is unavailable", ErrConfigurationFailed)
	}
	chatKey, err := settingsKey(input.ChatKey, "llmApiKey", priorChat)
	if err != nil {
		return SettingsStatus{}, err
	}
	embeddingKey, err := settingsKey(input.EmbeddingKey, "embeddingApiKey", priorEmbedding)
	if err != nil {
		return SettingsStatus{}, err
	}
	active := ActiveProviders{
		Source: "profile",
		Chat: ChatProvider{
			APIBase: profile.LLM.APIBase, APIKey: chatKey,
			ExtractModel: profile.LLM.Model, ConsolidateModel: profile.LLM.Model,
			IntegrateModel: profile.LLM.Model, RewriteModel: profile.LLM.Model,
		},
		Embedding: EmbeddingProvider{APIBase: profile.Embedding.APIBase, APIKey: embeddingKey, Model: profile.Embedding.Model},
	}
	diagnostics, err := client.Diagnose(ctx, active, expectedDimensions)
	if err != nil {
		return SettingsStatus{}, fmt.Errorf("%w: provider compatibility check failed", ErrConfigurationFailed)
	}
	if !diagnostics.Ready {
		issues := []string{}
		if len(diagnostics.Chat.MissingModels) > 0 {
			issues = append(issues, "missing chat model(s): "+strings.Join(diagnostics.Chat.MissingModels, ", "))
		} else if diagnostics.Chat.Probe.Error != nil {
			issues = append(issues, *diagnostics.Chat.Probe.Error)
		}
		if len(diagnostics.Embedding.MissingModels) > 0 {
			issues = append(issues, "missing embedding model(s): "+strings.Join(diagnostics.Embedding.MissingModels, ", "))
		} else if diagnostics.Embedding.Probe.Error != nil {
			issues = append(issues, *diagnostics.Embedding.Probe.Error)
		}
		message := "Provider compatibility check failed"
		if len(issues) > 0 {
			message += ": " + strings.Join(issues, "; ")
		}
		return SettingsStatus{}, fmt.Errorf("%w: %s", ErrConfigurationFailed, message)
	}
	if err := store.Set(ChatSecret, chatKey); err != nil {
		_ = restoreSettingsSecret(store, ChatSecret, priorChat)
		_ = restoreSettingsSecret(store, EmbeddingSecret, priorEmbedding)
		return SettingsStatus{}, fmt.Errorf("%w: credential storage is unavailable", ErrConfigurationFailed)
	}
	if err := store.Set(EmbeddingSecret, embeddingKey); err != nil {
		_ = restoreSettingsSecret(store, ChatSecret, priorChat)
		_ = restoreSettingsSecret(store, EmbeddingSecret, priorEmbedding)
		return SettingsStatus{}, fmt.Errorf("%w: credential storage is unavailable", ErrConfigurationFailed)
	}
	if _, err := SaveProfile(path, profile); err != nil {
		_ = restoreSettingsSecret(store, ChatSecret, priorChat)
		_ = restoreSettingsSecret(store, EmbeddingSecret, priorEmbedding)
		return SettingsStatus{}, fmt.Errorf("%w: provider settings could not be saved", ErrConfigurationFailed)
	}
	return SettingsStatus{Configured: true, Profile: profile, LLMKeyStored: true, EmbeddingKeyStored: true}, nil
}
