package ingest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type distilTransport func(*http.Request) (*http.Response, error)

func (transport distilTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestDistilValidatesProviderStagesAndPDFPageProvenance(t *testing.T) {
	models := []string{}
	client := provider.Client{HTTP: &http.Client{Transport: distilTransport(func(request *http.Request) (*http.Response, error) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		var model string
		_ = json.Unmarshal(body["model"], &model)
		models = append(models, model)
		content := `{"items":[{"title":"Research finding","type":"concept","body":"The source reports a measurable finding.","tags":["research"],"links":[],"source_pages":[2]}]}`
		if model == "consolidate" {
			content = `{"notes":[{"title":"Research finding","type":"concept","body":"The source reports a measurable finding.","tags":["research"],"links":[],"source_pages":[2]}]}`
		}
		encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": content}}}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(encoded)))}, nil
	})}}
	active := provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://127.0.0.1:11434/v1", APIKey: "local", ExtractModel: "extract", ConsolidateModel: "consolidate"}}
	result, err := Distil(context.Background(), client, active, "## PDF page 2\n\nEvidence text.", wiki.DefaultSchema, 2)
	if err != nil || len(result.Notes) != 1 || len(result.Notes[0].SourcePages) != 1 || result.Notes[0].SourcePages[0] != 2 {
		t.Fatalf("result=%v err=%v", result, err)
	}
	if len(models) != 2 || models[0] != "extract" || models[1] != "consolidate" {
		t.Fatalf("models=%v", models)
	}
	if _, err := Distil(context.Background(), client, active, "Text source.", wiki.DefaultSchema, 1); err == nil {
		t.Fatal("PDF provenance validation was bypassed")
	}
}

func TestDistilRejectsUntrustedCandidates(t *testing.T) {
	invalid := []byte(`{"title":"Duplicated","type":"concept","body":"Body","tags":["a"],"links":[]}`)
	items, _ := json.Marshal([]json.RawMessage{invalid, invalid})
	if _, err := parseDistilArray(items, "Extraction response.items", 8, 0, false); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate validation error = %v", err)
	}
	bad := []byte(`{"title":"Unsafe","type":"concept","body":"Body","tags":["a"],"links":[],"source_pages":[0]}`)
	if _, err := parseDistilNote(bad, "candidate"); err == nil {
		t.Fatal("invalid page provenance accepted")
	}
}
