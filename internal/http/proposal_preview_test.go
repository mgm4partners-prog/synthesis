package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func mergePreviewFixture(t *testing.T) (Handler, string, []byte) {
	t.Helper()
	h, _ := proposalFixture(t)
	note, err := h.DB.GetNote(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(note.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(before)
	baseHash := hex.EncodeToString(sum[:])
	source, err := h.DB.GetSource(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := wiki.RenderPage(wiki.Page{Title: "Example", Type: "concept", Body: "Updated proposal.", Tags: []string{}, Links: []string{}}, []wiki.SourceReference{{Title: source.Title, ContentHash: source.ContentHash}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	value, err := ingest.SerialiseProposal(ingest.Proposal{Version: 1, SourceID: source.ID, ContentHash: source.ContentHash, Changes: []ingest.ProposalChange{{Action: "merge", PageID: &note.ID, BaseContentHash: &baseHash, Markdown: markdown}}})
	if err != nil {
		t.Fatal(err)
	}
	if replaced, err := h.DB.ReplacePendingProposal(t.Context(), 1, value); err != nil || !replaced {
		t.Fatalf("replace proposal: %v %v", replaced, err)
	}
	return h, note.FilePath, before
}

func TestProposalPreviewDoesNotSaveOrApply(t *testing.T) {
	h, path, before := mergePreviewFixture(t)
	record, err := h.DB.GetProposal(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	status, data := proposalRequest(t, h, "POST", "/api/proposals/1/preview", `{"index":0,"body":"Changed evidence.\r\nNew line."}`)
	if status != 200 {
		t.Fatalf("preview status=%d data=%v", status, data)
	}
	preview := data["preview"].(map[string]any)
	if !strings.Contains(preview["currentHtml"].(string), "Verified finding.") || len(preview["diff"].([]any)) != 3 {
		t.Fatalf("preview = %v", preview)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != string(before) {
		t.Fatalf("preview changed wiki: %v", err)
	}
	after, err := h.DB.GetProposal(t.Context(), 1)
	if err != nil || !reflect.DeepEqual(record, after) {
		t.Fatalf("preview changed proposal: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(h.Config.VaultDir, "history")); err == nil && len(entries) != 0 {
		t.Fatal("preview created history")
	}
	if err := os.WriteFile(path, append(before, []byte("\nExternal edit.\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	status, data = proposalRequest(t, h, "POST", "/api/proposals/1/preview", `{"index":0,"body":"Edited."}`)
	if status != 409 || data["code"] != "PROPOSAL_STALE" {
		t.Fatalf("stale preview status=%d data=%v", status, data)
	}
}

func TestProposalPreviewRejectsInvalidAndReviewedRequests(t *testing.T) {
	h, _ := proposalFixture(t)
	for _, body := range []string{
		`{}`, `{"index":-1,"body":"Body"}`, `{"index":1,"body":"Body"}`, `{"index":null,"body":"Body"}`,
		`{"index":0.1,"body":"Body"}`, `{"index":"0","body":"Body"}`, `{"index":0,"body":null}`,
		`{"index":0,"body":4}`, `{"index":0,"body":"Body","pageId":1}`,
		`{"index":0,"body":"` + strings.Repeat("🙂", 10_001) + `"}`,
	} {
		status, data := proposalRequest(t, h, "POST", "/api/proposals/1/preview", body)
		if status != 400 || data["code"] != "INVALID_PROPOSAL_PREVIEW" {
			t.Fatalf("invalid preview status=%d data=%v", status, data)
		}
	}
	status, data := proposalRequest(t, h, "POST", "/api/proposals/1/preview", `{"index":0,"body":""}`)
	if status != 200 || data["preview"] == nil {
		t.Fatalf("empty edit must remain previewable: status=%d data=%v", status, data)
	}
	status, data = proposalRequest(t, h, "POST", "/api/proposals/999/preview", `{"index":0,"body":"Body"}`)
	if status != 404 || data["code"] != "PROPOSAL_NOT_FOUND" {
		t.Fatalf("missing proposal status=%d data=%v", status, data)
	}
	proposalRequest(t, h, "POST", "/api/proposals/1/reject", "{}")
	status, data = proposalRequest(t, h, "POST", "/api/proposals/1/preview", `{"index":0,"body":"Body"}`)
	if status != 409 || data["code"] != "PROPOSAL_NOT_PENDING" {
		t.Fatalf("reviewed preview status=%d data=%v", status, data)
	}
}

func TestProposalPreviewPreservesOriginContentTypeAndIngesterBoundary(t *testing.T) {
	h, _ := proposalFixture(t)
	for _, test := range []struct {
		origin, contentType, code string
		status                    int
	}{
		{"https://elsewhere.test", "application/json", "INVALID_ORIGIN", 403},
		{"http://127.0.0.1:8000", "text/plain", "INVALID_CONTENT_TYPE", 415},
	} {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8000/api/proposals/1/preview", strings.NewReader(`{"index":0,"body":"Body"}`))
		req.Header.Set("Origin", test.origin)
		req.Header.Set("Content-Type", test.contentType)
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req)
		var data map[string]any
		_ = json.Unmarshal(recorder.Body.Bytes(), &data)
		if recorder.Code != test.status || data["code"] != test.code {
			t.Fatalf("boundary status=%d data=%v", recorder.Code, data)
		}
	}
	h.Config.TrustProxyAuth, h.Config.PublicOrigin = true, "https://synthesis.example"
	h.Config.AllowedEmails = []string{"reader@example.test"}
	h.Config.IngesterEmails = []string{"writer@example.test"}
	req := httptest.NewRequest(http.MethodPost, "https://synthesis.example/api/proposals/1/preview", strings.NewReader(`{"index":0,"body":"Body"}`))
	req.Header.Set("Origin", "https://synthesis.example")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cf-Access-Authenticated-User-Email", "reader@example.test")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != 403 {
		t.Fatalf("viewer preview status=%d", recorder.Code)
	}
}
