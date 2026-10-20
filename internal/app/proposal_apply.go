package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var ErrProposalStale = errors.New("ingest proposal is stale")
var ErrProposalApproval = errors.New("invalid ingest proposal approval")
var ErrInvalidWikiLink = errors.New("invalid wiki link")

type AppliedProposal struct {
	Notes           []SavedSynthesis `json:"notes"`
	NewCount        int              `json:"newCount"`
	MergeCount      int              `json:"mergeCount"`
	ContradictCount int              `json:"contradictCount"`
	TouchedIDs      []int64          `json:"touchedIds"`
	HistoryID       string           `json:"historyId"`
	Warnings        []string         `json:"-"`
}

type proposedWrite struct {
	Action string
	Page   wiki.Page
	Path   string
	Before *string
	After  string
	NoteID int64
	Vector []byte
}

type automaticApproval struct {
	BatchID    string
	Active     provider.ActiveProviders
	Client     provider.Client
	Dimensions int
	Send       StageEvent
}

func shaText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func allocateProposalPath(ctx context.Context, db *catalogue.DB, root, title string, reserved map[string]bool) (string, error) {
	base := pageSlug(title)
	for suffix := 1; suffix <= 10_000; suffix++ {
		name := base + ".md"
		if suffix > 1 {
			name = fmt.Sprintf("%s-%d.md", base, suffix)
		}
		path := filepath.Join(root, "notes", name)
		if reserved[path] {
			continue
		}
		if _, err := db.GetNoteByPath(ctx, path); err == nil {
			continue
		} else if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			reserved[path] = true
			return path, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("Could not allocate a unique filename for note: %s", title)
}

func sourceReferences(ctx context.Context, db *catalogue.DB, noteID int64, markdown string, current catalogue.Source, currentPages []int) ([]wiki.SourceReference, error) {
	provenance, err := db.SourcesForNote(ctx, noteID)
	if err != nil {
		return nil, err
	}
	refs := []wiki.SourceReference{}
	index := map[string]int{}
	add := func(source catalogue.Source) {
		pages := wiki.SourcePages(markdown, source.ContentHash)
		if source.ContentHash == current.ContentHash {
			pages = append(pages, currentPages...)
		}
		if at, found := index[source.ContentHash]; found {
			seen := map[int]bool{}
			for _, page := range refs[at].Pages {
				seen[page] = true
			}
			for _, page := range pages {
				if !seen[page] {
					refs[at].Pages = append(refs[at].Pages, page)
				}
			}
			return
		}
		ref := wiki.SourceReference{Title: source.Title, ContentHash: source.ContentHash, Pages: pages}
		if source.SourceURL != nil {
			ref.URL = *source.SourceURL
		}
		index[source.ContentHash] = len(refs)
		refs = append(refs, ref)
	}
	for _, source := range provenance {
		add(source)
	}
	add(current)
	return refs, nil
}

func validateProposalLinks(ctx context.Context, db *catalogue.DB, writes []proposedWrite) error {
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return err
	}
	titles := map[string]int{}
	for _, note := range notes {
		titles[strings.ToLower(note.Title)]++
	}
	for _, write := range writes {
		if write.Action == "new" {
			key := strings.ToLower(write.Page.Title)
			if titles[key] != 0 {
				return fmt.Errorf("%w: proposed page title %q is already in use", ErrInvalidWikiLink, write.Page.Title)
			}
			titles[key] = 1
		}
	}
	for _, write := range writes {
		for _, link := range write.Page.Links {
			if titles[strings.ToLower(link)] != 1 {
				return fmt.Errorf("%w: wiki link %q on %q has %d targets; expected exactly one", ErrInvalidWikiLink, link, write.Page.Title, titles[strings.ToLower(link)])
			}
		}
	}
	return nil
}

func ApproveProposal(ctx context.Context, db *catalogue.DB, root string, id int64, approval ingest.Approval) (out AppliedProposal, finalErr error) {
	return approveProposal(ctx, db, root, id, approval, nil)
}

