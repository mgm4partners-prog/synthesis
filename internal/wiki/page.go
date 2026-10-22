package wiki

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

type Page struct {
	Title         string         `json:"title"`
	Type          string         `json:"type"`
	Body          string         `json:"body"`
	Tags          []string       `json:"tags"`
	Links         []string       `json:"links"`
	Relationships []Relationship `json:"relationships,omitempty"`
}

type Relationship struct {
	Target       string   `json:"target"`
	Type         string   `json:"type"`
	Explanation  string   `json:"explanation"`
	Significance string   `json:"significance"`
	PageHashes   []string `json:"pageHashes"`
	ConfirmedAt  string   `json:"confirmedAt"`
}

type SourceReference struct {
	Title       string
	URL         string
	ContentHash string
	Pages       []int
}

type ClaimCitation struct {
	Text         string
	SourceHashes []string
}

var (
	frontmatterPattern = regexp.MustCompile(`(?s)^---\n(.*?)\n---\n+`)
	fieldPattern       = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*):\s*(.*)$`)
	shaPattern         = regexp.MustCompile(`^[a-f0-9]{64}$`)
	claimPattern       = regexp.MustCompile(`^<!-- synthesis-claim:([a-f0-9]{64}(?:,[a-f0-9]{64})*) -->$`)
	sourcePattern      = regexp.MustCompile(`<!-- synthesis-source:([a-f0-9]{64}) -->`)
	pagePattern        = regexp.MustCompile(`;\s*pages:\s*(\d+(?:,\s*\d+)*)\s*;\s*SHA-256:`)
	managedHeading     = regexp.MustCompile(`(?m)^## (?:Related|Sources)\s*$`)
	managedClaim       = regexp.MustCompile(`(?m)^<!-- synthesis-claim:.* -->$`)
)

var pageTypes = map[string]bool{"concept": true, "entity": true, "synthesis": true}
var relationshipTypes = map[string]bool{
	"consolidation_candidate": true, "supports": true, "contradicts": true,
	"mechanistic": true, "causal_hypothesis": true, "temporal": true,
	"depends_on": true, "analogous": true, "shared_constraint": true,
	"research_gap": true,
}

func jsLength(value string) int { return len(utf16.Encode([]rune(value))) }

func requiredText(value, label string, max int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", fmt.Errorf("%s must not be empty", label)
	}
	if jsLength(text) > max {
		return "", fmt.Errorf("%s exceeds %d characters", label, max)
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%s must not contain control characters", label)
		}
	}
	return text, nil
}

func pageTitle(value, label string) (string, error) {
	title, err := requiredText(value, label, 120)
	if err != nil {
		return "", err
	}
	if strings.Contains(title, "[[") || strings.Contains(title, "]]") {
		return "", fmt.Errorf("%s must not contain wiki-link delimiters", label)
	}
	return title, nil
}

func unique(values []string, max int, label string, validate func(string, string) (string, error)) ([]string, error) {
	if len(values) > max {
		return nil, fmt.Errorf("%s must contain at most %d items", label, max)
	}
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for i, value := range values {
		parsed, err := validate(value, fmt.Sprintf("%s[%d]", label, i))
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(parsed)
		if !seen[key] {
			seen[key] = true
			result = append(result, parsed)
		}
	}
	return result, nil
}

