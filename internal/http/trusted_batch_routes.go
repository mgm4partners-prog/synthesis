package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func trustedBatchInput(body map[string]json.RawMessage) ([]string, error) {
	var reviewMode string
	if json.Unmarshal(body["reviewMode"], &reviewMode) != nil || reviewMode != "automatic" {
		return nil, failure(400, "INVALID_TRUSTED_BATCH", "Trusted batch reviewMode must be 'automatic'")
	}
	var input []json.RawMessage
	if json.Unmarshal(body["urls"], &input) != nil || len(input) < 1 || len(input) > 100 {
		return nil, failure(400, "INVALID_TRUSTED_BATCH", "Trusted batch must contain 1-100 video URLs")
	}
	urls := make([]string, len(input))
	seen := map[string]bool{}
	for i, raw := range input {
		var value string
		if json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) == "" || len(utf16.Encode([]rune(value))) > 2048 {
			return nil, failure(400, "INVALID_TRUSTED_BATCH", fmt.Sprintf("Trusted batch urls[%d] must be a valid YouTube video URL or ID", i))
		}
		normalised, err := ingest.NormaliseYouTubeVideoInput(strings.TrimSpace(value))
		if err != nil {
			return nil, failure(400, "INVALID_TRUSTED_BATCH", fmt.Sprintf("Trusted batch urls[%d] must be a valid YouTube video URL or ID", i))
		}
		if seen[normalised] {
			return nil, failure(400, "INVALID_TRUSTED_BATCH", "Trusted batch video URLs must be unique")
		}
		urls[i] = normalised
		seen[normalised] = true
	}
	expected := fmt.Sprintf("AUTO APPLY %d TRUSTED SOURCES", len(urls))
	var confirm string
	if json.Unmarshal(body["confirm"], &confirm) != nil || confirm != expected {
		return nil, failure(400, "CONFIRMATION_REQUIRED", fmt.Sprintf("Set 'confirm' to '%s' to automatically apply this trusted batch", expected))
	}
	return urls, nil
}

