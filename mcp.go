package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

type mcpSession struct {
	userID     string
	seen       time.Time   // guarded by Server.mu
	guideShown atomic.Bool // concurrent tool calls share a session
}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const serverInstructions = `vitrine hosts artifacts at stable links. Pick the kind by what you make:
- Live document (create with markdown and live: true): the default for anything people read: explainers, design docs, specs, plans, reports, notes. People edit it and comment on it together while you change it with update, and an ` + "```embed" + ` code block is a small interactive HTML widget (a simulation, a chart with sliders, a diagram to click through) right where the text needs it. Prefer it to a page whenever words carry the content: text and comments stay put across edits, which a page's script-drawn layout can't promise. Call guide with topic live first.
- HTML page (create with html): when the whole thing is one app, tool, game, dashboard or slide deck, or needs shared data (db), presence (room), a model (sample) or the viewer (user) through await claude.use(name), the same API as Claude artifacts. Call guide first for those. When the layout is yours but the words are for people to edit, put them in <live-text flow="name"> boxes: people edit and comment on them in the page, together, and the text runs from box to box (guide topic flows).
- Markdown document (markdown without live): only to host markdown written elsewhere as it is (a README, an exported report); no editing in the browser, no embeds.
Give the user the link. Change pages and markdown documents with edit (exact find-and-replace) or rewrite, passing base_version = the version you last saw; open views reload by themselves. When the content is already a file on disk, or a page needs files next to it (images, scripts, data, wasm), call upload rather than writing it out again. When the user pastes a link, call read first.`

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	p, ok := s.bearer(r)
	if !ok {
		s.unauthorized(w)
		return
	}
	body := http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxVersionBytes)*2+(1<<20))
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		writeJSON(w, 400, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
		return
	}
	sid := r.Header.Get("Mcp-Session-Id")
	batch := len(raw) > 0 && raw[0] == '['
	var reqs []rpcReq
	if batch {
		json.Unmarshal(raw, &reqs)
	} else {
		var one rpcReq
		if err := json.Unmarshal(raw, &one); err != nil {
			writeJSON(w, 400, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32600, "invalid request"}})
			return
		}
		reqs = []rpcReq{one}
	}
	hasInit := slices.ContainsFunc(reqs, func(rq rpcReq) bool { return rq.Method == "initialize" })
	if sid != "" && !hasInit && !s.knownMCPSession(p, sid) {
		// expired, evicted, lost in a restart, or someone else's: the spec's 404 makes the client initialize again
		http.Error(w, "unknown Mcp-Session-Id, send initialize again", http.StatusNotFound)
		return
	}
	var out []rpcResp
	for _, rq := range reqs {
		if rq.Method == "initialize" {
			sid = randToken("")[:32]
			w.Header().Set("Mcp-Session-Id", sid)
		}
		res, rerr := s.mcpDispatch(p, sid, rq)
		if len(rq.ID) == 0 || string(rq.ID) == "null" {
			continue // notification
		}
		out = append(out, rpcResp{JSONRPC: "2.0", ID: rq.ID, Result: res, Error: rerr})
	}
	if len(out) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if batch {
		writeJSON(w, 200, out)
	} else {
		writeJSON(w, 200, out[0])
	}
}

const mcpSessionsPerUser = 50

// newMCPSession stores sid for p. Past the per-user cap it drops p's least
// recently used session; that client gets a 404 and initializes again.
// ponytail: scans all sessions per initialize; index by user if that ever shows in a profile.
func (s *Server) newMCPSession(p *Principal, sid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, oldest := 0, ""
	for k, ms := range s.mcpSessions {
		if ms.userID == p.User.ID {
			if n++; oldest == "" || ms.seen.Before(s.mcpSessions[oldest].seen) {
				oldest = k
			}
		}
	}
	if n >= mcpSessionsPerUser {
		delete(s.mcpSessions, oldest)
	}
	s.mcpSessions[sid] = &mcpSession{userID: p.User.ID, seen: time.Now()}
}

func (s *Server) knownMCPSession(p *Principal, sid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms := s.mcpSessions[sid]
	return ms != nil && ms.userID == p.User.ID
}

// mcpSession returns p's session for sid. Only initialize stores sessions, so
// an unknown id, or one that belongs to another user, gets a throwaway: made-up
// ids can't grow the map or touch someone else's session.
func (s *Server) mcpSession(p *Principal, sid string) *mcpSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, ok := s.mcpSessions[sid]
	if !ok || ms.userID != p.User.ID {
		return &mcpSession{userID: p.User.ID}
	}
	ms.seen = time.Now()
	return ms
}