func ValidatePage(page Page) (Page, error) {
	if !pageTypes[page.Type] {
		return Page{}, errors.New("wiki page.type must be concept, entity, or synthesis")
	}
	title, err := pageTitle(page.Title, "Wiki page.title")
	if err != nil {
		return Page{}, err
	}
	links, err := unique(page.Links, 50, "Wiki page.links", pageTitle)
	if err != nil {
		return Page{}, err
	}
	filtered := links[:0]
	for _, link := range links {
		if !strings.EqualFold(link, title) {
			filtered = append(filtered, link)
		}
	}
	links = filtered
	tags, err := unique(page.Tags, 12, "Wiki page.tags", func(v, label string) (string, error) {
		return requiredText(v, label, 64)
	})
	if err != nil {
		return Page{}, err
	}
	body := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(page.Body, "\r\n", "\n"), "\r", "\n"))
	if body == "" || jsLength(body) > 20_000 {
		return Page{}, errors.New("wiki page.body must contain 1-20000 characters")
	}
	for _, r := range body {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return Page{}, errors.New("wiki page.body must not contain control characters")
		}
	}
	if managedHeading.MatchString(body) || managedClaim.MatchString(body) {
		return Page{}, errors.New("wiki page.body must not contain compiler-managed headings or citations")
	}
	if len(page.Relationships) > 50 {
		return Page{}, errors.New("wiki page.relationships must contain at most 50 items")
	}
	linkSet := make(map[string]bool, len(links))
	for _, link := range links {
		linkSet[strings.ToLower(link)] = true
	}
	relationships := make([]Relationship, 0, len(page.Relationships))
	positions := make(map[string]int)
	for i, relationship := range page.Relationships {
		label := fmt.Sprintf("Wiki page.relationships[%d]", i)
		target, err := pageTitle(relationship.Target, label+".target")
		if err != nil {
			return Page{}, err
		}
		if strings.EqualFold(target, title) || !linkSet[strings.ToLower(target)] {
			return Page{}, fmt.Errorf("%s.target must reference another linked page", label)
		}
		if !relationshipTypes[relationship.Type] {
			return Page{}, fmt.Errorf("%s.type is not supported", label)
		}
		if len(relationship.PageHashes) < 2 || len(relationship.PageHashes) > 4 {
			return Page{}, fmt.Errorf("%s.pageHashes must contain 2-4 SHA-256 hashes", label)
		}
		seenHashes := make(map[string]bool)
		hashes := make([]string, 0, len(relationship.PageHashes))
		for _, hash := range relationship.PageHashes {
			if !shaPattern.MatchString(hash) {
				return Page{}, fmt.Errorf("%s.pageHashes must contain 2-4 SHA-256 hashes", label)
			}
			if !seenHashes[hash] {
				seenHashes[hash] = true
				hashes = append(hashes, hash)
			}
		}
		confirmed, err := requiredText(relationship.ConfirmedAt, label+".confirmedAt", 40)
		if err != nil {
			return Page{}, err
		}
		when, err := time.Parse(time.RFC3339Nano, confirmed)
		if err != nil {
			return Page{}, fmt.Errorf("%s.confirmedAt must be an ISO timestamp", label)
		}
		explanation, err := requiredText(relationship.Explanation, label+".explanation", 1000)
		if err != nil {
			return Page{}, err
		}
		significance, err := requiredText(relationship.Significance, label+".significance", 1000)
		if err != nil {
			return Page{}, err
		}
		parsed := Relationship{target, relationship.Type, explanation, significance, hashes, when.UTC().Format("2006-01-02T15:04:05.000Z")}
		key := strings.ToLower(target) + "|" + parsed.Type
		if position, found := positions[key]; found {
			relationships[position] = parsed
		} else {
			positions[key] = len(relationships)
			relationships = append(relationships, parsed)
		}
	}
	return Page{title, page.Type, body, tags, links, relationships}, nil
}

func normaliseLineEndings(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n")
}

func parseFields(value string) (map[string]string, error) {
	fields := make(map[string]string)
	name := ""
	fragments := []string{}
	commit := func() error {
		if name == "" {
			return nil
		}
		if _, exists := fields[name]; exists {
			return fmt.Errorf("wiki frontmatter.%s is duplicated", name)
		}
		fields[name] = strings.TrimSpace(strings.Join(fragments, " "))
		return nil
	}
	for _, line := range strings.Split(value, "\n") {
		if match := fieldPattern.FindStringSubmatch(line); match != nil {
			if err := commit(); err != nil {
				return nil, err
			}
			name = match[1]
			fragments = []string{}
			if match[2] != "" {
				fragments = append(fragments, strings.TrimSpace(match[2]))
			}
		} else if name == "" || strings.TrimSpace(line) == "" {
			return nil, errors.New("wiki frontmatter contains an invalid field")
		} else {
			fragments = append(fragments, strings.TrimSpace(line))
		}
	}
	if err := commit(); err != nil {
		return nil, err
	}
	return fields, nil
}

