package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

const (
	modelTimeout        = 10 * time.Minute
	maxProviderResponse = 8 * 1024 * 1024
)

type Client struct {
	HTTP        *http.Client
	RecordUsage func(int64, time.Time) error
}

type ChatOptions struct {
	Temperature float64
	MaxTokens   int
	JSONMode    bool
}

type ServiceError struct{ Message string }

func (e ServiceError) Error() string { return e.Message }

func (client Client) httpClient() *http.Client {
	if client.HTTP != nil {
		return client.HTTP
	}
	return &http.Client{Timeout: modelTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (client Client) request(ctx context.Context, apiBase, apiKey, endpoint string, body any, result any) error {
	validated, err := ValidateAPIBase(apiBase, "Provider API base")
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	timed, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(timed, http.MethodPost, validated+endpoint, bytes.NewReader(encoded))
	if err != nil {
		return ServiceError{"Unable to contact the provider"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	res, err := client.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(timed.Err(), context.DeadlineExceeded) {
			return ServiceError{"Provider request timed out"}
		}
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return ServiceError{"Provider request timed out"}
		}
		return ServiceError{"Unable to contact the provider"}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return ServiceError{fmt.Sprintf("Provider rejected the request (%d)", res.StatusCode)}
	}
	responseBytes, err := io.ReadAll(io.LimitReader(res.Body, maxProviderResponse+1))
	if err != nil || len(responseBytes) > maxProviderResponse {
		return ServiceError{"Provider returned an oversized response"}
	}
	if err := json.Unmarshal(responseBytes, result); err != nil {
		return ServiceError{"Provider returned an invalid JSON response"}
	}
	return nil
}

func isOllamaAPI(apiBase string) bool {
	parsed, err := url.Parse(apiBase)
	return err == nil && parsed.Port() == "11434"
}

func (client Client) Chat(ctx context.Context, apiBase, apiKey, model, systemPrompt, userContent string, options ChatOptions) (string, error) {
	temperature := options.Temperature
	if math.IsNaN(temperature) || math.IsInf(temperature, 0) || temperature < 0 || temperature > 2 {
		return "", errors.New("chat temperature is invalid")
	}
	if options.MaxTokens < 0 || options.MaxTokens > 16_000 {
		return "", errors.New("chat max tokens is invalid")
	}
	body := map[string]any{
		"model":       model,
		"messages":    []map[string]string{{"role": "system", "content": systemPrompt}, {"role": "user", "content": userContent}},
		"temperature": temperature,
	}
	if options.MaxTokens > 0 {
		body["max_tokens"] = options.MaxTokens
	}
	if options.JSONMode {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	if isOllamaAPI(apiBase) {
		body["reasoning_effort"] = "none"
	}
	var payload struct {
		Usage   json.RawMessage `json:"usage"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content *string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := client.request(ctx, apiBase, apiKey, "/chat/completions", body, &payload); err != nil {
		return "", err
	}
	if client.RecordUsage != nil {
		parsed, parseErr := url.Parse(apiBase)
		if parseErr == nil && !loopbackHost(parsed.Hostname()) {
			var usage map[string]json.RawMessage
			if json.Unmarshal(payload.Usage, &usage) == nil {
				field := usage["output_tokens"]
				if field == nil {
					field = usage["completion_tokens"]
				}
				var tokens int64
				if len(field) > 0 && json.Unmarshal(field, &tokens) == nil && tokens >= 0 && tokens <= 9_007_199_254_740_991 {
					if err := client.RecordUsage(tokens, time.Now().UTC()); err != nil {
						log.Print("Remote AI usage accounting failed")
					}
				}
			}
		}
	}
	if len(payload.Choices) == 0 {
		return "", ServiceError{"LLM response.choices must contain a completion"}
	}
	choice := payload.Choices[0]
	if choice.FinishReason == "length" {
		return "", ServiceError{"LLM response exceeded the output token limit"}
	}
	if choice.Message.Content == nil || strings.TrimSpace(*choice.Message.Content) == "" {
		return "", ServiceError{"LLM response content must not be empty"}
	}
	return *choice.Message.Content, nil
}

func UsesNomicV2TaskPrefixes(model string) bool {
	name := strings.ToLower(strings.TrimSpace(norm.NFKC.String(model)))
	if index := strings.LastIndex(name, "/"); index >= 0 {
		name = name[index+1:]
	}
	if index := strings.Index(name, ":"); index >= 0 {
		name = name[:index]
	}
	return name == "nomic-embed-text-v2-moe"
}

func EmbeddingInput(value, model, purpose string) string {
	if !UsesNomicV2TaskPrefixes(model) {
		return value
	}
	prefix := "search_document: "
	if purpose == "query" {
		prefix = "search_query: "
	}
	if strings.HasPrefix(value, prefix) {
		return value
	}
	return prefix + value
}

func EmbeddingIdentity(apiBase, model string, dimensions int) (string, error) {
	parsed, err := ValidateAPIBase(apiBase, "Embedding provider URL")
	if err != nil {
		return "", err
	}
	base := strings.TrimSuffix(parsed, "/")
	identity := struct {
		Version     int    `json:"version"`
		APIBase     string `json:"apiBase"`
		Model       string `json:"model"`
		Dimensions  int    `json:"dimensions"`
		InputFormat string `json:"inputFormat,omitempty"`
	}{Version: 1, APIBase: base, Model: strings.TrimSpace(norm.NFKC.String(model)), Dimensions: dimensions}
	if UsesNomicV2TaskPrefixes(model) {
		identity.InputFormat = "nomic-v2-task-prefixes-v1"
	}
	encoded, err := json.Marshal(identity)
	return string(encoded), err
}

func (client Client) Embed(ctx context.Context, apiBase, apiKey, model, input, purpose string, dimensions int) ([]float32, error) {
	if purpose != "document" && purpose != "query" {
		return nil, errors.New("embedding purpose is invalid")
	}
	if dimensions < 64 || dimensions > 32768 {
		return nil, errors.New("embedding dimensions are invalid")
	}
	var payload struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	err := client.request(ctx, apiBase, apiKey, "/embeddings", map[string]any{
		"model": model, "input": EmbeddingInput(input, model, purpose), "dimensions": dimensions,
	}, &payload)
	if err != nil {
		return nil, err
	}
	if len(payload.Data) == 0 || len(payload.Data[0].Embedding) != dimensions {
		return nil, ServiceError{"Embedding service returned an invalid embedding"}
	}
	values := make([]float32, dimensions)
	for i, value := range payload.Data[0].Embedding {
		if math.IsNaN(value) || math.IsInf(value, 0) || value > math.MaxFloat32 || value < -math.MaxFloat32 {
			return nil, ServiceError{"Embedding service returned an invalid embedding"}
		}
		values[i] = float32(value)
	}
	return values, nil
}
