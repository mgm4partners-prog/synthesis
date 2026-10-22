package server

import (
	"io/fs"
	"net/http"
	"strings"
)

var staticAssets = map[string]string{
	"api_client.js":         "application/javascript; charset=utf-8",
	"app.bundle.js":         "application/javascript; charset=utf-8",
	"d3.v7.min.js":          "application/javascript; charset=utf-8",
	"discovery_review.js":   "application/javascript; charset=utf-8",
	"graph_layout.js":       "application/javascript; charset=utf-8",
	"graph_workspace.js":    "application/javascript; charset=utf-8",
	"graph_renderer.js":     "application/javascript; charset=utf-8",
	"index.html":            "text/html; charset=utf-8",
	"ingest_controller.js":  "application/javascript; charset=utf-8",
	"ingest_source.js":      "application/javascript; charset=utf-8",
	"proposal_review.js":    "application/javascript; charset=utf-8",
	"provider_readiness.js": "application/javascript; charset=utf-8",
	"provider_settings.js":  "application/javascript; charset=utf-8",
	"provider_usage.js":     "application/javascript; charset=utf-8",
	"reader_workspace.js":   "application/javascript; charset=utf-8",
	"review_workflow.js":    "application/javascript; charset=utf-8",
	"search_results.js":     "application/javascript; charset=utf-8",
	"semantic_index.js":     "application/javascript; charset=utf-8",
	"source_browser.js":     "application/javascript; charset=utf-8",
	"style.css":             "text/css; charset=utf-8",
	"ui_shell.js":           "application/javascript; charset=utf-8",
}

const originalBrowserEntry = `<script type="module" src="/app.bundle.js"></script>`
const goBrowserEntry = `<script src="/d3.v7.min.js"></script>
    <script type="module" src="/app.bundle.js"></script>`

func (h Handler) serveStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	contentType, allowed := staticAssets[name]
	if !allowed || h.Assets == nil || !fs.ValidPath(name) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Not found"))
		return
	}
	fileName := name
	if name == "app.bundle.js" {
		fileName = "app.js"
	}
	content, err := fs.ReadFile(h.Assets, fileName)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Not found"))
		return
	}
	if name == "index.html" {
		if strings.Count(string(content), originalBrowserEntry) != 1 {
			w.WriteHeader(500)
			return
		}
		content = []byte(strings.Replace(string(content), originalBrowserEntry, goBrowserEntry, 1))
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(200)
	_, _ = w.Write(content)
}
