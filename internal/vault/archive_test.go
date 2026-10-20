package vault

import "testing"

func TestTrackedDemoSourcesPassHashValidation(t *testing.T) {
	sources, err := LoadArchivedSources("../../demos/haca-2025-vault")
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 66 {
		t.Fatalf("archived source count = %d; want 66", len(sources))
	}
	for _, source := range sources {
		if source.ContentHash == "" || source.Transcript == "" || source.Title == "" {
			t.Fatal("accepted incomplete archived source")
		}
	}
}