func removeTrailingCommas(value string) string {
	var b strings.Builder
	inString, escaped := false, false
	for i := 0; i < len(value); i++ {
		c := value[i]
		if inString {
			b.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			b.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(value) && (value[j] == ' ' || value[j] == '\t' || value[j] == '\n') {
				j++
			}
			if j < len(value) && (value[j] == ']' || value[j] == '}') {
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func jsonField(fields map[string]string, name string, target any) error {
	value, ok := fields[name]
	if !ok {
		return fmt.Errorf("wiki frontmatter.%s is missing", name)
	}
	if err := json.Unmarshal([]byte(removeTrailingCommas(value)), target); err != nil {
		return fmt.Errorf("wiki frontmatter.%s is invalid JSON", name)
	}
	return nil
}

func splitPage(markdown string) (map[string]string, string, error) {
	normalised := normaliseLineEndings(markdown)
	frontmatter := frontmatterPattern.FindStringSubmatchIndex(normalised)
	if frontmatter == nil {
		return nil, "", errors.New("wiki page has invalid frontmatter")
	}
	fields, err := parseFields(normalised[frontmatter[2]:frontmatter[3]])
	if err != nil {
		return nil, "", err
	}
	return fields, normalised[frontmatter[1]:], nil
}

func pageBody(content string, title string) (string, error) {
	headingEnd := strings.IndexByte(content, '\n')
	if headingEnd == -1 || !strings.HasPrefix(content, "# ") {
		return "", errors.New("wiki page must start with a level-one title")
	}
	if strings.TrimSpace(content[2:headingEnd]) != title {
		return "", errors.New("wiki page heading does not match frontmatter.title")
	}
	afterHeading := strings.TrimPrefix(content[headingEnd+1:], "\n")
	end := len(afterHeading)
	for _, marker := range []string{"\n\n## Related\n", "\n\n## Sources\n"} {
		if at := strings.Index(afterHeading, marker); at >= 0 && at < end {
			end = at
		}
	}
	return strings.TrimSpace(afterHeading[:end]), nil
}

func ParsePage(markdown string) (Page, error) {
	fields, content, err := splitPage(markdown)
	if err != nil {
		return Page{}, err
	}
	var page Page
	if err := jsonField(fields, "title", &page.Title); err != nil {
		return Page{}, err
	}
	page.Type = fields["type"]
	if err := jsonField(fields, "tags", &page.Tags); err != nil {
		return Page{}, err
	}
	if err := jsonField(fields, "links", &page.Links); err != nil {
		return Page{}, err
	}
	if _, found := fields["relationships"]; found {
		if err := jsonField(fields, "relationships", &page.Relationships); err != nil {
			return Page{}, err
		}
	}
	body, err := pageBody(content, page.Title)
	if err != nil {
		return Page{}, err
	}
	lines := []string{}
	for _, line := range strings.Split(body, "\n") {
		if !claimPattern.MatchString(line) {
			lines = append(lines, line)
		}
	}
	page.Body = regexp.MustCompile(`\n{3,}`).ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return ValidatePage(page)
}

func jsonText(value any) string {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return strings.TrimSuffix(b.String(), "\n")
}

func RenderLink(title string) (string, error) {
	valid, err := pageTitle(title, "Wiki link title")
	if err != nil {
		return "", err
	}
	return "[[" + valid + "]]", nil
}

func claimBlocks(body string) []string {
	blocks := regexp.MustCompile(`\n{2,}`).Split(body, -1)
	result := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if trimmed := strings.TrimSpace(block); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func validateSource(source SourceReference) (SourceReference, error) {
	title, err := requiredText(source.Title, "Source title", 500)
	if err != nil {
		return SourceReference{}, err
	}
	if !shaPattern.MatchString(source.ContentHash) {
		return SourceReference{}, errors.New("source contentHash must be a lowercase SHA-256 digest")
	}
	if source.URL != "" {
		if _, err := requiredText(source.URL, "Source URL", 2048); err != nil {
			return SourceReference{}, err
		}
		parsed, err := url.Parse(source.URL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return SourceReference{}, errors.New("source URL must be an absolute HTTP(S) URL")
		}
	}
	if len(source.Pages) > 50 {
		return SourceReference{}, errors.New("source pages must contain 1-50 positive integers")
	}
	seen := map[int]bool{}
	pages := make([]int, 0, len(source.Pages))
	for _, page := range source.Pages {
		if page < 1 {
			return SourceReference{}, errors.New("source pages must contain 1-50 positive integers")
		}
		if !seen[page] {
			seen[page] = true
			pages = append(pages, page)
		}
	}
	sort.Ints(pages)
	return SourceReference{title, source.URL, source.ContentHash, pages}, nil
}

func sourceLine(source SourceReference) string {
	safeTitle := strings.NewReplacer("[", `\[`, "]", `\]`).Replace(source.Title)
	location := safeTitle
	if source.URL != "" {
		location = "[" + safeTitle + "](<" + strings.ReplaceAll(source.URL, ">", "%3E") + ">)"
	}
	pageText := ""
	if len(source.Pages) > 0 {
		parts := make([]string, len(source.Pages))
		for i, page := range source.Pages {
			parts[i] = fmt.Sprint(page)
		}
		pageText = "; pages: " + strings.Join(parts, ", ")
	}
	return "- " + location + pageText + "; SHA-256: `" + source.ContentHash + "` <!-- synthesis-source:" + source.ContentHash + " -->"
}

func RenderPage(value Page, sources []SourceReference, citations []ClaimCitation) (string, error) {
	page, err := ValidatePage(value)
	if err != nil {
		return "", err
	}
	validatedSources := make([]SourceReference, len(sources))
	sourceSet := map[string]bool{}
	for i, source := range sources {
		parsed, err := validateSource(source)
		if err != nil {
			return "", err
		}
		validatedSources[i] = parsed
		sourceSet[parsed.ContentHash] = true
	}
	blocks := claimBlocks(page.Body)
	explicitCitations := citations != nil
	if citations == nil {
		citations = make([]ClaimCitation, len(blocks))
		for i, block := range blocks {
			hashes := make([]string, 0, len(sourceSet))
			seen := map[string]bool{}
			for _, source := range validatedSources {
				if !seen[source.ContentHash] {
					hashes = append(hashes, source.ContentHash)
					seen[source.ContentHash] = true
				}
			}
			citations[i] = ClaimCitation{block, hashes}
		}
	}
	if len(citations) != len(blocks) {
		return "", errors.New("wiki claim citations must match every body block")
	}
	if len(sources) == 0 && explicitCitations {
		return "", errors.New("wiki claim citations require a Sources section")
	}
	renderedBlocks := make([]string, len(blocks))
	for i, block := range blocks {
		if strings.TrimSpace(citations[i].Text) != block {
			return "", errors.New("wiki claim citations must match every body block")
		}
		if len(sources) == 0 {
			renderedBlocks[i] = block
			continue
		}
		if len(citations[i].SourceHashes) == 0 {
			return "", fmt.Errorf("wiki claim %d must cite sources present in the Sources section", i+1)
		}
		uniqueHashes := []string{}
		seen := map[string]bool{}
		for _, hash := range citations[i].SourceHashes {
			if !sourceSet[hash] {
				return "", fmt.Errorf("wiki claim %d must cite sources present in the Sources section", i+1)
			}
			if !seen[hash] {
				uniqueHashes = append(uniqueHashes, hash)
				seen[hash] = true
			}
		}
		renderedBlocks[i] = block + "\n<!-- synthesis-claim:" + strings.Join(uniqueHashes, ",") + " -->"
	}
	front := []string{"---", "title: " + jsonText(page.Title), "type: " + page.Type,
		"tags: [" + jsonList(page.Tags) + "]", "links: [" + jsonList(page.Links) + "]"}
	if len(page.Relationships) > 0 {
		front = append(front, "relationships: "+jsonText(page.Relationships))
	}
	front = append(front, "---")
	body := page.Body
	if len(sources) > 0 {
		body = strings.Join(renderedBlocks, "\n\n")
	}
	sections := []string{strings.Join(front, "\n"), "# " + page.Title, body}
	if len(page.Links) > 0 {
		lines := make([]string, len(page.Links))
		for i, link := range page.Links {
			lines[i] = "- [[" + link + "]]"
		}
		sections = append(sections, "## Related\n\n"+strings.Join(lines, "\n"))
	}
	if len(sources) > 0 {
		lines := make([]string, len(validatedSources))
		for i, source := range validatedSources {
			lines[i] = sourceLine(source)
		}
		sections = append(sections, "## Sources\n\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(sections, "\n\n") + "\n", nil
}

func jsonList(values []string) string {
	items := make([]string, len(values))
	for i, value := range values {
		items[i] = jsonText(value)
	}
	return strings.Join(items, ", ")
}

func SourceHashes(markdown string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, match := range sourcePattern.FindAllStringSubmatch(markdown, -1) {
		if !seen[match[1]] {
			seen[match[1]] = true
			result = append(result, match[1])
		}
	}
	return result
}

func SourcePages(markdown, hash string) []int {
	if !shaPattern.MatchString(hash) {
		return nil
	}
	marker := "<!-- synthesis-source:" + hash + " -->"
	markerAt := strings.Index(markdown, marker)
	if markerAt == -1 {
		return nil
	}
	bulletAt := strings.LastIndex(markdown[:markerAt], "\n- ")
	if bulletAt == -1 {
		bulletAt = 0
	}
	match := pagePattern.FindStringSubmatch(markdown[bulletAt:markerAt])
	if match == nil {
		return nil
	}
	parts := strings.Split(match[1], ",")
	if len(parts) > 50 {
		return nil
	}
	seen := map[int]bool{}
	result := []int{}
	for _, part := range parts {
		var value int
		if _, err := fmt.Sscan(strings.TrimSpace(part), &value); err != nil || value < 1 {
			return nil
		}
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Ints(result)
	return result
}

// FormatPageRanges presents positive page numbers as sorted, compact ranges.
func FormatPageRanges(pages []int) string {
	values := make([]int, 0, len(pages))
	seen := make(map[int]bool, len(pages))
	for _, page := range pages {
		if page > 0 && !seen[page] {
			seen[page] = true
			values = append(values, page)
		}
	}
	if len(values) == 0 {
		return ""
	}
	sort.Ints(values)
	ranges := make([]string, 0, len(values))
	start, end := values[0], values[0]
	appendRange := func() {
		if start == end {
			ranges = append(ranges, strconv.Itoa(start))
		} else {
			ranges = append(ranges, strconv.Itoa(start)+"–"+strconv.Itoa(end))
		}
	}
	for _, page := range values[1:] {
		if page-end == 1 {
			end = page
			continue
		}
		appendRange()
		start, end = page, page
	}
	appendRange()
	return strings.Join(ranges, ", ")
}

// FindClaimCitations reads compiler-managed markers, with the same legacy
// fallback used for pages written before claim-level markers were added.
func FindClaimCitations(markdown string) ([]ClaimCitation, error) {
	page, err := ParsePage(markdown)
	if err != nil {
		return nil, err
	}
	_, content, err := splitPage(markdown)
	if err != nil {
		return nil, err
	}
	rawBody, err := pageBody(content, page.Title)
	if err != nil {
		return nil, err
	}
	rawBlocks := claimBlocks(rawBody)
	merged := make([]string, 0, len(rawBlocks))
	for _, block := range rawBlocks {
		if claimPattern.MatchString(block) && len(merged) > 0 {
			previous := merged[len(merged)-1]
			lines := strings.Split(previous, "\n")
			if !claimPattern.MatchString(lines[len(lines)-1]) {
				merged[len(merged)-1] = previous + "\n" + block
				continue
			}
		}
		merged = append(merged, block)
	}
	sources := SourceHashes(markdown)
	sourceSet := map[string]bool{}
	for _, hash := range sources {
		sourceSet[hash] = true
	}
	hasMarkers := false
	for _, block := range merged {
		lines := strings.Split(block, "\n")
		if claimPattern.MatchString(lines[len(lines)-1]) {
			hasMarkers = true
			break
		}
	}
	if !hasMarkers {
		result := []ClaimCitation{}
		for _, text := range claimBlocks(page.Body) {
			result = append(result, ClaimCitation{text, append([]string(nil), sources...)})
		}
		return result, nil
	}
	result := make([]ClaimCitation, 0, len(merged))
	for i, block := range merged {
		lines := strings.Split(block, "\n")
		marker := claimPattern.FindStringSubmatch(lines[len(lines)-1])
		if marker == nil {
			return nil, fmt.Errorf("wiki claim %d is missing source citations", i+1)
		}
		seen := map[string]bool{}
		hashes := []string{}
		for _, hash := range strings.Split(marker[1], ",") {
			if !sourceSet[hash] {
				return nil, fmt.Errorf("wiki claim %d cites a source absent from the Sources section", i+1)
			}
			if !seen[hash] {
				seen[hash] = true
				hashes = append(hashes, hash)
			}
		}
		text := strings.TrimSpace(strings.Join(lines[:len(lines)-1], "\n"))
		if text == "" {
			return nil, fmt.Errorf("wiki claim %d must not be empty", i+1)
		}
		result = append(result, ClaimCitation{text, hashes})
	}
	return result, nil
}
