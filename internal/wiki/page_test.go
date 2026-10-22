package wiki

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderedPageMatchesPortableMarkdown(t *testing.T) {
	hash := strings.Repeat("a", 64)
	page := Page{
		Title: "Evidence Map", Type: "synthesis",
		Body: "The available evidence supports the main claim.",
		Tags: []string{"research"}, Links: []string{"Claim One"},
	}
	got, err := RenderPage(page, []SourceReference{{
		Title: "Research report", URL: "https://example.test/report", ContentHash: hash,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\ntitle: \"Evidence Map\"\ntype: synthesis\ntags: [\"research\"]\nlinks: [\"Claim One\"]\n---\n\n# Evidence Map\n\nThe available evidence supports the main claim.\n<!-- synthesis-claim:" + hash + " -->\n\n## Related\n\n- [[Claim One]]\n\n## Sources\n\n- [Research report](<https://example.test/report>); SHA-256: `" + hash + "` <!-- synthesis-source:" + hash + " -->\n"
	if got != want {
		t.Fatalf("rendered Markdown differs:\n%s", got)
	}
	parsed, err := ParsePage(strings.ReplaceAll(got, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Title != page.Title || parsed.Body != page.Body || len(parsed.Links) != 1 || parsed.Links[0] != "Claim One" {
		t.Fatalf("parsed page differs: %+v", parsed)
	}
	if hashes := SourceHashes(got); len(hashes) != 1 || hashes[0] != hash {
		t.Fatalf("source hashes = %v", hashes)
	}
	citations, err := FindClaimCitations(got)
	if err != nil || len(citations) != 1 || citations[0].Text != page.Body || citations[0].SourceHashes[0] != hash {
		t.Fatalf("claim citations = %+v, %v", citations, err)
	}
}

func TestPageRejectsManagedBodyAndUnlinkedRelationship(t *testing.T) {
	page := Page{Title: "A", Type: "concept", Body: "Claim\n\n## Sources\n", Tags: []string{}, Links: []string{}}
	if _, err := ValidatePage(page); err == nil {
		t.Fatal("accepted managed Sources heading")
	}
	page.Body = "Claim"
	page.Relationships = []Relationship{{Target: "B", Type: "supports", PageHashes: []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}}}
	if _, err := ValidatePage(page); err == nil {
		t.Fatal("accepted relationship to unlinked page")
	}
}

func TestTrackedDemoPagesRemainReadable(t *testing.T) {
	paths, err := filepath.Glob("../../demos/haca-2025-vault/notes/*.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) < 300 {
		t.Fatalf("expected tracked demo pages, got %d", len(paths))
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if name == "index.md" || name == "log.md" {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParsePage(string(content)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestMarkdownHTMLDoesNotExecuteRawHTML(t *testing.T) {
	html, err := RenderHTML("# Heading\n\n<script>alert(1)</script>\n\n- [x] Done")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<script>") || !strings.Contains(html, "<h1") {
		t.Fatalf("unsafe or invalid HTML: %s", html)
	}
}

func TestFormatPageRanges(t *testing.T) {
	for _, test := range []struct {
		name  string
		pages []int
		want  string
	}{
		{"empty", nil, ""},
		{"invalid", []int{0, -1}, ""},
		{"single", []int{4}, "4"},
		{"mixed", []int{8, 3, 2, 3, 0, -2, 7, 10}, "2–3, 7–8, 10"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := FormatPageRanges(test.pages); got != test.want {
				t.Fatalf("FormatPageRanges(%v) = %q, want %q", test.pages, got, test.want)
			}
		})
	}
}
