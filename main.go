package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	server "github.com/The-Strategy-Unit/synthesis/internal/http"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/startup"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

//go:embed web/index.html web/style.css web/app.js web/d3.v7.min.js
//go:embed web/api_client.js web/discovery_review.js web/graph_renderer.js web/graph_workspace.js web/ingest_controller.js web/proposal_review.js web/provider_settings.js web/source_browser.js
//go:embed web/graph_layout.js web/ingest_source.js web/provider_readiness.js web/provider_usage.js web/reader_workspace.js web/review_workflow.js web/search_results.js web/semantic_index.js web/ui_shell.js
var browserAssets embed.FS

const usage = "Usage: synthesis [--vault <path>] [--no-open] [--help]"

type options struct {
	VaultPath         string
	OpenBrowser, Help bool
}

func parseOptions(args []string) (options, error) {
	result := options{OpenBrowser: true}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--help":
			if result.Help {
				return options{}, errors.New(usage)
			}
			result.Help = true
		case "--no-open":
			if !result.OpenBrowser {
				return options{}, errors.New(usage)
			}
			result.OpenBrowser = false
		case "--vault":
			i++
			if i >= len(args) || result.VaultPath != "" || args[i] == "" || strings.HasPrefix(args[i], "--") || len(utf16.Encode([]rune(args[i]))) > 4096 {
				return options{}, errors.New(usage)
			}
			for _, r := range args[i] {
				if unicode.IsControl(r) {
					return options{}, errors.New(usage)
				}
			}
			result.VaultPath = args[i]
		default:
			return options{}, errors.New(usage)
		}
	}
	return result, nil
}

func ensureOrdinaryDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Vault storage %s must be an ordinary directory", path)
	}
	return nil
}

