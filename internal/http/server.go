package server

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type Handler struct {
	DB               *catalogue.DB
	Config           app.Config
	Assets           fs.FS
	ResolveProviders func() (provider.ActiveProviders, error)
	ProviderClient   provider.Client
	LoadYouTube      YouTubeLoader
	LoadPlaylist     PlaylistLoader
	Usage            *provider.UsageStore
	Secrets          provider.SecretWriter
	OnVaultSwitch    func()
}

func (h Handler) environmentProviders() provider.EnvironmentProviders {
	return provider.EnvironmentProviders{
		Chat: provider.ChatProvider{
			APIBase: h.Config.ChatAPIBase, APIKey: h.Config.ChatAPIKey,
			ExtractModel: h.Config.ExtractModel, ConsolidateModel: h.Config.ConsolidateModel,
			IntegrateModel: h.Config.IntegrateModel, RewriteModel: h.Config.RewriteModel,
		},
		Embedding:  provider.EmbeddingProvider{APIBase: h.Config.EmbedAPIBase, APIKey: h.Config.EmbedAPIKey, Model: h.Config.EmbedModel},
		Dimensions: h.Config.EmbedDimensions,
	}
}

func (h Handler) secretReader() interface {
	Get(provider.SecretKind) (string, error)
} {
	if h.Secrets != nil {
		return h.Secrets
	}
	return provider.NewSecretStore()
}

func (h Handler) secretWriter() provider.SecretWriter {
	if h.Secrets != nil {
		return h.Secrets
	}
	return provider.NewSecretStore()
}

func (h Handler) activeProviders() (provider.ActiveProviders, error) {
	if h.ResolveProviders != nil {
		return h.ResolveProviders()
	}
	return provider.ResolveActive(filepath.Join(h.Config.AppDataDir, "provider-profile.json"), h.environmentProviders(), h.secretReader())
}

type apiError struct {
	status  int
	code    string
	message string
	extra   map[string]any
}

func (e apiError) Error() string { return e.message }

func failure(status int, code, message string) error {
	return apiError{status: status, code: code, message: message}
}

var (
	notePath          = regexp.MustCompile(`^/api/notes/(\d+)$`)
	sourcePath        = regexp.MustCompile(`^/api/sources/(\d+)$`)
	sourceContentPath = regexp.MustCompile(`^/api/sources/(\d+)/content$`)
	vaultJobGate      sync.Mutex
)

func newRequestID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "unknown"
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex.EncodeToString(value[:4]), hex.EncodeToString(value[4:6]), hex.EncodeToString(value[6:8]), hex.EncodeToString(value[8:10]), hex.EncodeToString(value[10:]))
}

func setResponseHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeAPIError(w http.ResponseWriter, id string, err error) {
	var api apiError
	if !errors.As(err, &api) {
		log.Printf("[%s] Request failed", id)
		api = apiError{status: 500, code: "INTERNAL_ERROR", message: "Request failed"}
	}
	body := map[string]any{"error": api.message, "code": api.code, "requestId": id}
	for key, value := range api.extra {
		body[key] = value
	}
	writeJSON(w, api.status, body)
}

func (h Handler) authenticate(r *http.Request) error {
	if !h.Config.TrustProxyAuth {
		return nil
	}
	if h.Config.PublicOrigin == "" || len(h.Config.AllowedEmails) == 0 {
		return failure(503, "AUTH_MISCONFIGURED", "Authentication is unavailable")
	}
	identity := strings.ToLower(strings.TrimSpace(r.Header.Get("Cf-Access-Authenticated-User-Email")))
	if identity == "" {
		return failure(401, "UNAUTHENTICATED", "Authentication required")
	}
	for _, allowed := range h.Config.AllowedEmails {
		if identity == allowed {
			return nil
		}
	}
	return failure(403, "FORBIDDEN", "Access denied")
}

func (h Handler) validateMutation(r *http.Request) error {
	expected := h.Config.PublicOrigin
	if expected == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		expected = scheme + "://" + r.Host
	}
	if r.Header.Get("Origin") != expected || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return failure(403, "INVALID_ORIGIN", "Request origin rejected")
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	want := "application/json"
	if r.URL.Path == "/api/ingest/file" {
		want = "multipart/form-data"
	}
	if contentType != want {
		return failure(415, "INVALID_CONTENT_TYPE", "Content-Type must be "+want)
	}
	return nil
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setResponseHeaders(w)
	id := newRequestID()
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		h.serveStatic(w, r)
		return
	}
	if err := h.authenticate(r); err != nil {
		writeAPIError(w, id, err)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if err := h.validateMutation(r); err != nil {
			writeAPIError(w, id, err)
			return
		}
	}
	if err := h.route(w, r, id); err != nil {
		writeAPIError(w, id, err)
	}
}

