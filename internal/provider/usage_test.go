package provider

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUsageLedgerPersistsMonthlyRemoteOutputTokens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "provider-usage.json")
	january := time.Date(2026, time.January, 20, 0, 0, 0, 0, time.UTC)
	february := time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	store := NewUsageStore(path)
	empty, err := store.Summary(january)
	if err != nil || empty.Period != "2026-01" || empty.OutputTokens != 0 {
		t.Fatalf("empty=%+v err=%v", empty, err)
	}
	recorded, err := store.Record(1_000_001, january)
	if err != nil || !recorded.HasWarning {
		t.Fatalf("recorded=%+v err=%v", recorded, err)
	}
	reopened := NewUsageStore(path)
	loaded, err := reopened.Summary(january)
	if err != nil || loaded.OutputTokens != 1_000_001 {
		t.Fatalf("loaded=%+v err=%v", loaded, err)
	}
	rolled, err := reopened.Summary(february)
	if err != nil || rolled.OutputTokens != 0 || rolled.HasWarning {
		t.Fatalf("new month=%+v err=%v", rolled, err)
	}
	if _, err := reopened.Record(-1, february); err == nil {
		t.Fatal("negative tokens recorded")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"period":"invalid","outputTokens":4}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewUsageStore(path).Summary(january); err == nil {
		t.Fatal("invalid ledger accepted")
	}
}
