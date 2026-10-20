package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
	"github.com/The-Strategy-Unit/synthesis/internal/vault"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
	"github.com/chromedp/chromedp"
)

func browserCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Microsoft\Edge\Application\msedge.exe`}
	case "darwin":
		return []string{"/Applications/Chromium.app/Contents/MacOS/Chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
	default:
		return []string{"google-chrome", "google-chrome-stable", "microsoft-edge", "ungoogled-chromium", "chromium", "chromium-browser"}
	}
}

func systemEnv() []string {
	keys := []string{"PATH", "SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "LANG", "LC_ALL"}
	result := []string{}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			result = append(result, key+"="+value)
		}
	}
	return result
}

func browserExecutable(explicit string) (string, error) {
	if explicit != "" {
		if path, err := exec.LookPath(explicit); err == nil {
			return path, nil
		}
		return "", fmt.Errorf("browser %s was not found", explicit)
	}
	for _, candidate := range browserCandidates() {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", errors.New("Chrome, Chromium, or Edge is required for browser smoke")
}

func seedVault(root string) error {
	if _, err := vault.EnsureManifest(root); err != nil {
		return err
	}
	if _, err := wiki.EnsureSchema(root); err != nil {
		return err
	}
	transcript := "Controlled evidence supports a stable operational fact."
	sum := sha256.Sum256([]byte(transcript))
	hash := hex.EncodeToString(sum[:])
	if _, _, _, err := vault.PersistSource(root, ingest.Source{Title: "Controlled operational evidence", Transcript: transcript, SourceType: "text"}, "Short controlled evidence for the reader workspace."); err != nil {
		return err
	}
	pages := []wiki.Page{{Title: "Operational fact", Type: "concept", Body: "The controlled operational fact remains stable.", Tags: []string{"operations"}, Links: []string{"Supporting context"}}, {Title: "Supporting context", Type: "concept", Body: "Supporting context explains how the operational fact is used.", Tags: []string{"operations"}, Links: []string{"Operational fact"}}}
	for i := 0; i < 32; i++ {
		pages = append(pages, wiki.Page{Title: fmt.Sprintf("Research topic %d: interpreting evidence across populations and settings", i+1), Type: "concept", Body: "A synthetic research topic for graph readability checks.", Tags: []string{"research"}, Links: []string{}})
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0700); err != nil {
		return err
	}
	for i, page := range pages {
		content, err := wiki.RenderPage(page, []wiki.SourceReference{{Title: "Controlled operational evidence", ContentHash: hash}}, nil)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(root, "notes", fmt.Sprintf("page-%02d.md", i)), []byte(content), 0600); err != nil {
			return err
		}
	}
	db, err := catalogue.Open(context.Background(), root, 64)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = app.RebuildCatalogue(context.Background(), db, root)
	return err
}

func waitForBrowser(ctx context.Context, expression string) error {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		ready, err := chromedp.Run(ctx, chromedp.Evaluate[bool](expression))
		if err == nil && ready {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("browser condition did not become true: %s", expression)
}

func smoke(executable, browser string) error {
	path, err := filepath.Abs(executable)
	if err != nil {
		return err
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return errors.New("compiled executable must be an ordinary file")
	}
	browser, err = browserExecutable(browser)
	if err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "synthesis-browser-smoke-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	vaultRoot := filepath.Join(root, "vault")
	if err := seedVault(vaultRoot); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, path, "--no-open")
	command.Env = append(systemEnv(), "SYNTHESIS_VAULT="+vaultRoot, "SYNTHESIS_APP_DATA="+filepath.Join(root, "config"), "SYNTHESIS_HOST=127.0.0.1", "SYNTHESIS_PORT="+strconv.Itoa(port), "SYNTHESIS_OPEN_BROWSER=false", "SYNTHESIS_EMBED_DIMENSIONS=64")
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return err
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	ready := false
	for i := 0; i < 100; i++ {
		response, err := client.Get(base + "/api/status")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		return errors.New("browser smoke server did not become ready")
	}
	allocator, cancelAllocator := chromedp.NewExecAllocator(ctx, chromedp.ExecPath(browser), chromedp.Headless, chromedp.NoSandbox, chromedp.DisableGPU, chromedp.WindowSize(1280, 800))
	defer cancelAllocator()
	browserCtx, cancelBrowser := chromedp.NewContext(allocator)
	defer cancelBrowser()
	if _, err := chromedp.Run(browserCtx, chromedp.Navigate(base)); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.WaitVisible(chromedp.CSS(`#note-list li`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('#note-list li').length >= 34`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.SendKeys(chromedp.CSS(`#search-input`), "operational")); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#note-list').textContent.includes('Operational fact')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#connections-view-btn`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#graph-panel').classList.contains('hidden') && document.querySelectorAll('#graph circle.node').length >= 2`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.EmulateViewport(560, 800)); err != nil {
		return err
	}
	dimensions, err := chromedp.Run(browserCtx, chromedp.Evaluate[struct{ Width, Scroll int }](`({width:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth})`))
	if err != nil {
		return err
	}
	if dimensions.Scroll > dimensions.Width+2 {
		return fmt.Errorf("narrow layout overflows by %d pixels", dimensions.Scroll-dimensions.Width)
	}
	expression := `(() => { document.querySelector('#add-source-btn').click(); const type=document.querySelector('#ingest-source-type'); type.value='queue'; type.dispatchEvent(new Event('change',{bubbles:true})); const input=document.querySelector('#ingest-input'); input.value='dQw4w9WgXcQ\n9bZkp7q19f0'; input.dispatchEvent(new Event('input',{bubbles:true})); const rows=[...document.querySelectorAll('#manual-queue-list li')]; return {rows:rows.length,waiting:rows.filter(row=>row.dataset.state==='waiting').length,visible:!document.querySelector('#manual-queue-controls').classList.contains('hidden')}; })()`
	queue, err := chromedp.Run(browserCtx, chromedp.Evaluate[struct {
		Rows, Waiting int
		Visible       bool
	}](expression))
	if err != nil {
		return err
	}
	if queue.Rows != 2 || queue.Waiting != 2 || !queue.Visible {
		return fmt.Errorf("manual queue browser state invalid: %+v", queue)
	}
	return nil
}

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "Usage: go run ./cmd/browser-smoke <compiled-executable> [chromium-path]")
		os.Exit(2)
	}
	browser := ""
	if len(os.Args) == 3 {
		browser = strings.TrimSpace(os.Args[2])
	}
	if err := smoke(os.Args[1], browser); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Browser smoke passed")
}
