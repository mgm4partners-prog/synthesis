package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

type Probe struct {
	Attempted bool    `json:"attempted"`
	OK        bool    `json:"ok"`
	LatencyMS *int64  `json:"latencyMs"`
	Error     *string `json:"error"`
}

type ChatDiagnostics struct {
	APIBase        string   `json:"apiBase"`
	RequiredModels []string `json:"requiredModels"`
	MissingModels  []string `json:"missingModels"`
	Probe          Probe    `json:"probe"`
}

type EmbeddingDiagnostics struct {
	APIBase            string   `json:"apiBase"`
	RequiredModels     []string `json:"requiredModels"`
	MissingModels      []string `json:"missingModels"`
	ExpectedDimensions int      `json:"expectedDimensions"`
	ActualDimensions   *int     `json:"actualDimensions"`
	Probe              Probe    `json:"probe"`
}

type Diagnostics struct {
	Mode      string               `json:"mode"`
	Source    string               `json:"source"`
	Ready     bool                 `json:"ready"`
	Chat      ChatDiagnostics      `json:"chat"`
	Embedding EmbeddingDiagnostics `json:"embedding"`
}

func elapsedProbe(start time.Time, err error) Probe {
	milliseconds := time.Since(start).Milliseconds()
	probe := Probe{Attempted: true, OK: err == nil, LatencyMS: &milliseconds}
	if err != nil {
		message := err.Error()
		probe.Error = &message
	}
	return probe
}

func (client Client) Diagnose(ctx context.Context, active ActiveProviders, dimensions int) (Diagnostics, error) {
	readiness, err := client.CheckReadiness(ctx, active)
	if err != nil {
		return Diagnostics{}, err
	}
	result := Diagnostics{
		Mode: Mode(active), Source: active.Source,
		Chat:      ChatDiagnostics{APIBase: active.Chat.APIBase, RequiredModels: readiness.Chat.RequiredModels, MissingModels: readiness.Chat.MissingModels},
		Embedding: EmbeddingDiagnostics{APIBase: active.Embedding.APIBase, RequiredModels: readiness.Embedding.RequiredModels, MissingModels: readiness.Embedding.MissingModels, ExpectedDimensions: dimensions},
	}
	if len(readiness.Chat.MissingModels) == 0 {
		start := time.Now()
		content, probeErr := client.Chat(ctx, active.Chat.APIBase, active.Chat.APIKey, active.Chat.ConsolidateModel, "Return exactly one JSON object and no commentary.", `Reply with {"ok":true}.`, ChatOptions{Temperature: 0, MaxTokens: 32, JSONMode: true})
		if probeErr == nil {
			var object map[string]json.RawMessage
			if probeErr = ParseJSONResponse(content, "Provider chat probe", &object); probeErr == nil {
				var ok bool
				if json.Unmarshal(object["ok"], &ok) != nil || !ok {
					probeErr = errors.New("Chat model did not follow the required JSON response format")
				}
			}
		}
		result.Chat.Probe = elapsedProbe(start, probeErr)
	}
	if len(readiness.Embedding.MissingModels) == 0 {
		start := time.Now()
		var payload struct {
			Data []struct {
				Embedding []float64 `json:"embedding"`
			} `json:"data"`
		}
		probeErr := client.request(ctx, active.Embedding.APIBase, active.Embedding.APIKey, "/embeddings", map[string]any{
			"model": active.Embedding.Model, "input": EmbeddingInput("Synthesis provider compatibility check", active.Embedding.Model, "query"), "dimensions": dimensions,
		}, &payload)
		if probeErr == nil {
			if len(payload.Data) == 0 || len(payload.Data[0].Embedding) == 0 {
				probeErr = errors.New("Embedding model returned an invalid vector")
			} else {
				actual := len(payload.Data[0].Embedding)
				result.Embedding.ActualDimensions = &actual
				for _, value := range payload.Data[0].Embedding {
					if math.IsNaN(value) || math.IsInf(value, 0) {
						probeErr = errors.New("Embedding model returned an invalid vector")
						break
					}
				}
				if probeErr == nil && actual != dimensions {
					probeErr = fmt.Errorf("Embedding model returned %d dimensions; this vault requires %d", actual, dimensions)
				}
			}
		}
		result.Embedding.Probe = elapsedProbe(start, probeErr)
	}
	result.Ready = len(result.Chat.MissingModels) == 0 && len(result.Embedding.MissingModels) == 0 && result.Chat.Probe.OK && result.Embedding.Probe.OK
	return result, nil
}
