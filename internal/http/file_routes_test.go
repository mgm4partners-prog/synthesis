package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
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

func TestPDFEvidenceUsesRecordedSpansWhenPageTextLooksLikeAMarker(t *testing.T) {
	h := readerFixture(t)
	first := "First page text.\n\n## PDF page 2\n\nThis is still on the first page."
	second := "Actual second page text."
	markerOne, markerTwo := "## PDF page 1\n\n", "## PDF page 2\n\n"
	transcript := markerOne + first + "\n\n" + markerTwo + second
	spans := []ingest.PDFPageSpan{
		{Start: len(markerOne), End: len(markerOne) + len(first)},
		{Start: len(markerOne) + len(first) + 2 + len(markerTwo), End: len(transcript)},
	}
	hash, path, summary, err := vault.PersistSource(h.Config.VaultDir, ingest.Source{
		Title: "PDF evidence", SourceType: "pdf", Transcript: transcript,
		OriginalFile: ingest.OriginalFile{FileName: "evidence.pdf", MediaType: "application/pdf", Bytes: []byte("%PDF-test-original")},
		PageCount:    2, PageSpans: spans,
	}, "Summary")
	if err != nil {
		t.Fatal(err)
	}
	source, err := h.DB.InsertSource(t.Context(), hash, "PDF evidence", "", "pdf", path, summary)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		page int
		want string
	}{{1, first}, {2, second}} {
		status, body, _ := response(t, h, "GET", fmt.Sprintf("/api/sources/%d/content?page=%d", source.ID, test.page), nil)
		if status != 200 || body["text"] != test.want || body["pageLabel"] != fmt.Sprintf("Page %d of 2", test.page) {
			t.Fatalf("page %d status=%d body=%v", test.page, status, body)
		}
	}
}
