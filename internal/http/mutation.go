package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const maxJSONBodyBytes = 1024 * 1024

func readJSONObject(r *http.Request) (map[string]json.RawMessage, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, failure(400, "INVALID_JSON", "JSON body required")
	}
	if r.ContentLength > maxJSONBodyBytes {
		return nil, failure(413, "INPUT_TOO_LARGE", "Request body is too large")
	}
	content, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return nil, failure(400, "INVALID_JSON", "Invalid JSON body")
	}
	if len(content) > maxJSONBodyBytes {
		return nil, failure(413, "INPUT_TOO_LARGE", "Request body is too large")
	}
	if !utf8.Valid(content) {
		return nil, failure(400, "INVALID_JSON", "Invalid JSON body")
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(content, &body); err != nil || body == nil {
		return nil, failure(400, "INVALID_JSON", "Invalid JSON body")
	}
	return body, nil
}

func (h Handler) requireIngester(r *http.Request) error {
	if !h.Config.TrustProxyAuth {
		return nil
	}
	identity := strings.ToLower(strings.TrimSpace(r.Header.Get("Cf-Access-Authenticated-User-Email")))
	for _, ingester := range h.Config.IngesterEmails {
		if identity == ingester {
			return nil
		}
	}
	return failure(403, "FORBIDDEN", "Ingest permission required")
}

func (h Handler) rebuild(w http.ResponseWriter, r *http.Request) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var confirmation string
	if err := json.Unmarshal(body["confirm"], &confirmation); err != nil || confirmation != "REBUILD" {
		return failure(400, "CONFIRMATION_REQUIRED", "Set 'confirm' to 'REBUILD' to rebuild the local catalogue")
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	result, err := app.RebuildCatalogue(r.Context(), h.DB, h.Config.VaultDir)
	if err != nil {
		if strings.HasPrefix(err.Error(), "Vault preflight failed:") {
			return failure(422, "VAULT_PREFLIGHT_FAILED", err.Error())
		}
		return err
	}
	writeJSON(w, 200, map[string]any{"rebuild": result})
	return nil
}

func (h Handler) rebuildSemanticIndex(w http.ResponseWriter, r *http.Request) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var confirmation string
	if err := json.Unmarshal(body["confirm"], &confirmation); err != nil || confirmation != "REBUILD SEMANTIC INDEX" {
		return failure(400, "CONFIRMATION_REQUIRED", "Set 'confirm' to 'REBUILD SEMANTIC INDEX' to rebuild semantic search and suggestions")
	}
	limit := 20
	if raw, found := body["limit"]; found {
		if err := json.Unmarshal(raw, &limit); err != nil || limit < 1 || limit > 100 {
			return failure(400, "INVALID_INPUT", "Semantic rebuild limit must be between 1 and 100")
		}
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	active, err := h.activeProviders()
	if err != nil {
		return failure(503, "PROVIDER_UNAVAILABLE", "AI provider is unavailable")
	}
	result, err := app.RebuildSemanticIndex(r.Context(), h.DB, active, h.ProviderClient, h.Config.EmbedDimensions, limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"semanticIndex": result})
	return nil
}

