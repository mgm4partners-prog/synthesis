package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfirmedUndoRestoresCatalogueAndKeepsHistoryReceipt(t *testing.T) {
	h, _ := proposalFixture(t)
	status, invalid := proposalRequest(t, h, http.MethodPost, "/api/ingest/undo", `{"confirm":"wrong"}`)
	if status != 400 || invalid["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("confirmation status=%d value=%v", status, invalid)
	}
	ingestApprovalForTest(t, h)
	created, err := h.DB.GetNoteByExactTitle(context.Background(), "Proposed finding")
	if err != nil {
		t.Fatal(err)
	}
	status, result := proposalRequest(t, h, http.MethodPost, "/api/ingest/undo", `{"confirm":"UNDO"}`)
	if status != 200 {
		t.Fatalf("undo status=%d result=%v", status, result)
	}
	undo := result["undo"].(map[string]any)
	if undo["removedCount"] != float64(1) || undo["indexUpdated"] != true {
		t.Fatalf("undo result=%v", undo)
	}
	if _, err := os.Stat(created.FilePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("accepted page remains after undo: %v", err)
	}
	if _, err := h.DB.GetNoteByExactTitle(context.Background(), "Proposed finding"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("catalogue retained undone page: %v", err)
	}
	status, repeated := proposalRequest(t, h, http.MethodPost, "/api/ingest/undo", `{"confirm":"UNDO"}`)
	if status != 404 || repeated["code"] != "NOTHING_TO_UNDO" {
		t.Fatalf("repeated undo status=%d value=%v", status, repeated)
	}
}

func TestUndoRefusesChangedAcceptedPage(t *testing.T) {
	h, _ := proposalFixture(t)
	ingestApprovalForTest(t, h)
	created, err := h.DB.GetNoteByExactTitle(context.Background(), "Proposed finding")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(created.FilePath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\nChanged after acceptance.\n"); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	status, result := proposalRequest(t, h, http.MethodPost, "/api/ingest/undo", `{"confirm":"UNDO"}`)
	if status != 409 || result["code"] != "UNDO_CONFLICT" {
		t.Fatalf("stale undo status=%d result=%v", status, result)
	}
}

func TestUndoRestoresFilesWhenCatalogueUpdateFails(t *testing.T) {
	h, _ := proposalFixture(t)
	ingestApprovalForTest(t, h)
	note, err := h.DB.GetNoteByExactTitle(context.Background(), "Proposed finding")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.DB.Immediate(context.Background(), func(conn *sql.Conn) error {
		_, err := conn.ExecContext(context.Background(), `CREATE TRIGGER refuse_undo BEFORE DELETE ON notes BEGIN SELECT RAISE(ABORT,'undo failure'); END`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	status, _ := proposalRequest(t, h, http.MethodPost, "/api/ingest/undo", `{"confirm":"UNDO"}`)
	if status == 200 {
		t.Fatal("undo unexpectedly committed")
	}
	if _, err := os.ReadFile(note.FilePath); err != nil {
		t.Fatalf("approved page was not restored: %v", err)
	}
	if _, err := h.DB.GetNoteByExactTitle(context.Background(), "Proposed finding"); err != nil {
		t.Fatalf("approved catalogue page was removed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(h.Config.VaultDir, "history"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("history entries=%v err=%v", entries, err)
	}
	for _, name := range []string{"undo.json", "after"} {
		if _, err := os.Stat(filepath.Join(h.Config.VaultDir, "history", entries[0].Name(), name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("undo artefact %s remains: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(h.Config.VaultDir, ".synthesis-journal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("undo journal remains: %v", err)
	}
}

func ingestApprovalForTest(t *testing.T, h Handler) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/proposals/1/approve", strings.NewReader(`{"changes":[{"index":0}]}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"stage":"done"`) {
		t.Fatalf("approval status=%d stream=%s", recorder.Code, recorder.Body.String())
	}
}
