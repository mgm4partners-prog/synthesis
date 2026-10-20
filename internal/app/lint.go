package app

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

type LintIssue struct {
	Code         string `json:"code"`
	Severity     string `json:"severity"`
	PageID       int64  `json:"pageId"`
	PageTitle    string `json:"pageTitle"`
	Message      string `json:"message"`
	RelatedTitle string `json:"relatedTitle,omitempty"`
}

type LintReport struct {
	GeneratedAt  string      `json:"generatedAt"`
	PageCount    int         `json:"pageCount"`
	SourceCount  int         `json:"sourceCount"`
	ErrorCount   int         `json:"errorCount"`
	WarningCount int         `json:"warningCount"`
	InfoCount    int         `json:"infoCount"`
	Issues       []LintIssue `json:"issues"`
}

func LintWiki(ctx context.Context, db *catalogue.DB, now time.Time) (LintReport, error) {
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return LintReport{}, err
	}
	issues := []LintIssue{}
	parsed := map[int64]wiki.Page{}
	titles := map[string][]catalogue.Note{}
	sourceIDs := map[int64]bool{}
	for _, note := range notes {
		key := strings.ToLower(note.Title)
		titles[key] = append(titles[key], note)
		provenance, err := db.SourcesForNote(ctx, note.ID)
		if err != nil {
			return LintReport{}, err
		}
		if len(provenance) == 0 {
			issues = append(issues, LintIssue{"missing_provenance", "warning", note.ID, note.Title, "Page has no immutable source provenance.", ""})
		}
		contradiction := false
		for _, source := range provenance {
			sourceIDs[source.ID] = true
			contradiction = contradiction || source.Action == "contradict"
		}
		if contradiction {
			issues = append(issues, LintIssue{"recorded_contradiction", "info", note.ID, note.Title, "Page has source provenance recorded as contradictory evidence.", ""})
		}
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			issues = append(issues, LintIssue{"unreadable_page", "error", note.ID, note.Title, "Registered Markdown file cannot be read.", ""})
			continue
		}
		page, err := wiki.ParsePage(string(content))
		if err != nil {
			issues = append(issues, LintIssue{"legacy_format", "warning", note.ID, note.Title, "Page is not in the current compiler-managed wiki format.", ""})
			continue
		}
		parsed[note.ID] = page
	}
	for key, group := range titles {
		if len(group) < 2 {
			continue
		}
		for _, note := range group {
			issues = append(issues, LintIssue{"duplicate_title", "error", note.ID, note.Title, "Multiple pages share the title \"" + note.Title + "\".", key})
		}
	}
	inbound := map[string]int{}
	for _, note := range notes {
		page, found := parsed[note.ID]
		if !found {
			continue
		}
		for _, link := range page.Links {
			key := strings.ToLower(link)
			if len(titles[key]) == 0 {
				issues = append(issues, LintIssue{"broken_link", "error", note.ID, note.Title, "Wiki link target \"" + link + "\" does not exist.", link})
				continue
			}
			inbound[key]++
		}
	}
	if len(parsed) > 1 {
		for _, note := range notes {
			if _, found := parsed[note.ID]; !found || inbound[strings.ToLower(note.Title)] > 0 {
				continue
			}
			issues = append(issues, LintIssue{"orphan_page", "warning", note.ID, note.Title, "Page has no inbound wiki links.", ""})
		}
	}
	severity := map[string]int{"error": 0, "warning": 1, "info": 2}
	slices.SortStableFunc(issues, func(left, right LintIssue) int {
		if severity[left.Severity] != severity[right.Severity] {
			return cmp.Compare(severity[left.Severity], severity[right.Severity])
		}
		if strings.ToLower(left.PageTitle) != strings.ToLower(right.PageTitle) {
			return strings.Compare(strings.ToLower(left.PageTitle), strings.ToLower(right.PageTitle))
		}
		return strings.Compare(left.Code, right.Code)
	})
	report := LintReport{GeneratedAt: now.UTC().Format("2006-01-02T15:04:05.000Z"), PageCount: len(notes), SourceCount: len(sourceIDs), Issues: issues}
	for _, issue := range issues {
		switch issue.Severity {
		case "error":
			report.ErrorCount++
		case "warning":
			report.WarningCount++
		case "info":
			report.InfoCount++
		}
	}
	return report, nil
}
