package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

type YouTubeLoader func(context.Context, string) (ingest.Source, error)
type PlaylistLoader func(context.Context, string) ([]string, error)

func (h Handler) loadYouTube(ctx context.Context, videoURL string) (ingest.Source, error) {
	if h.LoadYouTube != nil {
		return h.LoadYouTube(ctx, videoURL)
	}
	return ingest.IngestYouTube(ctx, h.Config.YtDlpPath, h.Config.SubtitlesLang, videoURL)
}

func (h Handler) loadPlaylist(ctx context.Context, playlistURL string) ([]string, error) {
	if h.LoadPlaylist != nil {
		return h.LoadPlaylist(ctx, playlistURL)
	}
	return ingest.PlaylistVideos(ctx, h.Config.YtDlpPath, playlistURL, 10)
}

func (h Handler) ingestSource(w http.ResponseWriter, r *http.Request, requestID string) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	_, hasText := body["text"]
	_, hasURL := body["url"]
	if hasText == hasURL {
		return failure(400, "INVALID_INPUT", "Provide either 'url' or 'text'")
	}
	var value string
	field := "text"
	if hasURL {
		field = "url"
	}
	if err := json.Unmarshal(body[field], &value); err != nil || strings.TrimSpace(value) == "" {
		return failure(400, "INVALID_INPUT", "'"+field+"' must be a non-empty string")
	}
	value = strings.TrimSpace(value)
	if len(utf16.Encode([]rune(value))) > 250_000 {
		return failure(413, "INPUT_TOO_LARGE", "Pasted text is too long")
	}
	if hasURL {
		value, err = ingest.NormaliseYouTubeVideoInput(value)
		if err != nil {
			return failure(400, "INVALID_YOUTUBE_INPUT", err.Error())
		}
	}
	title := "Pasted text"
	if raw, found := body["title"]; found {
		if err := json.Unmarshal(raw, &title); err != nil || strings.TrimSpace(title) == "" || len(utf16.Encode([]rune(title))) > 200 {
			return failure(400, "INVALID_INPUT", "'title' is invalid")
		}
		title = strings.TrimSpace(title)
	}
	return h.serveStagedIngest(w, r, requestID, func() (ingest.Source, error) {
		if hasURL {
			return h.loadYouTube(r.Context(), value)
		}
		return ingest.Source{Title: title, Transcript: value, SourceType: "text"}, nil
	})
}

func (h Handler) serveStagedIngest(w http.ResponseWriter, r *http.Request, requestID string, load func() (ingest.Source, error)) error {
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	send := func(stage string, fields map[string]any) { sendIngestStage(w, stage, fields) }
	send("ingesting", map[string]any{"title": "Processing source..."})
	source, err := load()
	if err != nil {
		var fileError *ingest.FileError
		var api apiError
		if errors.As(err, &fileError) {
			send("error", map[string]any{"error": fileError.Message, "code": fileError.Code, "requestId": requestID})
		} else if errors.As(err, &api) {
			send("error", map[string]any{"error": api.message, "code": api.code, "requestId": requestID})
		} else {
			log.Printf("[%s] Source acquisition failed", requestID)
			send("error", map[string]any{"error": "Ingest failed", "code": "INGEST_FAILED", "requestId": requestID})
		}
		return nil
	}
	fields := map[string]any{"title": source.Title}
	if source.SourceType != "text" && source.SourceType != "youtube" {
		fields["sourceType"] = source.SourceType
	}
	if source.PageCount > 0 {
		fields["pageCount"] = source.PageCount
	}
	send("ingested", fields)
	send("extracting", map[string]any{})
	active, err := h.activeProviders()
	if err != nil {
		send("error", map[string]any{"error": "AI provider is unavailable", "code": "INGEST_FAILED", "requestId": requestID})
		return nil
	}
	result, err := app.StageSource(r.Context(), h.DB, h.Config.VaultDir, source, active, h.ProviderClient, send)
	if err != nil {
		var service provider.ServiceError
		if errors.As(err, &service) {
			send("error", map[string]any{"error": service.Error(), "code": "LLM_SERVICE_ERROR", "requestId": requestID})
		} else {
			log.Printf("[%s] Ingest failed", requestID)
			send("error", map[string]any{"error": "Ingest failed", "code": "INGEST_FAILED", "requestId": requestID})
		}
		return nil
	}
	if result.Kind == "proposal" && result.Proposal != nil {
		counts := map[string]any{"proposal": result.Proposal, "new": 0, "merge": 0, "contradict": 0}
		for _, change := range result.Proposal.Changes {
			counts[change.Action] = counts[change.Action].(int) + 1
		}
		send("proposal", counts)
		send("done", map[string]any{"notes": []any{}})
	} else {
		send("done", map[string]any{"notes": result.Notes})
	}
	return nil
}