func (s *Server) mcpDispatch(p *Principal, sid string, rq rpcReq) (any, *rpcErr) {
	switch rq.Method {
	case "initialize":
		var ip struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(rq.Params, &ip)
		pv := ip.ProtocolVersion
		if pv == "" {
			pv = "2025-06-18"
		}
		s.newMCPSession(p, sid)
		return map[string]any{
			"protocolVersion": pv,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "vitrine", "title": "Artifacts", "version": version},
			"instructions":    serverInstructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolDefs()}, nil
	case "tools/call":
		var cp struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(rq.Params, &cp); err != nil {
			return nil, &rpcErr{-32602, "bad params"}
		}
		if !s.allow("mcp:"+p.User.ID, 10, 60) {
			return toolError("rate_limited", "too many calls, slow down", nil), nil
		}
		return s.callTool(p, s.mcpSession(p, sid), cp.Name, cp.Arguments), nil
	case "resources/list":
		return map[string]any{"resources": []any{}}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "prompts/list":
		return map[string]any{"prompts": []any{}}, nil
	}
	if strings.HasPrefix(rq.Method, "notifications/") {
		return nil, nil
	}
	return nil, &rpcErr{-32601, "method not found: " + rq.Method}
}

type toolResult struct {
	Content []map[string]any `json:"content"`
	IsError bool             `json:"isError,omitempty"`
}

func textResult(v any, extra ...string) *toolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	tr := &toolResult{Content: []map[string]any{{"type": "text", "text": string(b)}}}
	for _, e := range extra {
		tr.Content = append(tr.Content, map[string]any{"type": "text", "text": e})
	}
	return tr
}

func toolError(code, msg string, data map[string]any) *toolResult {
	v := map[string]any{"error": code, "message": msg}
	for k, x := range data {
		v[k] = x
	}
	b, _ := json.Marshal(v)
	return &toolResult{Content: []map[string]any{{"type": "text", "text": string(b)}}, IsError: true}
}

func errResult(err error) *toolResult {
	var oe *opError
	if errors.As(err, &oe) {
		return toolError(oe.Code, oe.Msg, oe.Data)
	}
	var de *DBError
	if errors.As(err, &de) {
		return toolError(de.Code, de.Message, nil)
	}
	log.Printf("tool error: %v", err)
	return toolError("internal", err.Error(), nil)
}

