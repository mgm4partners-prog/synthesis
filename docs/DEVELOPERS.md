# Developer guide

Synthesis 0.3.0 is an MIT-licensed MVP.

## Setup

Requirements:

- Go 1.27.3 or later; CI reads the version from `go.mod`.
- Ollama or another explicitly selected OpenAI-compatible provider.
- `yt-dlp` only for YouTube ingestion.

```bash
go run ./cmd/setup     # check Ollama, yt-dlp, models, and vault directory
go run .               # choose a local vault at http://localhost:8000
```

Use `.env.example` as the configuration reference. Never commit credentials or
real vault data.

## Repository map

| Path                  | Purpose                                   |
| --------------------- | ----------------------------------------- |
| `main.go`, `internal/startup/` | Composition and startup             |
| `internal/http/`      | HTTP/SSE policy and routes                |
| `internal/ingest/`    | Extraction and model pipeline             |
| `internal/app/`       | Review, apply, query, lint, discovery     |
| `internal/wiki/`      | Markdown, schema, links, rendering        |
| `internal/vault/`     | Export, history, archives, and recovery   |
| `internal/catalogue/` | SQLite, FTS5, vectors, and graph state    |
| `internal/provider/`  | Provider transport, profiles, secrets     |
| `web/`                | Browser ES modules, HTML, CSS, local D3   |
| `cmd/`                | Setup, recompile, legacy migration, smoke checks |

Go tests are collocated as `*_test.go`. Browser JavaScript is served directly;
no JavaScript runtime, bundler, or generated bundle is required.

`web/app.js` coordinates the shell, reader, search, maintenance actions, and
workspace navigation. Stateful workflows have explicit factory boundaries:

| Module | Responsibility |
| ------ | -------------- |
| `api_client.js` | Requests, operation feedback, and SSE completion checks |
| `proposal_review.js` | Ingest decisions, edited bodies, draft saves, and approval |
| `discovery_review.js` | Discovery paging, selection, sweeps, and exact confirmations |
| `ingest_controller.js` | Source choices, preflight, queues, progress, and cancellation |
| `provider_settings.js` | Profile forms, diagnostics, secret-field clearing, and usage display |
| `source_browser.js` | Archived evidence, source selection, and PDF paging |
| `graph_workspace.js` | Bounded graph-view requests, filters, and connection/directory UI |
| `graph_renderer.js` | D3 simulation, zoom, focus, labels, and viewport fitting |

Controllers receive explicit services and callbacks; their mutable state stays
inside the factory. Keep derived knowledge calculations in Go where the API
supplies them: search results arrive ranked; graph views include filtered nodes,
links, ordered directories, connection groups, and display values; review diffs
are calculated by the preview endpoint; and source page counts are aggregated
in SQLite. Browser preflight improves feedback; Go still validates every request.
D3 uses the locally served script directly. The server serves `app.js` unchanged
at the compatibility URL `/app.bundle.js`; it does not rewrite JavaScript imports
or load the obsolete bundle. Add new modules to both the explicit embed list in
`main.go` and the static allowlist in `internal/http/static.go`.

Graph interaction stays in `graph_renderer.js`: clicks on circles or their
titles focus pages; double-clicks open them. Titles retain their positions
between clicks. Double-clicks on blank SVG space clear focus without zooming.
Graph refreshes use their local loading states (`progress: false`), so the
global operation banner cannot move a node between its two clicks.
Enter opens the keyboard-focused node; Space focuses its connections.
Selecting a directory title transfers keyboard focus to its graph node. A short
cooling schedule paints the full settling motion in about 1.3 seconds at 60 Hz.
Auto-fit follows the expanding layout until it settles or the user takes over.
Node presses or keyboard focus stop movement and cancel a pending auto-fit;
only a drag beyond five pixels reheats the layout. Resizing preserves a stopped
layout and never cools a new animation prematurely.
Reduced-motion settling remains bounded and cancellable. The graph reports
`aria-busy` while settling. Page-pair explanations start collapsed. The Wiki
pages chevron stays outside its collapsible pane so it remains reachable;
its placement follows the vertical pane boundary at 650px and below.

## Quality gates