func positivePathID(match []string) (int64, error) {
	id, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || id < 1 {
		return 0, failure(400, "INVALID_INPUT", "Invalid ID")
	}
	return id, nil
}

func (h Handler) route(w http.ResponseWriter, r *http.Request, requestID string) error {
	if r.Method == http.MethodPost && r.URL.Path == "/api/ingest" {
		return h.ingestSource(w, r, requestID)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/ingest/file" {
		return h.ingestFile(w, r, requestID)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/ingest/queue" {
		return h.ingestQueue(w, r, requestID)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/ingest/batch" {
		return h.ingestTrustedBatch(w, r, requestID)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/ingest/playlist" {
		return h.ingestPlaylist(w, r, requestID)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/ingest/undo" {
		return h.undoIngest(w, r)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/provider/diagnose" {
		return h.diagnoseProvider(w, r)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/provider" {
		return h.configureProvider(w, r, requestID)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/rebuild" {
		return h.rebuild(w, r)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/semantic-index/rebuild" {
		return h.rebuildSemanticIndex(w, r)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/query" {
		return h.query(w, r)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/query/save" {
		return h.saveQuery(w, r)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/lint/analyze" {
		hasContext, err := app.HasReadableWikiLintContext(r.Context(), h.DB)
		if err != nil {
			return err
		}
		if !hasContext {
			return failure(422, "NO_WIKI_CONTEXT", app.ErrNoReadableWikiContext.Error())
		}
		active, err := h.activeProviders()
		if err != nil {
			return failure(503, "PROVIDER_UNAVAILABLE", "AI provider is unavailable")
		}
		analysis, err := app.AnalyseWikiHealth(r.Context(), h.DB, h.Config.VaultDir, active, h.ProviderClient, 2000)
		if errors.Is(err, app.ErrNoReadableWikiContext) {
			return failure(422, "NO_WIKI_CONTEXT", err.Error())
		}
		if err != nil {
			var service provider.ServiceError
			if errors.As(err, &service) {
				return failure(502, "LLM_SERVICE_ERROR", service.Error())
			}
			return err
		}
		writeJSON(w, 200, analysis)
		return nil
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/vault/switch" {
		if err := h.requireIngester(r); err != nil {
			return err
		}
		if h.OnVaultSwitch == nil {
			return failure(409, "VAULT_SWITCH_UNAVAILABLE", "This vault is fixed by the application configuration")
		}
		body, err := readJSONObject(r)
		if err != nil {
			return err
		}
		if len(body) != 0 {
			return failure(400, "INVALID_INPUT", "Vault switch request must be empty")
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		writeJSON(w, 202, map[string]any{"status": "switching"})
		time.AfterFunc(100*time.Millisecond, h.OnVaultSwitch)
		return nil
	}
	if r.Method == http.MethodPut && r.URL.Path == "/api/schema" {
		if err := h.requireIngester(r); err != nil {
			return err
		}
		body, err := readJSONObject(r)
		if err != nil {
			return err
		}
		var value string
		if json.Unmarshal(body["schema"], &value) != nil {
			return failure(400, "INVALID_SCHEMA", "Wiki schema is invalid")
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		saved, err := app.SaveWikiSchema(h.Config.VaultDir, value)
		if err != nil {
			if strings.HasPrefix(err.Error(), "Wiki schema") {
				return failure(400, "INVALID_SCHEMA", "Wiki schema is invalid")
			}
			return err
		}
		writeJSON(w, 200, map[string]any{"schema": saved})
		return nil
	}
	if handled, err := h.proposalRoute(w, r, requestID); handled {
		return err
	}
	if handled, err := h.discoveryRoute(w, r); handled {
		return err
	}
	if r.Method != http.MethodGet {
		return failure(404, "NOT_FOUND", "Not found")
	}
	ctx := r.Context()
	switch r.URL.Path {
	case "/api/config":
		_, youtubeError := exec.LookPath(h.Config.YtDlpPath)
		writeJSON(w, 200, map[string]any{"labelZoomThreshold": 1.5, "semanticNeighbors": 3, "maxSemanticNeighbors": 8, "vaultSwitchEnabled": h.OnVaultSwitch != nil, "youtubeAvailable": youtubeError == nil})
		return nil
	case "/api/status":
		writeJSON(w, 200, map[string]any{"status": "ok", "version": app.Version})
		return nil
	case "/api/lint":
		report, err := app.LintWiki(ctx, h.DB, time.Now())
		if err != nil {
			return err
		}
		writeJSON(w, 200, report)
		return nil
	case "/api/notes":
		notes, err := h.DB.ListNotes(ctx)
		if err != nil {
			return err
		}
		result := make([]any, 0, len(notes))
		for _, note := range notes {
			result = append(result, map[string]any{"id": note.ID, "title": note.Title, "source_url": note.SourceURL})
		}
		writeJSON(w, 200, map[string]any{"notes": result})
		return nil
	case "/api/sources":
		return h.sourceList(w, r)
	case "/api/search":
		return h.search(w, r)
	case "/api/graph":
		graph, err := h.loadGraph(ctx)
		if err != nil {
			return err
		}
		writeJSON(w, 200, graph)
		return nil
	case "/api/semantic-index":
		status, err := h.DB.SemanticStatus(ctx, nil)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"semanticIndex": map[string]any{"compatible": status.Compatible, "embedded": status.Embedded, "total": status.Total, "remaining": status.Remaining, "complete": status.Complete}})
		return nil
	case "/api/provider":
		return h.providerStatus(w)
	case "/api/provider/usage":
		return h.providerUsage(w)
	case "/api/provider/readiness":
		return h.providerReadiness(w, r)
	case "/api/schema":
		content, err := os.ReadFile(filepath.Join(h.Config.VaultDir, "schema.md"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"schema": string(content)})
		return nil
	case "/api/export":
		return h.export(w)
	case "/api/verify":
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		verification, err := vault.Verify(h.Config.VaultDir)
		if err != nil {
			return failure(422, "VAULT_PREFLIGHT_FAILED", err.Error())
		}
		writeJSON(w, 200, map[string]any{"verification": verification})
		return nil
	}
	if match := notePath.FindStringSubmatch(r.URL.Path); match != nil {
		id, err := positivePathID(match)
		if err != nil {
			return failure(400, "INVALID_INPUT", "Invalid note ID")
		}
		return h.noteDetail(w, r, id)
	}
	if match := sourceContentPath.FindStringSubmatch(r.URL.Path); match != nil {
		id, err := positivePathID(match)
		if err != nil {
			return failure(400, "INVALID_INPUT", "Invalid source ID")
		}
		return h.sourceContent(w, r, id)
	}
	if match := sourcePath.FindStringSubmatch(r.URL.Path); match != nil {
		id, err := positivePathID(match)
		if err != nil {
			return failure(400, "INVALID_INPUT", "Invalid source ID")
		}
		return h.sourceDetail(w, r, id)
	}
	return failure(404, "NOT_FOUND", "Not found")
}

