package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

var proposalPath = regexp.MustCompile(`^/api/proposals/(\d+)(?:/(draft|reject|approve|reprocess|preview))?$`)

func proposalError(err error) error {
	if errors.Is(err, app.ErrProposalNotFound) {
		return failure(404, "PROPOSAL_NOT_FOUND", strings.TrimPrefix(err.Error(), "ingest proposal not found: "))
	}
	if errors.Is(err, app.ErrProposalNotPending) {
		return failure(409, "PROPOSAL_NOT_PENDING", strings.TrimPrefix(err.Error(), "ingest proposal is no longer pending: "))
	}
	if errors.Is(err, app.ErrProposalStale) {
		return failure(409, "PROPOSAL_STALE", strings.TrimPrefix(err.Error(), "ingest proposal is stale: ")+". Reprocess it against the current wiki before reviewing it again.")
	}
	if errors.Is(err, app.ErrProposalPreview) {
		return failure(400, "INVALID_PROPOSAL_PREVIEW", strings.TrimPrefix(err.Error(), "invalid ingest proposal preview: "))
	}
	if errors.Is(err, app.ErrProposalApproval) {
		return failure(400, "INVALID_PROPOSAL_APPROVAL", strings.TrimPrefix(err.Error(), "invalid ingest proposal approval: "))
	}
	if errors.Is(err, app.ErrInvalidWikiLink) {
		return failure(422, "INVALID_WIKI_LINK", strings.TrimPrefix(err.Error(), "invalid wiki link: "))
	}
	return err
}

