package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ChatProvider struct {
	APIBase          string
	APIKey           string
	ExtractModel     string
	ConsolidateModel string
	IntegrateModel   string
	RewriteModel     string
}

type EmbeddingProvider struct {
	APIBase string
	APIKey  string
	Model   string
}

type ActiveProviders struct {
	Source    string
	Chat      ChatProvider
	Embedding EmbeddingProvider
}

type EnvironmentProviders struct {
	Chat       ChatProvider
	Embedding  EmbeddingProvider
	Dimensions int
}

type secretReader interface {
	Get(SecretKind) (string, error)
}

func ResolveActive(profilePath string, environment EnvironmentProviders, secrets secretReader) (ActiveProviders, error) {
	profile, err := LoadProfile(profilePath)
	if err != nil {
		return ActiveProviders{}, err
	}
	if profile == nil {
		return ActiveProviders{Source: "environment", Chat: environment.Chat, Embedding: environment.Embedding}, nil
	}
	if profile.Embedding.Dimensions != environment.Dimensions {
		return ActiveProviders{}, fmt.Errorf("Embedding dimensions (%d) do not match this vault (%d)", profile.Embedding.Dimensions, environment.Dimensions)
	}
	chatKey, err := secrets.Get(ChatSecret)
	if err != nil {
		return ActiveProviders{}, err
	}
	embeddingKey, err := secrets.Get(EmbeddingSecret)
	if err != nil {
		return ActiveProviders{}, err
	}
	if chatKey == "" {
		return ActiveProviders{}, errors.New("The llm API key is missing from OS credential storage")
	}
	if embeddingKey == "" {
		return ActiveProviders{}, errors.New("The embedding API key is missing from OS credential storage")
	}
	return ActiveProviders{
		Source:    "profile",
		Chat:      ChatProvider{APIBase: profile.LLM.APIBase, APIKey: chatKey, ExtractModel: profile.LLM.Model, ConsolidateModel: profile.LLM.Model, IntegrateModel: profile.LLM.Model, RewriteModel: profile.LLM.Model},
		Embedding: EmbeddingProvider{APIBase: profile.Embedding.APIBase, APIKey: embeddingKey, Model: profile.Embedding.Model},
	}, nil
}

func Mode(providers ActiveProviders) string {
	isLocal := func(value string) bool {
		parsed, err := url.Parse(value)
		return err == nil && loopbackHost(parsed.Hostname())
	}
	if isLocal(providers.Chat.APIBase) && isLocal(providers.Embedding.APIBase) {
		return "local"
	}
	return "remote"
}

func (client Client) CheckModels(ctx context.Context, apiBase, apiKey string, timeout time.Duration) ([]string, error) {
	validated, err := ValidateAPIBase(apiBase, "Provider API base")
	if err != nil {
		return nil, err
	}
	if timeout <= 0 || timeout > modelTimeout {
		timeout = modelTimeout
	}
	timed, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(timed, http.MethodGet, validated+"/models", nil)
	if err != nil {
		return nil, ServiceError{"Unable to contact provider"}
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	res, err := client.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(timed.Err(), context.DeadlineExceeded) {
			return nil, ServiceError{"Provider connection timed out"}
		}
		return nil, ServiceError{"Unable to contact provider"}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, ServiceError{fmt.Sprintf("Provider rejected connection (%d)", res.StatusCode)}
	}
	content, err := io.ReadAll(io.LimitReader(res.Body, maxProviderResponse+1))
	if err != nil || len(content) > maxProviderResponse {
		return nil, ServiceError{"Provider returned an invalid model list"}
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(content, &payload); err != nil || payload.Data == nil {
		return nil, ServiceError{"Provider returned an invalid model list"}
	}
	seen := map[string]bool{}
	models := []string{}
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" && !seen[id] {
			seen[id] = true
			models = append(models, id)
		}
	}
	return models, nil
}

type RequiredModels struct {
	RequiredModels []string `json:"requiredModels"`
	MissingModels  []string `json:"missingModels"`
}

type Readiness struct {
	Mode      string         `json:"mode"`
	Source    string         `json:"source"`
	Ready     bool           `json:"ready"`
	Chat      RequiredModels `json:"chat"`
	Embedding RequiredModels `json:"embedding"`
}

func uniqueModels(values ...string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func missingModels(required, available []string) []string {
	known := map[string]bool{}
	for _, name := range available {
		known[name] = true
	}
	missing := []string{}
	for _, name := range required {
		if !known[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

func (client Client) CheckReadiness(ctx context.Context, active ActiveProviders) (Readiness, error) {
	chatRequired := uniqueModels(active.Chat.ExtractModel, active.Chat.ConsolidateModel, active.Chat.IntegrateModel, active.Chat.RewriteModel)
	embedRequired := []string{active.Embedding.Model}
	chatModels, err := client.CheckModels(ctx, active.Chat.APIBase, active.Chat.APIKey, 3*time.Second)
	if err != nil {
		return Readiness{}, err
	}
	embedModels := chatModels
	if active.Chat.APIBase != active.Embedding.APIBase || active.Chat.APIKey != active.Embedding.APIKey {
		embedModels, err = client.CheckModels(ctx, active.Embedding.APIBase, active.Embedding.APIKey, 3*time.Second)
		if err != nil {
			return Readiness{}, err
		}
	}
	chatMissing := missingModels(chatRequired, chatModels)
	embedMissing := missingModels(embedRequired, embedModels)
	return Readiness{
		Mode: Mode(active), Source: active.Source, Ready: len(chatMissing) == 0 && len(embedMissing) == 0,
		Chat: RequiredModels{chatRequired, chatMissing}, Embedding: RequiredModels{embedRequired, embedMissing},
	}, nil
}
