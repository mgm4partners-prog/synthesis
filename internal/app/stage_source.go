package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type StagedSource struct {
	Kind     string           `json:"kind"`
	Proposal *ProposalReview  `json:"proposal,omitempty"`
	Created  bool             `json:"created,omitempty"`
	Notes    []SavedSynthesis `json:"notes,omitempty"`
}

type StageEvent func(string, map[string]any)

func emitStage(send StageEvent, stage string, fields map[string]any) {
	if send != nil {
		send(stage, fields)
	}
}

func StageSource(ctx context.Context, db *catalogue.DB, root string, source ingest.Source, active provider.ActiveProviders, client provider.Client, send StageEvent) (StagedSource, error) {
	return stageSource(ctx, db, root, source, active, client, send, 0)
}

func RestageProposal(ctx context.Context, db *catalogue.DB, root string, id int64, active provider.ActiveProviders, client provider.Client, send StageEvent) (ProposalReview, error) {
	record, err := db.GetProposal(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ProposalReview{}, fmt.Errorf("%w: %d", ErrProposalNotFound, id)
	}
	if err != nil {
		return ProposalReview{}, err
	}
	if record.Status != "pending" {
		return ProposalReview{}, fmt.Errorf("%w: ingest proposal %d is already %s", ErrProposalNotPending, id, record.Status)
	}
	source, err := db.GetSource(ctx, record.SourceID)
	if err != nil {
		return ProposalReview{}, fmt.Errorf("Ingest proposal %d has no source record", id)
	}
	archived, err := vault.LoadArchivedSource(root, source.ContentHash)
	if err != nil {
		return ProposalReview{}, err
	}
	input := ingest.Source{Title: archived.Title, Transcript: archived.Transcript, SourceURL: archived.SourceURL, SourceType: archived.SourceType, PageCount: archived.PageCount, PageSpans: archived.PageSpans}
	if archived.OriginalFile != nil {
		input.OriginalFile = *archived.OriginalFile
	}
	result, err := stageSource(ctx, db, root, input, active, client, send, id)
	if err != nil {
		return ProposalReview{}, err
	}
	if result.Kind == "already-applied" {
		return ProposalReview{}, fmt.Errorf("%w: ingest proposal %d source is already applied", ErrProposalNotPending, id)
	}
	if result.Proposal == nil {
		return ProposalReview{}, errors.New("reprocessed proposal was not stored")
	}
	return *result.Proposal, nil
}

