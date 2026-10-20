package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

const usage = `Usage: go run ./cmd/recompile --source <existing-vault> --destination <new-vault> --extract-model <model> --editor-model <model> [--embedding-model <model>] --confirm "RECOMPILE N SOURCES" [--resume]`

type arguments struct {
	Source, Destination, ExtractModel, EditorModel, EmbeddingModel, Confirmation string
	Resume                                                                       bool
}

func parseArguments(args []string) (arguments, error) {
	values := map[string]string{}
	result := arguments{EmbeddingModel: "nomic-embed-text-v2-moe:latest"}
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if flag == "--resume" {
			if result.Resume {
				return arguments{}, errors.New("--resume may be supplied only once")
			}
			result.Resume = true
			continue
		}
		if flag != "--source" && flag != "--destination" && flag != "--extract-model" && flag != "--editor-model" && flag != "--embedding-model" && flag != "--confirm" {
			return arguments{}, fmt.Errorf("Unknown argument: %s", flag)
		}
		if _, found := values[flag]; found {
			return arguments{}, fmt.Errorf("%s may be supplied only once", flag)
		}
		i++
		if i >= len(args) || strings.TrimSpace(args[i]) == "" || strings.HasPrefix(args[i], "--") {
			return arguments{}, fmt.Errorf("%s requires a value", flag)
		}
		values[flag] = strings.TrimSpace(args[i])
	}
	for _, flag := range []string{"--source", "--destination", "--extract-model", "--editor-model", "--confirm"} {
		if values[flag] == "" {
			return arguments{}, fmt.Errorf("%s is required", flag)
		}
	}
	for _, flag := range []string{"--extract-model", "--editor-model", "--embedding-model"} {
		value := values[flag]
		if value == "" {
			continue
		}
		if len(utf16.Encode([]rune(value))) > 200 {
			return arguments{}, fmt.Errorf("%s is invalid", flag)
		}
		for _, r := range value {
			if unicode.IsControl(r) {
				return arguments{}, fmt.Errorf("%s is invalid", flag)
			}
		}
	}
	var err error
	result.Source, err = filepath.Abs(values["--source"])
	if err != nil {
		return arguments{}, err
	}
	result.Destination, err = filepath.Abs(values["--destination"])
	if err != nil {
		return arguments{}, err
	}
	result.ExtractModel = values["--extract-model"]
	result.EditorModel = values["--editor-model"]
	result.Confirmation = values["--confirm"]
	if model := values["--embedding-model"]; model != "" {
		result.EmbeddingModel = model
	}
	return result, nil
}

func contained(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && (relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))))
}

