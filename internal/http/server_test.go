package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func readerFixture(t *testing.T) Handler {
	t.Helper()
	root := t.TempDir()
	ctx := context.Background()
	if _, err := vault.EnsureManifest(root); err != nil {
		t.Fatal(err)
	}
	if _, err := wiki.EnsureSchema(root); err != nil {
		t.Fatal(err)
	}
	db, err := catalogue.Open(ctx, root, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	transcript := "Verified source text"
	digest := sha256.Sum256([]byte(transcript))
	hash := hex.EncodeToString(digest[:])
	page, err := wiki.RenderPage(wiki.Page{Title: "Example", Type: "concept", Body: "Verified finding.", Tags: []string{}, Links: []string{}}, []wiki.SourceReference{{Title: "Source", ContentHash: hash}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(root, "notes", "example.md")
	archiveDir := filepath.Join(root, "sources", hash)
	if err := os.MkdirAll(filepath.Dir(notePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(archiveDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notePath, []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archiveDir, "source.txt"), []byte(transcript), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archiveDir, "summary.md"), []byte("Summary"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata := map[string]any{"contentHash": hash, "title": "Source", "sourceUrl": nil, "sourceType": "text"}
	bytes, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archiveDir, "meta.json"), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `INSERT INTO notes(id,title,file_path) VALUES(1,'Example','notes/example.md')`); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO sources(id,content_hash,title,source_type,file_path,summary) VALUES(1,?,'Source','text',?,'Summary')`, hash, filepath.ToSlash(filepath.Join("sources", hash, "source.txt"))); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(1,1,'new')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.IndexNote(ctx, 1, "Example", "Verified finding."); err != nil {
		t.Fatal(err)
	}
	return Handler{DB: db, Config: app.Config{VaultDir: root}}
}

func response(t *testing.T, handler Handler, method, path string, headers map[string]string) (int, map[string]any, http.Header) {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:8000"+path, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	data := map[string]any{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &data); err != nil {
		t.Fatalf("response JSON: %v; body %q", err, recorder.Body.String())
	}
	return recorder.Code, data, recorder.Header()
}

func TestConfigReportsYouTubeHelperAvailability(t *testing.T) {
	h := readerFixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.Config.YtDlpPath = executable
	status, body, _ := response(t, h, http.MethodGet, "/api/config", nil)
	if status != 200 || body["youtubeAvailable"] != true {
		t.Fatalf("available helper: status=%d body=%v", status, body)
	}
	h.Config.YtDlpPath = filepath.Join(t.TempDir(), "missing-yt-dlp")
	status, body, _ = response(t, h, http.MethodGet, "/api/config", nil)
	if status != 200 || body["youtubeAvailable"] != false {
		t.Fatalf("missing helper: status=%d body=%v", status, body)
	}
}

func TestSchemaUpdateValidatesBeforeWriting(t *testing.T) {
	handler := readerFixture(t)
	original, err := wiki.LoadSchema(handler.Config.VaultDir)
	if err != nil {
		t.Fatal(err)
	}
	put := func(value string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8000/api/schema", strings.NewReader(value))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder
	}
	if result := put(`{"schema":"short"}`); result.Code != 400 || !strings.Contains(result.Body.String(), "INVALID_SCHEMA") {
		t.Fatalf("invalid schema: %d %s", result.Code, result.Body.String())
	}
	if current, err := wiki.LoadSchema(handler.Config.VaultDir); err != nil || current != original {
		t.Fatalf("invalid write changed schema: %v", err)
	}
	updated := strings.Replace(original, "# Synthesis wiki schema", "# Reviewed wiki schema", 1)
	encoded, err := json.Marshal(map[string]string{"schema": updated})
	if err != nil {
		t.Fatal(err)
	}
	if result := put(string(encoded)); result.Code != 200 {
		t.Fatalf("valid schema: %d %s", result.Code, result.Body.String())
	}
	if current, err := wiki.LoadSchema(handler.Config.VaultDir); err != nil || current != updated {
		t.Fatalf("valid write missing: %v", err)
	}
}

func TestReaderRoutesKeepProvenanceAndSecurityHeaders(t *testing.T) {
	handler := readerFixture(t)
	status, page, headers := response(t, handler, "GET", "/api/notes/1", nil)
	if status != 200 || page["body"] != "Verified finding." {
		t.Fatalf("page status=%d body=%v", status, page["body"])
	}
	if !strings.Contains(page["bodyHtml"].(string), "Verified finding") {
		t.Fatalf("body HTML: %v", page["bodyHtml"])
	}
	if len(page["claims"].([]any)) != 1 || len(page["sources"].([]any)) != 1 {
		t.Fatalf("provenance: %+v", page)
	}
	if summary := page["evidenceSummary"].(map[string]any); summary["claimCount"] != float64(1) || summary["sourceCount"] != float64(1) || summary["explicitLinkCount"] != float64(0) || summary["semanticLinkCount"] != float64(0) {
		t.Fatalf("evidence summary: %+v", summary)
	}
	if headers.Get("Content-Security-Policy") == "" || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers: %+v", headers)
	}
	status, sources, _ := response(t, handler, "GET", "/api/sources", nil)
	if status != 200 || len(sources["sources"].([]any)) != 1 {
		t.Fatalf("sources status=%d body=%v", status, sources)
	}
	status, evidence, _ := response(t, handler, "GET", "/api/sources/1/content", nil)
	if status != 200 || evidence["text"] != "Verified source text" || evidence["extractedTextVerified"] != true {
		t.Fatalf("evidence status=%d body=%v", status, evidence)
	}
	status, search, _ := response(t, handler, "GET", "/api/search?q=verified&mode=keyword", nil)
	if status != 200 || len(search["results"].([]any)) != 1 {
		t.Fatalf("search status=%d body=%v", status, search)
	}
	status, lint, _ := response(t, handler, "GET", "/api/lint", nil)
	if status != 200 || lint["pageCount"] != float64(1) || lint["sourceCount"] != float64(1) {
		t.Fatalf("lint status=%d body=%v", status, lint)
	}
}

func TestReaderReturnsFormattedSourcePageRanges(t *testing.T) {
	handler := readerFixture(t)
	note, err := handler.DB.GetNote(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	source, err := handler.DB.GetSource(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := wiki.RenderPage(wiki.Page{
		Title: "Example", Type: "concept", Body: "Verified finding.", Tags: []string{}, Links: []string{},
	}, []wiki.SourceReference{{Title: "Source", ContentHash: source.ContentHash, Pages: []int{5, 3, 4, 3}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note.FilePath, []byte(markdown), 0600); err != nil {
		t.Fatal(err)
	}
	status, page, _ := response(t, handler, "GET", "/api/notes/1", nil)
	if status != 200 {
		t.Fatalf("note status=%d body=%v", status, page)
	}
	evidenceSource := page["sources"].([]any)[0].(map[string]any)
	if evidenceSource["sourcePageRange"] != "3–5" || len(evidenceSource["sourcePages"].([]any)) != 3 {
		t.Fatalf("note source pages: %+v", evidenceSource)
	}
	status, detail, _ := response(t, handler, "GET", "/api/sources/1", nil)
	if status != 200 {
		t.Fatalf("source status=%d body=%v", status, detail)
	}
	derivedPage := detail["pages"].([]any)[0].(map[string]any)
	if derivedPage["sourcePageRange"] != "3–5" || len(derivedPage["sourcePages"].([]any)) != 3 {
		t.Fatalf("source detail pages: %+v", derivedPage)
	}
}

func TestReaderRejectsInvalidInputAndCrossOriginMutation(t *testing.T) {
	handler := readerFixture(t)
	for _, test := range []struct {
		method, path string
		headers      map[string]string
		status       int
		code         string
	}{
		{"GET", "/api/notes/0", nil, 400, "INVALID_INPUT"},
		{"GET", "/api/notes/2", nil, 404, "NOT_FOUND"},
		{"GET", "/api/sources/1/content?page=2", nil, 400, "INVALID_INPUT"},
		{"GET", "/api/search?q=abc&mode=unknown", nil, 400, "INVALID_INPUT"},
		{"POST", "/api/rebuild", map[string]string{"Origin": "https://elsewhere.test", "Content-Type": "application/json"}, 403, "INVALID_ORIGIN"},
	} {
		status, body, _ := response(t, handler, test.method, test.path, test.headers)
		if status != test.status || body["code"] != test.code || body["requestId"] == "" {
			t.Fatalf("%s %s: status=%d body=%v", test.method, test.path, status, body)
		}
	}
	config := handler.Config
	config.TrustProxyAuth = true
	config.PublicOrigin = "https://synthesis.example"
	config.AllowedEmails = []string{"reader@example.com"}
	handler.Config = config
	status, body, _ := response(t, handler, "GET", "/api/notes", nil)
	if status != 401 || body["code"] != "UNAUTHENTICATED" {
		t.Fatalf("proxy auth status=%d body=%v", status, body)
	}
}

func TestGoAssetsLoadAsBrowserModulesWithoutJSRuntime(t *testing.T) {
	handler := Handler{Assets: os.DirFS("../../web")}
	for _, test := range []struct {
		path     string
		status   int
		contains string
		excludes string
	}{
		{"/", 200, `/d3.v7.min.js`, ""},
		{"/app.bundle.js", 200, "createGraphWorkspace", `from "d3-force"`},
		{"/graph_layout.js", 200, "graphFitTransform", ""},
		{"/graph_renderer.js", 200, "globalThis.d3", ""},
		{"/graph_workspace.js", 200, "createGraphWorkspace", ""},
		{"/api_client.js", 200, "createApiClient", ""},
		{"/proposal_review.js", 200, "createProposalReview", ""},
		{"/discovery_review.js", 200, "createDiscoveryReview", ""},
		{"/ingest_controller.js", 200, "createIngestController", ""},
		{"/provider_settings.js", 200, "createProviderSettings", ""},
		{"/source_browser.js", 200, "createSourceBrowser", ""},
		{"/graph_layout_test.js", 404, "Not found", ""},
		{"/../go.mod", 404, "Not found", ""},
	} {
		req := httptest.NewRequest("GET", "http://localhost"+test.path, nil)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		body := recorder.Body.String()
		if recorder.Code != test.status || !strings.Contains(body, test.contains) || test.excludes != "" && strings.Contains(body, test.excludes) {
			t.Fatalf("%s: status=%d body prefix=%q", test.path, recorder.Code, body[:min(len(body), 100)])
		}
	}
}

type roundTripStub func(*http.Request) (*http.Response, error)

func (stub roundTripStub) RoundTrip(request *http.Request) (*http.Response, error) {
	return stub(request)
}

func TestSemanticAndHybridSearchUseTheBoundProviderIdentity(t *testing.T) {
	handler := readerFixture(t)
	handler.Config.EmbedDimensions = 64
	handler.Config.EmbedAPIBase = "http://localhost:11434/v1"
	handler.Config.EmbedModel = "embed-model"
	active := provider.ActiveProviders{
		Source:    "environment",
		Embedding: provider.EmbeddingProvider{APIBase: handler.Config.EmbedAPIBase, APIKey: "key", Model: handler.Config.EmbedModel},
	}
	handler.ResolveProviders = func() (provider.ActiveProviders, error) { return active, nil }
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handler.DB.ActivateSemanticIndex(context.Background(), identity); err != nil {
		t.Fatal(err)
	}
	vector := make([]float32, 64)
	vector[0] = 1
	if err := handler.DB.UpsertEmbedding(context.Background(), 1, vector); err != nil {
		t.Fatal(err)
	}
	handler.ProviderClient = provider.Client{HTTP: &http.Client{Transport: roundTripStub(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("embedding request: %+v", r)
		}
		payload, err := json.Marshal(map[string]any{"data": []any{map[string]any{"embedding": vector}}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})}}
	status, semantic, _ := response(t, handler, "GET", "/api/search?q=Verified&mode=semantic", nil)
	if status != 200 || semantic["results"].([]any)[0].(map[string]any)["matchType"] != "semantic" {
		t.Fatalf("semantic status=%d body=%v", status, semantic)
	}
	status, hybrid, _ := response(t, handler, "GET", "/api/search?q=Verified&mode=hybrid", nil)
	if status != 200 || hybrid["results"].([]any)[0].(map[string]any)["matchType"] != "both" {
		t.Fatalf("hybrid status=%d body=%v", status, hybrid)
	}
}

func TestVerifyAndConfirmedRebuildRoutes(t *testing.T) {
	handler := readerFixture(t)
	status, body, _ := response(t, handler, "GET", "/api/verify", nil)
	if status != 200 || body["verification"].(map[string]any)["noteCount"] != float64(1) {
		t.Fatalf("verify=%d %+v", status, body)
	}
	request := func(confirm string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8000/api/rebuild", strings.NewReader(confirm))
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		body := map[string]any{}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return recorder.Code, body
	}
	status, body = request(`{"confirm":"wrong"}`)
	if status != 400 || body["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("confirmation=%d %+v", status, body)
	}
	status, body = request(`{"confirm":"REBUILD"}`)
	if status != 200 || body["rebuild"].(map[string]any)["noteCount"] != float64(1) {
		t.Fatalf("rebuild=%d %+v", status, body)
	}
	index, err := os.ReadFile(filepath.Join(handler.Config.VaultDir, "notes", "index.md"))
	if err != nil || !strings.Contains(string(index), "[[Example]]") {
		t.Fatalf("index=%q err=%v", index, err)
	}
}

func TestSemanticRebuildRequiresExactConfirmationAndBoundedBatch(t *testing.T) {
	handler := readerFixture(t)
	handler.Config.EmbedDimensions = 64
	active := provider.ActiveProviders{Source: "environment", Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed-model"}}
	handler.ResolveProviders = func() (provider.ActiveProviders, error) { return active, nil }
	handler.ProviderClient = provider.Client{HTTP: &http.Client{Transport: roundTripStub(func(r *http.Request) (*http.Response, error) {
		vector := make([]float32, 64)
		vector[0] = 1
		payload, err := json.Marshal(map[string]any{"data": []any{map[string]any{"embedding": vector}}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})}}
	request := func(body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8000/api/semantic-index/rebuild", strings.NewReader(body))
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		data := map[string]any{}
		if err := json.Unmarshal(recorder.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return recorder.Code, data
	}
	status, body := request(`{"confirm":"REBUILD"}`)
	if status != 400 || body["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("confirmation=%d %+v", status, body)
	}
	status, body = request(`{"confirm":"REBUILD SEMANTIC INDEX","limit":101}`)
	if status != 400 || body["code"] != "INVALID_INPUT" {
		t.Fatalf("limit=%d %+v", status, body)
	}
	status, body = request(`{"confirm":"REBUILD SEMANTIC INDEX","limit":20}`)
	if status != 200 || body["semanticIndex"].(map[string]any)["complete"] != true {
		t.Fatalf("rebuild=%d %+v", status, body)
	}
}

func TestQueryRouteReturnsValidatedCitations(t *testing.T) {
	handler := readerFixture(t)
	handler.Config.EmbedDimensions = 64
	active := provider.ActiveProviders{
		Chat:      provider.ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", ConsolidateModel: "chat"},
		Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed"},
	}
	handler.ResolveProviders = func() (provider.ActiveProviders, error) { return active, nil }
	handler.ProviderClient = provider.Client{HTTP: &http.Client{Transport: roundTripStub(func(r *http.Request) (*http.Response, error) {
		content := `{"answer":"Verified finding.","citations":[1],"suggested_page":{"title":"Finding synthesis","tags":[]}}`
		payload, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})}}
	req := httptest.NewRequest("POST", "http://127.0.0.1:8000/api/query", strings.NewReader(`{"question":"What is verified?"}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	data := map[string]any{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != 200 || data["citations"].([]any)[0].(map[string]any)["title"] != "Example" {
		t.Fatalf("query status=%d body=%+v", recorder.Code, data)
	}
}

func TestReviewedQuerySavePreservesExistingPageAndRejectsInventedCitation(t *testing.T) {
	handler := readerFixture(t)
	handler.Config.EmbedDimensions = 64
	active := provider.ActiveProviders{Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed"}}
	handler.ResolveProviders = func() (provider.ActiveProviders, error) { return active, nil }
	handler.ProviderClient = provider.Client{HTTP: &http.Client{Transport: roundTripStub(func(r *http.Request) (*http.Response, error) {
		vector := make([]float32, 64)
		vector[0] = 1
		payload, err := json.Marshal(map[string]any{"data": []any{map[string]any{"embedding": vector}}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})}}
	request := func(citations string) (int, map[string]any) {
		body := `{"question":"What is verified?","answer":"A reviewed synthesis.","citations":` + citations + `,"suggestedPage":{"title":"Reviewed synthesis","tags":[]}}`
		req := httptest.NewRequest("POST", "http://127.0.0.1:8000/api/query/save", strings.NewReader(body))
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		data := map[string]any{}
		if err := json.Unmarshal(recorder.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return recorder.Code, data
	}
	status, data := request("[99]")
	if status != 400 || data["code"] != "INVALID_INPUT" {
		t.Fatalf("invented citation status=%d body=%v", status, data)
	}
	status, data = request("[1]")
	if status != 201 || data["saved"].(map[string]any)["title"] != "Reviewed synthesis" {
		t.Fatalf("save status=%d body=%v", status, data)
	}
	status, data = request("[1]")
	if status != 409 || data["code"] != "PAGE_EXISTS" || data["existingNoteId"] == nil {
		t.Fatalf("duplicate status=%d body=%v", status, data)
	}
}
