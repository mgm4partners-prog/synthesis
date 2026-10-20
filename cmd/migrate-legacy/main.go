// migrate-legacy imports the old Elixir catalogue into a new, portable vault.
// Its source archives contain the legacy excerpts, not the original recordings.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
	_ "modernc.org/sqlite"
)

type legacyNote struct {
	id                                    int
	title, body, episodeTitle, episodeURL string
	tags, links                           []string
}
type legacySource struct {
	title, sourceURL, transcript, hash string
}

func parseLegacyInsight(id int, insight, tags, episodeTitle, episodeURL string) (legacyNote, error) {
	lines := strings.Split(strings.ReplaceAll(insight, "\r\n", "\n"), "\n")
	if len(lines) < 2 {
		return legacyNote{}, fmt.Errorf("legacy note %d has no body", id)
	}
	note := legacyNote{id: id, title: strings.TrimSpace(lines[0]), body: strings.TrimSpace(strings.Join(lines[1:], "\n")), episodeTitle: strings.TrimSpace(episodeTitle), episodeURL: strings.TrimSpace(episodeURL), links: []string{}}
	for _, tag := range strings.Split(tags, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			note.tags = append(note.tags, tag)
		}
	}
	if _, err := wiki.ValidatePage(wiki.Page{Title: note.title, Type: "concept", Body: note.body, Tags: note.tags, Links: note.links}); err != nil {
		return legacyNote{}, fmt.Errorf("legacy note %d: %w", id, err)
	}
	return note, nil
}

func destinationPreflight(source, destination string) error {
	if source == destination || strings.HasPrefix(destination, source+string(filepath.Separator)) || strings.HasPrefix(source, destination+string(filepath.Separator)) {
		return errors.New("source and destination must be separate")
	}
	info, err := os.Lstat(destination)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("destination must be an ordinary directory")
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("destination must be empty")
	}
	return nil
}

