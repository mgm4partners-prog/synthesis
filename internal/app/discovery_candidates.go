package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
	"golang.org/x/text/unicode/norm"
)

const discoveryPromptVersion = "cross-source-v4"

var discoveryWords = regexp.MustCompile(`[\p{L}\p{N}]+`)
var discoveryStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "by": true,
	"for": true, "from": true, "in": true, "is": true, "it": true, "of": true, "on": true, "or": true,
	"that": true, "the": true, "this": true, "to": true, "was": true, "were": true, "with": true,
}

type discoveryPage struct {
	ID                      int64
	Title, Type, Body, Hash string
	SourceIDs               []int64
}
type discoveryPairCandidate struct {
	Key            [2]int64
	Left, Right    discoveryPage
	SourceIDs      []int64
	Score, Lexical float64
	Semantic       *float64
}

func discoveryPages(ctx context.Context, db *catalogue.DB) (map[int64]discoveryPage, error) {
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	pages := map[int64]discoveryPage{}
	for _, note := range notes {
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			continue
		}
		page, err := wiki.ParsePage(string(content))
		if err != nil {
			continue
		}
		sources, err := db.SourcesForNote(ctx, note.ID)
		if err != nil {
			return nil, err
		}
		if len(sources) == 0 {
			continue
		}
		ids := make([]int64, len(sources))
		for i, source := range sources {
			ids[i] = source.ID
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		pages[note.ID] = discoveryPage{note.ID, note.Title, page.Type, page.Body, discoveryEvidenceHash(page, ids), ids}
	}
	return pages, nil
}

func discoveryJSONHash(value any) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	sum := sha256.Sum256(bytes.TrimSuffix(buffer.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

func discoverySnapshot(pages map[int64]discoveryPage) string {
	ids := make([]int64, 0, len(pages))
	for id := range pages {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	entries := make([][2]any, len(ids))
	for i, id := range ids {
		entries[i] = [2]any{id, pages[id].Hash}
	}
	return discoveryJSONHash(entries)
}

func discoveryFingerprint(pair discoveryPairCandidate, model string) string {
	value := struct {
		PromptVersion string `json:"promptVersion"`
		Model         string `json:"model"`
		Left          [2]any `json:"left"`
		Right         [2]any `json:"right"`
	}{discoveryPromptVersion, model, [2]any{pair.Left.ID, pair.Left.Hash}, [2]any{pair.Right.ID, pair.Right.Hash}}
	return discoveryJSONHash(value)
}

func discoveryUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex.EncodeToString(b[:4]), hex.EncodeToString(b[4:6]), hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]), hex.EncodeToString(b[10:])), nil
}

func NewBatchID() (string, error) { return discoveryUUID() }

func discoveryTokenSet(value string) map[string]bool {
	tokens := map[string]bool{}
	for _, word := range discoveryWords.FindAllString(strings.ToLower(norm.NFKC.String(value)), -1) {
		if len(utf16.Encode([]rune(word))) >= 2 && !discoveryStopWords[word] {
			tokens[word] = true
		}
	}
	return tokens
}

func discoverySetSimilarity(left, right map[string]bool) float64 {
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	intersection := 0
	for token := range left {
		if right[token] {
			intersection++
		}
	}
	return float64(intersection) / float64(len(left)+len(right)-intersection)
}

func discoveryLexical(left, right discoveryPage) float64 {
	title := discoverySetSimilarity(discoveryTokenSet(left.Title), discoveryTokenSet(right.Title))
	body := discoverySetSimilarity(discoveryTokenSet(left.Body), discoveryTokenSet(right.Body))
	return math.Max(title, body*0.65)
}

func sourceIDsOverlap(left, right []int64) bool {
	seen := map[int64]bool{}
	for _, id := range left {
		seen[id] = true
	}
	for _, id := range right {
		if seen[id] {
			return true
		}
	}
	return false
}

func knownDiscoveryPairs(ctx context.Context, db *catalogue.DB, pages map[int64]discoveryPage) (map[[2]int64]bool, error) {
	records, err := db.ListDiscoveries(ctx, "")
	if err != nil {
		return nil, err
	}
	pairs := map[[2]int64]bool{}
	for _, record := range records {
		ids, err := storedDiscoveryIDs(record.PageIDsJSON, "Discovery page IDs", 2, 4)
		if err != nil {
			return nil, err
		}
		var hashes []string
		if json.Unmarshal([]byte(record.PageHashesJSON), &hashes) != nil || len(hashes) != len(ids) {
			continue
		}
		current := true
		for i, id := range ids {
			page, found := pages[id]
			if !found || page.Hash != hashes[i] {
				current = false
				break
			}
		}
		if !current {
			continue
		}
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				pairs[discoveryPair(ids[i], ids[j])] = true
			}
		}
	}
	return pairs, nil
}

