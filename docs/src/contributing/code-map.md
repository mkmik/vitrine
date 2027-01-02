# Where things are

## The core

| File | What it does |
|---|---|
| `main.go` | settings and commands |
| `server.go` | routes, sessions, CSRF, rate limits |
| `store.go` | SQLite schema, users, sessions, tokens, artifacts, versions (gzip), FTS5 search, grants |
| `db.go` | the two SQL dialects: `?` rebinding for Postgres, row locks, unique-violation checks, Postgres migrations under an advisory lock |
| `access.go` | sharing levels, capability declarations, db access rules (`{self}`, `data/users/<id>`) |
| `views.go` | shell page, sandboxed frame/raw content with CSP, UI API |
| `hub.go` | WebSocket hub: head changes, db snapshots, rooms/presence |

## Agents

| File | What it does |
|---|---|
| `mcp.go` | MCP server (streamable HTTP, JSON responses) + the same tools at `/api/v1/tools/<name>` |
| `guide.go`, `guide_flows.md`, `guide_comments.md` | the `guide` tool's docs for agents |
| `upload.go` | the `upload` tool: a one-time curl command whose file becomes the content of a `create` or `rewrite`, or which sends a page with its files |
| `oauth.go` | OAuth 2.1 authorization server for MCP clients (RFC 9728/8414/7591, PKCE, rotating refresh) |
| `ops.go` | creating, editing, sharing and restoring, shared by the tools and the browser |

## Artifacts and comments

| File | What it does |
|---|---|
| `files.go` | the files next to an HTML page: storing them with its versions, and serving them to the sandboxed page |
| `docdb.go` | the `db` document store: paths, queries, set/update/delete, ifVersion, leases |
| `ai.go` | `sample` proxy to an Anthropic Messages gateway (exe.dev LLM integration) |
| `comments.go` | comments on documents: store, API, and placing a thread on a version's page |
| `anchor.go` | how one version's markdown became the next (a delta, worked out once and kept), and carrying a thread's span through it; see [Comments on markdown documents](../internals/comments.md) |
| `doctext.go` | a document page's text as the page reads it, and the markdown each character came from |
| `htmlanchor.go` | comments on a page's elements: each element's ordinal in the frame, a thread's id written into its element, and where each thread is in a version; see [Comments on pages](../internals/page-comments.md) |
| `markdown.go` | renders markdown documents, and cleans their HTML |

## Live text

| File | What it does |
|---|---|
| `live.go` | live documents on the server: the copy everyone edits, rev order, storage, WebSocket messages, cursors, checkpoints; see [Live documents](../internals/live.md) |
| `live_model.go` | a live document's items and operations (mirrored by `web/live_model.js`) |
| `live_md.go` | live documents to markdown and back |
| `live_ops.go` | an agent's `update` steps as operations |
| `flows.go` | live texts inside html pages (`<live-text>`): which a page has, their words in each version, restoring; see [Live text in pages](../internals/flows.md) |
| `live_diff.go` | a rewrite or restore as operations that keep what stays; see [Saving and rewriting](../internals/live-storage.md) |

## Running a server

| File | What it does |
|---|---|
| `auth.go` | pluggable browser sign-in: exedev, oidc, proxy (headers or signed JWT), dev; trusted proxies and client addresses |
| `requests.go` | access requests: the private page a signed-in visitor without access sees, and the owner's inbox (`web/static/requests.js`) |
| `migrate.go` | `migrate-store`: copy a whole store between SQLite and Postgres, either way |
| `metrics.go` | Prometheus metrics |
| `import.go` | the `import` command |

## In the browser

| File | What it does |
|---|---|
| `web/static/shell.js` | viewer chrome, live reload, history, share, and the bridge to the WebSocket |
| `web/runtime.js` | injected into every artifact: `window.claude.use()` talking to the shell over postMessage |
| `web/md.js` | the document renderer's touches in the page (contents, diagrams, code), and its comments: selection, highlights, margin cards |
| `web/pick.js` | injected into every page's frame: picking an element to comment on, and marking those with threads |
| `web/place.js` | written into pages with `<live-comments>`: says where that place is, for the viewer to draw the comments over it; see [A page's own place for its comments](../internals/placed-comments.md) |
| `web/live_core.js` | one live text in the browser: its two copies, sync with the server (through the shell), schema and editing. Live documents and the live texts of pages use it |
| `web/live.js`, `web/live.css` | the live document editor (ProseMirror): toolbar, embeds, cursors, comments |
| `web/flow.js` | written into pages with `<live-text>`: the boxes, the text that runs through them, and its caret, selection and comments; see [Live text in pages](../internals/flows.md) |
| `web/live_model.js` | `live_model.go` in JavaScript; `testdata/live_model_check.js` checks they agree |
| `web/pm.js` | ProseMirror, bundled: `tools/pmbundle/build.sh` rebuilds it from pinned versions |
| `web/static/app.js` | the list of artifacts and the Settings page |
| `web/harden.js` | closes holes in the sandbox before a page runs |

`web/pm.js` is the only bundled file. `tools/pmbundle/build.sh` makes it again.

## Addresses

### For people

| Address | What it is |
|---|---|
| `/` | the list, with search. `/?folder=<id>` is one folder |
| `/settings` | connecting agents, and tokens |
| `/a/<id>` | the viewer, with the newest version (or the one that was shared with you) |
| `/a/<id>/v/<n>` | the viewer, with version n |
| `/a/<id>/raw` | the bare page, without `claude.use` |
| `/a/<id>/source` | the stored text. `?flow=<name>`: the words of a text in the page. `?download=1`: as a file |
| `/a/<id>/thumb` | the uploaded thumbnail |

### For the frame

| Address | What it is |
|---|---|
| `/c/<id>/<n>` | what the sandboxed frame loads. `?vy=<px>` opens it scrolled down |
| `/c/<id>/<m>/<key>/` | the same for a page with files. `/c/<id>/<n>` redirects here. m is the version the files are from, and the key stands for the viewer's session (`files.go`) |
| `/c/<id>/<m>/<key>/<path>` | one of the files |
| `/c/embed` | the frame of an [embed](../internals/live-embeds.md) |

### For the viewer

| Address | What it is |
|---|---|
| `/ws/<id>` | the WebSocket |
| `/api/artifacts/<id>/comments` | lists comments (`?v=<n>`: placed in version n) and adds one |
| `/api/artifacts/<id>/comments/<cid>` | resolves, reopens or changes a comment (POST), or deletes it |
| `/api/artifacts/<id>/access-request` | asks the owner for access |
| `/api/access-requests` | the requests for your artifacts |
| `/api/artifacts/<id>/access-requests/<uid>` | allows (`level`) or denies (`none`) one |
| `/api/folders`, `/api/artifacts/<id>/folder` | folders, and putting an artifact in one |

`server.go` has the full list.

### For agents

| Address | What it is |
|---|---|
| `/mcp` | MCP |
| `/api/v1/tools/<name>` | the same tools over plain HTTP |
| `/api/v1/upload` | takes the files of an `upload` call, with the one-time token from it. For a page with files: a form with one field per file, named by its path |
| `/.well-known/oauth-*`, `/oauth/*` | sign-in for agents (OAuth 2.1) |