func readOnlyDSN(path, goos string) string {
	path = filepath.ToSlash(path)
	if goos == "windows" {
		path = strings.ReplaceAll(path, `\`, "/")
	}
	if goos == "windows" && len(path) >= 2 && path[1] == ':' {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String()
}

func readLegacy(db *sql.DB) ([]legacyNote, map[string]*legacySource, error) {
	rows, err := db.Query(`SELECT z.id, z.insight, COALESCE(z.tags,''), e.title, COALESCE(e.url,'') FROM zettels z JOIN episodes e ON z.episode_id=e.id ORDER BY z.id LIMIT 10001`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	notes := []legacyNote{}
	sources := map[string]*legacySource{}
	titles := map[string]bool{}
	for rows.Next() {
		var id int
		var insight, tags, episodeTitle, episodeURL string
		if err := rows.Scan(&id, &insight, &tags, &episodeTitle, &episodeURL); err != nil {
			return nil, nil, err
		}
		if len(notes) == 10000 {
			return nil, nil, errors.New("legacy database exceeds 10000 notes")
		}
		note, err := parseLegacyInsight(id, insight, tags, episodeTitle, episodeURL)
		if err != nil {
			return nil, nil, err
		}
		key := strings.ToLower(note.title)
		if titles[key] {
			return nil, nil, fmt.Errorf("duplicate legacy wiki title %q", note.title)
		}
		titles[key] = true
		if note.episodeTitle == "" {
			return nil, nil, fmt.Errorf("legacy note %d has no episode title", id)
		}
		if note.episodeURL != "" {
			parsed, err := url.Parse(note.episodeURL)
			if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
				return nil, nil, fmt.Errorf("legacy note %d has invalid episode URL", id)
			}
		}
		key = note.episodeTitle + "\x00" + note.episodeURL
		if sources[key] == nil {
			sources[key] = &legacySource{title: note.episodeTitle, sourceURL: note.episodeURL}
		}
		source := sources[key]
		source.transcript += fmt.Sprintf("Legacy excerpt %d: %s\n%s\n\n", id, note.title, note.body)
		notes = append(notes, note)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(sources) > 1000 {
		return nil, nil, errors.New("legacy database exceeds the 1000-source vault limit")
	}
	for _, source := range sources {
		if len(source.transcript) > 500000 {
			return nil, nil, fmt.Errorf("legacy excerpts for %q exceed the source size limit", source.title)
		}
	}
	links, err := db.Query(`SELECT zettel_id, related_zettel_id FROM zettel_links ORDER BY zettel_id, related_zettel_id LIMIT 100001`)
	if err != nil {
		return nil, nil, err
	}
	defer links.Close()
	byID := map[int]int{}
	for i, note := range notes {
		byID[note.id] = i
	}
	seenPairs := map[[2]int]bool{}
	linkRows := 0
	for links.Next() {
		linkRows++
		if linkRows > 100000 {
			return nil, nil, errors.New("legacy database exceeds 100000 links")
		}
		var left, right int
		if err := links.Scan(&left, &right); err != nil {
			return nil, nil, err
		}
		a, hasA := byID[left]
		b, hasB := byID[right]
		if !hasA || !hasB || a == b {
			continue
		}
		if left > right {
			left, right = right, left
		}
		pair := [2]int{left, right}
		if seenPairs[pair] {
			continue
		}
		seenPairs[pair] = true
		if len(notes[a].links) == 50 || len(notes[b].links) == 50 {
			return nil, nil, errors.New("legacy page exceeds 50 reviewed links")
		}
		notes[a].links = append(notes[a].links, notes[b].title)
		notes[b].links = append(notes[b].links, notes[a].title)
	}
	if err := links.Err(); err != nil {
		return nil, nil, err
	}
	for i, note := range notes {
		seen := map[string]bool{}
		uniqueLinks := []string{}
		for _, link := range note.links {
			key := strings.ToLower(link)
			if !seen[key] {
				seen[key] = true
				uniqueLinks = append(uniqueLinks, link)
			}
		}
		validated, err := wiki.ValidatePage(wiki.Page{Title: note.title, Type: "concept", Body: note.body, Tags: note.tags, Links: uniqueLinks})
		if err != nil {
			return nil, nil, fmt.Errorf("legacy note %d: %w", note.id, err)
		}
		notes[i].links = validated.Links
	}
	return notes, sources, nil
}

func run(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: go run ./cmd/migrate-legacy <old-elixir.db> <empty-destination-vault>")
	}
	source, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	destination, err := filepath.Abs(args[1])
	if err != nil {
		return err
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("source must be an ordinary SQLite file")
	}
	if err := destinationPreflight(source, destination); err != nil {
		return err
	}
	dsn := readOnlyDSN(source, runtime.GOOS)
	old, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer old.Close()
	notes, sources, err := readLegacy(old)
	if err != nil {
		return err
	}
	if _, err := vault.EnsureManifest(destination); err != nil {
		return err
	}
	lock, err := vault.AcquireProcessLock(context.Background(), destination)
	if err != nil {
		return err
	}
	defer lock.Release()
	if _, err := wiki.EnsureSchema(destination); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(destination, "notes"), 0700); err != nil {
		return err
	}
	keys := make([]string, 0, len(sources))
	for key := range sources {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		source := sources[key]
		summary := "Migrated legacy note excerpts. The original recording was not archived by the legacy catalogue."
		hash, _, _, err := vault.PersistSource(destination, ingest.Source{Title: "Legacy excerpts: " + source.title, Transcript: source.transcript, SourceType: "text", SourceURL: source.sourceURL}, summary)
		if err != nil {
			return err
		}
		source.hash = hash
	}
	for _, note := range notes {
		source := sources[note.episodeTitle+"\x00"+note.episodeURL]
		page, err := wiki.RenderPage(wiki.Page{Title: note.title, Type: "concept", Body: note.body, Tags: note.tags, Links: note.links}, []wiki.SourceReference{{Title: "Legacy excerpts: " + source.title, URL: source.sourceURL, ContentHash: source.hash}}, nil)
		if err != nil {
			return err
		}
		path := filepath.Join(destination, "notes", fmt.Sprintf("legacy-%06d.md", note.id))
		if err := os.WriteFile(path, []byte(page), 0600); err != nil {
			return err
		}
	}
	ctx := context.Background()
	catalogueDB, err := catalogue.Open(ctx, destination, 768)
	if err != nil {
		return err
	}
	defer catalogueDB.Close()
	if _, err := app.RebuildCatalogue(ctx, catalogueDB, destination); err != nil {
		return err
	}
	fmt.Printf("Migrated %d legacy pages and %d excerpt archives to %s. Original recordings were not present in the old catalogue.\n", len(notes), len(sources), destination)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
