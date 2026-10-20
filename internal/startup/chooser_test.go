package startup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/The-Strategy-Unit/synthesis/internal/vault"
)

func TestChooserValidatesOriginAndExistingVaultBeforeSelection(t *testing.T) {
	root := t.TempDir()
	if _, err := vault.EnsureManifest(root); err != nil {
		t.Fatal(err)
	}
	h := newChooserHandler("http://127.0.0.1:8000", root, "Open default vault", "")
	h.Browse = func(context.Context) (string, error) { return "", nil }
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8000"+path, strings.NewReader(body))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	page := request(http.MethodGet, "/", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Open a vault") || !strings.Contains(page.Header().Get("Content-Security-Policy"), "nonce-") {
		t.Fatalf("chooser HTML: %d %s", page.Code, page.Body.String())
	}
	badOrigin := request(http.MethodPost, "/api/vault/default", "{}", "http://evil.test")
	if badOrigin.Code != 403 {
		t.Fatalf("cross-origin request: %d", badOrigin.Code)
	}
	invalid := request(http.MethodPost, "/api/vault/open", `{"path":"/nonexistent-vault"}`, "http://127.0.0.1:8000")
	if invalid.Code != 422 {
		t.Fatalf("invalid vault: %d %s", invalid.Code, invalid.Body.String())
	}
	cancelled := request(http.MethodPost, "/api/vault/browse", "{}", "http://127.0.0.1:8000")
	if cancelled.Code != 200 || !strings.Contains(cancelled.Body.String(), `"cancelled":true`) {
		t.Fatalf("browse cancellation: %d %s", cancelled.Code, cancelled.Body.String())
	}
	accepted := request(http.MethodPost, "/api/vault/open", `{"path":`+strconv.Quote(root)+`}`, "http://127.0.0.1:8000")
	if accepted.Code != 200 {
		t.Fatalf("valid vault: %d %s", accepted.Code, accepted.Body.String())
	}
	select {
	case path := <-h.Selected:
		if path != root {
			t.Fatalf("selected %q", path)
		}
	case <-time.After(time.Second):
		t.Fatal("chooser did not commit selection")
	}
	repeated := request(http.MethodPost, "/api/vault/default", "{}", "http://127.0.0.1:8000")
	if repeated.Code != 409 {
		t.Fatalf("repeated selection: %d", repeated.Code)
	}
}
