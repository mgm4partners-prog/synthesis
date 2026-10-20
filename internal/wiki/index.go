package wiki

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf16"
)

type IndexEntry struct {
	Title   string
	Type    string
	Summary string
}

func indexSummary(value string) (string, error) {
	normalised := strings.Join(strings.Fields(value), " ")
	encoded := utf16.Encode([]rune(normalised))
	if len(encoded) > 200 {
		normalised = strings.TrimSpace(string(utf16.Decode(encoded[:197]))) + "…"
	}
	return requiredText(normalised, "Wiki index summary", 200)
}

func RenderIndex(entries []IndexEntry) (string, error) {
	validated := make([]IndexEntry, len(entries))
	for i, entry := range entries {
		title, err := pageTitle(entry.Title, "Wiki index title")
		if err != nil {
			return "", err
		}
		if !pageTypes[entry.Type] {
			return "", errors.New("Wiki index entry type must be concept, entity, or synthesis")
		}
		summary, err := indexSummary(entry.Summary)
		if err != nil {
			return "", err
		}
		validated[i] = IndexEntry{Title: title, Type: entry.Type, Summary: summary}
	}
	sections := []string{"# Synthesis Wiki", "This index is maintained automatically from compiled wiki pages."}
	for _, group := range []struct{ kind, heading string }{{"entity", "Entities"}, {"concept", "Concepts"}, {"synthesis", "Syntheses"}} {
		pages := []IndexEntry{}
		for _, entry := range validated {
			if entry.Type == group.kind {
				pages = append(pages, entry)
			}
		}
		if len(pages) == 0 {
			continue
		}
		slices.SortStableFunc(pages, func(left, right IndexEntry) int {
			return strings.Compare(strings.ToLower(left.Title), strings.ToLower(right.Title))
		})
		lines := make([]string, len(pages))
		for i, page := range pages {
			lines[i] = "- [[" + page.Title + "]] — " + page.Summary
		}
		sections = append(sections, "## "+group.heading+"\n\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(sections, "\n\n") + "\n", nil
}
