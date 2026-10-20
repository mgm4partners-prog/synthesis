package ingest

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const (
	maxProposalChanges  = 12
	maxProposalMarkdown = 30_000
	maxProposalBody     = 20_000
)

var proposalHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

type ProposalChange struct {
	Action          string  `json:"action"`
	PageID          *int64  `json:"pageId,omitempty"`
	BaseContentHash *string `json:"baseContentHash,omitempty"`
	Markdown        string  `json:"markdown"`
}

type ReviewedChange struct {
	ProposalChange
	Page wiki.Page
}

type Proposal struct {
	Version     int              `json:"version"`
	SourceID    int64            `json:"sourceId"`
	ContentHash string           `json:"contentHash"`
	Changes     []ProposalChange `json:"changes"`
}

type ReviewedProposal struct {
	Proposal
	ReviewedChanges []ReviewedChange
}

type ApprovalChange struct {
	Index int     `json:"index"`
	Body  *string `json:"body,omitempty"`
}

type Approval struct {
	Changes *[]ApprovalChange `json:"changes,omitempty"`
}

type DraftChange struct {
	Index    int    `json:"index"`
	Decision string `json:"decision"`
	Body     string `json:"body"`
}

type Draft struct {
	Changes []DraftChange `json:"changes"`
}

func proposalLength(value string) int { return len(utf16.Encode([]rune(value))) }
func normaliseProposalText(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n")
}

func ValidateProposal(proposal Proposal) (ReviewedProposal, error) {
	if proposal.Version != 1 {
		return ReviewedProposal{}, errors.New("Ingest proposal.version must be 1")
	}
	if proposal.SourceID < 1 || proposal.SourceID > 9_007_199_254_740_991 {
		return ReviewedProposal{}, errors.New("Ingest proposal.sourceId must be a positive integer")
	}
	if !proposalHash.MatchString(proposal.ContentHash) {
		return ReviewedProposal{}, errors.New("Ingest proposal.contentHash must be a lowercase SHA-256 digest")
	}
	if len(proposal.Changes) < 1 || len(proposal.Changes) > maxProposalChanges {
		return ReviewedProposal{}, errors.New("Ingest proposal.changes must contain 1-12 changes")
	}
	ids := map[int64]bool{}
	titles := map[string]bool{}
	reviewed := make([]ReviewedChange, len(proposal.Changes))
	for index, change := range proposal.Changes {
		label := fmt.Sprintf("Ingest proposal.changes[%d]", index)
		if change.Action != "new" && change.Action != "merge" && change.Action != "contradict" {
			return ReviewedProposal{}, fmt.Errorf("%s.action must be new, merge, or contradict", label)
		}
		change.Markdown = normaliseProposalText(change.Markdown)
		if proposalLength(change.Markdown) > maxProposalMarkdown {
			return ReviewedProposal{}, fmt.Errorf("%s.markdown must not exceed 30000 characters", label)
		}
		page, err := wiki.ParsePage(change.Markdown)
		if err != nil {
			return ReviewedProposal{}, err
		}
		if change.Action == "new" {
			change.PageID, change.BaseContentHash = nil, nil
		} else {
			if change.PageID == nil || *change.PageID < 1 || *change.PageID > 9_007_199_254_740_991 {
				return ReviewedProposal{}, fmt.Errorf("%s.pageId must be a positive integer", label)
			}
			if change.BaseContentHash == nil || !proposalHash.MatchString(*change.BaseContentHash) {
				return ReviewedProposal{}, fmt.Errorf("%s.baseContentHash must be a lowercase SHA-256 digest", label)
			}
			if ids[*change.PageID] {
				return ReviewedProposal{}, fmt.Errorf("Ingest proposal contains duplicate target page ID %d", *change.PageID)
			}
			ids[*change.PageID] = true
		}
		title := strings.ToLower(page.Title)
		if titles[title] {
			return ReviewedProposal{}, fmt.Errorf("Ingest proposal contains duplicate page title %q", page.Title)
		}
		titles[title] = true
		proposal.Changes[index] = change
		reviewed[index] = ReviewedChange{change, page}
	}
	return ReviewedProposal{proposal, reviewed}, nil
}

func SerialiseProposal(value Proposal) (string, error) {
	reviewed, err := ValidateProposal(value)
	if err != nil {
		return "", err
	}
	content, err := json.Marshal(reviewed.Proposal)
	return string(content), err
}

func ParseStoredProposal(value string) (ReviewedProposal, error) {
	var proposal Proposal
	if err := json.Unmarshal([]byte(value), &proposal); err != nil {
		return ReviewedProposal{}, errors.New("Stored ingest proposal is invalid JSON")
	}
	reviewed, err := ValidateProposal(proposal)
	if err != nil {
		return ReviewedProposal{}, fmt.Errorf("Stored ingest proposal is invalid: %w", err)
	}
	return reviewed, nil
}