func (h Handler) ingestTrustedBatch(w http.ResponseWriter, r *http.Request, requestID string) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	urls, err := trustedBatchInput(body)
	if err != nil {
		return err
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	send := func(stage string, data map[string]any) { sendIngestStage(w, stage, data) }
	send("ingesting", map[string]any{"title": "Processing source..."})
	active, err := h.activeProviders()
	if err != nil {
		send("error", map[string]any{"error": "AI provider is unavailable", "code": "INGEST_FAILED", "requestId": requestID})
		return nil
	}
	batchID, err := app.NewBatchID()
	if err != nil {
		send("error", map[string]any{"error": "Trusted batch failed", "code": "INGEST_FAILED", "requestId": requestID})
		return nil
	}
	send("batch_started", map[string]any{"batchId": batchID, "total": len(urls), "reviewMode": "automatic", "providerMode": provider.Mode(active)})
	notes := []app.SavedSynthesis{}
	applied, skipped := 0, 0
	for i, url := range urls {
		if r.Context().Err() != nil {
			return nil
		}
		fields := map[string]any{"batchId": batchID, "current": i + 1, "total": len(urls)}
		send("batch_source", map[string]any{"batchId": batchID, "current": i + 1, "total": len(urls), "url": url})
		source, err := h.loadYouTube(r.Context(), url)
		if err != nil {
			return trustedBatchError(w, requestID, err)
		}
		send("ingested", map[string]any{"batchId": batchID, "current": i + 1, "total": len(urls), "title": source.Title})
		send("extracting", fields)
		staged, err := app.StageSource(r.Context(), h.DB, h.Config.VaultDir, source, active, h.ProviderClient, send)
		if err != nil {
			return trustedBatchError(w, requestID, err)
		}
		if staged.Kind == "already-applied" {
			skipped++
			notes = append(notes, staged.Notes...)
			send("batch_skipped", map[string]any{"batchId": batchID, "current": i + 1, "total": len(urls), "title": source.Title, "reason": "already-applied"})
			continue
		}
		if staged.Proposal == nil {
			return trustedBatchError(w, requestID, errors.New("stage did not return a proposal"))
		}
		counts := map[string]int{"new": 0, "merge": 0, "contradict": 0}
		for _, change := range staged.Proposal.Changes {
			counts[change.Action]++
		}
		send("automatic_proposal", map[string]any{"batchId": batchID, "current": i + 1, "total": len(urls), "proposalId": staged.Proposal.ID, "title": source.Title, "new": counts["new"], "merge": counts["merge"], "contradict": counts["contradict"]})
		result, err := app.ApproveProposalAutomatic(r.Context(), h.DB, h.Config.VaultDir, staged.Proposal.ID, batchID, active, h.ProviderClient, h.Config.EmbedDimensions, send)
		if err != nil {
			return trustedBatchError(w, requestID, err)
		}
		applied++
		notes = append(notes, result.Notes...)
		send("integrated", map[string]any{"new": result.NewCount, "merge": result.MergeCount, "contradict": result.ContradictCount})
		for _, warning := range result.Warnings {
			send("warning", map[string]any{"error": warning, "requestId": requestID})
		}
		send("automatic_applied", map[string]any{"batchId": batchID, "current": i + 1, "total": len(urls), "proposalId": staged.Proposal.ID, "historyId": result.HistoryID, "new": result.NewCount, "merge": result.MergeCount, "contradict": result.ContradictCount})
	}
	if applied > 0 {
		send("linking", map[string]any{"batchId": batchID, "scope": "vault"})
		identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, h.Config.EmbedDimensions)
		if err != nil {
			return trustedBatchError(w, requestID, err)
		}
		status, err := h.DB.SemanticStatus(r.Context(), &identity)
		if err != nil {
			return trustedBatchError(w, requestID, err)
		}
		if status.Complete {
			if _, err := h.DB.ComputeLinks(r.Context(), 8); err != nil {
				return trustedBatchError(w, requestID, err)
			}
		} else {
			if err := h.DB.ClearLinks(r.Context()); err != nil {
				return trustedBatchError(w, requestID, err)
			}
		}
	}
	pageList, err := h.DB.ListNotes(r.Context())
	if err != nil {
		return trustedBatchError(w, requestID, err)
	}
	send("synthesizing", map[string]any{"batchId": batchID, "scope": "vault", "pageCount": len(pageList)})
	if err := h.finishTrustedDiscoveries(r.Context(), send, requestID, batchID, active); err != nil {
		if r.Context().Err() != nil {
			return nil
		}
		log.Printf("[%s] Cross-source synthesis failed", requestID)
		send("warning", map[string]any{"error": "Trusted sources were saved, but cross-source synthesis failed", "requestId": requestID})
	}
	send("batch_complete", map[string]any{"batchId": batchID, "total": len(urls), "applied": applied, "skipped": skipped})
	send("done", map[string]any{"notes": notes})
	return nil
}

func (h Handler) finishTrustedDiscoveries(ctx context.Context, send app.StageEvent, requestID, batchID string, active provider.ActiveProviders) error {
	schema, err := wiki.LoadSchema(h.Config.VaultDir)
	if err != nil {
		return err
	}
	var generation *string
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result, err := app.GenerateDiscoveries(ctx, h.DB, nil, "vault", generation, active, h.ProviderClient, schema, 2000, 8)
		if err != nil {
			return err
		}
		send("discoveries", map[string]any{"discoveries": result.Discoveries, "coverage": result.Coverage, "scope": "vault"})
		if result.Coverage.Complete {
			return nil
		}
		if result.Coverage.Generation == nil {
			return errors.New("incomplete discovery sweep has no generation")
		}
		generation = result.Coverage.Generation
	}
}

func trustedBatchError(w http.ResponseWriter, requestID string, err error) error {
	var service provider.ServiceError
	message, code := "Trusted batch failed", "INGEST_FAILED"
	if errors.As(err, &service) {
		message, code = service.Error(), "LLM_SERVICE_ERROR"
	}
	if !errors.As(err, &service) {
		log.Printf("[%s] Trusted batch failed", requestID)
	}
	sendIngestStage(w, "error", map[string]any{"error": message, "code": code, "requestId": requestID})
	return nil
}