func schema(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

var readOnly = map[string]any{"readOnlyHint": true}

func toolDefs() []map[string]any {
	idArg := str("Artifact id, or any link to it (a pasted URL works).")
	return []map[string]any{
		{"name": "guide", "description": "How to write each kind of artifact: live documents and their embeds (topic live), page rules and the CDN allowlist, and the db / room / sample / user capabilities behind await claude.use(name), with patterns. Call before writing a live document or a page that keeps data, shows other viewers, or calls a model.",
			"inputSchema": schema(map[string]any{"topic": map[string]any{"type": "string", "enum": append(slices.Clone(guideTopics), "all"), "description": "Default overview."}}),
			"annotations": readOnly},
		{"name": "create", "description": "Create a new artifact; returns its stable link (give it to the user) and version 1. If the content is already a file on disk, use upload instead. Three kinds: (1) Live document, markdown with live: true: the default for writing people read (explainers, design docs, specs, plans, reports). People edit and comment on it together, and ```embed code blocks run small interactive HTML widgets inside it (guide topic live). (2) Page, html: one self-contained page, for an app, game, dashboard or deck, or one that uses shared storage, presence or AI through claude.use() (call guide first; scripts and styles load only from the CDN allowlist, or from files next to the page: upload adds those). (3) Markdown document, markdown without live: hosts markdown written elsewhere as it is (GFM, tables, footnotes, ```mermaid); no editing in the browser, no embeds.",
			"inputSchema": schema(map[string]any{
				"title":        str("Short title. For markdown it defaults to the first # heading."),
				"html":         str("The complete HTML document (for a page)."),
				"markdown":     str("The complete markdown text (for a document; add live: true for a live one)."),
				"description":  str("Optional one-line description, used in listings and search."),
				"capabilities": map[string]any{"type": "object", "description": `HTML pages only. Optional declaration, e.g. {"db":{},"user":{"scopes":["profile"]},"room":{},"sample":{},"microphone":{}}. See guide.`},
				"flows":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": `HTML pages only: the first words of the page's live texts, as markdown by flow name, e.g. {"story": "# Title\n\nText…"} for <live-text flow="story"></live-text>. People edit them in the page. See guide topic flows.`},
				"live":         map[string]any{"type": "boolean", "description": "With markdown: a live document, the default for new writing: people edit and comment on it together, you change it with update, and ```embed blocks run interactive HTML. Leave it out only to host markdown made elsewhere as it is. See guide topic live."},
			})},
		{"name": "read", "description": "Read an artifact: its kind (html, markdown or live), the content of its head (or a given version), the head version, title, capabilities and the open comment threads people wrote on it (comments). Call this when the user pastes a link, and before editing an artifact you did not just write. A live document comes as blocks with ids and hashes, as it is this moment (rev); the options below apply to live documents only.",
			"inputSchema": schema(map[string]any{"id": idArg, "version": num("Optional version; default the head (for a live document: as it is now)."),
				"flow":      str("HTML pages: read this live text of the page (reading the page lists them), as a live document is read."),
				"path":      str("HTML pages: read this text file of the page, e.g. js/app.js (reading the page lists its files)."),
				"outline":   map[string]any{"type": "boolean", "description": "Live: cut long blocks to their first line."},
				"block":     str("Live: only this block id."),
				"find":      str("Live: only blocks whose text contains these words (case ignored)."),
				"since_rev": num("Live: only blocks changed since this rev, and <gone id/> for blocks deleted since."),
				"at_rev":    num("Live: the document as it was at this rev."),
			}, "id"),
			"annotations": readOnly},
		{"name": "update", "description": "Change a live document, or a live text of a page (flow), while people edit it: a list of steps, applied in order, all or none. No base_version: words are found by what they say and blocks by id, so others' edits elsewhere don't get in the way. Whole-block replace and delete need if_hash or if_rev from your read (or force). Returns each touched block's id, h and markdown. See guide topic live.",
			"inputSchema": schema(map[string]any{"id": idArg, "flow": str("HTML pages: the live text to change."),
				"ops": map[string]any{"type": "array", "description": "Steps, in order.", "items": schema(map[string]any{
					"op":       map[string]any{"type": "string", "enum": []string{"insert", "replace", "delete", "set", "format"}},
					"find":     str("Words inside one block as people see them (no markdown syntax). replace/delete/format these words."),
					"nth":      num("Which match of find, from 1, when it occurs more than once."),
					"with":     str("replace with find: the new words (plain text; they keep the marks of the first word replaced)."),
					"block":    str("A block id from read: replace/delete/set/format the whole block."),
					"blocks":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Several consecutive block ids, in order."},
					"markdown": str("insert, or replace by block: the new blocks as markdown."),
					"after":    str("insert after this block id."),
					"before":   str("insert before this block id."),
					"at":       map[string]any{"type": "string", "enum": []string{"start", "end"}, "description": "insert at the start or end (default end)."},
					"if_hash":  str("Guard: the block's h from your read."),
					"if_rev":   num("Guard: the rev of your read; refused if the block changed since."),
					"force":    map[string]any{"type": "boolean", "description": "Overwrite whole blocks without a guard."},
					"attrs":    map[string]any{"type": "object", "description": `set: {"type":"p|h|code|quote|hr|pending","level":1-6,"lang":"go","list":"bullet|ordered|check","depth":0-8,"checked":true,"intent":"..."}; null removes one.`},
					"mark":     map[string]any{"type": "string", "enum": []string{"strong", "em", "code", "strike", "link"}},
					"value":    map[string]any{"description": "format: true (or the URL for link); false removes the mark."},
				}, "op")},
			}, "id", "ops")},
		{"name": "edit", "description": "Change an artifact's content (HTML or markdown text) with exact find-and-replace edits, applied in order. Each old_text must occur exactly once; all edits apply or none do. With path, changes that text file of an HTML page instead. Creates a new version; open views reload. base_version must be the head you last saw, or the call is refused with the current head.",
			"inputSchema": schema(map[string]any{
				"id": idArg, "base_version": num("The version these edits apply to (the head)."),
				"edits": map[string]any{"type": "array", "items": schema(map[string]any{"old_text": str("Exact text to replace."), "new_text": str("Replacement (may be empty).")}, "old_text", "new_text")},
				"path":  str("HTML pages: the text file of the page to change, e.g. js/app.js, instead of its HTML."),
				"title": str("Optional new title."),
			}, "id", "base_version", "edits")},
		{"name": "rewrite", "description": "Replace an artifact's whole content, creating a new version; open views reload. Pass html for an html artifact or markdown for a markdown or live one (the kind cannot change). base_version must be the head you last saw; for a live document, the rev of your read. If the new content is already a file on disk, use upload instead.",
			"inputSchema": schema(map[string]any{"id": idArg, "base_version": num("The head you last saw."), "html": str("The complete new HTML (html artifacts)."), "markdown": str("The complete new markdown (markdown and live artifacts, and with flow)."), "flow": str("With markdown: replace this live text of a page, and leave the page as it is; base_version is then the rev of your read of it."), "title": str("Optional new title."), "description": str("Optional new description.")}, "id", "base_version")},
		{"name": "upload", "description": "Create an artifact, or replace one's whole content, from a file on disk, without writing the content out: use it instead of create or rewrite when the content is already a file, or is large, and you can run shell commands. Returns a curl command that works once, within 10 minutes; run it with the file's path, and it prints what create or rewrite returns. An HTML page can have files next to it (scripts, styles, images, fonts, data, wasm), which it loads by relative path: list them in files, and the command sends them all, as one version.",
			"inputSchema": schema(map[string]any{
				"kind":         map[string]any{"type": "string", "enum": []string{kindHTML, kindMarkdown, kindLive}, "description": "New artifact: what the file holds; the kinds of create (live: markdown, as a live document)."},
				"id":           str("New version: the artifact id, or any link to it. Leave it out for a new artifact."),
				"base_version": num("New version: the head you last saw; for a live document, the rev of your read."),
				"title":        str("Title. Required for a new html page; for a new document it defaults to the first # heading."),
				"description":  str("Optional one-line description."),
				"capabilities": map[string]any{"type": "object", "description": "New html page only: as in create."},
				"files":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": `HTML pages: the files to send, by the relative path the page loads them from, e.g. ["index.html", "js/app.js", "img/logo.png"]. index.html is the page itself: a new artifact needs it; leave it out to keep the page's HTML. The page's other files stay.`},
				"remove":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "New version of an HTML page: files to take away, by path. Without files it happens at once, with no command to run."},
			})},
		{"name": "list", "description": "List artifacts you own or that are shared with you, newest first.",
			"inputSchema": schema(map[string]any{"limit": num("Default 30, max 200."), "before": num("Pagination: updated_at of the last item seen.")}),
			"annotations": readOnly},
		{"name": "search", "description": "Full-text search over titles, descriptions and page text of artifacts you can see.",
			"inputSchema": schema(map[string]any{"query": str("Words to find (prefix match)."), "limit": num("Default 30.")}, "query"),
			"annotations": readOnly},
		{"name": "history", "description": "List an artifact's versions (number, size, author, time).",
			"inputSchema": schema(map[string]any{"id": idArg}, "id"), "annotations": readOnly},
		{"name": "restore", "description": "Make an old version the new head (writes it as a new version).",
			"inputSchema": schema(map[string]any{"id": idArg, "version": num("Version to restore."), "base_version": num("The head you last saw.")}, "id", "version", "base_version")},
		{"name": "share", "description": `Grant or revoke access. who: an email address, "users" (everyone who can sign in; it shows up in their list), "link" (anyone who can sign in and has the link; it stays out of their list) or "public" (anyone with the link; on a server that requires sign-in, anyone with the link who signs in; some servers turn public sharing off). level: view, interact (can also write a page's shared storage, or comment on a document), edit (people only), or none to revoke. For view/interact, version pins viewers to that version (omit for the live head). Only the owner can share. Returns all grants.`,
			"inputSchema": schema(map[string]any{"id": idArg, "who": str("email | users | public"), "level": map[string]any{"type": "string", "enum": []string{"view", "interact", "edit", "none"}}, "version": num("Optional pinned version.")}, "id", "who", "level")},
		{"name": "declare", "description": "Set an artifact's capability declaration (db rules, room topics, sample, user scopes). Replaces the whole declaration. When adding a capability, declare first, then publish code that uses it.",
			"inputSchema": schema(map[string]any{"id": idArg, "capabilities": map[string]any{"type": "object", "description": "Whole declaration; see guide."}}, "id", "capabilities")},
		{"name": "db_get", "description": "Read an artifact's storage: one document (even number of path segments) or every document in a collection (odd).",
			"inputSchema": schema(map[string]any{"id": idArg, "path": str("e.g. tasks/t1 or tasks")}, "id", "path"), "annotations": readOnly},
		{"name": "db_query", "description": "Query a collection of an artifact's storage with where / orderBy / limit, like the page API.",
			"inputSchema": schema(map[string]any{"id": idArg, "collection": str("Collection path."),
				"where":   map[string]any{"type": "array", "items": schema(map[string]any{"field": str("Top-level field."), "op": str("== != < <= > >= in not-in array-contains"), "value": map[string]any{"description": "Value to compare."}}, "field", "op", "value")},
				"orderBy": str("Top-level field."), "dir": map[string]any{"type": "string", "enum": []string{"asc", "desc"}}, "limit": num("1-1000")}, "id", "collection"),
			"annotations": readOnly},
		{"name": "db_write", "description": "Seed or fix an artifact's storage: set (replace), update (merge into an existing document) or delete one document. Open pages see it live.",
			"inputSchema": schema(map[string]any{"id": idArg, "path": str("Document path."), "op": map[string]any{"type": "string", "enum": []string{"set", "update", "delete"}}, "data": map[string]any{"type": "object"}}, "id", "path", "op")},
		{"name": "delete", "description": "Permanently delete an artifact with all versions and storage. Ask the user first, then pass confirm equal to the artifact id.",
			"inputSchema": schema(map[string]any{"id": idArg, "confirm": str("Must equal the artifact id.")}, "id", "confirm"),
			"annotations": map[string]any{"destructiveHint": true}},
	}
}