```bash
test -z "$(gofmt -l $(git ls-files '*.go'))"
go vet ./...
go test ./...
go build -trimpath -o synthesis .
go run ./cmd/smoke ./synthesis
go run ./cmd/browser-smoke ./synthesis
```

Backend, persistence, provider, ingest, or API changes require integration
tests. UI and route changes require E2E. Packaging changes require compilation
and `go run ./cmd/smoke <executable>` on each target OS. Automated tests
use temporary vaults and mocked providers; they must not need credentials,
Ollama, `yt-dlp`, or internet access.

`cmd/browser-smoke` needs Chrome, Chromium, or Edge. It accepts an executable
path as its second argument.

`go run ./cmd/fetch-yt-dlp` explicitly downloads the target-native YouTube
helper to the ignored `bundle/` directory. The running app also accepts an
installed `yt-dlp` on `PATH`.

`go run ./cmd/recompile` rebuilds a new vault from archived sources after an
exact source-count confirmation. `go run ./cmd/migrate-legacy old.db empty-vault`
imports the old Elixir catalogue into a new vault. Its archives contain the
legacy note excerpts because the old database did not archive the recordings;
verify provenance before using the migrated pages as evidence. Neither tool
modifies its source database or vault.

## Configuration

Deployment, provider, and external-tool variables are validated in
`internal/app/config.go`; `.env.example` contains the complete supported list.
Low-level product tuning and safety bounds are code constants.

### Runtime and access

| Variable                            | Default              | Purpose                                        |
| ----------------------------------- | -------------------- | ---------------------------------------------- |
| `SYNTHESIS_VAULT`                   | Startup chooser      | Authoritative vault; set to bypass the chooser |
| `SYNTHESIS_APP_DATA`                | Platform config dir  | Provider profile and usage data                |
| `SYNTHESIS_HOST` / `SYNTHESIS_PORT` | `127.0.0.1` / `8000` | Listener                                       |
| `SYNTHESIS_OPEN_BROWSER`            | `true`               | Launch browser                                 |
| `SYNTHESIS_PUBLIC_ORIGIN`           | unset                | Required protected origin                      |
| `SYNTHESIS_TRUST_PROXY_AUTH`        | `false`              | Trust Cloudflare identity header               |
| `SYNTHESIS_ALLOWED_EMAILS`          | empty                | Viewers                                        |
| `SYNTHESIS_INGESTER_EMAILS`         | empty                | Mutation identities                            |

Never enable proxy auth unless clients can reach the app only through that
trusted proxy.

### Providers

| Variable                                               | Default                          |
| ------------------------------------------------------ | -------------------------------- |
| `SYNTHESIS_API_BASE`                                   | `http://localhost:11434/v1`      |
| `SYNTHESIS_API_KEY`                                    | `ollama`                         |
| `SYNTHESIS_EMBED_API_BASE` / `SYNTHESIS_EMBED_API_KEY` | Inherit chat provider            |
| `SYNTHESIS_EXTRACT_MODEL`                              | `qwen3.6:27b`                    |
| `SYNTHESIS_CONSOLIDATE_MODEL`                          | `qwen3.6:27b`                    |
| `SYNTHESIS_INTEGRATE_MODEL`                            | `qwen3.6:27b`                    |
| `SYNTHESIS_REWRITE_MODEL`                              | `qwen3.6:27b`                    |
| `SYNTHESIS_EMBED_MODEL`                                | `nomic-embed-text-v2-moe:latest` |
| `SYNTHESIS_EMBED_DIMENSIONS`                           | `768`                            |

Changing embedding identity invalidates vectors and derived links. A different
vector width requires a new database. Temperatures, output ceilings, timeouts,
and other product-level behaviour use reviewed constants in Go rather
than environment overrides.

### Bounds

| Area    | Variables and defaults                                             |
| ------- | ------------------------------------------------------------------ |
| HTTP    | body 1 MiB; upload 25 MiB; pasted text 250,000 characters          |
| Source  | transcript 500,000 characters; subtitles 10 MiB                    |
| PDF     | 500 pages; 30-second parse timeout                                 |
| Models  | 10-minute request timeout; 12,000-character extraction input       |
| Queue   | 4 waiting; one active ingest per identity                          |
| YouTube | 2-minute `yt-dlp`; playlist 10; manual queue 20; trusted batch 100 |
| Search  | 500-character query; 20 results                                    |
| Graph   | retain 8 semantic neighbours; display 3 initially                  |

