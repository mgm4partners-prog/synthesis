package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
)

func TestOptionsMatchStandaloneCommand(t *testing.T) {
	parsed, err := parseOptions([]string{"--vault", "./vault", "--no-open"})
	if err != nil || parsed.VaultPath != "./vault" || parsed.OpenBrowser {
		t.Fatalf("options=%+v err=%v", parsed, err)
	}
	for _, args := range [][]string{{"--vault"}, {"--vault", "../x", "--vault", "../y"}, {"--bad"}, {"--no-open", "--no-open"}} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("accepted invalid options: %v", args)
		}
	}
}

func TestNewVaultStartsAndSwitchesWithoutProvider(t *testing.T) {
	root := t.TempDir()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	assets, err := fs.Sub(browserAssets, "web")
	if err != nil {
		t.Fatal(err)
	}
	config := app.Config{VaultDir: filepath.Join(root, "vault"), AppDataDir: filepath.Join(root, "config"), Host: "127.0.0.1", Port: port, EmbedDimensions: 64}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type outcome struct {
		Switched bool
		Err      error
	}
	finished := make(chan outcome, 1)
	go func() {
		switched, err := serveVault(ctx, config, assets, true, false)
		finished <- outcome{switched, err}
	}()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: time.Second}
	var response *http.Response
	for i := 0; i < 100; i++ {
		response, err = client.Get(base + "/api/config")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || !strings.Contains(string(content), `"vaultSwitchEnabled":true`) {
		t.Fatalf("config=%d %s", response.StatusCode, content)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/vault/switch", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/json")
	response, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != 202 {
		t.Fatalf("switch status=%d", response.StatusCode)
	}
	select {
	case result := <-finished:
		if result.Err != nil || !result.Switched {
			t.Fatalf("startup result=%+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not close after vault switch")
	}
	for _, name := range []string{"vault.json", "schema.md"} {
		if _, err := os.Stat(filepath.Join(config.VaultDir, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
}