func (s *Server) artifactSummary(a *Artifact) map[string]any {
	return map[string]any{"id": a.ID, "url": s.artifactURL(a.ID), "kind": a.Kind, "title": a.Title, "description": a.Description, "version": a.Head,
		"updated_at": time.Unix(a.UpdatedAt, 0).UTC().Format(time.RFC3339), "capabilities": a.Capabilities}
}

type toolArgs struct {
	ID           string            `json:"id"`
	Title        *string           `json:"title"`
	Description  *string           `json:"description"`
	HTML         string            `json:"html"`
	Markdown     string            `json:"markdown"`
	Capabilities json.RawMessage   `json:"capabilities"`
	Version      int               `json:"version"`
	BaseVersion  *int              `json:"base_version"`
	Edits        []Edit            `json:"edits"`
	Query        string            `json:"query"`
	Limit        int               `json:"limit"`
	Before       int64             `json:"before"`
	Who          string            `json:"who"`
	Level        string            `json:"level"`
	Topic        string            `json:"topic"`
	Path         string            `json:"path"`
	Collection   string            `json:"collection"`
	Where        []Filter          `json:"where"`
	OrderBy      string            `json:"orderBy"`
	Dir          string            `json:"dir"`
	Op           string            `json:"op"`
	Data         map[string]any    `json:"data"`
	Confirm      string            `json:"confirm"`
	Live         bool              `json:"live"`
	Kind         string            `json:"kind"`
	Flow         string            `json:"flow"`
	Flows        map[string]string `json:"flows"`
	Ops          []UpdateOp        `json:"ops"`
	Files        []string          `json:"files"`
	Remove       []string          `json:"remove"`
	liveReadArgs
	change *fileChange // what an upload brought
}