func ValidateApproval(value Approval, requireChanges bool) (Approval, error) {
	if value.Changes == nil {
		if requireChanges {
			return Approval{}, errors.New("Ingest proposal approval.changes must explicitly select reviewed changes")
		}
		return Approval{}, nil
	}
	if len(*value.Changes) < 1 || len(*value.Changes) > maxProposalChanges {
		return Approval{}, errors.New("Ingest proposal approval.changes must contain 1-12 changes")
	}
	seen := map[int]bool{}
	changes := make([]ApprovalChange, len(*value.Changes))
	for position, change := range *value.Changes {
		label := fmt.Sprintf("Ingest proposal approval.changes[%d]", position)
		if change.Index < 0 {
			return Approval{}, fmt.Errorf("%s.index must be a non-negative integer", label)
		}
		if seen[change.Index] {
			return Approval{}, fmt.Errorf("Ingest proposal approval contains duplicate index %d", change.Index)
		}
		seen[change.Index] = true
		if change.Body != nil {
			body := strings.TrimSpace(normaliseProposalText(*change.Body))
			if body == "" {
				return Approval{}, fmt.Errorf("%s.body must not be empty", label)
			}
			if proposalLength(body) > maxProposalBody {
				return Approval{}, fmt.Errorf("%s.body must not exceed 20000 characters", label)
			}
			change.Body = &body
		}
		changes[position] = change
	}
	return Approval{Changes: &changes}, nil
}

func ValidateDraft(value Draft) (Draft, error) {
	if len(value.Changes) < 1 || len(value.Changes) > maxProposalChanges {
		return Draft{}, errors.New("Ingest proposal draft.changes must contain 1-12 changes")
	}
	seen := map[int]bool{}
	changes := make([]DraftChange, len(value.Changes))
	for position, change := range value.Changes {
		label := fmt.Sprintf("Ingest proposal draft.changes[%d]", position)
		if change.Index < 0 {
			return Draft{}, fmt.Errorf("%s.index must be a non-negative integer", label)
		}
		if seen[change.Index] {
			return Draft{}, fmt.Errorf("Ingest proposal draft contains duplicate index %d", change.Index)
		}
		seen[change.Index] = true
		if change.Decision != "pending" && change.Decision != "include" && change.Decision != "exclude" {
			return Draft{}, fmt.Errorf("%s.decision is invalid", label)
		}
		change.Body = normaliseProposalText(change.Body)
		if proposalLength(change.Body) > maxProposalBody {
			return Draft{}, fmt.Errorf("%s.body must not exceed 20000 characters", label)
		}
		changes[position] = change
	}
	return Draft{Changes: changes}, nil
}

func ParseApprovalJSON(content []byte, requireChanges bool) (Approval, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(content, &object); err != nil || object == nil {
		return Approval{}, errors.New("Ingest proposal approval must be an object")
	}
	raw, found := object["changes"]
	if !found {
		return ValidateApproval(Approval{}, requireChanges)
	}
	if len(raw) == 0 || raw[0] != '[' {
		return Approval{}, errors.New("Ingest proposal approval.changes must contain 1-12 changes")
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) < 1 || len(items) > maxProposalChanges {
		return Approval{}, errors.New("Ingest proposal approval.changes must contain 1-12 changes")
	}
	changes := make([]ApprovalChange, len(items))
	for index, item := range items {
		label := fmt.Sprintf("Ingest proposal approval.changes[%d]", index)
		if item == nil {
			return Approval{}, fmt.Errorf("%s must be an object", label)
		}
		rawIndex, found := item["index"]
		if !found {
			return Approval{}, fmt.Errorf("%s.index must be a non-negative integer", label)
		}
		if string(rawIndex) == "null" || json.Unmarshal(rawIndex, &changes[index].Index) != nil {
			return Approval{}, fmt.Errorf("%s.index must be a non-negative integer", label)
		}
		if rawBody, found := item["body"]; found {
			var body string
			if string(rawBody) == "null" || json.Unmarshal(rawBody, &body) != nil {
				return Approval{}, fmt.Errorf("%s.body must be a string", label)
			}
			changes[index].Body = &body
		}
	}
	return ValidateApproval(Approval{Changes: &changes}, requireChanges)
}

func ParseDraftJSON(content []byte) (Draft, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(content, &object); err != nil || object == nil {
		return Draft{}, errors.New("Ingest proposal draft must be an object")
	}
	raw := object["changes"]
	if len(raw) == 0 || raw[0] != '[' {
		return Draft{}, errors.New("Ingest proposal draft.changes must contain 1-12 changes")
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) < 1 || len(items) > maxProposalChanges {
		return Draft{}, errors.New("Ingest proposal draft.changes must contain 1-12 changes")
	}
	changes := make([]DraftChange, len(items))
	for index, item := range items {
		label := fmt.Sprintf("Ingest proposal draft.changes[%d]", index)
		if item == nil {
			return Draft{}, fmt.Errorf("%s must be an object", label)
		}
		if rawIndex, found := item["index"]; !found || string(rawIndex) == "null" || json.Unmarshal(rawIndex, &changes[index].Index) != nil {
			return Draft{}, fmt.Errorf("%s.index must be a non-negative integer", label)
		}
		if rawDecision, found := item["decision"]; !found || string(rawDecision) == "null" || json.Unmarshal(rawDecision, &changes[index].Decision) != nil {
			return Draft{}, fmt.Errorf("%s.decision is invalid", label)
		}
		if rawBody, found := item["body"]; !found || string(rawBody) == "null" || json.Unmarshal(rawBody, &changes[index].Body) != nil {
			return Draft{}, fmt.Errorf("%s.body must be a string", label)
		}
	}
	return ValidateDraft(Draft{Changes: changes})
}