These bounds are fixed application safeguards. Synthesis does not impose daily
ingest or semantic-search quotas.

For remote chat endpoints, Synthesis records provider-reported
`completion_tokens` or `output_tokens` in `provider-usage.json` under the app
data directory. The ledger contains only the UTC calendar month and cumulative
output-token count. It resets on the next reported request in a new month and
shows a non-blocking browser warning above 1,000,000 output tokens. Loopback
providers are excluded, missing usage metadata is not estimated, and the
provider billing dashboard remains authoritative for costs and limits.

## Permissions and trust

The Go process opens only the selected vault, its application-data directory,
configured provider endpoints, and `yt-dlp` when YouTube ingestion is requested.
Run it as a dedicated local user and keep the listener on loopback.

Provider bases must be HTTPS URLs ending in `/v1`, except loopback HTTP. API
keys belong in the OS keyring or environment. Model output, uploads, JSON, URLs,
paths, Markdown, citations, IDs, and provider envelopes are validated at their
boundaries.

## API index

There is no generated OpenAPI document. `internal/http/` and its route tests are
authoritative.

| Area        | Routes                                                                                                                                                                     |
| ----------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| System      | `GET /api/config`, `/status`, `/verify`, `/schema`, `/export`, `/semantic-index`; `PUT /api/schema`; `POST /api/rebuild`, `/semantic-index/rebuild`, `/vault/switch`       |
| Provider    | `GET /api/provider`, `/provider/readiness`, `/provider/usage`; `POST /api/provider`, `/provider/diagnose`                                                                  |
| Wiki        | `GET /api/notes`, `/notes/:id`, `/sources`, `/sources/:id`, `/sources/:id/content`, `/search`, `/graph`, `/lint`; `POST /api/lint/analyze`, `/query`, `/query/save`        |
| Ingest      | `POST /api/ingest`, `/ingest/file`, `/ingest/playlist`, `/ingest/queue`, `/ingest/batch`, `/ingest/undo`                                                                   |
| Proposals   | `GET /api/proposals`, `/api/proposals/:id`; `PUT /api/proposals/:id/draft`; `POST /api/proposals/:id/approve`, `/api/proposals/:id/reject`, `/api/proposals/:id/reprocess`, `/api/proposals/:id/preview` |
| Discoveries | `GET /api/discoveries`, `/api/discoveries/:id`; `POST /api/discoveries/generate`, `/api/discoveries/batch`, `/api/discoveries/:id/investigate`, `/confirm`, `/reject`      |

Mutation bodies require JSON except `/api/ingest/file`, which requires multipart
form data. Ingest and approval use SSE. Errors expose only a safe `error`,
`code`, and `requestId`; diagnostics stay server-side.

`GET /api/config` includes `youtubeAvailable`, a local executable lookup for
the configured `yt-dlp`. The browser uses it to stop a YouTube submission early
when the helper is missing; source validation remains authoritative on the
server. The onboarding action counts sources with at least one compiled page,
so a staged source does not appear as applied.

Before application composition, local startup without `SYNTHESIS_VAULT` serves a
temporary same-origin chooser. Its `/api/vault/browse`, `/open`, and `/default`
routes exist only on loopback while no vault is open; they are not part of the
running application API. `POST /api/vault/switch` accepts `{}` only when that
interactive local launcher supervises the application; it returns `202`, closes
the current session after delivering the response, and restores the chooser on
the same address. Pinned and hosted/proxy configurations return
`VAULT_SWITCH_UNAVAILABLE`. Existing selections require a valid `vault.json`.
The default option uses the native profile path: `~/Synthesis` on Linux and
macOS, and `%USERPROFILE%\Synthesis` on Windows.

Important exact confirmations:

