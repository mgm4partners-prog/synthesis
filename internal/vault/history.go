package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

type HistoryChange struct {
	Action         string  `json:"action"`
	PageTitle      string  `json:"pageTitle"`
	NotePath       string  `json:"notePath"`
	BeforeRevision *string `json:"beforeRevision,omitempty"`
	BeforeHash     *string `json:"beforeHash,omitempty"`
	AfterHash      string  `json:"afterHash"`
}

type HistoryManifest struct {
	FormatVersion int             `json:"formatVersion"`
	HistoryID     string          `json:"historyId"`
	Operation     string          `json:"operation"`
	ProposalID    int64           `json:"proposalId"`
	SourceHash    string          `json:"sourceHash"`
	SourceTitle   string          `json:"sourceTitle"`
	AppliedAt     string          `json:"appliedAt"`
	ReviewMode    string          `json:"reviewMode"`
	BatchID       *string         `json:"batchId,omitempty"`
	Changes       []HistoryChange `json:"changes"`
}

var historyNotePath = regexp.MustCompile(`^notes/[^/]+\.md$`)
var beforeRevisionPath = regexp.MustCompile(`^before/\d{3}\.md$`)

func historyText(value, label string, max int) error {
	if strings.TrimSpace(value) == "" || len(utf16.Encode([]rune(value))) > max {
		return fmt.Errorf("%s is invalid", label)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s is invalid", label)
		}
	}
	return nil
}

func ValidateHistoryManifest(manifest HistoryManifest) (HistoryManifest, error) {
	if manifest.FormatVersion != 1 || manifest.Operation != "ingest" {
		return HistoryManifest{}, errors.New("Ingest history manifest version or operation is invalid")
	}
	if !uuidPattern.MatchString(manifest.HistoryID) {
		return HistoryManifest{}, errors.New("Ingest history historyId must be a UUID")
	}
	if manifest.ProposalID < 1 || manifest.ProposalID > 9_007_199_254_740_991 {
		return HistoryManifest{}, errors.New("Ingest history proposalId must be a positive integer")
	}
	if !shaPattern.MatchString(manifest.SourceHash) {
		return HistoryManifest{}, errors.New("Ingest history sourceHash must be a SHA-256 digest")
	}
	if err := historyText(manifest.SourceTitle, "Ingest history sourceTitle", 500); err != nil {
		return HistoryManifest{}, err
	}
	if err := historyText(manifest.AppliedAt, "Ingest history appliedAt", 40); err != nil {
		return HistoryManifest{}, err
	}
	if !isoPattern.MatchString(manifest.AppliedAt) {
		return HistoryManifest{}, errors.New("Ingest history appliedAt must be an ISO UTC timestamp")
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", manifest.AppliedAt); err != nil {
		return HistoryManifest{}, errors.New("Ingest history appliedAt must be an ISO UTC timestamp")
	}
	if manifest.ReviewMode == "" {
		manifest.ReviewMode = "manual"
	}
	if manifest.ReviewMode != "manual" && manifest.ReviewMode != "automatic" {
		return HistoryManifest{}, errors.New("Ingest history reviewMode is invalid")
	}
	if manifest.ReviewMode == "automatic" {
		if manifest.BatchID == nil || !uuidPattern.MatchString(*manifest.BatchID) {
			return HistoryManifest{}, errors.New("Ingest history batchId must be a UUID")
		}
	} else if manifest.BatchID != nil {
		return HistoryManifest{}, errors.New("Manual ingest history must not have a batchId")
	}
	if len(manifest.Changes) == 0 || len(manifest.Changes) > 10_000 {
		return HistoryManifest{}, errors.New("Ingest history changes must be a non-empty bounded array")
	}
	seen := map[string]bool{}
	for index, change := range manifest.Changes {
		label := fmt.Sprintf("Ingest history changes[%d]", index)
		if change.Action != "new" && change.Action != "merge" && change.Action != "contradict" {
			return HistoryManifest{}, fmt.Errorf("%s.action is invalid", label)
		}
		if err := historyText(change.PageTitle, label+".pageTitle", 120); err != nil {
			return HistoryManifest{}, err
		}
		if err := historyText(change.NotePath, label+".notePath", 500); err != nil {
			return HistoryManifest{}, err
		}
		if !historyNotePath.MatchString(change.NotePath) || seen[change.NotePath] {
			return HistoryManifest{}, fmt.Errorf("%s.notePath is invalid", label)
		}
		seen[change.NotePath] = true
		if !shaPattern.MatchString(change.AfterHash) {
			return HistoryManifest{}, fmt.Errorf("%s.afterHash is invalid", label)
		}
		if change.Action != "new" {
			if change.BeforeRevision == nil || !beforeRevisionPath.MatchString(*change.BeforeRevision) {
				return HistoryManifest{}, fmt.Errorf("%s.beforeRevision is invalid", label)
			}
			if change.BeforeHash == nil || !shaPattern.MatchString(*change.BeforeHash) {
				return HistoryManifest{}, fmt.Errorf("%s.beforeHash is invalid", label)
			}
		}
	}
	return manifest, nil
}

// HistoryActions reconstructs source attribution for catalogue rebuilds.
func HistoryActions(root string) (map[string]map[string]string, error) {
	path := filepath.Join(root, "history")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Vault history must be a regular directory")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	if len(entries) > 100_000 {
		return nil, errors.New("Vault history contains too many entries")
	}
	actions := map[string]map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("Vault history entry %s must be a directory", entry.Name())
		}
		manifestText, err := boundedText(filepath.Join(path, entry.Name(), "manifest.json"), "Ingest history manifest", maxHistoryBytes)
		if err != nil {
			return nil, err
		}
		var kind struct {
			Operation string `json:"operation"`
		}
		if err := json.Unmarshal([]byte(manifestText), &kind); err != nil {
			return nil, fmt.Errorf("History %s manifest contains invalid JSON", entry.Name())
		}
		if kind.Operation != "ingest" {
			continue
		}
		var manifest HistoryManifest
		if err := json.Unmarshal([]byte(manifestText), &manifest); err != nil {
			return nil, err
		}
		manifest, err = ValidateHistoryManifest(manifest)
		if err != nil {
			return nil, err
		}
		for _, change := range manifest.Changes {
			bySource := actions[change.NotePath]
			if bySource == nil {
				bySource = map[string]string{}
				actions[change.NotePath] = bySource
			}
			if prior := bySource[manifest.SourceHash]; prior != "" && prior != change.Action {
				return nil, fmt.Errorf("History records conflicting actions for %s and source %s", change.NotePath, manifest.SourceHash)
			}
			bySource[manifest.SourceHash] = change.Action
		}
	}
	return actions, nil
}
