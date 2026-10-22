package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
)

const (
	maxArchivedSources    = 1000
	maxLoadedArchiveBytes = 512 * 1024 * 1024
	maxMetadataBytes      = 32 * 1024
	maxHistoryBytes       = 2 * 1024 * 1024
	maxTranscriptBytes    = 20 * 1024 * 1024
	maxOriginalBytes      = 100 * 1024 * 1024
)

var shaPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type ArchivedSource struct {
	ContentHash           string
	ArchivedAt            string
	ExtractedTextVerified bool
	Transcript            string
	Title                 string
	SourceURL             string
	SourceType            string
	OriginalFile          *ingest.OriginalFile
	PageCount             int
	PageSpans             []ingest.PDFPageSpan
}

type sourceMetadata struct {
	ContentHash       string               `json:"contentHash"`
	Title             string               `json:"title"`
	SourceURL         *string              `json:"sourceUrl"`
	SourceType        string               `json:"sourceType"`
	OriginalFileName  *string              `json:"originalFileName,omitempty"`
	MediaType         *string              `json:"mediaType,omitempty"`
	PageCount         *int                 `json:"pageCount,omitempty"`
	PageSpans         []ingest.PDFPageSpan `json:"pageSpans,omitempty"`
	ExtractedTextHash *string              `json:"extractedTextHash,omitempty"`
}

func ordinaryDirectory(path, label string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s must be an ordinary directory", label)
	}
	return nil
}

func boundedFile(path, label string, max int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be an ordinary file", label)
	}
	if info.Size() > max {
		return nil, fmt.Errorf("%s exceeds %d bytes", label, max)
	}
	return os.ReadFile(path)
}

func boundedText(path, label string, max int64) (string, error) {
	bytes, err := boundedFile(path, label, max)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(bytes) {
		return "", fmt.Errorf("%s is not valid UTF-8", label)
	}
	return string(bytes), nil
}

func sha256Text(bytes []byte) string {
	digest := sha256.Sum256(bytes)
	return hex.EncodeToString(digest[:])
}

func validArchiveText(value, label string, max int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" || len([]rune(text)) > max {
		return "", fmt.Errorf("%s is invalid", label)
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%s is invalid", label)
		}
	}
	return text, nil
}

func archiveURL(value *string) (string, error) {
	if value == nil || *value == "" {
		return "", nil
	}
	text, err := validArchiveText(*value, "Archived source sourceUrl", 4096)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return "", errors.New("archived source sourceUrl must be an HTTP(S) URL without credentials")
	}
	return parsed.String(), nil
}

func readArchivedSource(directory, directoryHash string) (ArchivedSource, error) {
	metadataText, err := boundedText(filepath.Join(directory, "meta.json"), "Archived source metadata", maxMetadataBytes)
	if err != nil {
		return ArchivedSource{}, err
	}
	var metadata sourceMetadata
	if err := json.Unmarshal([]byte(metadataText), &metadata); err != nil {
		return ArchivedSource{}, fmt.Errorf("invalid metadata for source %s: %w", directoryHash, err)
	}
	if !shaPattern.MatchString(metadata.ContentHash) || metadata.ContentHash != directoryHash {
		return ArchivedSource{}, fmt.Errorf("archived source %s has a mismatched content hash", directoryHash)
	}
	if metadata.SourceType != "youtube" && metadata.SourceType != "text" && metadata.SourceType != "markdown" && metadata.SourceType != "pdf" {
		return ArchivedSource{}, errors.New("archived source sourceType is invalid")
	}
	transcriptBytes, err := boundedFile(filepath.Join(directory, "source.txt"), "Archived source text", maxTranscriptBytes)
	if err != nil {
		return ArchivedSource{}, err
	}
	if !utf8.Valid(transcriptBytes) || strings.TrimSpace(string(transcriptBytes)) == "" {
		return ArchivedSource{}, fmt.Errorf("archived source %s text is invalid or empty", directoryHash)
	}
	extension := "txt"
	if metadata.SourceType == "pdf" {
		extension = "pdf"
	} else if metadata.SourceType == "markdown" {
		extension = "md"
	}
	originalPath := filepath.Join(directory, "original."+extension)
	_, originalStatErr := os.Lstat(originalPath)
	originalExists := originalStatErr == nil
	if originalStatErr != nil && !errors.Is(originalStatErr, os.ErrNotExist) {
		return ArchivedSource{}, originalStatErr
	}
	declaresOriginal := metadata.OriginalFileName != nil || metadata.MediaType != nil
	if !originalExists && declaresOriginal {
		return ArchivedSource{}, fmt.Errorf("archived source %s is missing its original file", directory)
	}
	if originalExists && !declaresOriginal {
		return ArchivedSource{}, fmt.Errorf("archived source %s has unrecorded original bytes", directory)
	}
	var original *ingest.OriginalFile
	if originalExists {
		if metadata.OriginalFileName == nil || metadata.MediaType == nil {
			return ArchivedSource{}, errors.New("archived original source metadata is incomplete")
		}
		name, err := validArchiveText(*metadata.OriginalFileName, "Archived source originalFileName", 255)
		if err != nil {
			return ArchivedSource{}, err
		}
		mediaType, err := validArchiveText(*metadata.MediaType, "Archived source mediaType", 255)
		if err != nil {
			return ArchivedSource{}, err
		}
		bytes, err := boundedFile(originalPath, "Archived original source", maxOriginalBytes)
		if err != nil {
			return ArchivedSource{}, err
		}
		original = &ingest.OriginalFile{FileName: name, MediaType: mediaType, Bytes: bytes}
	}
	hashInput := transcriptBytes
	if original != nil {
		hashInput = original.Bytes
	}
	if sha256Text(hashInput) != metadata.ContentHash {
		return ArchivedSource{}, fmt.Errorf("archived source %s failed its hash check", directoryHash)
	}
	pageCount := 0
	if metadata.PageCount != nil {
		pageCount = *metadata.PageCount
		if pageCount < 1 {
			return ArchivedSource{}, errors.New("archived source pageCount must be a positive integer")
		}
	}
	if metadata.SourceType == "pdf" && (original == nil || pageCount == 0) {
		return ArchivedSource{}, fmt.Errorf("archived PDF source %s is missing original bytes or page count", directoryHash)
	}
	if metadata.SourceType == "pdf" && metadata.PageSpans != nil {
		if err := ingest.ValidatePDFPageSpans(string(transcriptBytes), pageCount, metadata.PageSpans); err != nil {
			return ArchivedSource{}, fmt.Errorf("archived PDF source %s has invalid page boundaries: %w", directoryHash, err)
		}
	} else if metadata.SourceType != "pdf" && metadata.PageSpans != nil {
		return ArchivedSource{}, errors.New("non-PDF source has PDF page boundaries")
	}
	verified := original == nil
	if metadata.ExtractedTextHash != nil {
		if !shaPattern.MatchString(*metadata.ExtractedTextHash) {
			return ArchivedSource{}, errors.New("archived source extractedTextHash is invalid")
		}
		if sha256Text(transcriptBytes) != *metadata.ExtractedTextHash {
			return ArchivedSource{}, fmt.Errorf("archived source %s extracted text failed its hash check", directoryHash)
		}
		verified = true
	}
	title, err := validArchiveText(metadata.Title, "Archived source title", 500)
	if err != nil {
		return ArchivedSource{}, err
	}
	sourceURL, err := archiveURL(metadata.SourceURL)
	if err != nil {
		return ArchivedSource{}, err
	}
	return ArchivedSource{
		ContentHash: directoryHash, ExtractedTextVerified: verified,
		Transcript: string(transcriptBytes), Title: title, SourceURL: sourceURL,
		SourceType: metadata.SourceType, OriginalFile: original, PageCount: pageCount, PageSpans: metadata.PageSpans,
	}, nil
}

