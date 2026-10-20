package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type PreparedSource struct {
	ContentHash string
	Title       string
	SourceURL   *string
	SourceType  string
	FilePath    string
	Summary     string
}

type PreparedNote struct {
	Title         string
	FilePath      string
	Body          string
	SourceHashes  []string
	SourceActions map[string]string
	Page          wiki.Page
}

type PreparedCatalogue struct {
	Sources []PreparedSource
	Notes   []PreparedNote
}

type Verification struct {
	Status          string `json:"status"`
	SourceCount     int    `json:"sourceCount"`
	NoteCount       int    `json:"noteCount"`
	ProvenanceCount int    `json:"provenanceCount"`
}

func readPreparedSources(root string) ([]PreparedSource, error) {
	directory := filepath.Join(root, "sources")
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return []PreparedSource{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Vault sources must be a regular directory")
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	if len(entries) > maxArchivedSources {
		return nil, errors.New("Vault contains too many sources")
	}
	sources := make([]PreparedSource, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !shaPattern.MatchString(entry.Name()) {
			return nil, fmt.Errorf("Vault source entry %s must be a SHA-256 directory", entry.Name())
		}
		name := entry.Name()
		archived, err := LoadArchivedSource(root, name)
		if err != nil {
			return nil, err
		}
		archiveDir := filepath.Join(directory, name)
		allowed := map[string]bool{"meta.json": true, "source.txt": true, "summary.md": true}
		if archived.OriginalFile != nil {
			extension := "txt"
			if archived.SourceType == "pdf" {
				extension = "pdf"
			} else if archived.SourceType == "markdown" {
				extension = "md"
			}
			allowed["original."+extension] = true
		}
		files, err := os.ReadDir(archiveDir)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if !allowed[file.Name()] || !file.Type().IsRegular() {
				return nil, fmt.Errorf("Source %s contains unsupported file %s", name, file.Name())
			}
		}
		summary, err := boundedText(filepath.Join(archiveDir, "summary.md"), "Source summary", 1<<20)
		if err != nil {
			return nil, err
		}
		summary = strings.TrimSpace(summary)
		if summary == "" {
			return nil, fmt.Errorf("Source %s summary must not be empty", name)
		}
		var sourceURL *string
		if archived.SourceURL != "" {
			sourceURL = &archived.SourceURL
		}
		sources = append(sources, PreparedSource{
			ContentHash: name, Title: archived.Title, SourceURL: sourceURL, SourceType: archived.SourceType,
			FilePath: filepath.Join(archiveDir, "source.txt"), Summary: summary,
		})
	}
	return sources, nil
}

func readPreparedNotes(root string, known map[string]bool, actions map[string]map[string]string) ([]PreparedNote, error) {
	directory := filepath.Join(root, "notes")
	files := []string{}
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) && path == directory {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("Vault notes must not contain symlinks")
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("Vault notes must contain only files and directories")
		}
		if strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	notes := []PreparedNote{}
	titles := map[string]string{}
	for _, path := range files {
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return nil, err
		}
		if relative == "index.md" || relative == "log.md" {
			continue
		}
		content, err := boundedText(path, "Wiki page", 1<<20)
		if err != nil {
			return nil, err
		}
		page, err := wiki.ParsePage(content)
		if err != nil {
			return nil, fmt.Errorf("Invalid wiki page %s: %w", relative, err)
		}
		key := strings.ToLower(page.Title)
		if previous := titles[key]; previous != "" {
			return nil, fmt.Errorf("Wiki title %q is duplicated in %s and %s", page.Title, previous, relative)
		}
		titles[key] = relative
		hashes := wiki.SourceHashes(content)
		if len(hashes) == 0 {
			return nil, fmt.Errorf("Wiki page %s has no source provenance", relative)
		}
		noteActions := map[string]string{}
		historyPath := "notes/" + filepath.ToSlash(relative)
		for _, hash := range hashes {
			if !known[hash] {
				return nil, fmt.Errorf("Wiki page %s references missing source %s", relative, hash)
			}
			action := actions[historyPath][hash]
			if action == "" {
				action = "reference"
			}
			noteActions[hash] = action
		}
		notes = append(notes, PreparedNote{Title: page.Title, FilePath: path, Body: page.Body, SourceHashes: hashes, SourceActions: noteActions, Page: page})
	}
	for _, note := range notes {
		for _, link := range note.Page.Links {
			if titles[strings.ToLower(link)] == "" {
				return nil, fmt.Errorf("Wiki page %q links to missing page %q", note.Title, link)
			}
		}
	}
	return notes, nil
}

// Preflight verifies authoritative files before a catalogue rebuild can start.
func Preflight(root string) (PreparedCatalogue, error) {
	if _, err := LoadManifest(root); err != nil {
		return PreparedCatalogue{}, fmt.Errorf("Vault preflight failed: %w", err)
	}
	if _, err := wiki.LoadSchema(root); err != nil {
		return PreparedCatalogue{}, fmt.Errorf("Vault preflight failed: %w", err)
	}
	sources, err := readPreparedSources(root)
	if err != nil {
		return PreparedCatalogue{}, fmt.Errorf("Vault preflight failed: %w", err)
	}
	actions, err := HistoryActions(root)
	if err != nil {
		return PreparedCatalogue{}, fmt.Errorf("Vault preflight failed: %w", err)
	}
	known := map[string]bool{}
	for _, source := range sources {
		known[source.ContentHash] = true
	}
	notes, err := readPreparedNotes(root, known, actions)
	if err != nil {
		return PreparedCatalogue{}, fmt.Errorf("Vault preflight failed: %w", err)
	}
	return PreparedCatalogue{Sources: sources, Notes: notes}, nil
}

func Verify(root string) (Verification, error) {
	prepared, err := Preflight(root)
	if err != nil {
		return Verification{}, err
	}
	count := 0
	for _, note := range prepared.Notes {
		count += len(note.SourceHashes)
	}
	return Verification{Status: "healthy", SourceCount: len(prepared.Sources), NoteCount: len(prepared.Notes), ProvenanceCount: count}, nil
}
