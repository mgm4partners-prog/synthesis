package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func TestLegacyMigrationCreatesPortableVault(t *testing.T) {
	root := t.TempDir()
	oldPath := filepath.Join(root, "old.db")
	old, err := sql.Open("sqlite", oldPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`CREATE TABLE episodes (id INTEGER PRIMARY KEY, title TEXT, url TEXT)`,
		`CREATE TABLE zettels (id INTEGER PRIMARY KEY, episode_id INTEGER, insight TEXT, tags TEXT)`,
		`CREATE TABLE zettel_links (zettel_id INTEGER, related_zettel_id INTEGER, strength REAL)`,
		`INSERT INTO episodes VALUES (1,'Test recording','https://example.com/recording')`,
		`INSERT INTO zettels VALUES (1,1,'First topic' || char(10) || 'Supported first claim.','evidence, method')`,
		`INSERT INTO zettels VALUES (2,1,'Second topic' || char(10) || 'Supported second claim.','evidence')`,
		`INSERT INTO zettel_links VALUES (1,2,0.7)`,
	} {
		if _, err := old.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "vault")
	if err := run([]string{oldPath, destination}); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join(destination, "notes", "legacy-000001.md"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := wiki.ParsePage(string(page))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Title != "First topic" || len(parsed.Links) != 1 || parsed.Links[0] != "Second topic" {
		t.Fatalf("lost legacy page or link: %+v", parsed)
	}
	archives, err := vault.LoadArchivedSources(destination)
	if err != nil {
		t.Fatal(err)
	}
	if len(archives) != 1 || !strings.Contains(archives[0].Transcript, "Legacy excerpt 1") || !strings.Contains(archives[0].Transcript, "Legacy excerpt 2") {
		t.Fatalf("unexpected archived excerpts: %+v", archives)
	}
	if _, err := os.Stat(filepath.Join(destination, "synthesis.db")); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{oldPath, destination}); err == nil {
		t.Fatal("migration overwrote non-empty destination")
	}
}

func TestReadOnlyDSN(t *testing.T) {
	if got := readOnlyDSN("/tmp/legacy vault.db", "linux"); got != "file:///tmp/legacy%20vault.db?mode=ro" {
		t.Fatalf("Linux URI: %s", got)
	}
	if got := readOnlyDSN(`C:\Users\Research\legacy.db`, "windows"); got != "file:///C:/Users/Research/legacy.db?mode=ro" {
		t.Fatalf("Windows URI: %s", got)
	}
}
