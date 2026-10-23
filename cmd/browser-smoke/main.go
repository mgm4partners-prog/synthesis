package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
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
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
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
	ctx := context.Background()
	if _, err := app.RebuildCatalogue(ctx, db, root); err != nil {
		return err
	}
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return err
	}
	sources, err := db.ListSources(ctx)
	if err != nil {
		return err
	}
	if len(notes) < 2 || len(sources) < 1 {
		return errors.New("browser smoke seed is incomplete")
	}
	current, err := os.ReadFile(notes[0].FilePath)
	if err != nil {
		return err
	}
	page, err := wiki.ParsePage(string(current))
	if err != nil {
		return err
	}
	page.Body += "\n\nProposed clarification for review."
	updated, err := wiki.RenderPage(page, []wiki.SourceReference{{Title: sources[0].Title, ContentHash: hash}}, nil)
	if err != nil {
		return err
	}
	base := sha256.Sum256(current)
	baseHash := hex.EncodeToString(base[:])
	proposal, err := ingest.SerialiseProposal(ingest.Proposal{
		Version: 1, SourceID: sources[0].ID, ContentHash: hash,
		Changes: []ingest.ProposalChange{{Action: "merge", PageID: &notes[0].ID, BaseContentHash: &baseHash, Markdown: updated}},
	})
	if err != nil {
		return err
	}
	if _, err := db.AddProposal(ctx, sources[0].ID, proposal); err != nil {
		return err
	}
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		for i := 0; i < 51; i++ {
			sum := sha256.Sum256([]byte(fmt.Sprintf("browser-smoke-discovery-%d", i)))
			explanation := fmt.Sprintf("Synthetic proposal %d", i+1)
			if i == 50 {
				explanation = "Unique browser filter target"
			}
			_, err := conn.ExecContext(ctx, `INSERT INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,?,?,?,?,?,?,?,?,?)`,
				hex.EncodeToString(sum[:]), "supports", explanation, "Browser paging check.",
				fmt.Sprintf("[%d,%d]", notes[0].ID, notes[1].ID),
				`["`+strings.Repeat("a", 64)+`","`+strings.Repeat("b", 64)+`"]`,
				fmt.Sprintf("[%d]", sources[0].ID), "cross-source-v4", "browser-smoke", 0.7)
			if err != nil {
				return err
			}
		}
		return nil
	})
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

