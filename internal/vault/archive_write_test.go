package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
)

func TestPersistSourceKeepsOriginalEvidenceAndStableIdentity(t *testing.T) {
	root := t.TempDir()
	source := ingest.Source{Title: "Evidence", SourceType: "markdown", Transcript: "Extracted evidence", OriginalFile: ingest.OriginalFile{FileName: "evidence.md", MediaType: "text/markdown", Bytes: []byte("# Original evidence\n")}}
	hash, path, summary, err := PersistSource(root, source, "Source summary")
	if err != nil || path == "" || summary != "Source summary" {
		t.Fatalf("archive hash=%q path=%q summary=%q err=%v", hash, path, summary, err)
	}
	archived, err := LoadArchivedSource(root, hash)
	if err != nil || archived.OriginalFile == nil || string(archived.OriginalFile.Bytes) != "# Original evidence\n" || !archived.ExtractedTextVerified {
		t.Fatalf("archived=%v err=%v", archived, err)
	}
	_, secondPath, _, err := PersistSource(root, source, "New summary should not replace prior evidence")
	if err != nil || secondPath != path {
		t.Fatalf("repeat archive path=%q err=%v", secondPath, err)
	}
	if err := os.WriteFile(path, []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := PersistSource(root, source, "Source summary"); err == nil {
		t.Fatal("archive accepted changed immutable source content")
	}
}

func TestPersistPlainTextMetadataKeepsLegacyOptionalFieldsAbsent(t *testing.T) {
	root := t.TempDir()
	hash, _, _, err := PersistSource(root, ingest.Source{Title: "Plain text", SourceType: "text", Transcript: "Evidence text"}, "Summary")
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(root, "sources", hash, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(content, &metadata); err != nil {
		t.Fatal(err)
	}
	for _, optional := range []string{"originalFileName", "mediaType", "pageCount", "extractedTextHash"} {
		if _, found := metadata[optional]; found {
			t.Fatalf("legacy optional field %s was present", optional)
		}
	}
}
