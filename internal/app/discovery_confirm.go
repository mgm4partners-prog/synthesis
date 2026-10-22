package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var sourceMarkerLine = regexp.MustCompile(`<!-- synthesis-source:[a-f0-9]{64} -->`)

func discoveryEvidenceHash(page wiki.Page, sourceIDs []int64) string {
	ids := append([]int64(nil), sourceIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	value := struct {
		Title     string  `json:"title"`
		Type      string  `json:"type"`
		Body      string  `json:"body"`
		SourceIDs []int64 `json:"sourceIds"`
	}{page.Title, page.Type, page.Body, ids}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	sum := sha256.Sum256(bytes.TrimSuffix(data.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

func assertDiscoveryEvidenceCurrent(ctx context.Context, db *catalogue.DB, record catalogue.DiscoveryRecord) error {
	ids, err := storedDiscoveryIDs(record.PageIDsJSON, fmt.Sprintf("Discovery %d page IDs", record.ID), 2, 4)
	if err != nil {
		return err
	}
	var hashes []string
	if json.Unmarshal([]byte(record.PageHashesJSON), &hashes) != nil || len(hashes) != len(ids) {
		return fmt.Errorf("Discovery %d page hashes are invalid", record.ID)
	}
	for i, id := range ids {
		note, err := db.GetNote(ctx, id)
		if err != nil {
			return fmt.Errorf("%w: Discovery %d is stale because its wiki evidence changed", ErrDiscoveryState, record.ID)
		}
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			return fmt.Errorf("%w: Discovery %d is stale because its wiki evidence changed", ErrDiscoveryState, record.ID)
		}
		page, err := wiki.ParsePage(string(content))
		if err != nil {
			return fmt.Errorf("%w: Discovery %d is stale because its wiki evidence changed", ErrDiscoveryState, record.ID)
		}
		sources, err := db.SourcesForNote(ctx, id)
		if err != nil {
			return err
		}
		if len(sources) == 0 {
			return fmt.Errorf("%w: Discovery %d is stale because its wiki evidence changed", ErrDiscoveryState, record.ID)
		}
		sourceIDs := make([]int64, len(sources))
		for j, source := range sources {
			sourceIDs[j] = source.ID
		}
		if !discoveryHash.MatchString(hashes[i]) || discoveryEvidenceHash(page, sourceIDs) != hashes[i] {
			return fmt.Errorf("%w: Discovery %d is stale because its wiki evidence changed", ErrDiscoveryState, record.ID)
		}
	}
	return nil
}

func renderDiscoveryLink(original string, target string, relation wiki.Relationship) (string, error) {
	page, err := wiki.ParsePage(original)
	if err != nil {
		return "", err
	}
	page.Links = append(page.Links, target)
	page.Relationships = append(page.Relationships, relation)
	rendered, err := wiki.RenderPage(page, nil, nil)
	if err != nil {
		return "", err
	}
	lines := []string{}
	for _, line := range strings.Split(original, "\n") {
		if sourceMarkerLine.MatchString(line) {
			lines = append(lines, line)
		}
	}
	if len(lines) > 0 {
		rendered = strings.TrimRight(rendered, "\n") + "\n\n## Sources\n\n" + strings.Join(lines, "\n") + "\n"
	}
	if _, err := wiki.ParsePage(rendered); err != nil {
		return "", err
	}
	return rendered, nil
}

type DiscoveryBatchResult struct {
	Action     string          `json:"action"`
	Reviewed   []DiscoveryView `json:"reviewed"`
	LinksAdded int             `json:"linksAdded"`
	Warnings   []string        `json:"warnings,omitempty"`
}

func discoveryPair(left, right int64) [2]int64 {
	if left > right {
		left, right = right, left
	}
	return [2]int64{left, right}
}

func selectDiscoveryPair(ctx context.Context, db *catalogue.DB, view DiscoveryView, explicit map[[2]int64]bool) ([2]int64, error) {
	for _, requireDifferent := range []bool{true, false} {
		for i := 0; i < len(view.Pages); i++ {
			for j := i + 1; j < len(view.Pages); j++ {
				left, right := view.Pages[i].ID, view.Pages[j].ID
				pair := discoveryPair(left, right)
				if explicit[pair] {
					continue
				}
				if requireDifferent {
					leftSources, err := db.SourcesForNote(ctx, left)
					if err != nil {
						return [2]int64{}, err
					}
					rightSources, err := db.SourcesForNote(ctx, right)
					if err != nil {
						return [2]int64{}, err
					}
					overlap := false
					for _, a := range leftSources {
						for _, b := range rightSources {
							if a.ID == b.ID {
								overlap = true
							}
						}
					}
					if overlap {
						continue
					}
				}
				return [2]int64{left, right}, nil
			}
		}
	}
	return [2]int64{}, nil
}

// ReviewDiscoveryBatch keeps Markdown writes and the catalogue review atomic from
// the caller's perspective. The original bytes are restored if any later step fails.
func ReviewDiscoveryBatch(ctx context.Context, db *catalogue.DB, root, action string, ids []int64) (DiscoveryBatchResult, error) {
	return reviewDiscoveryBatch(ctx, db, root, action, ids, true)
}

func reviewDiscoveryBatch(ctx context.Context, db *catalogue.DB, root, action string, ids []int64, allowExistingPair bool) (out DiscoveryBatchResult, finalErr error) {
	if action != "confirm" && action != "reject" {
		return DiscoveryBatchResult{}, errors.New("invalid discovery batch action")
	}
	if len(ids) == 0 || len(ids) > 500 {
		return DiscoveryBatchResult{}, errors.New("invalid discovery batch size")
	}
	views := make([]DiscoveryView, len(ids))
	records := make([]catalogue.DiscoveryRecord, len(ids))
	for i, id := range ids {
		record, err := db.GetDiscovery(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return DiscoveryBatchResult{}, fmt.Errorf("%w: Discovery %d not found", ErrDiscoveryNotFound, id)
		}
		if err != nil {
			return DiscoveryBatchResult{}, err
		}
		if record.Status != "pending" && record.Status != "investigating" {
			return DiscoveryBatchResult{}, fmt.Errorf("%w: Discovery %d is already %s", ErrDiscoveryState, id, record.Status)
		}
		if action == "confirm" {
			if err := assertDiscoveryEvidenceCurrent(ctx, db, record); err != nil {
				return DiscoveryBatchResult{}, err
			}
		}
		view, err := GetDiscoveryView(ctx, db, id)
		if err != nil {
			return DiscoveryBatchResult{}, err
		}
		records[i], views[i] = record, view
	}
	originals := map[string]string{}
	final := map[string]string{}
	if action == "confirm" {
		notes, err := db.ListNotes(ctx)
		if err != nil {
			return DiscoveryBatchResult{}, err
		}
		semantic, err := db.Links(ctx)
		if err != nil {
			return DiscoveryBatchResult{}, err
		}
		graphNotes := make([]wiki.GraphSourceNote, len(notes))
		byID := map[int64]catalogue.Note{}
		for i, note := range notes {
			graphNotes[i] = wiki.GraphSourceNote{ID: note.ID, Title: note.Title, FilePath: note.FilePath}
			byID[note.ID] = note
		}
		graphLinks := make([]wiki.GraphSemanticLink, len(semantic))
		for i, link := range semantic {
			graphLinks[i] = wiki.GraphSemanticLink{Source: link.Source, Target: link.Target, Similarity: link.Similarity}
		}
		graph := wiki.BuildGraph(graphNotes, graphLinks)
		explicit := map[[2]int64]bool{}
		for _, link := range graph.Links {
			if link.Kind == "explicit" {
				explicit[discoveryPair(link.Source, link.Target)] = true
			}
		}
		for _, view := range views {
			pair, err := selectDiscoveryPair(ctx, db, view, explicit)
			if err != nil {
				return DiscoveryBatchResult{}, err
			}
			if pair[0] == 0 && allowExistingPair {
				pair, err = selectDiscoveryPair(ctx, db, view, map[[2]int64]bool{})
				if err != nil {
					return DiscoveryBatchResult{}, err
				}
			}
			if pair[0] == 0 {
				return DiscoveryBatchResult{}, fmt.Errorf("%w: Discovery %d no longer has an unlinked page pair", ErrDiscoveryState, view.ID)
			}
			explicit[discoveryPair(pair[0], pair[1])] = true
			source, sourceOK := byID[pair[0]]
			target, targetOK := byID[pair[1]]
			if !sourceOK || !targetOK {
				return DiscoveryBatchResult{}, fmt.Errorf("%w: Discovery %d page is no longer available", ErrDiscoveryState, view.ID)
			}
			original, found := originals[source.FilePath]
			if !found {
				data, err := os.ReadFile(source.FilePath)
				if err != nil {
					return DiscoveryBatchResult{}, err
				}
				original = string(data)
				originals[source.FilePath] = original
			}
			current, found := final[source.FilePath]
			if !found {
				current = original
			}
			content, err := renderDiscoveryLink(current, target.Title, wiki.Relationship{Target: target.Title, Type: view.RelationshipType, Explanation: view.Explanation, Significance: view.Significance, PageHashes: view.PageHashes, ConfirmedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")})
			if err != nil {
				return DiscoveryBatchResult{}, err
			}
			final[source.FilePath] = content
		}
		for _, record := range records {
			if err := assertDiscoveryEvidenceCurrent(ctx, db, record); err != nil {
				return DiscoveryBatchResult{}, err
			}
		}
		for path, original := range originals {
			data, err := os.ReadFile(path)
			if err != nil {
				return DiscoveryBatchResult{}, err
			}
			if string(data) != original {
				return DiscoveryBatchResult{}, fmt.Errorf("%w: A wiki page changed while the discovery batch was being prepared", ErrDiscoveryState)
			}
		}
	}
	var operation *vault.PreparedOperation
	committed := false
	paths := make([]string, 0, len(final))
	for path := range final {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	if len(paths) > 0 {
		changes := make([]vault.OperationChange, 0, len(paths))
		for _, path := range paths {
			before, after := originals[path], final[path]
			changes = append(changes, vault.OperationChange{FilePath: path, BeforeContent: &before, AfterContent: &after})
		}
		var err error
		operation, err = vault.PrepareOperationKind(root, "discovery", changes)
		if err != nil {
			return DiscoveryBatchResult{}, err
		}
		defer func() {
			if committed {
				return
			}
			if err := vault.RollbackOperation(operation); err != nil {
				finalErr = errors.Join(finalErr, fmt.Errorf("discovery batch file restoration failed: %w", err))
				return
			}
			if err := vault.CompleteOperation(operation); err != nil {
				finalErr = errors.Join(finalErr, fmt.Errorf("discovery batch recovery cleanup failed: %w", err))
			}
		}()
		// A disconnect cannot interrupt a partially written confirmation.
		ctx = context.WithoutCancel(ctx)
		if err := vault.ApplyOperation(operation); err != nil {
			return DiscoveryBatchResult{}, err
		}
	}
	status := "confirmed"
	if action == "reject" {
		status = "rejected"
	}
	err := db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, id := range ids {
			result, err := conn.ExecContext(ctx, `UPDATE discoveries SET status=?,reviewed_at=datetime('now') WHERE id=? AND status IN ('pending','investigating')`, status, id)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("%w: Discovery %d is no longer reviewable", ErrDiscoveryState, id)
			}
		}
		return nil
	})
	if err != nil {
		return DiscoveryBatchResult{}, err
	}
	committed = true
	reviewed := make([]DiscoveryView, len(ids))
	result := DiscoveryBatchResult{Action: action, Reviewed: reviewed}
	for i, id := range ids {
		view, err := GetDiscoveryView(ctx, db, id)
		if err != nil {
			view = views[i]
			view.Status = status
			if len(result.Warnings) == 0 {
				result.Warnings = append(result.Warnings, "Changes were saved, but discovery details need refreshing")
			}
		}
		reviewed[i] = view
	}
	if action == "confirm" {
		result.LinksAdded = len(views)
	}
	if operation != nil {
		if err := vault.CompleteOperation(operation); err != nil {
			result.Warnings = append(result.Warnings, "Changes were saved, but startup recovery is still pending")
		}
	}
	return result, nil
}

func ConfirmDiscovery(ctx context.Context, db *catalogue.DB, root string, id int64) (DiscoveryBatchResult, error) {
	result, err := reviewDiscoveryBatch(ctx, db, root, "confirm", []int64{id}, false)
	if err != nil {
		return DiscoveryBatchResult{}, err
	}
	return result, nil
}