func checkPageListChevron(ctx context.Context) error {
	valid, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
  const button = document.querySelector('#page-list-toggle');
  const pane = document.querySelector('#sidebar');
  const toggle = button.getBoundingClientRect();
  const sidebar = pane.getBoundingClientRect();
  const onBoundary = innerWidth > 650
   ? Math.abs((toggle.left + toggle.right) / 2 - sidebar.right) < 2
   : Math.abs((toggle.top + toggle.bottom) / 2 - sidebar.bottom) < 2;
  button.focus(); button.click();
  const collapsed = getComputedStyle(pane).display === 'none' && pane.inert &&
   button.getAttribute('aria-expanded') === 'false' &&
   button.getAttribute('aria-label') === 'Expand wiki pages' && document.activeElement === button;
  const collapsedBounds = button.getBoundingClientRect();
  const visible = collapsedBounds.left >= 0 && collapsedBounds.right <= innerWidth && collapsedBounds.width > 0;
  button.click();
  return onBoundary && collapsed && visible && !pane.inert &&
   button.getAttribute('aria-expanded') === 'true' && !document.querySelector('.knowledge-toolbar').contains(button);
 })()`))
	if err != nil || !valid {
		return fmt.Errorf("wiki pages chevron is misplaced or inaccessible: %v", err)
	}
	return nil
}

// Find a genuine blank hit target so pointer tests cannot accidentally hit a node.
func blankGraphPoint(ctx context.Context) (float64, float64, error) {
	point, err := chromedp.Run(ctx, chromedp.Evaluate[struct {
		X, Y  float64
		Found bool
	}](`(() => {
  const graph = document.querySelector('#graph');
  const rect = graph.getBoundingClientRect();
  for (let y = rect.top + 12; y < rect.bottom - 12; y += 24) {
   for (let x = rect.left + 12; x < rect.right - 12; x += 24) {
    if (document.elementFromPoint(x, y) === graph) return {x, y, found: true};
   }
  }
  return {found: false};
 })()`))
	if err != nil || !point.Found {
		return 0, 0, fmt.Errorf("graph has no visible blank space: %v", err)
	}
	return point.X, point.Y, nil
}

func showAnimatedGraph(ctx context.Context) error {
	// An existing pointer over the new graph must not cancel its entrance.
	if _, err := chromedp.Run(ctx, chromedp.MouseEvent(chromedp.MouseMoved, 800, 500)); err != nil {
		return err
	}
	animated, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async () => {
  document.querySelector('#connections-view-btn').click();
  await new Promise(requestAnimationFrame);
  const graph = document.querySelector('#graph');
  const positions = () => JSON.stringify([...graph.querySelectorAll('circle.node')].map(node => [node.getAttribute('cx'), node.getAttribute('cy')]));
  const inView = () => {
   const box = graph.getBoundingClientRect();
   return [...graph.querySelectorAll('circle.node')].every(node => {
    const rect = node.getBoundingClientRect();
    return rect.left >= box.left && rect.right <= box.right && rect.top >= box.top && rect.bottom <= box.bottom;
   });
  };
  const before = positions();
  const started = graph.getAttribute('aria-busy') === 'true';
  let moved = false;
  for (let frame = 0; frame < 180; frame++) {
   await new Promise(requestAnimationFrame);
   if (!inView()) return false;
   moved ||= before !== positions();
   if (graph.getAttribute('aria-busy') === 'false') return started && moved;
  }
  return false;
 })()`, chromedp.EvalAwaitPromise))
	if err != nil || !animated {
		return fmt.Errorf("graph did not animate and settle on entering Connections: %v", err)
	}
	return nil
}

