package vault

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	journalDirectory      = ".synthesis-journal"
	maxOperationChanges   = 512
	maxOperationContent   = 2_000_000
	maxOperationTotal     = 25_000_000
	maxOperationJSONBytes = 100_000_000
)

var operationPathPattern = regexp.MustCompile(`^(?:notes/[^/\\]+\.md|history/[^/\\]+/(?:manifest\.json|undo\.json|(?:before|after)/\d{3}\.md))$`)
var ingestOperationPathPattern = regexp.MustCompile(`^(?:notes/[^/\\]+\.md|history/[^/\\]+/(?:manifest\.json|before/\d{3}\.md))$`)
var undoOperationPathPattern = regexp.MustCompile(`^(?:notes/[^/\\]+\.md|history/[^/\\]+/(?:undo\.json|after/\d{3}\.md))$`)
var discoveryOperationPathPattern = regexp.MustCompile(`^notes/[^/\\]+\.md$`)

type OperationChange struct {
	FilePath      string
	BeforeContent *string
	AfterContent  *string
}

type storedOperationChange struct {
	Path          string  `json:"path"`
	BeforeContent *string `json:"beforeContent"`
	AfterContent  *string `json:"afterContent"`
}

type storedOperation struct {
	FormatVersion int                     `json:"formatVersion"`
	OperationID   string                  `json:"operationId"`
	Operation     string                  `json:"operation"`
	CreatedAt     string                  `json:"createdAt"`
	Changes       []storedOperationChange `json:"changes"`
}

type PreparedOperation struct {
	JournalPath string
	VaultDir    string
	stored      storedOperation
}

type OperationConflictError struct{ Message string }

func (e *OperationConflictError) Error() string { return e.Message }

func newUUID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}

func operationContentLength(value *string) int {
	if value == nil {
		return 0
	}
	return len(utf16.Encode([]rune(*value)))
}

func equalContent(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func operationAllowsPath(operation, path string) bool {
	switch operation {
	case "ingest":
		return ingestOperationPathPattern.MatchString(path)
	case "undo":
		return undoOperationPathPattern.MatchString(path)
	case "discovery":
		return discoveryOperationPathPattern.MatchString(path)
	default:
		return false
	}
}

func validateStoredOperation(operation storedOperation) error {
	if operation.FormatVersion != 1 || (operation.Operation != "ingest" && operation.Operation != "undo" && operation.Operation != "discovery") || !uuidPattern.MatchString(operation.OperationID) || len(operation.Changes) < 1 || len(operation.Changes) > maxOperationChanges {
		return errors.New("vault operation journal metadata is invalid")
	}
	if _, err := time.Parse(time.RFC3339Nano, operation.CreatedAt); err != nil {
		return errors.New("vault operation journal metadata is invalid")
	}
	paths := map[string]bool{}
	total := 0
	for i, change := range operation.Changes {
		if !operationAllowsPath(operation.Operation, change.Path) || paths[change.Path] || strings.Contains(change.Path, "..") {
			return fmt.Errorf("vault operation change %d path is invalid", i)
		}
		paths[change.Path] = true
		for _, entry := range []struct {
			name string
			text *string
		}{{"beforeContent", change.BeforeContent}, {"afterContent", change.AfterContent}} {
			if operationContentLength(entry.text) > maxOperationContent {
				return fmt.Errorf("vault operation change %d %s is invalid", i, entry.name)
			}
			total += operationContentLength(entry.text)
		}
		if equalContent(change.BeforeContent, change.AfterContent) {
			return fmt.Errorf("vault operation change %d has no effect", i)
		}
	}
	if total > maxOperationTotal {
		return errors.New("vault operation journal content is too large")
	}
	return nil
}

func operationPath(root, path string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return "", err
	}
	stored := filepath.ToSlash(relative)
	if !operationPathPattern.MatchString(stored) || strings.Contains(stored, "..") {
		return "", errors.New("vault operation path is outside supported vault files")
	}
	return stored, nil
}

func readIfPresent(path string) (*string, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value := string(content)
	return &value, nil
}

func replaceFile(path, content string) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(parent, ".synthesis-operation-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.WriteString(content); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

func journalDir(root string) string { return filepath.Join(root, journalDirectory) }

func checkJournalDirectory(root string) (string, error) {
	directory := journalDir(root)
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("vault operation journal must be an ordinary directory")
	}
	return directory, nil
}

func noPendingRecovery(root string) error {
	directory, err := checkJournalDirectory(root)
	if err != nil || directory == "" {
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errors.New("the vault has a pending recovery operation; restart Synthesis before making more changes")
	}
	return nil
}

func PrepareOperation(root string, changes []OperationChange) (*PreparedOperation, error) {
	return PrepareOperationKind(root, "ingest", changes)
}

