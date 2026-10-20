package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArgumentsAndDestinationPreflight(t *testing.T) {
	args, err := parseArguments([]string{"--source", "/tmp/source", "--destination", "/tmp/destination", "--extract-model", "extract", "--editor-model", "edit", "--confirm", "RECOMPILE 2 SOURCES"})
	if err != nil || args.EmbeddingModel != "nomic-embed-text-v2-moe:latest" {
		t.Fatalf("parse arguments: %+v, %v", args, err)
	}
	for _, invalid := range [][]string{
		{"--source", "/tmp/source", "--source", "/tmp/other"},
		{"--source", "/tmp/source", "--destination"},
		{"--unrecognised"},
	} {
		if _, err := parseArguments(invalid); err == nil {
			t.Fatalf("accepted invalid arguments: %v", invalid)
		}
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := destinationPreflight(source, filepath.Join(source, "child"), false); err == nil {
		t.Fatal("accepted nested destination")
	}
	if err := destinationPreflight(source, destination, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "unrelated"), []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := destinationPreflight(source, destination, false); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("accepted non-empty destination: %v", err)
	}
}