// Send both clicks at the same screen position, as a person would. A lone CDP
// click with clickCount=2 misses movement caused by the first click.
func doubleClickGraphItem(ctx context.Context, selector string) error {
	expression := fmt.Sprintf(`(() => {
  const selector = %q;
  const node = [...document.querySelectorAll('#graph ' + selector)]
   .sort((a, b) => b.querySelectorAll('tspan').length - a.querySelectorAll('tspan').length)
   .find(node => {
   const rect = node.getBoundingClientRect();
   return String(node.__data__.id) !== new URL(location.href).searchParams.get('note') &&
    node.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
  });
  if (!node) throw new Error('No visible ' + selector + ' for another wiki page: ' + JSON.stringify({
   graph: document.querySelector('#graph').getBoundingClientRect().toJSON(),
   nodes: [...document.querySelectorAll('#graph circle.node')].slice(0, 3).map(node => {
    const rect = node.getBoundingClientRect();
    return {title: node.__data__.title, rect: rect.toJSON(), hit: document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)?.outerHTML.slice(0, 150)};
   })
  }));
  window.__openedGraphTitle = node.__data__.title;
  window.__openedGraphId = node.__data__.id;
  window.__graphNodeBeforeClick = node;
  const rect = node.getBoundingClientRect();
  // Keep the focus request pending across both clicks: its loading feedback
  // must not move the node even when a graph response is slow.
  const originalFetch = window.fetch;
  window.__graphActivationOriginalFetch = originalFetch;
  const pendingFocus = new Promise(resolve => { window.__graphActivationRelease = resolve; });
  window.fetch = async (input, options) => {
   const url = new URL(input, location.href);
   const response = await originalFetch(input, options);
   if (url.pathname === '/api/graph' && url.searchParams.get('focus') === String(node.__data__.id)) await pendingFocus;
   return response;
  };
  window.__graphClickPoint = {x: rect.x + rect.width / 2, y: rect.y + rect.height / 2};
  return {x: rect.x + rect.width / 2, y: rect.y + rect.height / 2,
   jitter: Math.min(1, rect.width / 8, rect.height / 8)};
 })()`, selector)
	point, err := chromedp.Run(ctx, chromedp.Evaluate[struct{ X, Y, Jitter float64 }](expression))
	if err != nil {
		return err
	}
	defer func() {
		_, _ = chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
  window.fetch = window.__graphActivationOriginalFetch;
  window.__graphActivationRelease();
  delete window.__graphActivationOriginalFetch;
  delete window.__graphActivationRelease;
  return true;
 })()`))
	}()
	if _, err := chromedp.Run(ctx, chromedp.MouseEvent(chromedp.MouseMoved, point.X, point.Y)); err != nil {
		return err
	}
	if _, err := chromedp.Run(ctx, chromedp.MouseEvent(chromedp.MousePressed, point.X, point.Y, chromedp.ButtonLeft, chromedp.ClickCount(1))); err != nil {
		return err
	}
	if _, err := chromedp.Run(ctx, chromedp.MouseEvent(chromedp.MouseMoved, point.X+point.Jitter, point.Y+point.Jitter, chromedp.ButtonLeft)); err != nil {
		return err
	}
	if _, err := chromedp.Run(ctx, chromedp.MouseEvent(chromedp.MouseReleased, point.X+point.Jitter, point.Y+point.Jitter, chromedp.ButtonLeft, chromedp.ClickCount(1))); err != nil {
		return err
	}
	stable, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async () => {
  for (let frame = 0; frame < 3; frame++) await new Promise(requestAnimationFrame);
  return document.querySelector('#graph').getAttribute('aria-busy') === 'false' &&
   !document.querySelector('#graph-focus-context').classList.contains('hidden') &&
   document.querySelector('#reader-panel').classList.contains('hidden') &&
   window.__graphNodeBeforeClick.isConnected &&
   window.__graphNodeBeforeClick.contains(document.elementFromPoint(window.__graphClickPoint.x, window.__graphClickPoint.y));
 })()`, chromedp.EvalAwaitPromise))
	if err != nil || !stable {
		return fmt.Errorf("first node click did not focus and freeze the graph: %v", err)
	}
	if _, err := chromedp.Run(ctx, chromedp.MouseClickXY(point.X, point.Y, chromedp.ClickCount(2))); err != nil {
		return err
	}
	return waitForBrowser(ctx, `!document.querySelector('#reader-panel').classList.contains('hidden') &&
  document.querySelector('#graph-panel').classList.contains('hidden') &&
  document.querySelector('#note-content h1')?.textContent === window.__openedGraphTitle &&
  new URL(location.href).searchParams.get('note') === String(window.__openedGraphId) &&
  document.activeElement === document.querySelector('#note-content')`)
}