// PrepareOperationKind journals an approved file change before any visible write.
func PrepareOperationKind(root, operation string, changes []OperationChange) (*PreparedOperation, error) {
	if err := noPendingRecovery(root); err != nil {
		return nil, err
	}
	id, err := newUUID()
	if err != nil {
		return nil, err
	}
	stored := storedOperation{
		FormatVersion: 1, OperationID: id, Operation: operation,
		CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Changes:   make([]storedOperationChange, 0, len(changes)),
	}
	for _, change := range changes {
		path, err := operationPath(root, change.FilePath)
		if err != nil {
			return nil, err
		}
		stored.Changes = append(stored.Changes, storedOperationChange{path, change.BeforeContent, change.AfterContent})
	}
	if err := validateStoredOperation(stored); err != nil {
		return nil, err
	}
	for _, change := range stored.Changes {
		current, err := readIfPresent(filepath.Join(root, filepath.FromSlash(change.Path)))
		if err != nil {
			return nil, err
		}
		if !equalContent(current, change.BeforeContent) {
			return nil, &OperationConflictError{"vault file " + change.Path + " changed before the operation was prepared"}
		}
	}
	directory := journalDir(root)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(directory, id+".json")
	encoded, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if len(encoded) > maxOperationJSONBytes {
		return nil, errors.New("vault operation journal is too large")
	}
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer os.Remove(temporary)
	if _, err := file.Write(encoded); err != nil {
		file.Close()
		return nil, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary, path); err != nil {
		return nil, err
	}
	return &PreparedOperation{path, root, stored}, nil
}

func preflightOperation(root string, stored storedOperation, rollback bool) error {
	for _, change := range stored.Changes {
		current, err := readIfPresent(filepath.Join(root, filepath.FromSlash(change.Path)))
		if err != nil {
			return err
		}
		if !equalContent(current, change.BeforeContent) && !equalContent(current, change.AfterContent) {
			stage := "pending recovery"
			if rollback {
				stage = "operation rollback"
			}
			return &OperationConflictError{"vault file " + change.Path + " conflicts with " + stage}
		}
	}
	return nil
}

func applyOperation(root string, stored storedOperation) error {
	if err := preflightOperation(root, stored, false); err != nil {
		return err
	}
	for _, change := range stored.Changes {
		path := filepath.Join(root, filepath.FromSlash(change.Path))
		current, err := readIfPresent(path)
		if err != nil {
			return err
		}
		if equalContent(current, change.AfterContent) {
			continue
		}
		if !equalContent(current, change.BeforeContent) {
			return &OperationConflictError{"vault file " + change.Path + " conflicts with pending recovery"}
		}
		if change.AfterContent == nil {
			if err := os.Remove(path); err != nil {
				return err
			}
		} else if err := replaceFile(path, *change.AfterContent); err != nil {
			return err
		}
	}
	return nil
}

func ApplyOperation(prepared *PreparedOperation) error {
	return applyOperation(prepared.VaultDir, prepared.stored)
}

func removeEmptyDirectory(path string) error {
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return os.Remove(path)
	}
	return nil
}

func RollbackOperation(prepared *PreparedOperation) error {
	if err := preflightOperation(prepared.VaultDir, prepared.stored, true); err != nil {
		return err
	}
	for i := len(prepared.stored.Changes) - 1; i >= 0; i-- {
		change := prepared.stored.Changes[i]
		path := filepath.Join(prepared.VaultDir, filepath.FromSlash(change.Path))
		current, err := readIfPresent(path)
		if err != nil {
			return err
		}
		if equalContent(current, change.BeforeContent) {
			continue
		}
		if !equalContent(current, change.AfterContent) {
			return &OperationConflictError{"vault file " + change.Path + " conflicts with operation rollback"}
		}
		if change.BeforeContent == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else if err := replaceFile(path, *change.BeforeContent); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, change := range prepared.stored.Changes {
		if !strings.HasPrefix(change.Path, "history/") {
			continue
		}
		directory := filepath.Dir(filepath.Join(prepared.VaultDir, filepath.FromSlash(change.Path)))
		for directory != filepath.Join(prepared.VaultDir, "history") && !seen[directory] {
			if err := removeEmptyDirectory(directory); err != nil {
				return err
			}
			seen[directory] = true
			directory = filepath.Dir(directory)
		}
	}
	return nil
}

func CompleteOperation(prepared *PreparedOperation) error {
	if err := os.Remove(prepared.JournalPath); err != nil {
		return err
	}
	return removeEmptyDirectory(filepath.Dir(prepared.JournalPath))
}

// RecoverPendingOperations applies exact before/after images. The caller rebuilds
// derived catalogue state before completing the returned journals.
func RecoverPendingOperations(root string) ([]*PreparedOperation, error) {
	directory, err := checkJournalDirectory(root)
	if err != nil || directory == "" {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasSuffix(name, ".json.tmp") && uuidPattern.MatchString(strings.TrimSuffix(name, ".json.tmp")) {
			if err := os.Remove(filepath.Join(directory, name)); err != nil {
				return nil, err
			}
			continue
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".json") || !uuidPattern.MatchString(strings.TrimSuffix(name, ".json")) {
			return nil, errors.New("vault operation journal directory contains an invalid entry")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	recovered := make([]*PreparedOperation, 0, len(names))
	for _, name := range names {
		path := filepath.Join(directory, name)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxOperationJSONBytes {
			return nil, errors.New("vault operation journal file is invalid")
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var stored storedOperation
		if err := json.Unmarshal(content, &stored); err != nil {
			return nil, err
		}
		if err := validateStoredOperation(stored); err != nil {
			return nil, err
		}
		if stored.OperationID+".json" != name {
			return nil, errors.New("vault operation journal filename does not match its ID")
		}
		if err := applyOperation(root, stored); err != nil {
			return nil, err
		}
		recovered = append(recovered, &PreparedOperation{path, root, stored})
	}
	return recovered, nil
}