| Operation              | Confirmation                   |
| ---------------------- | ------------------------------ |
| Catalogue rebuild      | `REBUILD`                      |
| Semantic index rebuild | `REBUILD SEMANTIC INDEX`       |
| Undo newest ingest     | `UNDO`                         |
| Trusted batch          | `AUTO APPLY N TRUSTED SOURCES` |
| Confirm discoveries    | `CONFIRM N LINKS`              |
| Reject discoveries     | `REJECT N PROPOSALS`           |

Manual proposal approval requires a non-empty array of exact reviewed change
indexes; `{}` is invalid. Applying an already staged proposal is provider-free;
changed pages lose stale embeddings until the semantic index is rebuilt. Draft
decisions are bounded derived state and are cleared on reprocess, approval,
rejection, or catalogue rebuild. Trusted batches are the only flow that selects
all staged wiki changes automatically. Discovery proposals always remain pending
for human review.

`GET /api/discoveries` retains its unpaged `{discoveries}` response for existing
callers. Supplying any of `limit`, `offset`, `q` (text), or `type` (relationship
type) opts into server-side filtering and paging; the response adds `total`,
`limit`, `offset`, and `types`. The default page size is 50, with a maximum of
100. The browser keeps explicit batch selection across pages. The confirmation
phrase still names the exact number selected. Queue badges use the paged
response's `total`; graph loading does not fetch proposal details.

Browser SSE consumers require a `done` stage before reporting completion. If a
stream ends earlier, the browser asks the user to check current state before
retrying; an accepted apply may already have changed the wiki.

Search accepts `mode=keyword|semantic|hybrid`; hybrid is the API default.
Semantic mode returns `409 SEMANTIC_INDEX_INCOMPLETE` until the current index is
complete. Scores rank results within a query and are not probabilities.

`GET /api/graph` without `view` retains the existing full `{nodes, links}`
response: nodes have full `reviewedConnections`, `suggestedConnections`, and
ordered `neighbours`; semantic links have `sourceRank` and `targetRank`.

`GET /api/graph?view=1` calculates the browser view in Go. Its optional query
parameters are exact, single-valued, and validated before catalogue access:

| Parameter | Bounds and behaviour |
| --------- | -------------------- |
| `breadth` | Integer 0–8; default 3; an edge survives if either endpoint ranks it within this breadth |
| `matches` | Up to 20 unique positive safe-integer page IDs, comma-separated; includes one directly connected hop after breadth filtering; an empty value produces an empty search view |
| `focus` | One positive safe-integer page ID; a missing or invisible page clears focus |
| `pageQuery` | Up to 500 UTF-16 characters; filters the directory by title |
| `connectionQuery` | Up to 500 UTF-16 characters; filters full-graph page pairs by title or explanation |

The complete encoded query is limited to 16 KiB. Unknown options, duplicates,
invalid UTF-8, and invalid values return `400 INVALID_INPUT`. Omitted `matches`
shows the full graph at the selected breadth, including isolated pages.

The view response contains `nodes`, `links`, `matchedIds`, nullable `focusId`,
`focusConnections`, `directory: {rows, total}`, and `connectionGroups`. The
ordered, filtered directory preserves reviewed-neighbour priority when focused;
the overview places search matches first. Each connection group reports a total
and at most 40 matching rows from the full graph. Nodes retain their full counts
and add `visibleNeighbours` plus `display` values for radii, suggestion counts,
and halos. Links add `display` values for force distance/strength and stroke.
Reviewed links render above suggestions. D3 still handles screen positions,
zoom, dragging, text measurement, label collisions, and viewport fitting.
Browser requests are debounced and superseded responses cannot replace newer
filter state. Cancelled graph requests stop between page reads.

`POST /api/proposals/:id/preview` accepts exactly `{index, body}` for one change
in a pending proposal. It uses the existing same-origin JSON and ingester
checks, the 1 MiB request limit, and the 20,000-character draft-body bound.
Empty edited bodies can be previewed; approval still requires valid content.
The response is `{preview: {currentHtml, diff}}`, where each diff entry has
`kind: same|add|remove` and `text`. Current HTML uses the normal safe renderer.
The Go line diff normalises line endings and uses the previous bounded LCS
algorithm, falling back to complete removal/addition above 25,600 comparisons.
A missing proposal returns `PROPOSAL_NOT_FOUND`; a reviewed proposal returns
`PROPOSAL_NOT_PENDING`; invalid preview values return `INVALID_PROPOSAL_PREVIEW`.
Existing-page previews recheck the exact staged page hash and return
`409 PROPOSAL_STALE` if it changed or disappeared. This endpoint saves nothing,
uses no provider, and never substitutes for approval's mutation-time checks.
Draft saving and exact approval/confirmation semantics remain unchanged.

