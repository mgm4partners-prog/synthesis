package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

func queueError(err error) string {
	var service provider.ServiceError
	if errors.As(err, &service) {
		return service.Error()
	}
	var api apiError
	if errors.As(err, &api) {
		return api.message
	}
	if mapped := proposalError(err); errors.As(mapped, &api) {
		return api.message
	}
	return "Could not prepare this source"
}

func (h Handler) ingestQueue(w http.ResponseWriter, r *http.Request, requestID string) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	content, err := json.Marshal(body)
	if err != nil {
		return err
	}
	urls, err := ingest.ValidateManualQueueJSON(content, 20)
	if err != nil {
		return failure(400, "INVALID_SOURCE_QUEUE", err.Error())
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	send := func(stage string, data map[string]any) { sendIngestStage(w, stage, data) }
	send("ingesting", map[string]any{"title": "Processing source..."})
	active, err := h.activeProviders()
	if err != nil {
		send("error", map[string]any{"error": "Ingest failed", "code": "INGEST_FAILED", "requestId": requestID})
		return nil
	}
	queueID := newRequestID()
	total := len(urls)
	send("queue_started", map[string]any{"queueId": queueID, "total": total, "reviewMode": "manual", "providerMode": provider.Mode(active)})
	notes := []app.SavedSynthesis{}
	staged, existing, applied, rejected, failed := 0, 0, 0, 0, 0
	for index, videoURL := range urls {
		if err := r.Context().Err(); err != nil {
			return nil
		}
		item := map[string]any{"queueId": queueID, "current": index + 1, "total": total}
		fields := func(extra map[string]any) map[string]any {
			merged := map[string]any{}
			for key, value := range item {
				merged[key] = value
			}
			for key, value := range extra {
				merged[key] = value
			}
			return merged
		}
		send("queue_source", fields(map[string]any{"url": videoURL}))
		source, err := h.loadYouTube(r.Context(), videoURL)
		if err == nil {
			send("ingested", fields(map[string]any{"title": source.Title}))
			result, stageErr := app.StageSource(r.Context(), h.DB, h.Config.VaultDir, source, active, h.ProviderClient, func(stage string, data map[string]any) {
				send(stage, fields(data))
			})
			if stageErr == nil {
				if result.Kind == "already-applied" {
					applied++
					notes = append(notes, result.Notes...)
					send("queue_skipped", fields(map[string]any{"title": source.Title, "reason": "already-applied"}))
					continue
				}
				if result.Proposal != nil && result.Proposal.Status == "rejected" {
					rejected++
					send("queue_skipped", fields(map[string]any{"title": source.Title, "proposalId": result.Proposal.ID, "reason": "rejected"}))
					continue
				}
				if result.Proposal != nil {
					if result.Created {
						staged++
					} else {
						existing++
					}
					counts := fields(map[string]any{"title": source.Title, "proposalId": result.Proposal.ID, "existing": !result.Created, "new": 0, "merge": 0, "contradict": 0})
					for _, change := range result.Proposal.Changes {
						counts[change.Action] = counts[change.Action].(int) + 1
					}
					send("queue_proposal", counts)
					continue
				}
			}
			err = stageErr
		}
		if r.Context().Err() != nil {
			return nil
		}
		failed++
		log.Printf("[%s] Queued source %d failed", requestID, index+1)
		send("queue_failed", fields(map[string]any{"error": queueError(err), "requestId": requestID}))
	}
	send("queue_complete", map[string]any{"queueId": queueID, "total": total, "staged": staged, "existing": existing, "applied": applied, "rejected": rejected, "failed": failed})
	send("done", map[string]any{"notes": notes})
	return nil
}
