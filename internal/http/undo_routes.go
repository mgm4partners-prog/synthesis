package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
)

func (h Handler) undoIngest(w http.ResponseWriter, r *http.Request) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	body, err := readJSONObject(r)
	if err != nil {
		return err
	}
	var confirmation string
	if err := json.Unmarshal(body["confirm"], &confirmation); err != nil || confirmation != "UNDO" {
		return failure(400, "CONFIRMATION_REQUIRED", "Set 'confirm' to 'UNDO' to undo the last accepted ingest")
	}
	vaultJobGate.Lock()
	defer vaultJobGate.Unlock()
	result, err := app.UndoLastIngest(r.Context(), h.DB, h.Config.VaultDir)
	if errors.Is(err, app.ErrNothingToUndo) {
		return failure(404, "NOTHING_TO_UNDO", "There is no accepted ingest to undo")
	}
	if errors.Is(err, app.ErrUndoConflict) {
		return failure(409, "UNDO_CONFLICT", err.Error())
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"undo": result})
	return nil
}
