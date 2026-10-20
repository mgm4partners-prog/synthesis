package ingest

import (
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func TestProposalValidationAndManualSelection(t *testing.T) {
	markdown, err := wiki.RenderPage(wiki.Page{Title: "New page", Type: "concept", Body: "Evidence.", Tags: []string{}, Links: []string{}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 64)
	proposal := Proposal{Version: 1, SourceID: 2, ContentHash: hash, Changes: []ProposalChange{{Action: "new", Markdown: markdown}}}
	reviewed, err := ValidateProposal(proposal)
	if err != nil || len(reviewed.ReviewedChanges) != 1 || reviewed.ReviewedChanges[0].Page.Title != "New page" {
		t.Fatalf("proposal=%+v err=%v", reviewed, err)
	}
	serialised, err := SerialiseProposal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseStoredProposal(serialised); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseApprovalJSON([]byte(`{}`), true); err == nil {
		t.Fatal("missing reviewed selection accepted")
	}
	if _, err := ParseApprovalJSON([]byte(`{"changes":null}`), true); err == nil {
		t.Fatal("null reviewed selection accepted")
	}
	if _, err := ParseApprovalJSON([]byte(`{"changes":[{"index":0,"body":null}]}`), true); err == nil {
		t.Fatal("null edited body accepted")
	}
	approval, err := ParseApprovalJSON([]byte(`{"changes":[{"index":0}]}`), true)
	if err != nil || approval.Changes == nil || len(*approval.Changes) != 1 {
		t.Fatalf("approval=%+v err=%v", approval, err)
	}
	if _, err := ParseDraftJSON([]byte(`{"changes":[{"index":0,"decision":"include"}]}`)); err == nil {
		t.Fatal("draft without body accepted")
	}
}