func (s *Server) callTool(p *Principal, ms *mcpSession, name string, args json.RawMessage) *toolResult {
	var a toolArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &a); err != nil {
			res := toolError("invalid_argument", "arguments: "+err.Error(), nil)
			countToolCall(name, ms != nil, res)
			return res
		}
	}
	return s.runTool(p, ms, name, a)
}

func (s *Server) runTool(p *Principal, ms *mcpSession, name string, a toolArgs) (res *toolResult) {
	defer func() { countToolCall(name, ms != nil, res) }()
	if a.Path == pageFile && (name == "read" || name == "edit") {
		a.Path = "" // the page itself, as upload calls it
	}
	var with []func(*Tx, *Artifact) error
	if a.change != nil {
		with = append(with, s.putFiles(a.change))
	}
	needBase := func() (int, *toolResult) {
		if a.BaseVersion == nil {
			return 0, toolError("invalid_argument", "base_version is required: pass the head version you last saw (read gives it)", nil)
		}
		return *a.BaseVersion, nil
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	// content picks the html or markdown argument; exactly one must be given.
	content := func() (string, string, *toolResult) {
		switch {
		case a.HTML != "" && a.Markdown != "":
			return "", "", toolError("invalid_argument", "pass html or markdown, not both", nil)
		case a.Markdown != "":
			return kindMarkdown, a.Markdown, nil
		case a.HTML != "":
			return kindHTML, a.HTML, nil
		}
		return "", "", toolError("invalid_argument", "pass the content as html (a page) or markdown (a document)", nil)
	}
	switch name {
	case "guide":
		return &toolResult{Content: []map[string]any{{"type": "text", "text": guideText(a.Topic, s.cfg)}}}
	case "create":
		kind, text, e := content()
		if e != nil {
			return e
		}
		if a.Live {
			if kind != kindMarkdown {
				return toolError("invalid_argument", "a live document starts from markdown", nil)
			}
			kind = kindLive
			text = unescapeB(text) // as update and rewrite, for markdown copied from a read
		}
		for n, md := range a.Flows {
			a.Flows[n] = unescapeB(md)
		}
		art, warnings, err := s.opCreatePage(p, kind, deref(a.Title), deref(a.Description), text, a.Flows, a.Capabilities, with...)
		if err != nil {
			return errResult(err)
		}
		out := s.artifactSummary(art)
		out["note"] = fmt.Sprintf("Give the user the url. To change it later, call edit or rewrite with base_version %d.", art.Head)
		if kind == kindLive {
			out["note"] = "Give the user the url. To change it, read it (for block ids) and call update; see guide topic live."
		}
		if names := flowsIn(text); kind == kindHTML && len(names) > 0 {
			out["flows"] = names
			out["note"] = fmt.Sprintf("Give the user the url. To change the page later, call edit or rewrite with base_version %d. To change the words of its live texts, read them (id, flow) and call update (id, flow, ops); see guide topic flows.", art.Head)
		}
		if len(warnings) > 0 {
			out["warnings"] = warnings
		}
		s.listFiles(art, art.Head, out)
		var extra []string
		if ms != nil && ms.guideShown.CompareAndSwap(false, true) {
			extra = append(extra, guideShort(s.cfg))
		}
		return textResult(out, extra...)
	case "read":
		art, acc, err := s.loadForAgent(p, a.ID, lvView)
		if err != nil {
			return errResult(err)
		}
		_, refN := parseRef(a.ID)
		n := a.Version
		if n == 0 {
			n = refN
		}
		shown, follow, ok := s.resolveView(art, acc, n)
		if !ok {
			return toolError("not_permitted", fmt.Sprintf("version %d is not visible to you", n), nil)
		}
		if a.Flow != "" {
			if err := s.flowFor(art, acc, shown, a.Flow); err != nil {
				return errResult(err)
			}
		}
		if (art.Kind == kindLive || a.Flow != "") && follow {
			if a.AtRev != nil && acc.Level < lvEdit {
				return toolError("not_permitted", "at_rev shows the document's history, which needs edit access", nil)
			}
			// Read before the text is: then it has every character they are on.
			// Not with at_rev: they are about the text as it is now.
			var cs []Comment
			if mayComment(acc) && a.AtRev == nil {
				if cs, err = s.st.comments(art.ID); err != nil {
					return errResult(err)
				}
			}
			sum, doc, err := s.liveRead(flowKey(art.ID, a.Flow), a.liveReadArgs, cs...)
			if err == nil && a.Flow != "" {
				err = s.flowNow(art.ID, acc, a.Flow)
			}
			if err != nil {
				return errResult(err)
			}
			out := s.artifactSummary(art)
			for k, v := range sum {
				out[k] = v
			}
			out["access"] = levelName(acc.Level)
			out["note"] = "A live document, as it is now. Change it with update (find words, or name blocks by id; whole-block changes pass if_hash = the block's h). Versions are saved copies; rewrite takes base_version = rev."
			if a.Flow != "" {
				out["flow"] = a.Flow
				out["note"] = "A live text of the page, as it is now. Change it with update (id, flow, ops: find words, or name blocks by id; whole-block changes pass if_hash = the block's h), or replace it with rewrite (id, flow, markdown, base_version = rev). The page around it: read without flow."
			}
			return textResult(out, doc)
		}
		out := s.artifactSummary(art)
		out["head"] = art.Head
		out["version"] = shown
		out["access"] = levelName(acc.Level)
		if a.Flow != "" {
			texts, err := flowTexts(s.st.db, art.ID, shown)
			if err != nil {
				return errResult(err)
			}
			out["flow"] = a.Flow
			out["note"] = fmt.Sprintf("These are the words of this live text at version %d of the page. To change it, read it without a version: update works on it as it is now.", shown)
			return textResult(out, escapeB(texts[a.Flow]))
		}
		if a.Path != "" {
			text, size, err := s.fileText(art, shown, a.Path, maxFileText)
			if err != nil {
				return errResult(err)
			}
			out["path"], out["size"] = a.Path, size
			if len(text) < size {
				out["note"] = fmt.Sprintf("Only the first %d bytes are shown.", len(text))
			}
			return textResult(out, text)
		}
		html, err := s.st.versionHTML(art.ID, shown)
		if err != nil {
			return errResult(err)
		}
		if err := s.listFiles(art, shown, out); err != nil {
			return errResult(err)
		}
		fs, err := s.pageFlows(art, acc, shown, follow)
		if err != nil {
			return errResult(err)
		}
		if len(fs) > 0 {
			out["flows"] = fs
			out["flows_note"] = "Live texts people edit in the page: their words are not in this HTML. read (id, flow) shows one, update (id, flow, ops) changes it; edit and rewrite change the HTML around them. unplaced: the page has no <live-text> for it, so it shows nowhere. See guide topic flows."
		}
		if art.Kind == kindLive {
			html = escapeB(html) // as read shows it now (escapeB)
			out["note"] = fmt.Sprintf("This is version %d, a saved copy of a live document. To change the document, read it without a version: update works on it as it is now, and rewrite takes base_version = the rev that read gives.", shown)
		} else if shown != art.Head {
			out["note"] = fmt.Sprintf("This is version %d; the head is %d. Edits must use base_version %d.", shown, art.Head, art.Head)
		}
		if art.Kind != kindLive && mayComment(acc) { // (a saved version of a live document has none)
			var ts []agentThread
			if art.Kind == kindHTML {
				ts, err = s.pageThreads(art, acc, shown)
			} else {
				ts, err = s.docThreads(art, shown, html)
			}
			if err != nil {
				return errResult(err)
			}
			if len(ts) > 0 {
				out["comments"] = ts
			}
		}
		return textResult(out, html)
	case "edit":
		base, e := needBase()
		if e != nil {
			return e
		}
		var art *Artifact
		var err error
		switch {
		case a.change != nil:
			art, err = s.opFiles(p, a.ID, base, a.change, a.Title, a.Description)
		case a.Path != "":
			art, err = s.opEditFile(p, a.ID, base, a.Path, a.Edits, a.Title)
		default:
			art, err = s.opEdit(p, a.ID, base, a.Edits, a.Title)
		}
		if err != nil {
			return errResult(err)
		}
		out := map[string]any{"id": art.ID, "url": s.artifactURL(art.ID), "version": art.Head}
		if a.change != nil {
			s.listFiles(art, art.Head, out)
		} else {
			out["applied"] = len(a.Edits)
		}
		if same, err := onlyWords(s.st.db, art.ID, base, art.Head-1); err == nil && !same { // applied to a later page, with threads people added since (opEdit)
			out["note"] = fmt.Sprintf("People commented on elements of the page after version %d: it applied to version %d, which has their data-vitrine-comment ids. Read the page before an edit that touches those elements.", base, art.Head-1)
		}
		s.warnDropped(art, out)
		s.warnUnplaced(art, out)
		return textResult(out)
	case "update":
		art, acc, err := s.loadForAgent(p, a.ID, lvEdit)
		if err != nil {
			return errResult(err)
		}
		switch {
		case a.Flow != "" || art.Kind == kindHTML:
			if a.Flow == "" {
				fs, err := flowNames(s.st.db, art.ID)
				if err != nil {
					return errResult(err)
				}
				if len(fs) == 0 {
					return toolError("invalid_argument", art.ID+" is a page without live texts: change it with edit or rewrite", nil)
				}
				return toolError("invalid_argument", art.ID+" is a page: pass flow, the live text to change ("+strings.Join(fs, ", ")+"). Its HTML changes with edit or rewrite.", nil)
			}
			if err := s.flowFor(art, acc, art.Head, a.Flow); err != nil {
				return errResult(err)
			}
		case art.Kind != kindLive:
			return toolError("invalid_argument", art.ID+" is not a live document: change it with edit or rewrite", nil)
		}
		out, err := s.liveUpdate(p, flowKey(art.ID, a.Flow), a.Ops)
		if err != nil {
			return errResult(err)
		}
		return textResult(out)
	case "rewrite":
		base, e := needBase()
		if e != nil {
			return e
		}
		if a.Flow != "" {
			art, acc, err := s.loadForAgent(p, a.ID, lvEdit)
			if err != nil {
				return errResult(err)
			}
			if a.HTML != "" || a.Markdown == "" || a.Title != nil || a.Description != nil {
				return toolError("invalid_argument", "with flow, rewrite takes that text's new words as markdown and nothing else: change the page in a call of its own", nil)
			}
			if err := s.flowFor(art, acc, art.Head, a.Flow); err != nil {
				return errResult(err)
			}
			rev, err := s.opRewriteFlow(p, art, a.Flow, base, a.Markdown)
			if err != nil {
				return errResult(err)
			}
			return textResult(map[string]any{"id": art.ID, "url": s.artifactURL(art.ID), "flow": a.Flow, "rev": rev})
		}
		kind, text, ce := content()
		if ce != nil {
			return ce
		}
		art, rev, err := s.opRewrite(p, a.ID, base, kind, text, a.Title, a.Description, with...)
		if err != nil {
			return errResult(err)
		}
		out := map[string]any{"id": art.ID, "url": s.artifactURL(art.ID), "version": art.Head}
		if art.Kind == kindLive {
			out["rev"] = rev
		}
		if a.change != nil {
			s.listFiles(art, art.Head, out)
		}
		s.warnDropped(art, out)
		s.warnUnplaced(art, out)
		return textResult(out)
	case "upload":
		return s.toolUpload(p, a)
	case "list", "search":
		lim := a.Limit
		if lim == 0 {
			lim = 30
		}
		q := ""
		if name == "search" {
			if q = strings.TrimSpace(a.Query); q == "" {
				return toolError("invalid_argument", "query is required", nil)
			}
		}
		items, err := s.st.listFor(p.User, q, lim, a.Before, ListFilter{})
		if err != nil {
			return errResult(err)
		}
		out := []map[string]any{}
		for _, it := range items {
			m := map[string]any{"id": it.ID, "url": s.artifactURL(it.ID), "kind": it.Kind, "title": it.Title, "version": it.Head,
				"updated_at": it.UpdatedAt, "owner": it.OwnerEmail}
			if it.Description != "" {
				m["description"] = it.Description
			}
			if it.Snippet != "" {
				m["snippet"] = it.Snippet
			}
			out = append(out, m)
		}
		return textResult(map[string]any{"items": out})
	case "history":
		art, _, err := s.loadForAgent(p, a.ID, lvEdit)
		if err != nil {
			return errResult(err)
		}
		vs, _ := s.st.versions(art.ID)
		return textResult(map[string]any{"id": art.ID, "head": art.Head, "versions": vs})
	case "restore":
		base, e := needBase()
		if e != nil {
			return e
		}
		art, _, err := s.loadForAgent(p, a.ID, lvEdit)
		if err != nil {
			return errResult(err)
		}
		na, err := s.opRestore(art.ID, a.Version, base, p.Label)
		if err != nil {
			return errResult(err)
		}
		out := map[string]any{"id": na.ID, "version": na.Head, "restored_from": a.Version}
		s.warnDropped(na, out)
		s.warnUnplaced(na, out)
		return textResult(out)
	case "share":
		art, _, err := s.loadForAgent(p, a.ID, lvOwner)
		if err != nil {
			return errResult(err)
		}
		gs, err := s.opShare(art, a.Who, a.Level, a.Version)
		if err != nil {
			return errResult(err)
		}
		return textResult(map[string]any{"id": art.ID, "url": s.artifactURL(art.ID), "grants": gs})
	case "declare":
		art, warnings, err := s.opDeclare(p, a.ID, a.Capabilities)
		if err != nil {
			return errResult(err)
		}
		out := map[string]any{"id": art.ID, "capabilities": art.Capabilities}
		if len(warnings) > 0 {
			out["warnings"] = warnings
		}
		return textResult(out)
	case "db_get", "db_query", "db_write":
		art, acc, err := s.loadForAgent(p, a.ID, lvView)
		if err != nil {
			return errResult(err)
		}
		v := Viewer{UID: p.User.ID, Level: acc.Level}
		c := art.Caps()
		switch name {
		case "db_get":
			path := strings.Trim(a.Path, "/")
			if len(splitPath(path))%2 == 1 {
				docs, derr := s.st.docQuery(art.ID, c, v, Query{Coll: path})
				if derr != nil {
					return errResult(derr)
				}
				return textResult(map[string]any{"collection": path, "docs": docsOut(docs)})
			}
			d, derr := s.st.docGet(art.ID, c, v, path)
			if derr != nil {
				return errResult(derr)
			}
			return textResult(d)
		case "db_query":
			docs, derr := s.st.docQuery(art.ID, c, v, Query{Coll: strings.Trim(a.Collection, "/"), Where: a.Where, OrderBy: a.OrderBy, Dir: a.Dir, Limit: a.Limit})
			if derr != nil {
				return errResult(derr)
			}
			return textResult(map[string]any{"docs": docsOut(docs)})
		default:
			if acc.Level < lvEdit {
				return toolError("not_permitted", "db_write needs edit access", nil)
			}
			op := a.Op
			if op == "" {
				op = "set"
			}
			path := strings.Trim(a.Path, "/")
			res, derr := s.st.docWrite(art.ID, c, v, WriteOp{Op: op, Path: path, Data: a.Data}, s.cfg.MaxDocBytes, s.cfg.MaxDocs)
			if derr != nil {
				return errResult(derr)
			}
			s.hub.docChanged(art.ID, path)
			return textResult(map[string]any{"path": path, "op": op, "version": res.Version})
		}
	case "delete":
		art, _, err := s.loadForAgent(p, a.ID, lvOwner)
		if err != nil {
			return errResult(err)
		}
		if a.Confirm != art.ID {
			return toolError("confirm_required", `ask the user to confirm, then pass confirm = "`+art.ID+`"`, nil)
		}
		if err := s.st.deleteArtifact(art.ID); err != nil {
			return errResult(err)
		}
		s.hub.artifactDeleted(art.ID)
		return textResult(map[string]any{"deleted": art.ID})
	}
	return toolError("unknown_tool", "no tool "+name, nil)
}

func docsOut(docs []*Doc) []map[string]any {
	out := []map[string]any{}
	for _, d := range docs {
		out = append(out, map[string]any{"path": d.Path, "id": d.ID, "data": d.Data, "version": d.Version})
	}
	return out
}

// ---- the same tools over plain HTTP ----

func (s *Server) apiToolList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.bearer(r); !ok {
		s.unauthorized(w)
		return
	}
	writeJSON(w, 200, map[string]any{"tools": toolDefs()})
}