func stageSource(ctx context.Context, db *catalogue.DB, root string, source ingest.Source, active provider.ActiveProviders, client provider.Client, send StageEvent, replaceID int64) (StagedSource, error) {
	hash := vault.SourceHash(source)
	known, err := db.GetSourceByHash(ctx, hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return StagedSource{}, err
	}
	if err == nil {
		_, path, _, err := vault.PersistSource(root, source, known.Summary)
		if err != nil {
			return StagedSource{}, err
		}
		if filepath.Clean(path) != filepath.Clean(known.FilePath) {
			return StagedSource{}, fmt.Errorf("Source %s has a conflicting file path", hash)
		}
		notes, err := db.NotesForSource(ctx, known.ID)
		if err != nil {
			return StagedSource{}, err
		}
		if len(notes) > 0 {
			result := StagedSource{Kind: "already-applied", Notes: make([]SavedSynthesis, 0, len(notes))}
			for _, note := range notes {
				result.Notes = append(result.Notes, SavedSynthesis{ID: note.ID, Title: note.Title})
			}
			emitStage(send, "source_exists", map[string]any{"title": known.Title, "noteCount": len(notes)})
			return result, nil
		}
		if pending, err := db.GetProposalForSource(ctx, known.ID); err == nil {
			if replaceID == 0 {
				view, err := proposalReview(ctx, db, pending)
				return StagedSource{Kind: "proposal", Proposal: &view}, err
			}
			if pending.ID != replaceID {
				return StagedSource{}, fmt.Errorf("%w: ingest proposal %d is no longer pending", ErrProposalNotPending, replaceID)
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return StagedSource{}, err
		}
	}
	schema, err := wiki.EnsureSchema(root)
	if err != nil {
		return StagedSource{}, err
	}
	if source.SourceType == "pdf" && source.PageCount < 1 {
		return StagedSource{}, errors.New("PDF source page count is invalid")
	}
	emitStage(send, "extracting", nil)
	pageCount := 0
	if source.SourceType == "pdf" {
		pageCount = source.PageCount
	}
	distilled, err := ingest.Distil(ctx, client, active, source.Transcript, schema, pageCount)
	if err != nil {
		return StagedSource{}, err
	}
	emitStage(send, "distilled", map[string]any{"noteCount": len(distilled.Notes)})
	hash, rawPath, summary, err := vault.PersistSource(root, source, distilled.Summary)
	if err != nil {
		return StagedSource{}, err
	}
	if known.ID == 0 {
		known, err = db.InsertSource(ctx, hash, source.Title, source.SourceURL, source.SourceType, rawPath, summary)
		if err != nil {
			return StagedSource{}, err
		}
	}
	candidateByID := map[int64]ingest.IntegrationCandidate{}
	candidateOrder := []int64{}
	for _, note := range distilled.Notes {
		candidates, err := db.FindIntegrationCandidateDetails(ctx, note.Title+"\n"+note.Body, 8)
		if err != nil {
			return StagedSource{}, err
		}
		for _, candidate := range candidates {
			if len(candidateOrder) >= 40 {
				break
			}
			if _, found := candidateByID[candidate.ID]; !found {
				candidateByID[candidate.ID] = ingest.IntegrationCandidate{ID: candidate.ID, Title: candidate.Title, Body: candidate.Body}
				candidateOrder = append(candidateOrder, candidate.ID)
			}
		}
	}
	existing := make([]ingest.IntegrationCandidate, 0, len(candidateOrder))
	for _, id := range candidateOrder {
		existing = append(existing, candidateByID[id])
	}
	emitStage(send, "integrating", map[string]any{"noteCount": len(distilled.Notes), "candidateCount": len(existing)})
	decisions, err := ingest.Integrate(ctx, client, active, distilled.Notes, existing, schema)
	if err != nil {
		return StagedSource{}, err
	}
	canonicalTitles := map[string]string{}
	for index, note := range distilled.Notes {
		title := note.Title
		if decisions[index].Action != "new" {
			title = candidateByID[decisions[index].ExistingID].Title
		}
		canonicalTitles[strings.ToLower(note.Title)] = title
	}
	resolved := make([]ingest.DistilNote, len(distilled.Notes))
	for index, note := range distilled.Notes {
		links := make([]string, len(note.Links))
		for at, link := range note.Links {
			if canonical := canonicalTitles[strings.ToLower(link)]; canonical != "" {
				links[at] = canonical
			} else {
				links[at] = link
			}
		}
		note.Links = links
		page, err := wiki.ValidatePage(note.Page)
		if err != nil {
			return StagedSource{}, err
		}
		note.Page = page
		resolved[index] = note
	}
	type updateGroup struct {
		ID     int64
		Action string
		Notes  []ingest.DistilNote
	}
	groups := []updateGroup{}
	groupIndex := map[int64]int{}
	changes := []ingest.ProposalChange{}
	writes := []proposedWrite{}
	for index, note := range resolved {
		decision := decisions[index]
		if decision.Action == "new" {
			ref := wiki.SourceReference{Title: source.Title, URL: source.SourceURL, ContentHash: hash, Pages: note.SourcePages}
			markdown, err := wiki.RenderPage(note.Page, []wiki.SourceReference{ref}, nil)
			if err != nil {
				return StagedSource{}, err
			}
			changes = append(changes, ingest.ProposalChange{Action: "new", Markdown: markdown})
			writes = append(writes, proposedWrite{Action: "new", Page: note.Page})
			continue
		}
		at, found := groupIndex[decision.ExistingID]
		if !found {
			at = len(groups)
			groupIndex[decision.ExistingID] = at
			groups = append(groups, updateGroup{ID: decision.ExistingID, Action: decision.Action})
		}
		groups[at].Notes = append(groups[at].Notes, note)
		if decision.Action == "contradict" {
			groups[at].Action = "contradict"
		}
	}
	updates := []ingest.ProposalChange{}
	updateWrites := []proposedWrite{}
	for index, group := range groups {
		note, err := db.GetNote(ctx, group.ID)
		if err != nil {
			return StagedSource{}, err
		}
		emitStage(send, "rewriting", map[string]any{"current": index + 1, "total": len(groups), "title": note.Title})
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			return StagedSource{}, err
		}
		original, err := wiki.ParsePage(string(content))
		if err != nil {
			return StagedSource{}, err
		}
		rewritten, err := ingest.RewritePage(ctx, client, active, original, group.Notes, group.Action, schema)
		if err != nil {
			return StagedSource{}, err
		}
		pages := []int{}
		seenPages := map[int]bool{}
		for _, incoming := range group.Notes {
			for _, page := range incoming.SourcePages {
				if !seenPages[page] {
					pages = append(pages, page)
					seenPages[page] = true
				}
			}
		}
		sort.Ints(pages)
		refs, err := sourceReferences(ctx, db, note.ID, string(content), known, pages)
		if err != nil {
			return StagedSource{}, err
		}
		markdown, err := wiki.RenderPage(rewritten, refs, nil)
		if err != nil {
			return StagedSource{}, err
		}
		updated, err := wiki.ParsePage(markdown)
		if err != nil || updated.Title != note.Title || updated.Type != original.Type {
			return StagedSource{}, fmt.Errorf("Rewritten wiki page title or type changed from %q", note.Title)
		}
		baseHash := shaText(string(content))
		updates = append(updates, ingest.ProposalChange{Action: group.Action, PageID: &note.ID, BaseContentHash: &baseHash, Markdown: markdown})
		updateWrites = append(updateWrites, proposedWrite{Action: group.Action, Page: rewritten})
	}
	changes = append(updates, changes...)
	writes = append(updateWrites, writes...)
	if err := validateProposalLinks(ctx, db, writes); err != nil {
		return StagedSource{}, err
	}
	proposalJSON, err := ingest.SerialiseProposal(ingest.Proposal{Version: 1, SourceID: known.ID, ContentHash: hash, Changes: changes})
	if err != nil {
		return StagedSource{}, err
	}
	proposalID := replaceID
	if replaceID == 0 {
		proposalID, err = db.AddProposal(ctx, known.ID, proposalJSON)
		if err != nil {
			return StagedSource{}, err
		}
	} else {
		updated, err := db.ReplacePendingProposal(ctx, replaceID, proposalJSON)
		if err != nil {
			return StagedSource{}, err
		}
		if !updated {
			return StagedSource{}, fmt.Errorf("%w: ingest proposal %d is no longer pending", ErrProposalNotPending, replaceID)
		}
	}
	view, err := GetProposalReview(ctx, db, proposalID)
	if err != nil {
		return StagedSource{}, err
	}
	return StagedSource{Kind: "proposal", Proposal: &view, Created: true}, nil
}
