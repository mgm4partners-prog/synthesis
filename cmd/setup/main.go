package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func requiredModels(config app.Config) []string {
	seen := map[string]bool{}
	models := []string{}
	for _, model := range []string{config.ExtractModel, config.ConsolidateModel, config.IntegrateModel, config.RewriteModel, config.EmbedModel} {
		if model != "" && !seen[model] {
			seen[model] = true
			models = append(models, model)
		}
	}
	sort.Strings(models)
	return models
}

func ollamaVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost:11434/api/version", nil)
	if err != nil {
		return "", err
	}
	response, err := (&http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}).Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Ollama returned HTTP %d", response.StatusCode)
	}
	var result struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result); err != nil {
		return "", err
	}
	return result.Version, nil
}

func run() error {
	config, err := app.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	fmt.Printf("=== Synthesis setup for %s/%s ===\n", runtime.GOOS, runtime.GOARCH)
	version, err := ollamaVersion()
	if err != nil {
		return fmt.Errorf("Ollama is unavailable; install and start it from https://ollama.com/download, then rerun setup: %w", err)
	}
	fmt.Printf("Ollama is running (%s).\n", version)
	if _, err := exec.LookPath("yt-dlp"); err != nil {
		fmt.Println("yt-dlp is unavailable; install it before ingesting YouTube videos.")
	} else {
		fmt.Println("yt-dlp is installed.")
	}
	output, _ := exec.Command("ollama", "list").CombinedOutput()
	for _, model := range requiredModels(config) {
		if !strings.Contains(string(output), model) {
			fmt.Printf("Model missing: %s; run ollama pull %s\n", model, model)
		}
	}
	if _, err := vault.EnsureManifest(config.VaultDir); err != nil {
		return err
	}
	if _, err := wiki.EnsureSchema(config.VaultDir); err != nil {
		return err
	}
	fmt.Printf("Vault ready: %s\nRun: go run .\n", config.VaultDir)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