func serveVault(ctx context.Context, config app.Config, assets fs.FS, allowSwitch, openBrowser bool) (bool, error) {
	root, err := filepath.Abs(config.VaultDir)
	if err != nil {
		return false, err
	}
	config.VaultDir = root
	for _, path := range []string{root, filepath.Join(root, "notes"), filepath.Join(root, "sources"), filepath.Join(root, "history")} {
		if err := ensureOrdinaryDirectory(path); err != nil {
			return false, err
		}
	}
	lock, err := vault.AcquireProcessLock(ctx, root)
	if err != nil {
		return false, err
	}
	defer lock.Release()
	if _, err := vault.EnsureManifest(root); err != nil {
		return false, err
	}
	if _, err := wiki.EnsureSchema(root); err != nil {
		return false, err
	}
	recovered, err := vault.RecoverPendingOperations(root)
	if err != nil {
		return false, fmt.Errorf("recover pending vault writes: %w", err)
	}
	db, err := catalogue.Open(ctx, root, config.EmbedDimensions)
	if err != nil {
		return false, err
	}
	defer db.Close()
	if len(recovered) > 0 {
		if _, err := app.RebuildCatalogue(ctx, db, root); err != nil {
			return false, fmt.Errorf("rebuild catalogue after recovery: %w", err)
		}
		for _, operation := range recovered {
			if err := vault.CompleteOperation(operation); err != nil {
				return false, fmt.Errorf("complete recovered vault write: %w", err)
			}
		}
	}
	active, err := provider.ResolveActive(filepath.Join(config.AppDataDir, "provider-profile.json"), provider.EnvironmentProviders{Chat: provider.ChatProvider{APIBase: config.ChatAPIBase, APIKey: config.ChatAPIKey, ExtractModel: config.ExtractModel, ConsolidateModel: config.ConsolidateModel, IntegrateModel: config.IntegrateModel, RewriteModel: config.RewriteModel}, Embedding: provider.EmbeddingProvider{APIBase: config.EmbedAPIBase, APIKey: config.EmbedAPIKey, Model: config.EmbedModel}, Dimensions: config.EmbedDimensions}, provider.NewSecretStore())
	if err == nil {
		if identity, identityErr := provider.EmbeddingIdentity(active.Embedding.APIBase, active.Embedding.Model, config.EmbedDimensions); identityErr == nil {
			_, _ = db.ActivateSemanticIndex(ctx, identity)
		}
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(config.Host, fmt.Sprint(config.Port)))
	if err != nil {
		return false, err
	}
	defer listener.Close()
	usageStore := provider.NewUsageStore(filepath.Join(config.AppDataDir, "provider-usage.json"))
	client := provider.Client{RecordUsage: func(tokens int64, at time.Time) error { _, err := usageStore.Record(tokens, at); return err }}
	switchRequested := make(chan struct{}, 1)
	handler := server.Handler{DB: db, Config: config, Assets: assets, ProviderClient: client, Usage: usageStore}
	if allowSwitch {
		handler.OnVaultSwitch = func() {
			select {
			case switchRequested <- struct{}{}:
			default:
			}
		}
	}
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	finished := make(chan error, 1)
	go func() {
		err := httpServer.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		finished <- err
	}()
	url := "http://" + net.JoinHostPort(config.Host, fmt.Sprint(config.Port))
	fmt.Printf("Open browser to: %s\n", url)
	if openBrowser {
		go func() { _ = startup.OpenBrowser(url) }()
	}
	var switched bool
	var serveErr error
	select {
	case <-switchRequested:
		switched = true
	case serveErr = <-finished:
	case <-ctx.Done():
		serveErr = ctx.Err()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdown)
	if switched {
		return true, nil
	}
	if errors.Is(serveErr, context.Canceled) {
		return false, nil
	}
	return false, serveErr
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "--pdf-worker" {
		return ingest.RunPDFWorker(args[1:], os.Stdin, os.Stdout)
	}
	options, err := parseOptions(args)
	if err != nil {
		return err
	}
	if options.Help {
		fmt.Println("Synthesis - local-first knowledge compiler\n\n" + usage + "\nStart without --vault to choose a vault in the browser.\n\nOptions:\n  --vault    Start with the vault at the supplied path.\n  --no-open  Start without opening a browser.\n  --help     Show this help and exit.")
		return nil
	}
	config, err := app.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	if !options.OpenBrowser {
		config.OpenBrowser = false
	}
	configuredVault := strings.TrimSpace(os.Getenv("SYNTHESIS_VAULT"))
	if options.VaultPath != "" {
		root, err := startup.ValidateExistingVaultDirectory(options.VaultPath)
		if err != nil {
			return err
		}
		config.VaultDir = root
	}
	assets, err := fs.Sub(browserAssets, "web")
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	allowSwitch := options.VaultPath == "" && configuredVault == "" && startup.IsLoopbackHost(config.Host) && config.PublicOrigin == "" && !config.TrustProxyAuth
	selectedWithChooser := false
	if allowSwitch {
		config.VaultDir, err = startup.ChooseVault(ctx, config.Host, config.Port, config.VaultDir, "Open default vault", "", config.OpenBrowser)
		if err != nil {
			return err
		}
		selectedWithChooser = true
	}
	previous := config.VaultDir
	for ctx.Err() == nil {
		switched, err := serveVault(ctx, config, assets, allowSwitch, config.OpenBrowser && !selectedWithChooser)
		if err != nil {
			if !allowSwitch || !selectedWithChooser {
				return err
			}
			fmt.Fprintln(os.Stderr, "The selected vault could not be opened safely.")
			config.VaultDir, err = startup.ChooseVault(ctx, config.Host, config.Port, previous, "Reopen previous vault", "That vault could not be opened. Choose another vault or reopen the previous one.", false)
			if err != nil {
				return err
			}
			selectedWithChooser = true
			continue
		}
		if !switched {
			return nil
		}
		previous = config.VaultDir
		config.VaultDir, err = startup.ChooseVault(ctx, config.Host, config.Port, previous, "Reopen previous vault", "Current vault closed safely. Choose another vault.", false)
		if err != nil {
			return err
		}
		selectedWithChooser = true
	}
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
