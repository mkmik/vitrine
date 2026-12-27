# Feature map

What vitrine does today, and what it does not do yet.

✅ done and covered by tests · 🟡 partly there · ⬜ not built

```mermaid
flowchart LR
  agent[Agent] -->|MCP / OAuth / tokens| core
  person[Person] -->|browser sign-in| shell
  subgraph core[vitrine]
    store[(Store: SQLite or Postgres)]
    tools[MCP tools]
    shell[Viewer shell]
    runtime[Page runtime]
  end
  tools --> store
  shell --> runtime
  runtime -->|db / room / user| store
  runtime -->|sample| llm[LLM gateway]
```

## Artifacts

| Feature | State | Notes |
|---|---|---|
| HTML pages | ✅ | scripts and styles only from the CDN allowlist and the page's own files |
| Markdown documents | ✅ | GFM, task lists, footnotes, mermaid; sanitized. Kept to host markdown written elsewhere: agents are told to write live documents instead |
| Live documents | ✅ | edited together in the browser and by agents (`update`), with cursors, offline edits kept on the device, checkpoints into versions; embeds (` ```embed ` blocks run as sandboxed HTML widgets) and mermaid diagrams in the editor (saved versions show an embed as its code); one replica, comments on characters' ids (see `docs/live.md`). What agents are told to make for writing people read |
| Live texts in pages (`<live-text>`) | 🟡 | text in the boxes of an HTML page, edited together and by agents (`update` with `flow`), running from box to box; comments on its words; a new layout takes the old one's place without losing the caret (see `docs/flows.md`). Not tried on real phones or with screen readers; saved copies and print don't have the words' layout |
| Versions, history, restore | ✅ | every change is a new version, stored gzipped |
| Edit (find/replace) and rewrite | ✅ | `base_version` check refuses stale writes |
| Full-text search | ✅ | FTS5 on SQLite, tsvector on Postgres |
| Import HTML / markdown files | ✅ | `vitrinectl import` |
| Files next to a page | ✅ | scripts, images, fonts, data, wasm, loaded by relative path; part of each version, stored gzipped where that helps, with a limit per page on what all versions keep. Agents send them with `upload` (`files`, `remove`), and `read` and `edit` text ones (`path`). HTML pages only: a live document can't show an image from a file yet; "Page source" saves the HTML without them |
| Comments | 🟡 | documents (markdown and live): select text, comment, reply, edit your own, resolve, show resolved and reopen, delete; live for everyone viewing. Threads follow their words through new versions, moves and rewrites by a stored delta per version, never by searching (see `docs/comments.md`). Pages (html): pick an element, as in a browser's inspector; the thread's id goes into the page on that element, and `read` gives agents the open threads (see "Comments on pages" in `docs/comments.md`); no editing your own words there yet. Not in MCP for documents yet |
| Version compaction | ⬜ | |

## Agents

| Feature | State | Notes |
|---|---|---|
| MCP server (streamable HTTP) | ✅ | `guide`, `create`, `read`, `edit`, `update`, `rewrite`, `upload`, `list`, `search`, `history`, `restore`, `share`, `declare`, `db_*`, `delete` |
| Same tools over plain HTTP | ✅ | `/api/v1/tools/<name>` |
| Upload from a file | ✅ | `upload` gives the agent a one-time `curl` command, so a large page, or a page's files, do not go through the model |
| OAuth 2.1 for MCP clients | ✅ | dynamic registration, PKCE, rotating refresh tokens |
| Personal API tokens | ✅ | `/settings` or `vitrinectl token` |
| Scoped agent tokens | ⬜ | a token can do everything its user can |
| `sendToClaudeSession` | ⬜ | |

## Viewer

| Feature | State | Notes |
|---|---|---|
| Shell with live reload | ✅ | WebSocket pushes new heads |
| Pinned and fixed versions | ✅ | `/a/<id>/v/<n>`, or a share pinned to a version |
| Raw page and source | ✅ | `/a/<id>/raw`, `/a/<id>/source` |
| Sandboxed frame, CSP | ✅ | opaque origin per frame |
| Page hardening | ✅ | blocks WebRTC, child frames, self-navigation, popups, network hints |
| Reading position for documents | ✅ | |
| Title menu: rename, duplicate | ✅ | duplicate copies the shown version, not its `db` data |
| Organizing the gallery | ✅ | tabs (all, yours, shared with you), type filter, search, grid or list; personal folders, one level deep: drag a card onto a folder or use its menu; personal stars (on a card or in the viewer's bar) and a Starred tab, which also keeps link-only shares findable |
| Gallery thumbnails | 🟡 | the page itself, scaled down; editors can upload an image, or "use current view": a page draws its live DOM (db data, inputs, canvases) to an image through an SVG foreignObject, a document keeps its scroll position. Store tests only, no browser test yet |

## Page runtime (`claude.use(...)`)

| Capability | State | Notes |
|---|---|---|
| `db` shared document store | ✅ | queries, `ifVersion`, leases, per-user paths, live snapshots |
| Offline / saved copies | ✅ | `fromCache`, HTTP fallback, polling |
| `room` presence and topics | ✅ | |
| `user` identity | ✅ | |
| `sample` (call a model) | 🟡 | text works with consent; page tools and images are refused |
| `artifact`, `assets`, `mcp` | ⬜ | declaring them warns and they resolve to null |

## Sharing and sign-in

| Feature | State | Notes |
|---|---|---|
| Share levels: view, interact, edit | ✅ | to an email, all users, or public |
| Access requests | ✅ | a signed-in visitor without access sees a private page (no title) and can ask; the owner allows or denies from a corner card on any page. No email |
| Creator allowlist | ✅ | `VITRINE_CREATORS` |
| Sign-in: exedev, oidc, proxy (headers / secret / JWT), dev | ✅ | refuses unsafe configurations at start |
| Rate limits, trusted proxies | ✅ | |

## Storage and operations

| Feature | State | Notes |
|---|---|---|
| SQLite store | ✅ | |
| Postgres store | ✅ | migrations under an advisory lock |
| Copy between stores | ✅ | `vitrine migrate-store` |
| Backups | ✅ | daily timer on exe.dev, `vitrinectl backup` |
| Several replicas | 🟡 | Postgres store is ready; live updates still go through one process's hub, so run one replica until the event bus lands |

## Tests

| Suite | State | Notes |
|---|---|---|
| Go store tests (SQLite + Postgres) | ✅ | `go test ./...` |
| End-to-end (MCP, OAuth, browsers, auth) | 🟡 | all pass; `browser_test` vote check is flaky, `sample` needs `VITRINE_LLM_URL` |