func ApproveProposalAutomatic(ctx context.Context, db *catalogue.DB, root string, id int64, batchID string, active provider.ActiveProviders, client provider.Client, dimensions int, send StageEvent) (AppliedProposal, error) {
	record, err := db.GetProposal(ctx, id)
	if err != nil {
		return AppliedProposal{}, err
	}
	proposal, err := ingest.ParseStoredProposal(record.ProposalJSON)
	if err != nil {
		return AppliedProposal{}, err
	}
	changes := make([]ingest.ApprovalChange, len(proposal.Changes))
	for i := range changes {
		changes[i] = ingest.ApprovalChange{Index: i}
	}
	return approveProposal(ctx, db, root, id, ingest.Approval{Changes: &changes}, &automaticApproval{BatchID: batchID, Active: active, Client: client, Dimensions: dimensions, Send: send})
}

func approveProposal(ctx context.Context, db *catalogue.DB, root string, id int64, approval ingest.Approval, automatic *automaticApproval) (out AppliedProposal, finalErr error) {
	record, err := db.GetProposal(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return AppliedProposal{}, fmt.Errorf("%w: %d", ErrProposalNotFound, id)
	}
	if err != nil {
		return AppliedProposal{}, err
	}
	if record.Status != "pending" {
		return AppliedProposal{}, fmt.Errorf("%w: ingest proposal %d is already %s", ErrProposalNotPending, id, record.Status)
	}
	proposal, err := ingest.ParseStoredProposal(record.ProposalJSON)
	if err != nil {
		return AppliedProposal{}, err
	}
	source, err := db.GetSource(ctx, record.SourceID)
	if err != nil || proposal.SourceID != source.ID || proposal.ContentHash != source.ContentHash {
		return AppliedProposal{}, fmt.Errorf("ingest proposal %d source identity is invalid", id)
	}
	approval, err = ingest.ValidateApproval(approval, true)
	if err != nil {
		return AppliedProposal{}, fmt.Errorf("%w: %v", ErrProposalApproval, err)
	}
	selected := map[int]bool{}
	for _, change := range *approval.Changes {
		if change.Index >= len(proposal.Changes) {
			return AppliedProposal{}, fmt.Errorf("%w: ingest proposal approval index %d is out of range", ErrProposalApproval, change.Index)
		}
		selected[change.Index] = true
	}
	excludedTitles := map[string]bool{}
	for index, change := range proposal.ReviewedChanges {
		if change.Action == "new" && !selected[index] {
			excludedTitles[strings.ToLower(change.Page.Title)] = true
		}
	}
	writes := make([]proposedWrite, 0, len(*approval.Changes))
	reserved := map[string]bool{}
	for _, request := range *approval.Changes {
		change := proposal.ReviewedChanges[request.Index]
		page := change.Page
		if request.Body != nil {
			page.Body = *request.Body
		}
		links := []string{}
		for _, link := range page.Links {
			if !excludedTitles[strings.ToLower(link)] {
				links = append(links, link)
			}
		}
		page.Links = links
		page, err = wiki.ValidatePage(page)
		if err != nil {
			return AppliedProposal{}, fmt.Errorf("%w: ingest proposal change %d is invalid: %v", ErrProposalApproval, request.Index+1, err)
		}
		write := proposedWrite{Action: change.Action, Page: page}
		if change.Action == "new" {
			if _, err := db.GetNoteByExactTitle(ctx, page.Title); err == nil {
				return AppliedProposal{}, fmt.Errorf("%w: a wiki page titled %q now exists", ErrProposalStale, page.Title)
			} else if !errors.Is(err, sql.ErrNoRows) {
				return AppliedProposal{}, err
			}
			write.Path, err = allocateProposalPath(ctx, db, root, page.Title, reserved)
		} else {
			if change.PageID == nil || change.BaseContentHash == nil {
				return AppliedProposal{}, errors.New("stored proposal has no target identity")
			}
			note, getErr := db.GetNote(ctx, *change.PageID)
			if errors.Is(getErr, sql.ErrNoRows) {
				return AppliedProposal{}, fmt.Errorf("%w: target wiki page %d no longer exists", ErrProposalStale, *change.PageID)
			}
			if getErr != nil {
				return AppliedProposal{}, getErr
			}
			content, readErr := os.ReadFile(note.FilePath)
			if readErr != nil {
				return AppliedProposal{}, readErr
			}
			before := string(content)
			if shaText(before) != *change.BaseContentHash {
				return AppliedProposal{}, fmt.Errorf("%w: wiki page %q changed after this proposal was created", ErrProposalStale, note.Title)
			}
			current, parseErr := wiki.ParsePage(before)
			if parseErr != nil || page.Title != note.Title || page.Type != current.Type {
				return AppliedProposal{}, fmt.Errorf("%w: rewritten wiki page title or type changed", ErrProposalApproval)
			}
			write.NoteID, write.Path, write.Before = note.ID, note.FilePath, &before
		}
		if err != nil {
			return AppliedProposal{}, err
		}
		var refs []wiki.SourceReference
		if write.Action == "new" {
			ref := wiki.SourceReference{Title: source.Title, ContentHash: source.ContentHash, Pages: wiki.SourcePages(change.Markdown, source.ContentHash)}
			if source.SourceURL != nil {
				ref.URL = *source.SourceURL
			}
			refs = []wiki.SourceReference{ref}
		} else {
			refs, err = sourceReferences(ctx, db, write.NoteID, change.Markdown, source, nil)
			if err != nil {
				return AppliedProposal{}, err
			}
		}
		write.After, err = wiki.RenderPage(page, refs, nil)
		if err != nil {
			return AppliedProposal{}, fmt.Errorf("%w: ingest proposal change %d is invalid: %v", ErrProposalApproval, request.Index+1, err)
		}
		writes = append(writes, write)
	}
	if err := validateProposalLinks(ctx, db, writes); err != nil {
		return AppliedProposal{}, err
	}
	reviewMode := "manual"
	var batchID *string
	if automatic != nil {
		reviewMode, batchID = "automatic", &automatic.BatchID
		identity, err := provider.EmbeddingIdentity(automatic.Active.Embedding.APIBase, automatic.Active.Embedding.Model, automatic.Dimensions)
		if err != nil {
			return AppliedProposal{}, err
		}
		if _, err := db.ActivateSemanticIndex(ctx, identity); err != nil {
			return AppliedProposal{}, err
		}
		emitStage(automatic.Send, "embedding", nil)
		for i := range writes {
			vector, err := automatic.Client.Embed(ctx, automatic.Active.Embedding.APIBase, automatic.Active.Embedding.APIKey, automatic.Active.Embedding.Model, writes[i].Page.Title+"\n"+writes[i].Page.Body, "document", automatic.Dimensions)
			if err != nil {
				return AppliedProposal{}, err
			}
			writes[i].Vector, err = catalogue.VectorBytes(vector)
			if err != nil {
				return AppliedProposal{}, err
			}
		}
	}
	historyChanges := make([]vault.IngestHistoryInputChange, 0, len(writes))
	operationChanges := make([]vault.OperationChange, 0, len(writes)*2+1)
	for _, write := range writes {
		historyChanges = append(historyChanges, vault.IngestHistoryInputChange{Action: write.Action, PageTitle: write.Page.Title, FilePath: write.Path, BeforeContent: write.Before, AfterContent: write.After})
		after := write.After
		operationChanges = append(operationChanges, vault.OperationChange{FilePath: write.Path, BeforeContent: write.Before, AfterContent: &after})
	}
	history, err := vault.PrepareIngestHistory(root, id, source.ContentHash, source.Title, reviewMode, batchID, historyChanges)
	if err != nil {
		return AppliedProposal{}, err
	}
	for _, file := range history.Files {
		content := file.Content
		operationChanges = append(operationChanges, vault.OperationChange{FilePath: file.FilePath, AfterContent: &content})
	}
	operation, err := vault.PrepareOperation(root, operationChanges)
	if err != nil {
		return AppliedProposal{}, err
	}
	// Once a journal exists, finish or roll back the atomic apply even if the
	// browser disconnects.
	ctx = context.WithoutCancel(ctx)
	committed := false
	defer func() {
		if !committed {
			rollbackErr := vault.RollbackOperation(operation)
			if rollbackErr != nil {
				finalErr = fmt.Errorf("wiki update failed and file restoration failed: %v: %w", rollbackErr, finalErr)
				return
			}
			if cleanupErr := vault.CompleteOperation(operation); cleanupErr != nil {
				finalErr = fmt.Errorf("wiki update failed and recovery cleanup failed: %v: %w", cleanupErr, finalErr)
			}
		}
	}()
	if err := vault.ApplyOperation(operation); err != nil {
		return AppliedProposal{}, err
	}
	result := AppliedProposal{Notes: make([]SavedSynthesis, 0, len(writes)), TouchedIDs: make([]int64, 0, len(writes)), HistoryID: history.Manifest.HistoryID}
	err = db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, write := range writes {
			noteID := write.NoteID
			if write.Action == "new" {
				storedPath, err := db.StorePath(write.Path)
				if err != nil {
					return err
				}
				inserted, err := conn.ExecContext(ctx, `INSERT INTO notes(title, file_path, source_url, source_type) VALUES(?,?,?,?)`, write.Page.Title, storedPath, source.SourceURL, source.SourceType)
				if err != nil {
					return err
				}
				noteID, err = inserted.LastInsertId()
				if err != nil {
					return err
				}
				result.NewCount++
			} else if write.Action == "merge" {
				result.MergeCount++
			} else {
				result.ContradictCount++
			}
			if _, err := conn.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid = ?`, noteID); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO notes_fts(rowid,title,content) VALUES(?,?,?)`, noteID, write.Page.Title, write.Page.Body); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `DELETE FROM embeddings WHERE note_id = ?`, noteID); err != nil {
				return err
			}
			if len(write.Vector) > 0 {
				if _, err := conn.ExecContext(ctx, `INSERT INTO embeddings(note_id, vector) VALUES(?,?)`, noteID, write.Vector); err != nil {
					return err
				}
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO note_sources(note_id,source_id,action) VALUES(?,?,?) ON CONFLICT(note_id,source_id) DO UPDATE SET action=excluded.action`, noteID, source.ID, write.Action); err != nil {
				return err
			}
			result.Notes = append(result.Notes, SavedSynthesis{ID: noteID, Title: write.Page.Title})
			result.TouchedIDs = append(result.TouchedIDs, noteID)
		}
		updated, err := conn.ExecContext(ctx, `UPDATE ingest_proposals SET status='approved', reviewed_at=datetime('now'), draft_json=NULL, draft_updated_at=NULL WHERE id=? AND status='pending'`, id)
		if err != nil {
			return err
		}
		count, err := updated.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("%w: ingest proposal %d is no longer pending", ErrProposalNotPending, id)
		}
		_, err = conn.ExecContext(ctx, `DELETE FROM links`)
		return err
	})
	if err != nil {
		return AppliedProposal{}, err
	}
	committed = true
	if err := RebuildWikiIndex(ctx, db, root); err != nil {
		result.Warnings = append(result.Warnings, "Changes were saved, but the wiki index needs rebuilding")
	} else {
		logChanges := make([]wiki.LogChange, len(writes))
		for i, write := range writes {
			action := "update"
			if write.Action == "new" {
				action = "create"
			}
			if write.Action == "contradict" {
				action = "contradict"
			}
			logChanges[i] = wiki.LogChange{Action: action, PageTitle: write.Page.Title, PageType: write.Page.Type}
		}
		if err := AppendWikiLog(root, wiki.LogEntry{Operation: "ingest", Subject: source.Title, ContentHash: source.ContentHash, Changes: logChanges}); err != nil {
			result.Warnings = append(result.Warnings, "Changes were saved, but the wiki index needs rebuilding")
		}
	}
	if err := vault.CompleteOperation(operation); err != nil {
		result.Warnings = append(result.Warnings, "Changes were saved, but startup recovery is still pending")
	}
	return result, nil
}
