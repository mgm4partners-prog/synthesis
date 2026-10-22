package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var ErrProposalPreview = errors.New("invalid ingest proposal preview")

type ReviewDiffLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type ProposalPreview struct {
	CurrentHTML string           `json:"currentHtml"`
	Diff        []ReviewDiffLine `json:"diff"`
}

// ReviewTextDiff uses the existing 25,600-comparison LCS budget.
// Large inputs remain reviewable as a complete removal followed by additions.
func ReviewTextDiff(beforeValue, afterValue string) []ReviewDiffLine {
	lines := func(value string) []string {
		return strings.Split(strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n"), "\n")
	}
	before, after := lines(beforeValue), lines(afterValue)
	result := make([]ReviewDiffLine, 0, len(before)+len(after))
	if len(before) > 25_600/len(after) {
		for _, text := range before {
			result = append(result, ReviewDiffLine{"remove", text})
		}
		for _, text := range after {
			result = append(result, ReviewDiffLine{"add", text})
		}
		return result
	}
	width := len(after) + 1
	lengths := make([]uint16, (len(before)+1)*width)
	for left := len(before) - 1; left >= 0; left-- {
		for right := len(after) - 1; right >= 0; right-- {
			if before[left] == after[right] {
				lengths[left*width+right] = lengths[(left+1)*width+right+1] + 1
			} else {
				lengths[left*width+right] = max(lengths[(left+1)*width+right], lengths[left*width+right+1])
			}
		}
	}
	left, right := 0, 0
	for left < len(before) || right < len(after) {
		switch {
		case left < len(before) && right < len(after) && before[left] == after[right]:
			result = append(result, ReviewDiffLine{"same", before[left]})
			left++
			right++
		case right < len(after) && (left >= len(before) || lengths[left*width+right+1] >= lengths[(left+1)*width+right]):
			result = append(result, ReviewDiffLine{"add", after[right]})
			right++
		default:
			result = append(result, ReviewDiffLine{"remove", before[left]})
			left++
		}
	}
	return result
}

func PreviewProposalChange(ctx context.Context, db *catalogue.DB, id int64, index int, body string) (ProposalPreview, error) {
	draft, err := ingest.ValidateDraft(ingest.Draft{Changes: []ingest.DraftChange{{Index: index, Decision: "pending", Body: body}}})
	if err != nil {
		return ProposalPreview{}, fmt.Errorf("%w: %s", ErrProposalPreview, err)
	}
	record, err := db.GetProposal(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ProposalPreview{}, fmt.Errorf("%w: %d", ErrProposalNotFound, id)
	}
	if err != nil {
		return ProposalPreview{}, err
	}
	if record.Status != "pending" {
		return ProposalPreview{}, fmt.Errorf("%w: ingest proposal %d is already %s", ErrProposalNotPending, id, record.Status)
	}
	proposal, err := ingest.ParseStoredProposal(record.ProposalJSON)
	if err != nil {
		return ProposalPreview{}, err
	}
	source, err := db.GetSource(ctx, record.SourceID)
	if err != nil {
		return ProposalPreview{}, err
	}
	if proposal.SourceID != source.ID || proposal.ContentHash != source.ContentHash {
		return ProposalPreview{}, fmt.Errorf("ingest proposal %d source identity is invalid", id)
	}
	if index >= len(proposal.ReviewedChanges) {
		return ProposalPreview{}, fmt.Errorf("%w: change index is out of range", ErrProposalPreview)
	}
	change := proposal.ReviewedChanges[index]
	before := ""
	if change.PageID != nil {
		note, err := db.GetNote(ctx, *change.PageID)
		if errors.Is(err, sql.ErrNoRows) {
			return ProposalPreview{}, fmt.Errorf("%w: target wiki page no longer exists", ErrProposalStale)
		}
		if err != nil {
			return ProposalPreview{}, err
		}
		content, err := os.ReadFile(note.FilePath)
		if errors.Is(err, os.ErrNotExist) {
			return ProposalPreview{}, fmt.Errorf("%w: target wiki page no longer exists", ErrProposalStale)
		}
		if err != nil {
			return ProposalPreview{}, err
		}
		if change.BaseContentHash == nil || shaText(string(content)) != *change.BaseContentHash {
			return ProposalPreview{}, fmt.Errorf("%w: target wiki page changed after staging", ErrProposalStale)
		}
		page, err := wiki.ParsePage(string(content))
		if err != nil {
			return ProposalPreview{}, err
		}
		before = page.Body
	}
	if err := ctx.Err(); err != nil {
		return ProposalPreview{}, err
	}
	html, err := wiki.RenderHTML(before)
	if err != nil {
		return ProposalPreview{}, err
	}
	return ProposalPreview{CurrentHTML: html, Diff: ReviewTextDiff(before, draft.Changes[0].Body)}, nil
}