`GET /api/notes/:id` adds `evidenceSummary` with claim, source, explicit-link,
and semantic-link counts. Its sources and the proposal review changes include
`sourcePageRange` for cited PDF pages. Source detail notes also include this
range, and PDF source content includes `pageLabel`. Raw `sourcePages` remain
available for evidence navigation.

`POST /api/query/save` returns a saved page even if later graph, wiki index, or
log maintenance fails. Its optional `saved.warnings` lists the follow-up work;
clients must not retry a committed save as a failed one. Undo and discovery
confirmation responses can also include maintenance or recovery warnings.
PDF source metadata can include validated `pageSpans` for exact extracted-page
reading. Older PDF archives without spans read the requested page from their
hash-checked original through the bounded PDF worker.

## Packaging

```bash
go build -trimpath -ldflags='-s -w' -o dist/synthesis .
go run ./cmd/smoke dist/synthesis
go run ./cmd/browser-smoke dist/synthesis
# Set GOOS and GOARCH to cross-compile; run smoke tests on each target OS.
```

Compiled executables use Go's native runtime, a pure-Go SQLite driver, and the
target OS keyring. Browser assets are embedded; the HACA vault and D3 licence
are placed beside the executable in release archives. The 80 MiB executable
ceiling guards against accidental dependency or private-data inclusion.

The release workflow includes the exact `v<internal/app.Version>` value in new
archive and contained-executable names; local compile output remains
unversioned.

The GitHub workflow runs the full test suite on Linux, macOS, and Windows for
pull requests, manual dispatch, and `v*` tags. Tag releases require
`v<internal/app.Version>`, native smoke tests, and publish immutable archives,
`SHA256SUMS`, and build-provenance attestations. The executables are currently
unsigned, and macOS builds are not notarized. Add signing or notarization only
after maintainers confirm that the required accounts, certificates, and CI
secrets are provisioned and the resulting builds have been tested.

Manual dispatch on `main` verifies and uploads the platform archives but does
not publish a release. Pushing the matching `v*` tag starts the release job
after all three platform jobs pass.

Prepare and merge a release commit that updates `internal/app.Version` and versioned
documentation. From an up-to-date `main`, create the matching annotated tag:

```bash
VERSION=0.3.0
test "$(go run ./cmd/version)" = "$VERSION"
test "$(git branch --show-current)" = main
test -z "$(git status --porcelain --untracked-files=no)"
git fetch --no-tags origin refs/heads/main:refs/remotes/origin/main
test "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)"
test -z "$(git tag --list "v$VERSION")"
git tag -a "v$VERSION" -m "Synthesis v$VERSION"
git push origin "v$VERSION"
```

Do not move a published release tag. Verify the generated checksums and run each
archive on its target operating system before announcing the release.

## Troubleshooting

- **Provider unavailable:** open **Provider**, run diagnostics, and verify the
  explicit endpoint and models. Offline wiki functions remain available.
- **Semantic index incomplete:** use **Build semantic index**; it resumes in
  bounded batches.
- **PDF has no text:** OCR it before upload.
- **YouTube fails:** install `yt-dlp` beside the executable or on `PATH`.
- **Moved or restored vault:** rebuild the catalogue, then rebuild embeddings if
  semantic search is needed.
- **Interrupted ingest, undo, or link confirmation:** restart Synthesis. The
  process lock is released by the operating system; startup completes an exact
  pending journal and rebuilds the provider-free catalogue. Conflicting
  external edits stop recovery.

## Frozen boundaries

Do not treat the MVP as multi-tenant, serverless, clinical, or production-ready.
The supported private-beta boundary, manual update path, and incident procedure
are in `docs/DEPLOYMENT.md` and `SECURITY.md`. Preserve the local-first trust
boundary, exact review, portable files, and recoverable mutation design in any
fork.
