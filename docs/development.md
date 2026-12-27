# Development

## Layout

| file | what |
| --- | --- |
| `store.go` | SQLite schema, users, sessions, tokens, artifacts, versions (gzip), FTS5 search, grants |
| `access.go` | sharing levels, capability declarations, db access rules (`{self}`, `data/users/<id>`) |
| `docdb.go` | the `db` document store: paths, queries, set/update/delete, ifVersion, leases |
| `comments.go` | comments on documents: store, API, and placing a thread on a version's page |
| `htmlanchor.go` | comments on a page's elements: each element's ordinal in the frame, a thread's id written into its element, and where each thread is in a version; see `docs/comments.md` |
| `anchor.go` | how one version's markdown became the next (a delta, worked out once and kept), and carrying a thread's span through it; see `docs/comments.md` |
| `doctext.go` | a document page's text as the page reads it, and the markdown each character came from |
| `hub.go` | WebSocket hub: head changes, db snapshots, rooms/presence |
| `live.go` | live documents on the server: the copy everyone edits, rev order, storage, WebSocket messages, cursors, checkpoints; see `docs/live.md` |
| `flows.go` | live texts inside html pages (`<live-text>`): which a page has, their words in each version, restoring; see `docs/flows.md` |
| `live_model.go` | a live document's items and operations (mirrored by `web/live_model.js`) |
| `live_md.go` | live documents to markdown and back |
| `live_ops.go` | an agent's `update` steps as operations |
| `ai.go` | `sample` proxy to an Anthropic Messages gateway (exe.dev LLM integration) |
| `mcp.go` | MCP server (streamable HTTP, JSON responses) + the same tools at `/api/v1/tools/<name>` |
| `upload.go` | the `upload` tool: a one-time curl command whose file becomes the content of a `create` or `rewrite`, or which sends a page with its files |
| `files.go` | the files next to an HTML page: storing them with its versions, and serving them to the sandboxed page |
| `oauth.go` | OAuth 2.1 authorization server for MCP clients (RFC 9728/8414/7591, PKCE, rotating refresh) |
| `db.go` | the two SQL dialects: `?` rebinding for Postgres, row locks, unique-violation checks, Postgres migrations under an advisory lock |
| `migrate.go` | `migrate-store`: copy a whole store between SQLite and Postgres, either way |
| `server.go` | routes, sessions, CSRF, rate limits |
| `auth.go` | pluggable browser sign-in: exedev, oidc, proxy (headers or signed JWT), dev; trusted proxies and client addresses |
| `requests.go` | access requests: the private page a signed-in visitor without access sees, and the owner's inbox (`web/static/requests.js`) |
| `views.go` | shell page, sandboxed frame/raw content with CSP, UI API |
| `guide.go`, `guide_flows.md` | the `guide` tool's docs for agents |
| `web/md.js` | the document renderer's touches in the page (contents, diagrams, code), and its comments: selection, highlights, margin cards |
| `web/runtime.js` | injected into every artifact: `window.claude.use()` talking to the shell over postMessage |
| `web/pick.js` | injected into every page's frame: picking an element to comment on, and marking those with threads |
| `web/static/shell.js` | viewer chrome, live reload, history, share, and the bridge to the WebSocket |
| `web/live_core.js` | one live text in the browser: its two copies, sync with the server (through the shell), schema and editing. Live documents and the live texts of pages use it |
| `web/live.js`, `web/live.css` | the live document editor (ProseMirror): toolbar, embeds, cursors, comments |
| `web/flow.js` | written into pages with `<live-text>`: the boxes, the text that runs through them, and its caret, selection and comments; see `docs/flows.md` |
| `web/live_model.js` | `live_model.go` in JavaScript; `testdata/live_model_check.js` checks they agree |
| `web/pm.js` | ProseMirror, bundled: `tools/pmbundle/build.sh` rebuilds it from pinned versions |


## Routes

- `/a/<id>` shell (live head, or the viewer's pinned version), `/a/<id>/v/<n>` fixed version,
  `/a/<id>/raw` bare page (no runtime), `/c/<id>/<n>` frame content (sandboxed, opaque origin; `?vy=<px>` opens it scrolled down),
  `/c/<id>/<m>/<key>/` the same for a page with files, which `/c/<id>/<n>` redirects to, and `/c/<id>/<m>/<key>/<path>` a file: m is the version the files are from, the key stands for the viewer's session (`files.go`),
  `/c/embed` the frame a live document's embed runs in (see `docs/live.md`),
  `/a/<id>/thumb` uploaded thumbnail image
- `/?folder=<id>` one of the viewer's folders; `/api/folders` lists, creates, renames, deletes them, `/api/artifacts/<id>/folder` files an artifact
- `/a/<id>/source` the stored text (`?flow=<name>`: the words of that live text of a page, as markdown; `?download=1` as a file)
- `/api/artifacts/<id>/comments` lists a document's comments (`?v=<n>`: placed in version n), adds one; `/comments/<cid>` resolves or reopens a thread, or changes a comment's words (POST), or deletes one
- `/api/artifacts/<id>/access-request` asks the owner for access; `/api/access-requests` lists the asks for the caller's artifacts, `/api/artifacts/<id>/access-requests/<uid>` allows (`level`) or denies (`none`) one
- `/api/v1/upload` takes the file of an `upload` tool call, with the one-time token from that call; for a page with files, a form with one field for each, named by its path
- `/mcp` MCP; `/.well-known/oauth-*`, `/oauth/*` OAuth for MCP clients
- `/` index + search, `/settings` connect agents and personal tokens

## Tests

```
go test ./...       # store tests, each on SQLite and on a real Postgres
```

Postgres comes from [embedded-postgres](https://github.com/fergusstrange/embedded-postgres),
which downloads and runs the real server binaries (cached in `~/.cache/embedded-postgres-go`);
set `VITRINE_TEST_PG_URL=postgres://user:pass@host:port/` to use an existing server instead.
`go run ./cmd/pgtest serve` keeps one running for the end-to-end suites, and
`pgtest fresh -db NAME` resets a database between them.

End-to-end suites: see [e2e/README.md](../e2e/README.md).
