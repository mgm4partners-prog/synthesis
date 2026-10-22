package server

import (
	"encoding/json"
	"net/http"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
)

func (h Handler) previewProposal(w http.ResponseWriter, r *http.Request, id int64) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var index int
	var text string
	if len(body) != 2 || body["index"] == nil || string(body["index"]) == "null" || json.Unmarshal(body["index"], &index) != nil || body["body"] == nil || string(body["body"]) == "null" || json.Unmarshal(body["body"], &text) != nil {
		return failure(400, "INVALID_PROPOSAL_PREVIEW", "Preview requires a change index and proposed body")
	}
	preview, err := app.PreviewProposalChange(r.Context(), h.DB, id, index, text)
	if err != nil {
		return proposalError(err)
	}
	writeJSON(w, 200, map[string]any{"preview": preview})
	return nil
}