func LoadArchivedSource(root, hash string) (ArchivedSource, error) {
	if !shaPattern.MatchString(hash) {
		return ArchivedSource{}, errors.New("archived source content hash is invalid")
	}
	if err := ordinaryDirectory(root, "Source vault"); err != nil {
		return ArchivedSource{}, err
	}
	directory := filepath.Join(root, "sources", hash)
	if err := ordinaryDirectory(directory, "Archived source"); err != nil {
		return ArchivedSource{}, err
	}
	return readArchivedSource(directory, hash)
}

func historyOrder(root string) (map[string]string, error) {
	directory := filepath.Join(root, "history")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	order := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		text, err := boundedText(filepath.Join(directory, entry.Name(), "manifest.json"), "Ingest history manifest", maxHistoryBytes)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var identity struct {
			SourceHash string `json:"sourceHash"`
			AppliedAt  string `json:"appliedAt"`
		}
		if err := json.Unmarshal([]byte(text), &identity); err != nil {
			return nil, fmt.Errorf("invalid ingest history %s: %w", entry.Name(), err)
		}
		if !shaPattern.MatchString(identity.SourceHash) || !isoPattern.MatchString(identity.AppliedAt) {
			return nil, fmt.Errorf("invalid ingest history identity in %s", entry.Name())
		}
		if _, err := time.Parse("2006-01-02T15:04:05.000Z", identity.AppliedAt); err != nil {
			return nil, fmt.Errorf("invalid ingest history identity in %s", entry.Name())
		}
		if previous := order[identity.SourceHash]; previous == "" || identity.AppliedAt < previous {
			order[identity.SourceHash] = identity.AppliedAt
		}
	}
	return order, nil
}

func LoadArchivedSources(root string) ([]ArchivedSource, error) {
	if err := ordinaryDirectory(root, "Source vault"); err != nil {
		return nil, err
	}
	directory := filepath.Join(root, "sources")
	if err := ordinaryDirectory(directory, "Source vault sources/"); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("source vault contains no archived sources")
	}
	if len(entries) > maxArchivedSources {
		return nil, fmt.Errorf("source archive exceeds %d sources", maxArchivedSources)
	}
	order, err := historyOrder(root)
	if err != nil {
		return nil, err
	}
	sources := make([]ArchivedSource, 0, len(entries))
	loadedBytes := 0
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !shaPattern.MatchString(entry.Name()) {
			return nil, fmt.Errorf("unexpected entry in source archive: %s", entry.Name())
		}
		loaded, err := readArchivedSource(filepath.Join(directory, entry.Name()), entry.Name())
		if err != nil {
			return nil, err
		}
		loaded.ArchivedAt = order[entry.Name()]
		loadedBytes += len([]rune(loaded.Transcript)) * 2
		if loaded.OriginalFile != nil {
			loadedBytes += len(loaded.OriginalFile.Bytes)
		}
		if loadedBytes > maxLoadedArchiveBytes {
			return nil, fmt.Errorf("source archive exceeds the %d-byte in-memory recompilation limit", maxLoadedArchiveBytes)
		}
		sources = append(sources, loaded)
	}
	sort.Slice(sources, func(i, j int) bool {
		left, right := sources[i], sources[j]
		if left.ArchivedAt != right.ArchivedAt {
			if left.ArchivedAt == "" {
				return false
			}
			if right.ArchivedAt == "" {
				return true
			}
			return left.ArchivedAt < right.ArchivedAt
		}
		return left.ContentHash < right.ContentHash
	})
	return sources, nil
}