func (h Handler) sourceList(w http.ResponseWriter, r *http.Request) error {
	sources, err := h.DB.ListSources(r.Context())
	if err != nil {
		return err
	}
	result := make([]any, 0, len(sources))
	for _, source := range sources {
		notes, err := h.DB.NotesForSource(r.Context(), source.ID)
		if err != nil {
			return err
		}
		result = append(result, map[string]any{"id": source.ID, "title": source.Title, "sourceUrl": source.SourceURL, "sourceType": source.SourceType, "summary": source.Summary, "createdAt": source.CreatedAt, "pageCount": len(notes)})
	}
	writeJSON(w, 200, map[string]any{"sources": result})
	return nil
}

func (h Handler) sourceDetail(w http.ResponseWriter, r *http.Request, id int64) error {
	source, err := h.DB.GetSource(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return failure(404, "NOT_FOUND", "Not found")
	}
	if err != nil {
		return err
	}
	notes, err := h.DB.NotesForSource(r.Context(), id)
	if err != nil {
		return err
	}
	pages := make([]any, 0, len(notes))
	for _, note := range notes {
		item := map[string]any{"id": note.ID, "title": note.Title, "action": note.Action}
		if content, err := os.ReadFile(note.FilePath); err == nil {
			if sourcePages := wiki.SourcePages(string(content), source.ContentHash); sourcePages != nil {
				item["sourcePages"] = sourcePages
				item["sourcePageRange"] = wiki.FormatPageRanges(sourcePages)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		pages = append(pages, item)
	}
	writeJSON(w, 200, map[string]any{"id": source.ID, "title": source.Title, "sourceUrl": source.SourceURL, "sourceType": source.SourceType, "summary": source.Summary, "createdAt": source.CreatedAt, "pages": pages})
	return nil
}

func (h Handler) sourceContent(w http.ResponseWriter, r *http.Request, id int64) error {
	source, err := h.DB.GetSource(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return failure(404, "NOT_FOUND", "Not found")
	}
	if err != nil {
		return err
	}
	archived, err := vault.LoadArchivedSource(h.Config.VaultDir, source.ContentHash)
	if err != nil {
		return failure(422, "SOURCE_ARCHIVE_INVALID", "The archived source failed its integrity check")
	}
	pageValue := r.URL.Query().Get("page")
	_, pageSelected := r.URL.Query()["page"]
	text := archived.Transcript
	result := map[string]any{"id": id, "sourceType": archived.SourceType, "extractedTextVerified": archived.ExtractedTextVerified}
	if archived.SourceType == "pdf" {
		page := 1
		if pageSelected {
			page, err = strconv.Atoi(pageValue)
			if err != nil {
				return failure(400, "INVALID_INPUT", "Invalid PDF page")
			}
		}
		if page < 1 || page > archived.PageCount {
			return failure(400, "INVALID_INPUT", "Invalid PDF page")
		}
		if len(archived.PageSpans) > 0 {
			span := archived.PageSpans[page-1]
			text = text[span.Start:span.End]
		} else {
			text, err = ingest.PDFPageFromOriginal(r.Context(), archived.OriginalFile.Bytes, page)
			if err != nil {
				return failure(422, "SOURCE_ARCHIVE_INVALID", "The archived PDF page could not be extracted from its original")
			}
		}
		text = strings.TrimSpace(text)
		result["page"] = page
		result["pageCount"] = archived.PageCount
		result["pageLabel"] = fmt.Sprintf("Page %d of %d", page, archived.PageCount)
	} else if pageSelected {
		return failure(400, "INVALID_INPUT", "Page selection is available only for PDF sources")
	}
	if len(utf16.Encode([]rune(text))) > 100_000 {
		encoded := utf16.Encode([]rune(text))[:100_000]
		text = string(utf16.Decode(encoded))
		result["truncated"] = true
	} else {
		result["truncated"] = false
	}
	result["text"] = text
	writeJSON(w, 200, result)
	return nil
}

func (h Handler) noteDetail(w http.ResponseWriter, r *http.Request, id int64) error {
	note, err := h.DB.GetNote(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return failure(404, "NOT_FOUND", "Not found")
	}
	if err != nil {
		return err
	}
	content, err := os.ReadFile(note.FilePath)
	if err != nil {
		return err
	}
	page, err := wiki.ParsePage(string(content))
	if err != nil {
		return err
	}
	provenance, err := h.DB.SourcesForNote(r.Context(), id)
	if err != nil {
		return err
	}
	sources := make([]any, 0, len(provenance))
	idsByHash := map[string]int64{}
	for _, source := range provenance {
		idsByHash[source.ContentHash] = source.ID
		item := map[string]any{"id": source.ID, "title": source.Title, "sourceUrl": source.SourceURL, "sourceType": source.SourceType, "summary": source.Summary, "action": source.Action}
		if pages := wiki.SourcePages(string(content), source.ContentHash); pages != nil {
			item["sourcePages"] = pages
			item["sourcePageRange"] = wiki.FormatPageRanges(pages)
		}
		sources = append(sources, item)
	}
	citations, err := wiki.FindClaimCitations(string(content))
	if err != nil {
		return err
	}
	claims := make([]any, 0, len(citations))
	for _, claim := range citations {
		ids := make([]int64, 0, len(claim.SourceHashes))
		for _, hash := range claim.SourceHashes {
			sourceID, found := idsByHash[hash]
			if !found {
				return errors.New("wiki claim has uncatalogued source provenance")
			}
			ids = append(ids, sourceID)
		}
		claims = append(claims, map[string]any{"text": claim.Text, "sourceIds": ids})
	}
	html, err := wiki.RenderHTML(page.Body)
	if err != nil {
		return err
	}
	graph, err := h.loadGraph(r.Context())
	if err != nil {
		return err
	}
	related := graph.Related(id)
	explicitLinks, semanticLinks := 0, 0
	for _, item := range related {
		switch item.Kind {
		case "explicit":
			explicitLinks++
		case "semantic":
			semanticLinks++
		}
	}
	summary := map[string]int{
		"claimCount": len(claims), "sourceCount": len(sources),
		"explicitLinkCount": explicitLinks, "semanticLinkCount": semanticLinks,
	}
	writeJSON(w, 200, map[string]any{"id": note.ID, "title": note.Title, "source_url": note.SourceURL, "source_type": note.SourceType, "content": string(content), "body": page.Body, "bodyHtml": html, "sources": sources, "claims": claims, "related": related, "evidenceSummary": summary})
	return nil
}

func (h Handler) export(w http.ResponseWriter) error {
	snapshot, err := vault.Export(h.Config.VaultDir)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", "attachment; filename=\"synthesis-vault-"+time.Now().UTC().Format("2006-01-02")+".tar\"")
	w.Header().Set("X-Synthesis-File-Count", strconv.Itoa(snapshot.FileCount))
	w.WriteHeader(200)
	_, err = io.Copy(w, snapshot.File)
	return err
}