func (h Handler) query(w http.ResponseWriter, r *http.Request) error {
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var question string
	if err := json.Unmarshal(body["question"], &question); err != nil || strings.TrimSpace(question) == "" {
		return failure(400, "INVALID_INPUT", "'question' must be a non-empty string")
	}
	question = strings.TrimSpace(question)
	if len(utf16.Encode([]rune(question))) > 500 {
		return failure(413, "INPUT_TOO_LARGE", "'question' is too long")
	}
	active, err := h.activeProviders()
	if err != nil {
		return failure(500, "QUERY_FAILED", "Wiki query failed")
	}
	answer, contextPages, err := app.AnswerWiki(r.Context(), h.DB, h.Config.VaultDir, active, h.ProviderClient, question, h.Config.EmbedDimensions)
	if err != nil {
		if errors.Is(err, app.ErrNoWikiContext) {
			return failure(422, "NO_WIKI_CONTEXT", "No relevant wiki pages were found")
		}
		var service provider.ServiceError
		if errors.As(err, &service) {
			return failure(502, "LLM_SERVICE_ERROR", service.Error())
		}
		return failure(500, "QUERY_FAILED", "Wiki query failed")
	}
	titles := map[int64]string{}
	for _, page := range contextPages {
		titles[page.ID] = page.Title
	}
	citations := make([]any, 0, len(answer.Citations))
	for _, id := range answer.Citations {
		citations = append(citations, map[string]any{"id": id, "title": titles[id]})
	}
	writeJSON(w, 200, map[string]any{"answer": answer.Answer, "citations": citations, "suggestedPage": answer.SuggestedPage})
	return nil
}

func (h Handler) saveQuery(w http.ResponseWriter, r *http.Request) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var question string
	if err := json.Unmarshal(body["question"], &question); err != nil || strings.TrimSpace(question) == "" {
		return failure(400, "INVALID_INPUT", "'question' must be a non-empty string")
	}
	question = strings.TrimSpace(question)
	if len(utf16.Encode([]rune(question))) > 500 {
		return failure(413, "INPUT_TOO_LARGE", "'question' is too long")
	}
	if len(body["citations"]) == 0 || body["citations"][0] != '[' {
		return failure(400, "INVALID_INPUT", "'citations' must be an array")
	}
	var citations []int64
	if err := json.Unmarshal(body["citations"], &citations); err != nil {
		return failure(400, "INVALID_INPUT", "Citation IDs must be positive integers")
	}
	for _, id := range citations {
		if id < 1 || id > 9_007_199_254_740_991 {
			return failure(400, "INVALID_INPUT", "Citation IDs must be positive integers")
		}
	}
	var answerText string
	if err := json.Unmarshal(body["answer"], &answerText); err != nil {
		return failure(400, "INVALID_INPUT", "The reviewed wiki answer is invalid")
	}
	var suggestion struct {
		Title string   `json:"title"`
		Tags  []string `json:"tags"`
	}
	if err := json.Unmarshal(body["suggestedPage"], &suggestion); err != nil {
		return failure(400, "INVALID_INPUT", "The reviewed wiki answer is invalid")
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	contextPages, err := app.LoadQueryPages(r.Context(), h.DB, citations)
	if err != nil {
		if strings.HasPrefix(err.Error(), "Cited wiki page") || strings.HasPrefix(err.Error(), "Wiki query context") {
			return failure(400, "INVALID_INPUT", err.Error())
		}
		return err
	}
	var draft wiki.AnswerDraft
	draft.Answer, draft.Citations, draft.SuggestedPage.Title, draft.SuggestedPage.Tags = answerText, citations, suggestion.Title, suggestion.Tags
	validated, err := wiki.ValidateAnswer(draft, contextPages)
	if err != nil {
		return failure(400, "INVALID_INPUT", "The reviewed wiki answer is invalid")
	}
	active, err := h.activeProviders()
	if err != nil {
		return failure(500, "QUERY_SAVE_FAILED", "Wiki answer could not be saved")
	}
	saved, err := app.SaveQuery(r.Context(), h.DB, h.Config.VaultDir, validated.SuggestedPage, validated.Citations, active, h.ProviderClient, question, h.Config.EmbedDimensions)
	if err != nil {
		var exists catalogue.ExistingTitleError
		if errors.As(err, &exists) {
			return apiError{status: 409, code: "PAGE_EXISTS", message: exists.Error(), extra: map[string]any{"existingNoteId": exists.ID}}
		}
		return failure(500, "QUERY_SAVE_FAILED", "Wiki answer could not be saved")
	}
	writeJSON(w, 201, map[string]any{"saved": saved})
	return nil
}
