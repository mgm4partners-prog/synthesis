package vault

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrackedDemoHistoryCanRebuildSourceActions(t *testing.T) {
	actions, err := HistoryActions("../../demos/haca-2025-vault")
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) == 0 {
		t.Fatal("tracked demo has no recoverable ingest actions")
	}
}

func TestHistoryRejectsUnsafePathsBeforeRebuild(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "history", "sample")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	content := `{"formatVersion":1,"historyId":"f0391249-3f9f-41aa-b7c7-31ea194733f1","operation":"ingest","proposalId":1,"sourceHash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTitle":"Source","appliedAt":"2026-01-01T00:00:00.000Z","reviewMode":"manual","changes":[{"action":"new","pageTitle":"Page","notePath":"notes/../outside.md","afterHash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]}`
	if err := os.WriteFile(filepath.Join(directory, "manifest.json"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := HistoryActions(root); err == nil {
		t.Fatal("unsafe history path accepted")
	}
}
