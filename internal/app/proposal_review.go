package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var ErrProposalNotFound = errors.New("ingest proposal not found")
var ErrProposalNotPending = errors.New("ingest proposal is no longer pending")

type ProposalSourceView struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	SourceURL   *string `json:"sourceUrl"`
	SourceType  string  `json:"sourceType"`
	Summary     string  `json:"summary"`
	ContentHash string  `json:"contentHash"`
}

type ProposalChangeView struct {
	Action          string    `json:"action"`
	PageID          *int64    `json:"pageId,omitempty"`
	Page            wiki.Page `json:"page"`
	Markdown        string    `json:"markdown"`
	SourcePages     []int     `json:"sourcePages,omitempty"`
	SourcePageRange string    `json:"sourcePageRange"`
}

type ProposalReview struct {
	ID             int64                `json:"id"`
	Status         string               `json:"status"`
	CreatedAt      string               `json:"createdAt"`
	ReviewedAt     *string              `json:"reviewedAt"`
	Draft          *ingest.Draft        `json:"draft,omitempty"`
	DraftUpdatedAt *string              `json:"draftUpdatedAt,omitempty"`
	Source         ProposalSourceView   `json:"source"`
	Changes        []ProposalChangeView `json:"changes"`
}

func proposalReview(ctx context.Context, db *catalogue.DB, record catalogue.ProposalRecord) (ProposalReview, error) {
	proposal, err := ingest.ParseStoredProposal(record.ProposalJSON)
	if err != nil {
		return ProposalReview{}, err
	}
	source, err := db.GetSource(ctx, record.SourceID)
	if err != nil {
		return ProposalReview{}, fmt.Errorf("ingest proposal %d has no source record: %w", record.ID, err)
	}
	if proposal.SourceID != source.ID || proposal.ContentHash != source.ContentHash {
		return ProposalReview{}, fmt.Errorf("ingest proposal %d source identity is invalid", record.ID)
	}
	view := ProposalReview{
		ID: record.ID, Status: record.Status, CreatedAt: record.CreatedAt,
		ReviewedAt: record.ReviewedAt, DraftUpdatedAt: record.DraftUpdatedAt,
		Source:  ProposalSourceView{source.ID, source.Title, source.SourceURL, source.SourceType, source.Summary, source.ContentHash},
		Changes: make([]ProposalChangeView, 0, len(proposal.ReviewedChanges)),
	}
	if record.DraftJSON != nil {
		var draft ingest.Draft
		if err := json.Unmarshal([]byte(*record.DraftJSON), &draft); err != nil {
			return ProposalReview{}, fmt.Errorf("invalid stored proposal draft: %w", err)
		}
		validated, err := ingest.ValidateDraft(draft)
		if err != nil {
			return ProposalReview{}, err
		}
		view.Draft = &validated
	}
	for _, change := range proposal.ReviewedChanges {
		pages := wiki.SourcePages(change.Markdown, source.ContentHash)
		view.Changes = append(view.Changes, ProposalChangeView{
			Action: change.Action, PageID: change.PageID, Page: change.Page,
			Markdown: change.Markdown, SourcePages: pages, SourcePageRange: wiki.FormatPageRanges(pages),
		})
	}
	return view, nil
}

func GetProposalReview(ctx context.Context, db *catalogue.DB, id int64) (ProposalReview, error) {
	record, err := db.GetProposal(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ProposalReview{}, fmt.Errorf("%w: %d", ErrProposalNotFound, id)
	}
	if err != nil {
		return ProposalReview{}, err
	}
	return proposalReview(ctx, db, record)
}

func ListProposalReviews(ctx context.Context, db *catalogue.DB, status string) ([]ProposalReview, error) {
	records, err := db.ListProposals(ctx, status)
	if err != nil {
		return nil, err
	}
	views := make([]ProposalReview, 0, len(records))
	for _, record := range records {
		view, err := proposalReview(ctx, db, record)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func RejectProposal(ctx context.Context, db *catalogue.DB, id int64) (ProposalReview, error) {
	record, err := db.GetProposal(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ProposalReview{}, fmt.Errorf("%w: %d", ErrProposalNotFound, id)
	}
	if err != nil {
		return ProposalReview{}, err
	}
	ok, err := db.ReviewProposal(ctx, id, "rejected")
	if err != nil {
		return ProposalReview{}, err
	}
	if !ok {
		return ProposalReview{}, fmt.Errorf("%w: ingest proposal %d is already %s", ErrProposalNotPending, id, record.Status)
	}
	return GetProposalReview(ctx, db, id)
}
