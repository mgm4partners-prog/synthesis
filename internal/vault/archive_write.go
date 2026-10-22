package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
)

func SourceHash(source ingest.Source) string {
	if source.OriginalFile.Bytes != nil {
		return sha256Text(source.OriginalFile.Bytes)
	}
	return sha256Text([]byte(source.Transcript))
}

func createOrReadArchivedFile(path string, content []byte) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return boundedFile(path, "Archived source file", maxOriginalBytes)
	}
	if err != nil {
		return nil, err
	}
	completed := false
	defer func() {
		if !completed {
			_ = os.Remove(path)
		}
	}()
	if _, err := file.Write(content); err != nil {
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
	completed = true
	return content, nil
}

// PersistSource archives immutable evidence before its derived catalogue row.
func PersistSource(root string, source ingest.Source, summary string) (string, string, string, error) {
	if source.SourceType != "youtube" && source.SourceType != "text" && source.SourceType != "markdown" && source.SourceType != "pdf" {
		return "", "", "", errors.New("source type is invalid")
	}
	if strings.TrimSpace(source.Transcript) == "" || len(source.Transcript) > maxTranscriptBytes {
		return "", "", "", errors.New("source text is invalid")
	}
	if _, err := validArchiveText(source.Title, "Archived source title", 500); err != nil {
		return "", "", "", err
	}
	if _, err := archiveURL(&source.SourceURL); err != nil {
		return "", "", "", err
	}
	if source.OriginalFile.Bytes != nil {
		if _, err := validArchiveText(source.OriginalFile.FileName, "Archived source originalFileName", 255); err != nil {
			return "", "", "", err
		}
		if _, err := validArchiveText(source.OriginalFile.MediaType, "Archived source mediaType", 255); err != nil {
			return "", "", "", err
		}
	}
	if len(source.OriginalFile.Bytes) > maxOriginalBytes {
		return "", "", "", errors.New("original source exceeds size limit")
	}
	if source.SourceType == "pdf" && (source.OriginalFile.Bytes == nil || source.PageCount < 1) {
		return "", "", "", errors.New("PDF source requires original bytes and a page count")
	}
	if source.SourceType == "pdf" && source.PageSpans != nil {
		if err := ingest.ValidatePDFPageSpans(source.Transcript, source.PageCount, source.PageSpans); err != nil {
			return "", "", "", err
		}
	} else if source.SourceType != "pdf" && source.PageSpans != nil {
		return "", "", "", errors.New("non-PDF source has PDF page boundaries")
	}
	if err := ordinaryDirectory(root, "Source vault"); err != nil {
		return "", "", "", err
	}
	sourcesDirectory := filepath.Join(root, "sources")
	if err := os.MkdirAll(sourcesDirectory, 0700); err != nil {
		return "", "", "", err
	}
	if err := ordinaryDirectory(sourcesDirectory, "Sources directory"); err != nil {
		return "", "", "", err
	}
	hash := SourceHash(source)
	directory := filepath.Join(sourcesDirectory, hash)
	if err := os.Mkdir(directory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", "", "", err
	}
	if err := ordinaryDirectory(directory, "Archived source"); err != nil {
		return "", "", "", err
	}
	rawPath := filepath.Join(directory, "source.txt")
	storedRaw, err := createOrReadArchivedFile(rawPath, []byte(source.Transcript))
	if err != nil {
		return "", "", "", err
	}
	if !bytes.Equal(storedRaw, []byte(source.Transcript)) {
		return "", "", "", fmt.Errorf("Stored source content does not match SHA-256 %s", hash)
	}
	metadata := sourceMetadata{ContentHash: hash, Title: source.Title, SourceType: source.SourceType, PageSpans: source.PageSpans}
	if source.SourceURL != "" {
		metadata.SourceURL = &source.SourceURL
	}
	if source.OriginalFile.Bytes != nil {
		extension := "txt"
		if source.SourceType == "pdf" {
			extension = "pdf"
		} else if source.SourceType == "markdown" {
			extension = "md"
		}
		storedOriginal, err := createOrReadArchivedFile(filepath.Join(directory, "original."+extension), source.OriginalFile.Bytes)
		if err != nil {
			return "", "", "", err
		}
		if !bytes.Equal(storedOriginal, source.OriginalFile.Bytes) {
			return "", "", "", fmt.Errorf("Stored original file does not match SHA-256 %s", hash)
		}
		metadata.OriginalFileName = &source.OriginalFile.FileName
		metadata.MediaType = &source.OriginalFile.MediaType
		textHash := sha256Text([]byte(source.Transcript))
		metadata.ExtractedTextHash = &textHash
	}
	if source.PageCount > 0 {
		metadata.PageCount = &source.PageCount
	}
	encoded, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return "", "", "", err
	}
	encoded = append(encoded, '\n')
	storedMetadata, err := createOrReadArchivedFile(filepath.Join(directory, "meta.json"), encoded)
	if err != nil {
		return "", "", "", err
	}
	var persistedMetadata sourceMetadata
	if err := json.Unmarshal(storedMetadata, &persistedMetadata); err != nil || persistedMetadata.ContentHash != hash {
		return "", "", "", fmt.Errorf("Invalid source metadata for %s", hash)
	}
	storedSummary, err := createOrReadArchivedFile(filepath.Join(directory, "summary.md"), []byte(strings.TrimSpace(summary)+"\n"))
	if err != nil {
		return "", "", "", err
	}
	if _, err := LoadArchivedSource(root, hash); err != nil {
		return "", "", "", err
	}
	return hash, rawPath, strings.TrimSpace(string(storedSummary)), nil
}