func destinationPreflight(source, destination string, resume bool) error {
	if contained(source, destination) || contained(destination, source) {
		return errors.New("Source and destination vaults must be separate siblings")
	}
	info, err := os.Lstat(destination)
	if errors.Is(err, os.ErrNotExist) {
		if resume {
			return errors.New("Cannot resume: destination does not exist")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Destination must be an ordinary directory")
	}
	if resume {
		for _, file := range []string{"vault.json", "schema.md"} {
			item, err := os.Lstat(filepath.Join(destination, file))
			if err != nil || !item.Mode().IsRegular() {
				return fmt.Errorf("Cannot resume: destination %s is invalid", file)
			}
		}
		return nil
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errors.New("Destination must be empty; use --resume only for an interrupted recompilation")
	}
	return nil
}

var logSourceHash = regexp.MustCompile("(?m)^[-] Source SHA-256: `([a-f0-9]{64})`$")

func loggedHashes(root string) (map[string]bool, error) {
	content, err := os.ReadFile(filepath.Join(root, "notes", "log.md"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := map[string]bool{}
	for _, match := range logSourceHash.FindAllStringSubmatch(string(content), -1) {
		result[match[1]] = true
	}
	return result, nil
}

func sourceInput(archived vault.ArchivedSource) ingest.Source {
	input := ingest.Source{Transcript: archived.Transcript, Title: archived.Title, SourceURL: archived.SourceURL, SourceType: archived.SourceType, PageCount: archived.PageCount}
	if archived.OriginalFile != nil {
		input.OriginalFile = *archived.OriginalFile
	}
	return input
}

func repairLog(ctx context.Context, db *catalogue.DB, root string, archived vault.ArchivedSource) error {
	source, err := db.GetSourceByHash(ctx, archived.ContentHash)
	if err != nil {
		return err
	}
	notes, err := db.NotesForSource(ctx, source.ID)
	if err != nil {
		return err
	}
	changes := make([]wiki.LogChange, len(notes))
	for i, note := range notes {
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			return err
		}
		page, err := wiki.ParsePage(string(content))
		if err != nil {
			return err
		}
		action := "update"
		if note.Action == "new" {
			action = "create"
		} else if note.Action == "contradict" {
			action = "contradict"
		} else if note.Action != "merge" {
			return fmt.Errorf("Recompiled source has invalid note action: %s", note.Action)
		}
		changes[i] = wiki.LogChange{Action: action, PageTitle: page.Title, PageType: page.Type}
	}
	return app.AppendWikiLog(root, wiki.LogEntry{Operation: "ingest", Subject: source.Title, ContentHash: archived.ContentHash, Changes: changes})
}

func run(args arguments) error {
	if _, err := vault.LoadManifest(args.Source); err != nil {
		return err
	}
	sources, err := vault.LoadArchivedSources(args.Source)
	if err != nil {
		return err
	}
	expected := fmt.Sprintf("RECOMPILE %d SOURCES", len(sources))
	if args.Confirmation != expected {
		return fmt.Errorf("Confirmation must be exactly: %s", expected)
	}
	if err := destinationPreflight(args.Source, args.Destination, args.Resume); err != nil {
		return err
	}
	schema, err := wiki.LoadSchema(args.Source)
	if err != nil {
		return err
	}
	config, err := app.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	config.VaultDir = args.Destination
	config.ExtractModel = args.ExtractModel
	config.ConsolidateModel = args.EditorModel
	config.IntegrateModel = args.EditorModel
	config.RewriteModel = args.EditorModel
	config.EmbedModel = args.EmbeddingModel
	active := provider.ActiveProviders{Source: "environment", Chat: provider.ChatProvider{APIBase: config.ChatAPIBase, APIKey: config.ChatAPIKey, ExtractModel: config.ExtractModel, ConsolidateModel: config.ConsolidateModel, IntegrateModel: config.IntegrateModel, RewriteModel: config.RewriteModel}, Embedding: provider.EmbeddingProvider{APIBase: config.EmbedAPIBase, APIKey: config.EmbedAPIKey, Model: config.EmbedModel}}
	ctx := context.Background()
	client := provider.Client{}
	readiness, err := client.CheckReadiness(ctx, active)
	if err != nil {
		return err
	}
	if !readiness.Ready {
		return fmt.Errorf("Provider is not ready; missing models: %s", strings.Join(append(readiness.Chat.MissingModels, readiness.Embedding.MissingModels...), ", "))
	}
	if err := os.MkdirAll(args.Destination, 0700); err != nil {
		return err
	}
	lock, err := vault.AcquireProcessLock(ctx, args.Destination)
	if err != nil {
		return err
	}
	defer lock.Release()
	if _, err := vault.EnsureManifest(args.Destination); err != nil {
		return err
	}
	for _, directory := range []string{"notes", "sources", "history"} {
		if err := os.MkdirAll(filepath.Join(args.Destination, directory), 0700); err != nil {
			return err
		}
	}
	if args.Resume {
		destinationSchema, err := wiki.LoadSchema(args.Destination)
		if err != nil {
			return err
		}
		if destinationSchema != schema {
			return errors.New("Cannot resume because the destination schema differs from the source vault")
		}
	} else {
		if _, err := app.SaveWikiSchema(args.Destination, schema); err != nil {
			return err
		}
	}
	db, err := catalogue.Open(ctx, args.Destination, config.EmbedDimensions)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := app.RebuildWikiIndex(ctx, db, args.Destination); err != nil {
		return err
	}
	logged, err := loggedHashes(args.Destination)
	if err != nil {
		return err
	}
	batchID, err := app.NewBatchID()
	if err != nil {
		return err
	}
	fmt.Printf("Recompiling %d archived sources\n  extract: %s\n  edit: %s\n  embed: %s\n  destination: %s\n", len(sources), args.ExtractModel, args.EditorModel, args.EmbeddingModel, args.Destination)
	for index, archived := range sources {
		prefix := fmt.Sprintf("[%d/%d]", index+1, len(sources))
		fmt.Printf("%s %s\n", prefix, archived.Title)
		last := ""
		send := func(stage string, _ map[string]any) {
			if stage != last {
				fmt.Printf("%s   %s\n", prefix, stage)
			}
			last = stage
		}
		staged, err := app.StageSource(ctx, db, args.Destination, sourceInput(archived), active, client, send)
		if err != nil {
			return err
		}
		if staged.Kind == "already-applied" {
			if !logged[archived.ContentHash] {
				if err := repairLog(ctx, db, args.Destination, archived); err != nil {
					return err
				}
				logged[archived.ContentHash] = true
				fmt.Printf("%s   repaired catalogue log\n", prefix)
			}
			fmt.Printf("%s   already applied\n", prefix)
			continue
		}
		if staged.Proposal == nil {
			return errors.New("recompilation did not stage a proposal")
		}
		applied, err := app.ApproveProposalAutomatic(ctx, db, args.Destination, staged.Proposal.ID, batchID, active, client, config.EmbedDimensions, send)
		if err != nil {
			return err
		}
		fmt.Printf("%s   accepted: %d new, %d merged, %d conflicting\n", prefix, applied.NewCount, applied.MergeCount, applied.ContradictCount)
	}
	identity, err := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, config.EmbedDimensions)
	if err != nil {
		return err
	}
	status, err := db.SemanticStatus(ctx, &identity)
	if err != nil {
		return err
	}
	if !status.Complete {
		return fmt.Errorf("Semantic index is incomplete (%d/%d pages)", status.Embedded, status.Total)
	}
	links, err := db.ComputeLinks(ctx, 8)
	if err != nil {
		return err
	}
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Recompilation complete: %d pages, %d semantic proximity suggestions.\n", len(notes), links)
	return nil
}

func main() {
	args, err := parseArguments(os.Args[1:])
	if err == nil {
		err = run(args)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(1)
	}
}