func (s *Server) apiTool(w http.ResponseWriter, r *http.Request) {
	p, ok := s.bearer(r)
	if !ok {
		s.unauthorized(w)
		return
	}
	var args json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxVersionBytes)*2)).Decode(&args); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad json"})
		return
	}
	if !s.allow("mcp:"+p.User.ID, 10, 60) {
		writeJSON(w, 429, map[string]string{"error": "rate_limited"})
		return
	}
	tool := r.PathValue("tool")
	writeToolResult(w, tool, s.callTool(p, nil, tool, args))
}

// writeToolResult answers a plain HTTP call with a tool's result as JSON.
func writeToolResult(w http.ResponseWriter, tool string, res *toolResult) {
	code := 200
	if res.IsError {
		code = 400
	}
	out := map[string]any{}
	if len(res.Content) > 0 {
		if t, ok := res.Content[0]["text"].(string); ok {
			var v any
			if json.Unmarshal([]byte(t), &v) == nil {
				out["result"] = v
			} else {
				out["text"] = t
			}
		}
		if len(res.Content) > 1 && tool == "read" {
			key := "html"
			if r, ok := out["result"].(map[string]any); ok && (isDoc(fmt.Sprint(r["kind"])) || r["flow"] != nil) {
				key = "markdown"
				if _, live := r["rev"]; live {
					key = "document"
				}
			} else if ok && r["path"] != nil {
				key = "text"
			}
			out[key] = res.Content[1]["text"]
		}
	}
	writeJSON(w, code, out)
}
