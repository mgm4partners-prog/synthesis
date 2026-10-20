package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var legacyFrontmatter = regexp.MustCompile(`(?s)^---\s*\n.*?\n---\s*\n`)
var legacyHeading = regexp.MustCompile(`^# .*\n+`)
var paragraphBreak = regexp.MustCompile(`\n\s*\n`)

func firstParagraph(value string) string {
	return paragraphBreak.Split(value, 2)[0]
}

func legacyIndexSummary(markdown string) string {
	text := legacyFrontmatter.ReplaceAllString(markdown, "")
	text = legacyHeading.ReplaceAllString(text, "")
	for _, paragraph := range paragraphBreak.Split(text, -1) {
		summary := strings.Join(strings.Fields(paragraph), " ")
		if summary != "" && !strings.HasPrefix(summary, "## Sources") {
			return summary
		}
	}
	return "Legacy wiki page."
}

func replaceTextFile(path, content string) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	if existing, err := os.Lstat(path); err == nil {
		if !existing.Mode().IsRegular() {
			return errors.New("Wiki catalogue target must be a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temporary, err := os.CreateTemp(directory, ".synthesis-catalogue-*.tmp")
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

func RebuildWikiIndex(ctx context.Context, db *catalogue.DB, root string) error {
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return err
	}
	entries := make([]wiki.IndexEntry, 0, len(notes))
	for _, note := range notes {
		markdown, err := os.ReadFile(note.FilePath)
		if err != nil {
			return err
		}
		page, err := wiki.ParsePage(string(markdown))
		if err != nil {
			entries = append(entries, wiki.IndexEntry{Title: note.Title, Type: "concept", Summary: legacyIndexSummary(string(markdown))})
			continue
		}
		entries = append(entries, wiki.IndexEntry{Title: page.Title, Type: page.Type, Summary: firstParagraph(page.Body)})
	}
	content, err := wiki.RenderIndex(entries)
	if err != nil {
		return err
	}
	return replaceTextFile(filepath.Join(root, "notes", "index.md"), content)
}

func AppendWikiLog(root string, entry wiki.LogEntry) error {
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	}
	rendered, err := wiki.RenderLogEntry(entry)
	if err != nil {
		return err
	}
	path := filepath.Join(root, "notes", "log.md")
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	content := "# Synthesis Wiki Log\n\n" + rendered
	if len(existing) > 0 {
		content = strings.TrimRight(string(existing), " \t\r\n") + "\n\n" + rendered
	}
	return replaceTextFile(path, content)
}
