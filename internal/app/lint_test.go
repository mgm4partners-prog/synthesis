package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeterministicLintReadsCatalogueAndMarkdownWithoutProvider(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	if _, err := RebuildCatalogue(context.Background(), db, root); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	report, err := LintWiki(context.Background(), db, now)
	if err != nil || report.PageCount != 1 || report.SourceCount != 1 || len(report.Issues) != 0 || report.GeneratedAt != "2026-10-20T12:00:00.000Z" {
		t.Fatalf("healthy lint: %+v %v", report, err)
	}
	path := filepath.Join(root, "notes", "example.md")
	if err := os.WriteFile(path, []byte("old format"), 0600); err != nil {
		t.Fatal(err)
	}
	report, err = LintWiki(context.Background(), db, now)
	if err != nil || report.WarningCount != 1 || report.Issues[0].Code != "legacy_format" {
		t.Fatalf("legacy lint: %+v %v", report, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	report, err = LintWiki(context.Background(), db, now)
	if err != nil || report.ErrorCount != 1 || report.Issues[0].Code != "unreadable_page" {
		t.Fatalf("missing lint: %+v %v", report, err)
	}
}