func crossSourceCandidates(ctx context.Context, db *catalogue.DB, seedIDs []int64, scope string, pages map[int64]discoveryPage, linkK int) ([]discoveryPairCandidate, error) {
	seeds := []int64{}
	seenSeeds := map[int64]bool{}
	if scope == "vault" {
		for id := range pages {
			seeds = append(seeds, id)
		}
		sort.Slice(seeds, func(i, j int) bool { return seeds[i] < seeds[j] })
	} else {
		for _, id := range seedIDs {
			if _, found := pages[id]; found && !seenSeeds[id] {
				seeds = append(seeds, id)
				seenSeeds[id] = true
			}
		}
	}
	if len(seeds) == 0 || len(pages) < 2 {
		return []discoveryPairCandidate{}, nil
	}
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	links, err := db.Links(ctx)
	if err != nil {
		return nil, err
	}
	graphNotes := make([]wiki.GraphSourceNote, len(notes))
	for i, note := range notes {
		graphNotes[i] = wiki.GraphSourceNote{ID: note.ID, Title: note.Title, FilePath: note.FilePath}
	}
	graphLinks := make([]wiki.GraphSemanticLink, len(links))
	for i, link := range links {
		graphLinks[i] = wiki.GraphSemanticLink{Source: link.Source, Target: link.Target, Similarity: link.Similarity}
	}
	excluded, err := knownDiscoveryPairs(ctx, db, pages)
	if err != nil {
		return nil, err
	}
	for _, link := range wiki.BuildGraph(graphNotes, graphLinks).Links {
		if link.Kind == "explicit" {
			excluded[discoveryPair(link.Source, link.Target)] = true
		}
	}
	pairs := map[[2]int64]discoveryPairCandidate{}
	addPair := func(seed, candidate discoveryPage, semantic *float64, allowWeak bool) bool {
		if seed.ID == candidate.ID || sourceIDsOverlap(seed.SourceIDs, candidate.SourceIDs) {
			return false
		}
		key := discoveryPair(seed.ID, candidate.ID)
		if excluded[key] {
			return false
		}
		lexical := discoveryLexical(seed, candidate)
		if !allowWeak && (semantic == nil || *semantic < 0.5) && lexical < 0.12 {
			return false
		}
		var bounded *float64
		if semantic != nil {
			value := math.Max(-1, math.Min(1, *semantic))
			bounded = &value
		}
		score := lexical
		if bounded != nil && *bounded > score {
			score = *bounded
		}
		score = math.Min(1, score)
		left, right := seed, candidate
		if left.ID > right.ID {
			left, right = right, left
		}
		ids := append(append([]int64{}, left.SourceIDs...), right.SourceIDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		unique := ids[:0]
		for _, id := range ids {
			if len(unique) == 0 || unique[len(unique)-1] != id {
				unique = append(unique, id)
			}
		}
		_, found := pairs[key]
		if !found || pairs[key].Score < score {
			pairs[key] = discoveryPairCandidate{key, left, right, unique, score, lexical, bounded}
		}
		return !found
	}
	nearestLimit := len(pages)
	if nearestLimit > 64 && nearestLimit > linkK {
		nearestLimit = 64
	}
	if linkK > 64 && linkK < nearestLimit {
		nearestLimit = linkK
	}
	for _, seedID := range seeds {
		seed := pages[seedID]
		embedding, err := db.Embedding(ctx, seedID)
		if err != nil && !errorsIsNoRows(err) {
			return nil, err
		}
		if err == nil {
			nearest, err := db.FindNearest(ctx, seedID, embedding, nearestLimit)
			if err != nil {
				return nil, err
			}
			added := 0
			for _, item := range nearest {
				candidate, found := pages[item.ID]
				if !found || sourceIDsOverlap(seed.SourceIDs, candidate.SourceIDs) {
					continue
				}
				similarity := item.Similarity
				if addPair(seed, candidate, &similarity, false) {
					added++
				}
				if added >= 8 {
					break
				}
			}
		}
		matches, err := db.FindIntegrationCandidates(ctx, seed.Title+"\n"+seed.Body, 16)
		if err != nil {
			return nil, err
		}
		for _, id := range matches {
			if candidate, found := pages[id]; found {
				addPair(seed, candidate, nil, false)
			}
		}
	}
	if len(pairs) == 0 && len(pages) <= 24 {
		for _, id := range seeds {
			for _, candidate := range pages {
				addPair(pages[id], candidate, nil, true)
			}
		}
	}
	result := make([]discoveryPairCandidate, 0, len(pairs))
	for _, pair := range pairs {
		result = append(result, pair)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Score != result[j].Score {
			return result[i].Score > result[j].Score
		}
		return fmt.Sprintf("%d:%d", result[i].Key[0], result[i].Key[1]) < fmt.Sprintf("%d:%d", result[j].Key[0], result[j].Key[1])
	})
	return result, nil
}

func errorsIsNoRows(err error) bool { return err == sql.ErrNoRows }
