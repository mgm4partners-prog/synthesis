package ingest

import (
	"strings"
	"testing"
)

func TestSplitTranscriptPreservesOrderedContentAndBoundsCalls(t *testing.T) {
	paragraphs := []string{}
	for i := 0; i < 30; i++ {
		paragraphs = append(paragraphs, "Evidence paragraph about a durable finding. Details follow. 🧪")
	}
	text := strings.Join(paragraphs, "\n\n")
	chunks, err := SplitTranscript(text, 500, 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 || len(chunks) > 32 {
		t.Fatalf("unexpected chunk count %d", len(chunks))
	}
	for index, chunk := range chunks {
		if utf16Length(chunk) > 500 {
			t.Fatalf("chunk %d has %d UTF-16 units", index, utf16Length(chunk))
		}
	}
	if !strings.HasPrefix(chunks[0], paragraphs[0]) || !strings.HasSuffix(chunks[len(chunks)-1], paragraphs[len(paragraphs)-1]) {
		t.Fatal("chunk boundaries lost source content")
	}
}

func TestSplitTranscriptKeepsPDFPageContext(t *testing.T) {
	text := "## PDF page 1\n\n" + strings.Repeat("First page sentence. ", 100) + "\n\n## PDF page 2\n\n" + strings.Repeat("Second page sentence. ", 100)
	chunks, err := SplitTranscript(text, 700, 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 {
		t.Fatal("expected multiple chunks")
	}
	for index, chunk := range chunks[1:] {
		if !strings.HasPrefix(chunk, "## PDF page ") {
			t.Fatalf("chunk %d has no PDF page context", index+1)
		}
	}
}
