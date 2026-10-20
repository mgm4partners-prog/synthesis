package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

func TestTextFileUploadPreservesOriginalAndStagesReview(t *testing.T) {
	h := readerFixture(t)
	h.ResolveProviders = func() (provider.ActiveProviders, error) {
		return provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://127.0.0.1:11434/v1", APIKey: "local", ExtractModel: "extract", ConsolidateModel: "consolidate", IntegrateModel: "integrate"}}, nil
	}
	h.ProviderClient = provider.Client{HTTP: &http.Client{Transport: ingestTransport(func(request *http.Request) (*http.Response, error) {
		var payload map[string]json.RawMessage
		_ = json.NewDecoder(request.Body).Decode(&payload)
		var model string
		_ = json.Unmarshal(payload["model"], &model)
		content := `{"items":[{"title":"File finding","type":"concept","body":"The uploaded source contains evidence.","tags":["evidence"],"links":[]}]}`
		if model == "consolidate" {
			content = `{"notes":[{"title":"File finding","type":"concept","body":"The uploaded source contains evidence.","tags":["evidence"],"links":[]}]}`
		} else if model == "integrate" {
			content = `{"decisions":[{"incoming_index":0,"action":"new"}]}`
		}
		encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": content}}}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(encoded)))}, nil
	})}}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", "evidence.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("Evidence from the uploaded file.")); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("title", "Uploaded evidence"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/file", &body)
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"stage":"proposal"`) {
		t.Fatalf("upload status=%d stream=%s", recorder.Code, recorder.Body.String())
	}
	sources, err := h.DB.ListSources(t.Context())
	if err != nil || len(sources) != 2 {
		t.Fatalf("sources=%v err=%v", sources, err)
	}
}

func TestFileUploadRejectsUnexpectedField(t *testing.T) {
	h := readerFixture(t)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, _ := writer.CreateFormFile("file", "evidence.txt")
	_, _ = file.Write([]byte("Evidence"))
	_ = writer.WriteField("unexpected", "value")
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/ingest/file", &body)
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"code":"INVALID_INPUT"`) {
		t.Fatalf("unexpected field status=%d stream=%s", recorder.Code, recorder.Body.String())
	}
}
