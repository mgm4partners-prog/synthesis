package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

type IngestHistoryInputChange struct {
	Action        string
	PageTitle     string
	FilePath      string
	BeforeContent *string
	AfterContent  string
}

type PreparedHistory struct {
	Directory string
	Manifest  HistoryManifest
	Files     []struct {
		FilePath string
		Content  string
	}
}

func historyHash(content string) string {
	hash := sha256.Sum256([]byte(content))
	return hex.EncodeToString(hash[:])
}

func PrepareIngestHistory(root string, proposalID int64, sourceHash, sourceTitle, reviewMode string, batchID *string, input []IngestHistoryInputChange) (PreparedHistory, error) {
	historyID, err := newUUID()
	if err != nil {
		return PreparedHistory{}, err
	}
	appliedAt := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	safeTimestamp := strings.NewReplacer(":", "-", ".", "-").Replace(appliedAt)
	directory := filepath.Join(root, "history", fmt.Sprintf("%s-proposal-%d-%s", safeTimestamp, proposalID, historyID))
	prepared := PreparedHistory{Directory: directory, Files: make([]struct{ FilePath, Content string }, 0, len(input)+1)}
	changes := make([]HistoryChange, 0, len(input))
	for index, entry := range input {
		relative, err := filepath.Rel(root, entry.FilePath)
		if err != nil {
			return PreparedHistory{}, err
		}
		notePath := filepath.ToSlash(relative)
		if !historyNotePath.MatchString(notePath) {
			return PreparedHistory{}, errors.New("Ingest history note path must be inside vault notes/")
		}
		change := HistoryChange{Action: entry.Action, PageTitle: entry.PageTitle, NotePath: notePath, AfterHash: historyHash(entry.AfterContent)}
		if entry.Action != "new" {
			if entry.BeforeContent == nil {
				return PreparedHistory{}, errors.New("Updated history pages require prior content")
			}
			revision := fmt.Sprintf("before/%03d.md", index)
			beforeHash := historyHash(*entry.BeforeContent)
			change.BeforeRevision = &revision
			change.BeforeHash = &beforeHash
			prepared.Files = append(prepared.Files, struct{ FilePath, Content string }{filepath.Join(directory, filepath.FromSlash(revision)), *entry.BeforeContent})
		}
		changes = append(changes, change)
	}
	manifest, err := ValidateHistoryManifest(HistoryManifest{
		FormatVersion: 1, HistoryID: historyID, Operation: "ingest", ProposalID: proposalID,
		SourceHash: sourceHash, SourceTitle: sourceTitle, AppliedAt: appliedAt,
		ReviewMode: reviewMode, BatchID: batchID, Changes: changes,
	})
	if err != nil {
		return PreparedHistory{}, err
	}
	content, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return PreparedHistory{}, err
	}
	prepared.Manifest = manifest
	prepared.Files = append(prepared.Files, struct{ FilePath, Content string }{filepath.Join(directory, "manifest.json"), string(content) + "\n"})
	return prepared, nil
}
