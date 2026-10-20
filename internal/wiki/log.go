package wiki

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var logTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)

type LogChange struct {
	Action    string
	PageTitle string
	PageType  string
}

type LogEntry struct {
	Timestamp   string
	Operation   string
	Subject     string
	ContentHash string
	Changes     []LogChange
}

func RenderLogEntry(entry LogEntry) (string, error) {
	if entry.Operation != "ingest" && entry.Operation != "query" && entry.Operation != "lint" && entry.Operation != "discovery" {
		return "", errors.New("Wiki log operation must be ingest, query, lint, or discovery")
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", entry.Timestamp); err != nil || !logTimestamp.MatchString(entry.Timestamp) {
		return "", errors.New("Wiki log timestamp is invalid")
	}
	subject, err := requiredText(entry.Subject, "Wiki log subject", 500)
	if err != nil {
		return "", err
	}
	if entry.ContentHash != "" && !shaPattern.MatchString(entry.ContentHash) {
		return "", errors.New("Wiki log contentHash must be a lowercase SHA-256 digest")
	}
	lines := []string{fmt.Sprintf("## [%s] %s | %s", entry.Timestamp, entry.Operation, subject)}
	if entry.ContentHash != "" {
		lines = append(lines, "- Source SHA-256: `"+entry.ContentHash+"`")
	}
	for _, change := range entry.Changes {
		if change.Action != "create" && change.Action != "update" && change.Action != "contradict" {
			return "", errors.New("Wiki change action must be create, update, or contradict")
		}
		if !pageTypes[change.PageType] {
			return "", errors.New("Wiki change pageType must be concept, entity, or synthesis")
		}
		title, err := pageTitle(change.PageTitle, "Wiki link title")
		if err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("- %s %s: [[%s]]", change.Action, change.PageType, title))
	}
	return strings.Join(lines, "\n") + "\n", nil
}