func sendIngestStage(w http.ResponseWriter, stage string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	data["stage"] = stage
	encoded, err := json.Marshal(data)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", encoded)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (h Handler) proposalRoute(w http.ResponseWriter, r *http.Request, requestID string) (bool, error) {
	if r.URL.Path == "/api/proposals" && r.Method == http.MethodGet {
		status := r.URL.Query().Get("status")
		if status == "" {
			status = "pending"
		}
		if status != "pending" && status != "approved" && status != "rejected" && status != "all" {
			return true, failure(400, "INVALID_INPUT", "Invalid proposal status")
		}
		if status == "all" {
			status = ""
		}
		views, err := app.ListProposalReviews(r.Context(), h.DB, status)
		if err != nil {
			return true, err
		}
		writeJSON(w, 200, map[string]any{"proposals": views})
		return true, nil
	}
	match := proposalPath.FindStringSubmatch(r.URL.Path)
	if match == nil {
		return false, nil
	}
	id, err := positivePathID(match)
	if err != nil {
		return true, failure(400, "INVALID_INPUT", "Invalid proposal ID")
	}
	if match[2] == "" && r.Method == http.MethodGet {
		view, err := app.GetProposalReview(r.Context(), h.DB, id)
		if err != nil {
			return true, proposalError(err)
		}
		writeJSON(w, 200, map[string]any{"proposal": view})
		return true, nil
	}
	if match[2] == "preview" && r.Method == http.MethodPost {
		return true, h.previewProposal(w, r, id)
	}
	if match[2] == "draft" && r.Method == http.MethodPut {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		body, err := readJSONObject(r)
		if err != nil {
			return true, err
		}
		content, err := json.Marshal(body)
		if err != nil {
			return true, err
		}
		draft, err := ingest.ParseDraftJSON(content)
		if err != nil {
			return true, failure(400, "INVALID_PROPOSAL_DRAFT", err.Error())
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		view, err := app.GetProposalReview(r.Context(), h.DB, id)
		if err != nil {
			return true, proposalError(err)
		}
		if len(draft.Changes) != len(view.Changes) {
			return true, failure(400, "INVALID_PROPOSAL_DRAFT", "Draft decisions must match every proposed change")
		}
		for _, change := range draft.Changes {
			if change.Index >= len(view.Changes) {
				return true, failure(400, "INVALID_PROPOSAL_DRAFT", "Draft decisions must match every proposed change")
			}
		}
		content, err = json.Marshal(draft)
		if err != nil {
			return true, err
		}
		saved, err := h.DB.SavePendingProposalDraft(r.Context(), id, string(content))
		if err != nil {
			return true, err
		}
		if !saved {
			return true, failure(409, "PROPOSAL_NOT_PENDING", "Ingest proposal is no longer pending")
		}
		writeJSON(w, 200, map[string]any{"saved": true})
		return true, nil
	}
	if match[2] == "reject" && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		view, err := app.RejectProposal(r.Context(), h.DB, id)
		if err != nil {
			return true, proposalError(err)
		}
		writeJSON(w, 200, map[string]any{"proposal": view})
		return true, nil
	}
	if match[2] == "approve" && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		body, err := readJSONObject(r)
		if err != nil {
			return true, err
		}
		content, err := json.Marshal(body)
		if err != nil {
			return true, err
		}
		approval, err := ingest.ParseApprovalJSON(content, true)
		if err != nil {
			return true, failure(400, "INVALID_PROPOSAL_APPROVAL", err.Error())
		}
		view, err := app.GetProposalReview(r.Context(), h.DB, id)
		if err != nil {
			return true, proposalError(err)
		}
		for _, change := range *approval.Changes {
			if change.Index >= len(view.Changes) {
				return true, failure(400, "INVALID_PROPOSAL_APPROVAL", fmt.Sprintf("Ingest proposal approval index %d is out of range", change.Index))
			}
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		sendIngestStage(w, "ingesting", map[string]any{"title": "Processing source..."})
		result, err := app.ApproveProposal(r.Context(), h.DB, h.Config.VaultDir, id, approval)
		if err != nil {
			api := proposalError(err)
			var typed apiError
			if errors.As(api, &typed) {
				sendIngestStage(w, "error", map[string]any{"error": typed.message, "code": typed.code, "requestId": requestID})
			} else {
				log.Printf("[%s] Ingest failed", requestID)
				sendIngestStage(w, "error", map[string]any{"error": "Ingest failed", "code": "INGEST_FAILED", "requestId": requestID})
			}
			return true, nil
		}
		sendIngestStage(w, "integrated", map[string]any{"new": result.NewCount, "merge": result.MergeCount, "contradict": result.ContradictCount})
		sendIngestStage(w, "linking", map[string]any{})
		for _, warning := range result.Warnings {
			sendIngestStage(w, "warning", map[string]any{"error": warning, "requestId": requestID})
		}
		sendIngestStage(w, "done", map[string]any{"notes": result.Notes})
		return true, nil
	}
	if match[2] == "reprocess" && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		send := func(stage string, fields map[string]any) { sendIngestStage(w, stage, fields) }
		send("ingesting", map[string]any{"title": "Processing source..."})
		active, err := h.activeProviders()
		if err != nil {
			send("error", map[string]any{"error": "AI provider is unavailable", "code": "INGEST_FAILED", "requestId": requestID})
			return true, nil
		}
		proposal, err := app.RestageProposal(r.Context(), h.DB, h.Config.VaultDir, id, active, h.ProviderClient, send)
		if err != nil {
			api := proposalError(err)
			var typed apiError
			var service provider.ServiceError
			if errors.As(api, &typed) {
				send("error", map[string]any{"error": typed.message, "code": typed.code, "requestId": requestID})
			} else if errors.As(err, &service) {
				send("error", map[string]any{"error": service.Error(), "code": "LLM_SERVICE_ERROR", "requestId": requestID})
			} else {
				log.Printf("[%s] Ingest failed", requestID)
				send("error", map[string]any{"error": "Ingest failed", "code": "INGEST_FAILED", "requestId": requestID})
			}
			return true, nil
		}
		counts := map[string]int{"new": 0, "merge": 0, "contradict": 0}
		for _, change := range proposal.Changes {
			counts[change.Action]++
		}
		send("proposal", map[string]any{"proposal": proposal, "reprocessed": true, "new": counts["new"], "merge": counts["merge"], "contradict": counts["contradict"]})
		send("done", map[string]any{"notes": []any{}})
		return true, nil
	}
	return true, failure(404, "NOT_FOUND", "Not found")
}
