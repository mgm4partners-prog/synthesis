package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
)

func (h Handler) ingestPlaylist(w http.ResponseWriter, r *http.Request, requestID string) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var input string
	if err := json.Unmarshal(body["url"], &input); err != nil || strings.TrimSpace(input) == "" || len(utf16.Encode([]rune(input))) > 2048 {
		return failure(400, "INVALID_INPUT", "'url' is invalid")
	}
	playlistURL, err := ingest.NormaliseYouTubePlaylistInput(input)
	if err != nil {
		return failure(400, "INVALID_YOUTUBE_INPUT", err.Error())
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	send := func(stage string, fields map[string]any) { sendIngestStage(w, stage, fields) }
	send("ingesting", map[string]any{"title": "Processing source..."})
	urls, err := h.loadPlaylist(r.Context(), playlistURL)
	if err != nil {
		log.Printf("[%s] Playlist retrieval failed", requestID)
		send("error", map[string]any{"error": "Ingest failed", "code": "INGEST_FAILED", "requestId": requestID})
		return nil
	}
	send("ingested", map[string]any{"title": strconv.Itoa(len(urls)) + " videos found"})
	notes := []app.SavedSynthesis{}
	successes, failures := 0, 0
	for index, videoURL := range urls {
		if r.Context().Err() != nil {
			return nil
		}
		send("distilling", map[string]any{"title": "Video " + strconv.Itoa(index+1) + "/" + strconv.Itoa(len(urls))})
		source, err := h.loadYouTube(r.Context(), videoURL)
		if err == nil {
			active, resolveErr := h.activeProviders()
			if resolveErr == nil {
				result, stageErr := app.StageSource(r.Context(), h.DB, h.Config.VaultDir, source, active, h.ProviderClient, send)
				if stageErr == nil {
					if result.Kind == "already-applied" {
						notes = append(notes, result.Notes...)
					} else if result.Proposal != nil {
						counts := map[string]any{"proposal": result.Proposal, "new": 0, "merge": 0, "contradict": 0}
						for _, change := range result.Proposal.Changes {
							counts[change.Action] = counts[change.Action].(int) + 1
						}
						send("proposal", counts)
					}
					successes++
					continue
				}
				err = stageErr
			} else {
				err = resolveErr
			}
		}
		if r.Context().Err() != nil {
			return nil
		}
		failures++
		log.Printf("[%s] Playlist video %d failed", requestID, index+1)
	}
	if successes == 0 {
		send("error", map[string]any{"error": "Every playlist video failed to ingest", "code": "PLAYLIST_INGEST_FAILED", "requestId": requestID})
		return nil
	}
	if failures > 0 {
		send("warning", map[string]any{"error": strconv.Itoa(failures) + " of " + strconv.Itoa(len(urls)) + " playlist videos failed", "requestId": requestID})
	}
	send("done", map[string]any{"notes": notes})
	return nil
}
