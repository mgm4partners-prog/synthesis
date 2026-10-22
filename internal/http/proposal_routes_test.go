package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func proposalFixture(t *testing.T) (Handler, int64) {
	t.Helper()
	h := readerFixture(t)
	ctx := context.Background()
	source, err := h.DB.GetSource(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := wiki.RenderPage(wiki.Page{Title: "Proposed finding", Type: "concept", Body: "A reviewed finding.", Tags: []string{}, Links: []string{}}, []wiki.SourceReference{{Title: source.Title, ContentHash: source.ContentHash}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	proposalJSON, err := ingest.SerialiseProposal(ingest.Proposal{Version: 1, SourceID: source.ID, ContentHash: source.ContentHash, Changes: []ingest.ProposalChange{{Action: "new", Markdown: markdown}}})
	if err != nil {
		t.Fatal(err)
	}
	id, err := h.DB.AddProposal(ctx, source.ID, proposalJSON)
	if err != nil {
		t.Fatal(err)
	}
	return h, id
}

func proposalRequest(t *testing.T, h Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:8000"+path, strings.NewReader(body))
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	var value map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return recorder.Code, value
}

func TestProposalReviewDraftAndRejectPreserveWiki(t *testing.T) {
	h, id := proposalFixture(t)
	path := "/api/proposals/" + json.Number("1").String()
	if id != 1 {
		t.Fatalf("proposal ID = %d", id)
	}
	status, listed := proposalRequest(t, h, http.MethodGet, "/api/proposals", "")
	if status != 200 || len(listed["proposals"].([]any)) != 1 {
		t.Fatalf("list: status=%d value=%v", status, listed)
	}
	status, invalid := proposalRequest(t, h, http.MethodPut, path+"/draft", `{"changes":[{"index":1,"decision":"include","body":""}]}`)
	if status != 400 || invalid["code"] != "INVALID_PROPOSAL_DRAFT" {
		t.Fatalf("out-of-range draft: status=%d value=%v", status, invalid)
	}
	status, saved := proposalRequest(t, h, http.MethodPut, path+"/draft", `{"changes":[{"index":0,"decision":"include","body":"Reviewed."}]}`)
	if status != 200 || saved["saved"] != true {
		t.Fatalf("save draft: status=%d value=%v", status, saved)
	}
	status, detail := proposalRequest(t, h, http.MethodGet, path, "")
	if status != 200 || detail["proposal"].(map[string]any)["draft"] == nil {
		t.Fatalf("detail: status=%d value=%v", status, detail)
	}
	change := detail["proposal"].(map[string]any)["changes"].([]any)[0].(map[string]any)
	if change["sourcePageRange"] != "" {
		t.Fatalf("unexpected page range: %+v", change)
	}
	status, rejected := proposalRequest(t, h, http.MethodPost, path+"/reject", "")
	if status != 200 || rejected["proposal"].(map[string]any)["status"] != "rejected" {
		t.Fatalf("reject: status=%d value=%v", status, rejected)
	}
	status, rejectedAgain := proposalRequest(t, h, http.MethodPost, path+"/reject", "")
	if status != 409 || rejectedAgain["code"] != "PROPOSAL_NOT_PENDING" {
		t.Fatalf("repeated reject: status=%d value=%v", status, rejectedAgain)
	}
	notes, err := h.DB.ListNotes(context.Background())
	if err != nil || len(notes) != 1 {
		t.Fatalf("rejected proposal changed wiki: notes=%v err=%v", notes, err)
	}
}

func TestProposalReviewReturnsFormattedSourcePageRange(t *testing.T) {
	h := readerFixture(t)
	source, err := h.DB.GetSource(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := wiki.RenderPage(wiki.Page{
		Title: "Proposed finding", Type: "concept", Body: "A reviewed finding.", Tags: []string{}, Links: []string{},
	}, []wiki.SourceReference{{Title: source.Title, ContentHash: source.ContentHash, Pages: []int{7, 5, 6, 5}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	proposalJSON, err := ingest.SerialiseProposal(ingest.Proposal{
		Version: 1, SourceID: source.ID, ContentHash: source.ContentHash,
		Changes: []ingest.ProposalChange{{Action: "new", Markdown: markdown}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.AddProposal(t.Context(), source.ID, proposalJSON); err != nil {
		t.Fatal(err)
	}
	status, body := proposalRequest(t, h, http.MethodGet, "/api/proposals/1", "")
	if status != 200 {
		t.Fatalf("proposal status=%d body=%v", status, body)
	}
	change := body["proposal"].(map[string]any)["changes"].([]any)[0].(map[string]any)
	if change["sourcePageRange"] != "5–7" || len(change["sourcePages"].([]any)) != 3 {
		t.Fatalf("source page range: %+v", change)
	}
}

func TestProposalApprovalWritesHistoryAndCatalogueTogether(t *testing.T) {
	h, _ := proposalFixture(t)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/proposals/1/approve", strings.NewReader(`{"changes":[{"index":0,"body":"Reviewed replacement."}]}`))
	req.Header.Set("Origin", "http://127.0.0.1:8000")
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"stage":"done"`) {
		t.Fatalf("approve status=%d stream=%s", recorder.Code, recorder.Body.String())
	}
	notes, err := h.DB.ListNotes(context.Background())
	if err != nil || len(notes) != 2 {
		t.Fatalf("notes=%v err=%v", notes, err)
	}
	created, err := h.DB.GetNoteByExactTitle(context.Background(), "Proposed finding")
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(created.FilePath)
	if err != nil || !strings.Contains(string(content), "Reviewed replacement.") {
		t.Fatalf("created page=%q err=%v", content, err)
	}
	view, err := h.DB.GetProposal(context.Background(), 1)
	if err != nil || view.Status != "approved" {
		t.Fatalf("proposal=%v err=%v", view, err)
	}
	entries, err := os.ReadDir(filepath.Join(h.Config.VaultDir, "history"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("history=%v err=%v", entries, err)
	}
	status, rejected := proposalRequest(t, h, http.MethodPost, "/api/proposals/1/reject", "")
	if status != 409 || rejected["code"] != "PROPOSAL_NOT_PENDING" {
		t.Fatalf("review state status=%d response=%v", status, rejected)
	}
}

func TestProposalApprovalRollsBackFilesWhenCatalogueFails(t *testing.T) {
	h, _ := proposalFixture(t)
	ctx := context.Background()
	if err := h.DB.Immediate(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `CREATE TRIGGER fail_new_proposal BEFORE INSERT ON notes WHEN NEW.title = 'Proposed finding' BEGIN SELECT RAISE(ABORT, 'forced failure'); END`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	changes := []ingest.ApprovalChange{{Index: 0}}
	_, err := app.ApproveProposal(ctx, h.DB, h.Config.VaultDir, 1, ingest.Approval{Changes: &changes})
	if err == nil {
		t.Fatal("approval unexpectedly succeeded")
	}
	if _, err := h.DB.GetNoteByExactTitle(ctx, "Proposed finding"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("catalogue retained rolled back page: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.Config.VaultDir, "notes", "proposed-finding.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wiki retained rolled back page: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.Config.VaultDir, ".synthesis-journal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal was not cleared: %v", err)
	}
	if history, err := os.ReadDir(filepath.Join(h.Config.VaultDir, "history")); err == nil && len(history) != 0 {
		t.Fatalf("history retained rolled back approval: %v", history)
	}
	record, err := h.DB.GetProposal(ctx, 1)
	if err != nil || record.Status != "pending" {
		t.Fatalf("review state changed: %v %v", record, err)
	}
}

func TestProposalApprovalRejectsStalePageHash(t *testing.T) {
	h, _ := proposalFixture(t)
	ctx := context.Background()
	note, err := h.DB.GetNote(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(note.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(before)
	baseHash := hex.EncodeToString(sum[:])
	source, err := h.DB.GetSource(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := wiki.RenderPage(wiki.Page{Title: "Example", Type: "concept", Body: "Updated proposal.", Tags: []string{}, Links: []string{}}, []wiki.SourceReference{{Title: source.Title, ContentHash: source.ContentHash}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	proposalJSON, err := ingest.SerialiseProposal(ingest.Proposal{Version: 1, SourceID: source.ID, ContentHash: source.ContentHash, Changes: []ingest.ProposalChange{{Action: "merge", PageID: &note.ID, BaseContentHash: &baseHash, Markdown: markdown}}})
	if err != nil {
		t.Fatal(err)
	}
	if replaced, err := h.DB.ReplacePendingProposal(ctx, 1, proposalJSON); err != nil || !replaced {
		t.Fatalf("replace proposal: %v %v", replaced, err)
	}
	if err := os.WriteFile(note.FilePath, append(before, []byte("\nChanged since staging.\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	changes := []ingest.ApprovalChange{{Index: 0}}
	_, err = app.ApproveProposal(ctx, h.DB, h.Config.VaultDir, 1, ingest.Approval{Changes: &changes})
	if !errors.Is(err, app.ErrProposalStale) {
		t.Fatalf("stale approval error = %v", err)
	}
	record, err := h.DB.GetProposal(ctx, 1)
	if err != nil || record.Status != "pending" {
		t.Fatalf("stale proposal changed review state: %v %v", record, err)
	}
}