func setReducedMotion(ctx context.Context, value string) error {
	_, err := chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		_, err := cdp.Call(ctx, target, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
			Features: []*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: value}},
		})
		return err
	}))
	return err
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
	command.Env = append(systemEnv(), "SYNTHESIS_VAULT="+vaultRoot, "SYNTHESIS_APP_DATA="+filepath.Join(root, "config"), "SYNTHESIS_HOST=127.0.0.1", "SYNTHESIS_PORT="+strconv.Itoa(port), "SYNTHESIS_OPEN_BROWSER=false", "SYNTHESIS_EMBED_DIMENSIONS=64", "SYNTHESIS_API_BASE=http://127.0.0.1:1/v1", "SYNTHESIS_EMBED_API_BASE=http://127.0.0.1:1/v1")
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
	if err := waitForBrowser(browserCtx, `!document.querySelector('#note-content').classList.contains('hidden')`); err != nil {
		return err
	}
	if err := showAnimatedGraph(browserCtx); err != nil {
		return err
	}
	// The initial, shorter viewport exposes directory-driven layout shifts.
	if err := doubleClickGraphItem(browserCtx, "text.label"); err != nil {
		return fmt.Errorf("opening a node title in the initial viewport: %w", err)
	}
	if err := showAnimatedGraph(browserCtx); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#graph-focus-clear`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-focus-context').classList.contains('hidden') && document.querySelectorAll('#graph-page-list li').length === 34`); err != nil {
		return err
	}
	if err := doubleClickGraphItem(browserCtx, "circle.node"); err != nil {
		return fmt.Errorf("opening a circle in the initial viewport: %w", err)
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#page-view-btn`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#next-action-button').textContent === 'Review proposed changes' && !document.querySelector('#next-action').classList.contains('hidden')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#provider-mode`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#provider-modal').open && !document.querySelector('#provider-advanced').open && !!document.querySelector('#provider-llm-base').value`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#provider-close`))); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#review-open-btn`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('.proposal-change').length === 1 && document.querySelectorAll('.proposal-text-diff .proposal-diff-add').length > 0 && document.querySelector('#proposal-approve').disabled`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		const decision = document.querySelector('.proposal-change-decision');
		decision.value = 'include'; decision.dispatchEvent(new Event('change'));
		const body = document.querySelector('.proposal-body-edit');
		body.value += '\nSaved browser review edit.'; body.dispatchEvent(new Event('input'));
		return !body.readOnly && !document.querySelector('#proposal-approve').disabled;
	})()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#review-status').textContent === 'Review draft saved locally.'`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('.proposal-text-diff').textContent.includes('Saved browser review edit.') && document.querySelector('.proposal-text-diff').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		const originalFetch = window.fetch;
		window.__previewOriginalFetch = originalFetch;
		window.__obsoletePreviewStarted = false;
		window.__obsoletePreviewFinished = false;
		window.fetch = async (input, options) => {
			if (String(input).endsWith('/preview') && options?.body?.includes('Obsolete preview.')) {
				window.__obsoletePreviewStarted = true;
				const response = await originalFetch(input, {...options, signal: undefined});
				await new Promise(resolve => setTimeout(resolve, 900));
				window.__obsoletePreviewFinished = true;
				return response;
			}
			return originalFetch(input, options);
		};
		const body = document.querySelector('.proposal-body-edit');
		body.value = 'Saved browser review edit.\nObsolete preview.';
		body.dispatchEvent(new Event('input'));
		return true;
	})()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `window.__obsoletePreviewStarted`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		const body = document.querySelector('.proposal-body-edit');
		body.value = 'Saved browser review edit.\nLatest preview.';
		body.dispatchEvent(new Event('input'));
		return true;
	})()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `window.__obsoletePreviewFinished && document.querySelector('.proposal-text-diff').textContent.includes('Latest preview.') && !document.querySelector('.proposal-text-diff').textContent.includes('Obsolete preview.') && document.querySelector('#review-status').textContent === 'Review draft saved locally.'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { window.fetch = window.__previewOriginalFetch; return true; })()`)); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#wiki-nav-btn`))); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#review-open-btn`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#review-status').textContent.includes('restored') && document.querySelector('.proposal-body-edit').value.includes('Saved browser review edit.') && document.querySelector('.proposal-change-decision').value === 'include' && !document.querySelector('#proposal-approve').disabled`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#wiki-nav-btn`))); err != nil {
		return err
	}
	for _, width := range []int{1280, 1050, 900, 781, 780, 650, 561, 560, 375, 320} {
		if _, err := chromedp.Run(browserCtx, chromedp.EmulateViewport(int64(width), 800)); err != nil {
			return err
		}
		clear, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
			const badge = document.querySelector('#provider-mode').getBoundingClientRect();
			const search = document.querySelector('#search-input').getBoundingClientRect();
			const actions = document.querySelector('.topbar-actions').getBoundingClientRect();
			const overlap = badge.left < search.right && badge.right > search.left && badge.top < search.bottom && badge.bottom > search.top;
			return !overlap && badge.left >= 0 && badge.right <= innerWidth + 1 && actions.right <= innerWidth + 1 && search.right <= innerWidth + 1;
		})()`))
		if err != nil || !clear {
			return fmt.Errorf("top bar controls overlap or leave the viewport at %dpx: %v", width, err)
		}
		if err := checkPageListChevron(browserCtx); err != nil {
			return fmt.Errorf("at %dpx: %w", width, err)
		}
	}
	if _, err := chromedp.Run(browserCtx, chromedp.EmulateViewport(1280, 800)); err != nil {
		return err
	}
	choices := `(() => { document.querySelector('#add-source-btn').click(); const fileVisible=!document.querySelector('#source-file-row').classList.contains('hidden'); document.querySelector('[data-source-choice="text"]').click(); const textVisible=!document.querySelector('#ingest-input').classList.contains('hidden'); document.querySelector('[data-source-choice="video"]').click(); const videoLabel=document.querySelector('#ingest-input-label').textContent.includes('YouTube'); document.querySelector('#source-panel-close').click(); return {fileVisible,textVisible,videoLabel}; })()`
	choiceState, err := chromedp.Run(browserCtx, chromedp.Evaluate[struct{ FileVisible, TextVisible, VideoLabel bool }](choices))
	if err != nil || !choiceState.FileVisible || !choiceState.TextVisible || !choiceState.VideoLabel {
		return fmt.Errorf("source choices invalid: %+v: %v", choiceState, err)
	}
	if _, err := chromedp.Run(browserCtx, chromedp.SendKeys(chromedp.CSS(`#search-input`), "operational")); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { document.querySelector('#search-input').dispatchEvent(new KeyboardEvent('keydown', {key:'Enter',bubbles:true})); return true; })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#note-list').textContent.includes('Operational fact')`); err != nil {
		return err
	}
	if err := showAnimatedGraph(browserCtx); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#graph-panel').classList.contains('hidden') && document.querySelectorAll('#graph circle.node').length >= 2`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#connection-guide').open && document.querySelector('#graph').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('.connection-group[data-state="reviewed"] .connection-row').length > 0`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#connection-proposals-open').textContent.includes('Review 51 relationship proposals') && !document.querySelector('.connection-group[data-state="proposal"]')`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#graph-search-context').classList.contains('hidden') && document.querySelectorAll('#graph circle.node').length === 2`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#graph-search-clear`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-search-context').classList.contains('hidden') && document.querySelectorAll('#graph circle.node').length === 34`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		const slider = document.querySelector('#semantic-neighbours-slider');
		slider.value = '0'; slider.dispatchEvent(new Event('input'));
		const input = document.querySelector('#graph-page-filter');
		input.value = 'Operational'; input.dispatchEvent(new Event('input'));
		return true;
	})()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('#graph-page-list li').length === 1 && document.querySelector('#graph-page-list').textContent.includes('Operational fact') && document.querySelectorAll('#graph .link-explicit').length === 1 && document.querySelector('#graph-page-list').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#graph-page-list button`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-focus-summary').textContent.includes('1 visible connection') && document.querySelector('#graph-page-list').textContent.includes('Supporting context')`); err != nil {
		return err
	}
	accessible, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`document.activeElement.matches('#graph circle.node') && document.activeElement.__data__.title === 'Operational fact' && !document.querySelector('#graph-focus-open')`))
	if err != nil || !accessible {
		return fmt.Errorf("directory selection did not focus its graph node: %v", err)
	}
	x, y, err := blankGraphPoint(browserCtx)
	if err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.MouseClickXY(x, y)); err != nil {
		return err
	}
	focused, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`!document.querySelector('#graph-focus-context').classList.contains('hidden')`))
	if err != nil || !focused {
		return fmt.Errorf("a single blank click cleared graph focus: %v", err)
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { window.__zoomBeforeClear = document.querySelector('#graph').__zoom.k; return true; })()`)); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.MouseClickXY(x, y, chromedp.ClickCount(2))); err != nil {
		return err
	}
	unchanged, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`document.querySelector('#graph').__zoom.k === window.__zoomBeforeClear`))
	if err != nil || !unchanged {
		return fmt.Errorf("double-clicking blank space changed graph zoom: %v", err)
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-focus-context').classList.contains('hidden') && document.querySelectorAll('#graph-page-list li').length === 34`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		const originalFetch = window.fetch;
		window.__graphOriginalFetch = originalFetch;
		window.__obsoleteGraphStarted = false;
		window.__obsoleteGraphFinished = false;
		window.fetch = async (input, options) => {
			const url = new URL(input, location.href);
			if (url.pathname === '/api/graph' && url.searchParams.get('pageQuery') === 'Research') {
				window.__obsoleteGraphStarted = true;
				const response = await originalFetch(input, {...options, signal: undefined});
				await new Promise(resolve => setTimeout(resolve, 900));
				window.__obsoleteGraphFinished = true;
				return response;
			}
			if (url.pathname === '/api/graph' && url.searchParams.get('pageQuery') === 'Force error') {
				return new Response(JSON.stringify({error:'Controlled graph failure'}), {status:503});
			}
			return originalFetch(input, options);
		};
		const input = document.querySelector('#graph-page-filter');
		input.value = 'Research'; input.dispatchEvent(new Event('input'));
		return true;
	})()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `window.__obsoleteGraphStarted`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { const input = document.querySelector('#graph-page-filter'); input.value = 'Supporting'; input.dispatchEvent(new Event('input')); return true; })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `window.__obsoleteGraphFinished && document.querySelectorAll('#graph-page-list li').length === 1 && document.querySelector('#graph-page-list').textContent.includes('Supporting context')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { const input = document.querySelector('#graph-page-filter'); input.value = 'Force error'; input.dispatchEvent(new Event('input')); return true; })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-page-count').textContent.includes('unavailable') && document.querySelectorAll('#graph-page-list li').length === 0`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		window.fetch = window.__graphOriginalFetch;
		document.querySelector('#connection-guide').querySelector('summary').click();
		const input = document.querySelector('#graph-page-filter'); input.value = ''; input.dispatchEvent(new Event('input'));
		const filter = document.querySelector('#connection-filter'); filter.value = 'No matching pair'; filter.dispatchEvent(new Event('input'));
		return true;
	})()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('#graph circle.node').length === 34 && document.querySelectorAll('#graph-page-list li').length === 34 && document.querySelectorAll('.connection-row').length === 0 && document.querySelector('#connection-groups').textContent.includes('No matching page pairs.')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { const input = document.querySelector('#connection-filter'); input.value = 'Operational'; input.dispatchEvent(new Event('input')); return true; })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('.connection-row').length === 1 && document.querySelector('#connection-groups').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	folded, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
		const guide = document.querySelector('#connection-guide');
		const graph = document.querySelector('.graph-workspace');
		const before = graph.getBoundingClientRect().height;
		guide.querySelector('summary').click();
		const folded = !guide.open && graph.getBoundingClientRect().height > before;
		guide.querySelector('summary').click();
		return folded && guide.open;
	})()`))
	if err != nil || !folded {
		return fmt.Errorf("folding page-pair explanations did not expand the graph: %v", err)
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#connection-guide summary`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph').viewBox.baseVal.height === document.querySelector('#graph').clientHeight`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#graph-fit`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if err := doubleClickGraphItem(browserCtx, "circle.node"); err != nil {
		return err
	}
	if err := showAnimatedGraph(browserCtx); err != nil {
		return err
	}
	if err := doubleClickGraphItem(browserCtx, "text.label"); err != nil {
		return fmt.Errorf("double-clicking a node title: %w", err)
	}
	if err := showAnimatedGraph(browserCtx); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('#graph circle.node').length === 34`); err != nil {
		return err
	}
	// Keyboard users can explore with Space and open the selected page with Enter.
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { const node = document.querySelector('#graph circle.node'); window.__keyboardGraphTitle = node.__data__.title; node.focus(); return true; })()`)); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.KeyEvent(" ")); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#graph-focus-context').classList.contains('hidden')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.KeyEvent(kb.Enter)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#reader-panel').classList.contains('hidden') && document.querySelector('#note-content h1')?.textContent === window.__keyboardGraphTitle`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#note-content').classList.contains('hidden') && document.querySelectorAll('#evidence-content .note-source-link').length > 0 && document.querySelectorAll('#evidence-content .evidence-summary strong').length === 3`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { document.querySelector('#evidence-content .note-source-link').click(); return true; })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#sources-modal').open && document.querySelector('#source-evidence-text').textContent.includes('Controlled evidence')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#sources-close`))); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#connections-view-btn`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#graph-panel').classList.contains('hidden')`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#graph-maximize`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-panel').getAttribute('role') === 'dialog' && document.querySelector('#page-list-toggle').inert`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.KeyEvent(kb.Escape)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `!document.querySelector('#page-list-toggle').inert && document.activeElement === document.querySelector('#graph-maximize')`); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#connection-guide summary`))); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#connection-proposals-open`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#discoveries-modal').open && document.querySelectorAll('#discoveries-list .discovery-list-row').length === 50 && document.querySelector('#discovery-page-position').textContent === '1–50 of 51'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#discoveries-list .discovery-select-checkbox`))); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#discovery-next-page`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('#discoveries-list .discovery-list-row').length === 1 && document.querySelector('#discovery-page-position').textContent === '51–51 of 51'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#discoveries-list .discovery-select-checkbox`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#discovery-selection-count').textContent === '2 selected'`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.SendKeys(chromedp.CSS(`#discovery-filter-text`), "Unique browser filter target")); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelectorAll('#discoveries-list .discovery-list-row').length === 1 && document.querySelector('#discovery-page-position').textContent === '1–1 of 1' && document.querySelector('#discovery-selection-count').textContent === '2 selected'`); err != nil {
		return err
	}
	unpaged, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`performance.getEntriesByType('resource').some(entry => { const url = new URL(entry.name); return url.pathname === '/api/discoveries' && !url.search; })`))
	if err != nil || unpaged {
		return fmt.Errorf("browser loaded the unpaged discovery queue: %v", err)
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#discoveries-close`))); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#connection-guide summary`))); err != nil {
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
	if err := showAnimatedGraph(browserCtx); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Click(chromedp.CSS(`#graph-maximize`))); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#graph-panel').getAttribute('role') === 'dialog' && document.querySelector('#graph').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if err := doubleClickGraphItem(browserCtx, "circle.node"); err != nil {
		return fmt.Errorf("at narrow width: %w", err)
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
	interrupted := `(() => {
		const originalFetch = window.fetch;
		window.__smokeCompleteStream = false;
		window.fetch = (input, options) => {
			if (String(input) === '/api/ingest') {
				const stream = new ReadableStream({start(controller) {
					controller.enqueue(new TextEncoder().encode('data: {"stage":"ingesting"}\n\n'));
					if (window.__smokeCompleteStream) {
						controller.enqueue(new TextEncoder().encode('data: {"stage":"done","notes":[]}\n\n'));
					}
					controller.close();
				}});
				return Promise.resolve(new Response(stream, {status: 200, headers: {'Content-Type': 'text/event-stream'}}));
			}
			return originalFetch(input, options);
		};
		window.__smokeOriginalFetch = originalFetch;
		document.querySelector('[data-source-choice="text"]').click();
		document.querySelector('#ingest-input').value = 'Synthetic source text for interrupted stream check.';
		const button = document.querySelector('#ingest-btn');
		button.disabled = false;
		button.click();
		return true;
	})()`
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](interrupted)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#ingest-status').textContent.includes('response ended before completion') && !document.querySelector('#ingest-input').disabled`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { window.__smokeCompleteStream = true; const button = document.querySelector('#ingest-btn'); button.disabled = false; button.click(); return true; })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `document.querySelector('#ingest-status').textContent.includes('0 existing pages found') && document.querySelector('#ingest-input').value === ''`); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => { window.fetch = window.__smokeOriginalFetch; delete window.__smokeOriginalFetch; delete window.__smokeCompleteStream; return true; })()`)); err != nil {
		return err
	}
	if err := setReducedMotion(browserCtx, "reduce"); err != nil {
		return err
	}
	if _, err := chromedp.Run(browserCtx, chromedp.Evaluate[bool](`(() => {
  document.querySelector('#source-panel-close').click();
  document.querySelector('#page-view-btn').click();
  document.querySelector('#connections-view-btn').click();
  document.querySelector('#page-view-btn').click();
  document.querySelector('#connections-view-btn').click();
  return true;
 })()`)); err != nil {
		return err
	}
	if err := waitForBrowser(browserCtx, `matchMedia('(prefers-reduced-motion: reduce)').matches && document.querySelectorAll('#graph circle.node').length === 34 && document.querySelector('#graph').getAttribute('aria-busy') === 'false'`); err != nil {
		return err
	}
	if err := setReducedMotion(browserCtx, "no-preference"); err != nil {
		return err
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
