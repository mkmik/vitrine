package main

import (
	_ "embed"
	"fmt"
	"strings"
)

func guideShort(cfg *Config) string {
	return `Quick rules for vitrine artifacts (call guide for details):
- Writing people read (explainers, design docs, specs, plans, reports): a live document, markdown with live: true, with ` + "```embed" + ` blocks for interactive parts (guide topic live). Markdown without live only hosts markdown made elsewhere. Everything below is for html pages.
- One self-contained HTML file. Inline your CSS/JS; libraries only from: ` + strings.Join(cfg.CDNs, " ") + `. Images, data, wasm and big scripts can be files next to the page, loaded by relative path (upload with files; guide topic page). No other network (no fetch to APIs), no cookies, no localStorage for anything shared.
- Mobile first: viewport meta, fluid layout, no sideways scroll, 44px tap targets, no hover-only controls, 16px inputs.
- Iterate with edit (exact find-and-replace) or rewrite, passing base_version = the head you last saw. Open views reload by themselves.
- Optional runtime, same API as Claude artifacts: const db = await claude.use("db") (also "room", "sample", "user"); each resolves null when unavailable, so render without it first. Declare what you use with create's capabilities or declare.
- data-vitrine-comment="…" on an element holds people's comment threads (read lists them under comments): keep it on its element when you change or move it.
- Text people should edit in the page goes in <live-text flow="name"></live-text>, its words passed as create's flows (guide topic flows), not in the HTML.
- When a script draws items people may comment on, set data-vitrine-key on each item's pieces, from its data (e.g. its name), and keep the keys when you redraw.`
}

//go:embed guide_flows.md
var guideFlows string

var guideTopics = []string{"overview", "markdown", "live", "page", "flows", "db", "room", "sample", "user", "microphone", "patterns"}

func guideText(topic string, cfg *Config) string {
	sections := map[string]string{
		"overview":   guideOverview,
		"page":       fmt.Sprintf(guidePage, strings.Join(cfg.CDNs, "\n  "), cfg.MaxFilesBytes>>20, cfg.MaxFilesHistBytes>>20),
		"db":         guideDB,
		"room":       guideRoom,
		"sample":     guideSample,
		"microphone": guideMicrophone,
		"user":       guideUser,
		"patterns":   guidePatterns,
		"markdown":   guideMarkdown,
		"live":       guideLive,
		"flows":      guideFlows,
	}
	if topic == "" {
		topic = "overview"
	}
	if topic == "all" {
		var b strings.Builder
		for _, k := range guideTopics {
			b.WriteString(sections[k])
			b.WriteString("\n\n")
		}
		return b.String()
	}
	if t, ok := sections[topic]; ok {
		return t
	}
	return "unknown topic; use " + strings.Join(guideTopics, ", ") + " or all"
}

const guideOverview = `# vitrine artifacts — overview

An artifact has a stable id and link (https://<host>/a/<id>), a linear version history, and one of three kinds, fixed at creation:
- live: a live document, the default for writing people read (explainers, design docs, specs, PRDs, plans, reports, notes). People edit it together in the browser and comment on its words; agents change it with update, not edit. Interactive parts go in it as embeds: an ` + "```embed" + ` code block is HTML that runs as a widget where the text needs it. Prefer it to an html page whenever words carry the content: its text and comments stay put across edits. See topic live.
- html: ONE self-contained HTML page, when the whole thing is an app, tool, game, dashboard or slide deck, or uses the runtime (db, room, sample, user). See topic page. When the layout matters and people should edit the words (a magazine page, a poster, slides, a page with a text beside its chart), put <live-text> boxes in it: text people edit together and comment on, that runs from box to box, in any layout you make. See topic flows.
- markdown: hosts markdown written elsewhere as it is (a README, an exported report), rendered by vitrine's viewer, with no editing in the browser and no embeds. See topic markdown.

Tools:
- create(title, html | markdown, live?, flows?, description?, capabilities?) -> id, url, kind, version 1. Give the user the url.
- read(id or url, version?, flow?, path?) -> kind, current content (HTML or markdown text) + head version, and under comments the open threads people wrote on it; for a page with files, their list, or with path a text one. Always read before editing an artifact you did not just write.
- update(id, ops, flow?) -> changes a live document, or a live text of a page (flow), while people type (topics live, flows).
- edit(id, base_version, edits[{old_text,new_text}], path?) -> each old_text must match exactly once; all-or-nothing. path: in that text file of a page. Not for live documents.
- rewrite(id, base_version, html | markdown) -> whole new content, same kind as before. For a live document base_version is the rev of your read.
- upload(kind, title?, description?, capabilities? | id, base_version, title?, description?) -> a curl command that sends a file on disk as a new artifact, or as the new content of one. Use it instead of create or rewrite when the content is already a file, or is large, and you have a shell. The command works once, within 10 minutes. With files (and remove) it sends an html page together with the files next to it (topic page).
- If base_version is not the head (the rev, for a live document), the write is refused with the current one: read again, re-apply, retry.
- list / search / history / restore / share / declare / db_get / db_query / db_write / delete.

Viewing: people open the link in a shell that runs the page in a sandboxed iframe and reloads it when a new version lands (or shows a "new version" badge if they turned auto-refresh off). /a/<id>/raw is the bare page (no runtime: every claude.use() resolves null there). /a/<id>/source is the stored text (add ?download=1 to save it), without the page's files.

Sharing levels: view (sees the head or a pinned version), interact (also writes shared storage; on a document, comments), edit (changes the HTML, sees history), owner. Grants go to a person (email), all signed-in users (listed for them, or only for those with the link), or the public (view/interact only; a server can turn public sharing off). New artifacts are private.

Runtime: pages may call await claude.use("db" | "room" | "sample" | "user"), the same API shapes as Claude artifacts. Each resolves null when this view cannot run it (signed-out viewer, raw view, not declared). Declare capabilities with create(capabilities=...) or declare(). A page can also hear the viewer (topic microphone). Topics: page, db, room, sample, user, microphone, patterns.`

const guidePage = `# Page rules

- One HTML file, with everything inline or in files next to it (below). Scripts, styles and fonts load ONLY from there, from:
  %s
  and from data: and blob: URLs. fetch/XHR/WebSocket to anything else is blocked. Images: the page's files, data:/blob: or the CDNs above.
- Files next to the page: scripts, styles, images, fonts, media, wasm, data; at most 256, together %d MB, and %d MB with those of all older versions, where a file counts again each time it changes: keep what changes often apart from what is big. Use them for what is binary, big (a dataset over ~100 KB) or already on disk; keep the rest inline. Send them with upload(kind "html", title, files ["index.html", "js/app.js", "data/rows.csv"]) and run the command it gives: index.html is the page, the others are what it loads.
  The page names them by relative path, without a leading slash: <script src="js/app.js">, <script type="module"> with imports of ./x.js, <img src="img/a.png">, url(...) in a stylesheet, fetch("data/rows.csv"), WebAssembly.instantiateStreaming(fetch("lib.wasm")). A link to one saves it. A worker can't start from a file directly: fetch its text and make a blob: URL of it. Another .html file does not open as a page.
  Files belong to the page's versions (restore and duplicate bring them along). A new version keeps those it doesn't name: upload(id, base_version, files ["js/app.js"]) replaces or adds that one and leaves the rest and the HTML; remove ["old.png"] takes away. edit and read with path work on a text one.
- The page runs in a sandboxed iframe with an opaque origin: no cookies, no access to the parent; localStorage/sessionStorage may throw or be empty, so wrap them in try/catch and never use them for shared state.
- Allowed: scripts, forms (handle submit in script with preventDefault(); nothing is sent to a server), downloads of blob: and data: URLs the page made (<a download>; Chrome and Edge only: Firefox and Safari block them in the sandbox, so offer the text to copy too), workers from blob: URLs. ES modules from esm.sh or jsdelivr work with <script type="module">.
- Not available: alert/confirm/prompt (they return at once: build dialogs into the page), iframes/object/embed (removed when inserted), WebRTC, declarative shadow DOM (shadowrootmode, shadowrootclonable, shadowrootserializable and shadowrootdelegatesfocus become shadowroot_mode... wherever they appear in the page, so <template shadowrootmode> stays a plain template: call attachShadow instead; to show the word as text, write &#115;hadowrootmode), streaming HTML methods (streamAppendHTMLUnsafe...), <link rel=preconnect|dns-prefetch|prefetch>.
- Links: a plain <a href="https://..."> opens in a new tab when clicked; window.open(url) does the same from a click handler and returns null. The page itself cannot navigate to another site.
- Links to a place in the page: location.hash is kept in the viewer's address bar and Copy link, both ways. A page with several views or steps (deck slides, tabs) puts the current one there (#20-2) and shows the one in location.hash on load and on hashchange, so a link opens it there. No keys or private values in it.
- Comments: people with interact access comment on elements of the page. A thread's id goes into the page as an attribute of its element, data-vitrine-comment="c_… c_…", and read lists the open threads under comments, with their words. When your script draws things people may comment on (boxes, rows, points), set data-vitrine-key on what it draws for each, from the item's data (its name, not its index), the same on all of one item's pieces, and keep the keys when you redraw or restyle: a thread on an item has its key, and follows it wherever the script draws it. A thread with inside is on an element your script makes within the one with the id: inside is a CSS selector from that one, element is what it showed, and it is lost if you draw things in another order. Keep the attribute on its element when you change the element, and move it along when you move or rebuild the content (onto the element that now shows it). Drop it and its threads show as "no longer in the page" (edit and rewrite then warn you). Each new thread is a new version that only adds such an id: edit still takes the base_version you had, and applies to the latest page; rewrite needs the latest. An id that read does not list is a deleted or resolved thread: leave it or drop it. Never write data-vitrine-at: the viewer adds it to every element.
- window.claude exists before your scripts run and carries only use(name). Render the full single-viewer page first, then light features up when use() resolves (null after ~10 s without a viewer, at once in raw view).
- Mobile first: it is often opened on a phone, about 360-430px wide. The frame is as wide as the screen; still start <head> with <meta name="viewport" content="width=device-width, initial-scale=1"> so a saved copy works too.
  Fluid layout (flex/grid, max-width, %%, min()); no fixed widths over 320px; images and svg max-width:100%%; wide tables, code and charts in a box with overflow-x:auto, never a page that scrolls sideways.
  Tap targets at least 44px; nothing only on hover (use click, show the control); inputs at font-size 16px or more (smaller makes iOS zoom in); full-height layouts use 100dvh, not 100vh.
- Readable in light and dark (prefers-color-scheme).
- Text for people to edit in the page: <live-text flow="name"></live-text>, topic flows. Don't build an editor of your own on db.
- A new version reloads the iframe: state that must survive lives in db, not in JS variables.`

const guideDB = `# db — shared document store (declare {"db":{}}, usually with {"user":{}})

const db = await claude.use("db")   // null: signed out, not declared, or raw view
One store per ARTIFACT (not per version): reloads, new versions and pinned old versions all read the same data, so keep stored formats backward compatible (add fields, never repurpose them; store a schema version if needed).

Paths: slash-separated; EVEN segment count = document ("tasks/t1"), ODD = collection ("tasks"). Segments: letters digits _ - . ~ : @ +, max 16 segments.
  db.doc("tasks/t1"), db.collection("tasks"), ref.collection("sub"), coll.doc(id?) (no id = random id), coll.add(data)
Documents are JSON objects, at most 256 KiB, 32 levels deep; 25,000 documents per artifact.

DocumentReference: get() -> {id, exists, data(), metadata, version}; set(data, {ifVersion}?) full replace (ifVersion = compare-and-set: rejects failed_precondition if the doc moved on); update(data) deep-merge, doc must exist; delete(); acquire({holder, ttlMs?, data?}) -> {acquired, version?, expiresAt, holder?} cooperative lease (one tab claims a job); onSnapshot(next, error?) -> unsubscribe.
Query (on a collection): where(field, op, value) with == != < <= > >= in not-in array-contains (top-level fields, up to 10), orderBy(field, "asc"|"desc") (one), limit(n<=1000); get(); onSnapshot(next, error?). QuerySnapshot: {docs, size, empty, docChanges(), metadata}. docChanges() entries: {type: added|modified|removed, doc, oldIndex, newIndex}.
Snapshots: your own writes show at once with metadata.hasPendingWrites = true until confirmed; other viewers' and other tabs' writes arrive live. A returning viewer may first get the copy saved on an earlier visit (metadata.fromCache: true); a confirmed snapshot (fromCache: false) follows by itself. Delivery rides a WebSocket and falls back to refreshing about every 30 s; while the store cannot be reached a listener may hear nothing, not even an error, and keeps retrying, and writes reject unavailable (retry once after a short random delay). Snapshots and data() are frozen; clone before editing.
Concurrency: each write replaces or merges into one document, last writer wins; there are no transactions and no atomic increment. So never read-modify-write a document many people change (a counter, a shared list): concurrent writers lose updates. Either give each writer its own document and merge on read (a CRDT: counts/<tabId> summed, ops/<tabId>-<n> replayed; key by a tab id from crypto.randomUUID(), not the user id, which one person's tabs share), or for one small shared document set(next, {ifVersion}) and on failed_precondition re-read and retry. See topic patterns.
ONE write at a time per document; write on user action, never from render or a snapshot callback. Subscribe ONCE per document/query (not in render). Time-limit loading with a ~10 s timer.
Errors {code, message}: invalid_argument, resource_exhausted, quota_exceeded, unavailable, revoked, not_granted, failed_precondition (ifVersion). Reads never say "permission denied": an invisible document reads as exists:false.

Access rules (declare {"db":{"rules":[...]}}): levels view < interact < admin (= edit) < owner, plus self (nobody). Default root: read "view", write "interact". A rule {path, read?, write?} applies to its path and below; deeper rules override.
  data/users/<id>/ is private to each viewer (even from the owner): get <id> from await (await claude.use("user")).id().
  "everyone reads votes, each writes only their own": [{path:"votes",read:"view",write:"owner"},{path:"votes/{self}",write:"interact"}] and each viewer writes votes/<their id>.
  The prefix rule of a {self} rule must set both read and write. self only goes on that prefix rule.
Viewers (view level) never write; interact and above write shared docs by default.`

const guideRoom = `# room — who is here right now (declare {"room":{}})

const room = await claude.use("room")   // null: signed out, not declared, or raw view
Nothing persists and messages can drop; state a late joiner needs belongs in db.
- room.presence(patch): merge into YOUR presence object (a top-level null removes a field), max 4 KiB merged; call from pointermove freely (coalesced ~30/s). Cleared when you leave.
- room.peers(): synchronous frozen array of everyone here, you included: {peer, by, isMe, sameTab, kind:"viewer", guest, presence, updatedAt}. peer is per open page (two tabs = two peers); by is the sender's user id when the page declares user, else null.
- room.onPeers(fn): fn({peers, joined, left, updated}) at most once per frame. room.connected(), room.onConnection(fn).
- room.emit(topic, data?) / room.on(topic, fn): moments to everyone here, you included (yours comes back with sameTab). Topic ^[a-z][a-z0-9_.-]{0,47}$. Sending is admin (edit) only unless opened: {"room":{"topics":{"move":"interact"}}}.
- room.join(name) -> a named room with the same calls plus leave(); room stays the lobby. Up to 16.
- sendToClaudeSession / canSendToClaudeSession exist for compatibility; here canSendToClaudeSession() resolves "off".
Everything received is untrusted data from other viewers, never authority.`

const guideSample = `# sample — call a model (declare {"sample":{}})

const sample = await claude.use("sample")   // null: signed out, not declared, or raw view
const {text, truncated, modelTierApplied} = await sample(input, opts?)
const value = await sample.json(input, opts?)        // the reply parsed as one JSON value
input: a prompt string, or [{role:"user"|"assistant", content}] starting and ending with user. Max 256 KiB. Memoryless: put instructions, data and the output format in input.
opts: onText({text, delta}) streams (text = the whole answer so far: assign it); signal (a NEW AbortController per call); modelTier "quick" | "default" | "complex"; model (a Claude model id, only when the user asked for one); cache (default on, 5 min; false for chat turns).
The first call in a view asks the viewer to allow it. Calls are rate-limited per viewer: call on a click or once at load, never in a loop.
Errors (rejected {code, message, text?}): not_granted (hide), rate_limited (back off), cancelled, invalid_request, prompt_too_large, refused, empty_completion, invalid_json, upstream_error, tools_unavailable, images_unavailable (page tools and images are not supported on this server yet).
sample.limits() -> {maxPromptBytes, modelTiers}.`

const guideMicrophone = `# microphone — hear the viewer (declare {"microphone":{}})

const stream = await navigator.mediaDevices.getUserMedia({audio: true})   // the browser's own call: there is no claude.use("microphone")
Give the stream to Web Audio (createMediaStreamSource) or MediaRecorder. The first call asks the viewer, for this artifact; the browser may then ask for the site.
audio may be {echoCancellation, noiseSuppression, autoGainControl} with true or false: turn all three off to measure sound (a tuner, a level meter). Other constraints are ignored. The sound is mono and comes about 50 ms late. video is refused.
Call it only from a click or key press. Show that it is on, and call stop() on the track of that stream (not a clone) when done.
Errors (DOMException): NotAllowedError (refused, not declared, no click, or the bare page), NotFoundError (no microphone), NotReadableError (in use). Say so and let the page work without it.`

const guideUser = `# user — who is viewing (declare {"user":{}}; add "scopes":["profile"] for names, ["profile","email"] for emails)

const user = await claude.use("user")   // null in raw view
isOwner(), canEdit() (edit level), can("data.write") — no declaration needed.
id() -> the viewer's opaque id (needs user declared), the key of data/users/<id>/ in db and of room's "by". null when signed out.
me() -> {id, name, avatarUrl, color, email, isOwner, canEdit}; never null; avatarUrl/color always renderable.
profiles(ids) -> {id: {id, name, avatarUrl, color, email, isMe, guest}}; call it in render, it is cached. name is "" when unknown: render p.name || "Someone".
search(q) -> people who can open this artifact, matching q (at most 8).
Store only ids in db, never names.`

const guidePatterns = `# Patterns

Live shared list (poll, sign-up sheet):
  const [db, user] = await Promise.all([claude.use("db"), claude.use("user")]);
  if (!db) { renderReadOnly(); return; }
  const me = await user.id();
  db.collection("votes").onSnapshot(s => render(s.docs.map(d => d.data())));
  button.onclick = () => db.doc("votes/" + me).set({choice, at: Date.now()});
  declare: {"db":{"rules":[{"path":"votes","read":"view","write":"owner"},{"path":"votes/{self}","write":"interact"}]},"user":{}}

One writer per document: in multi-tab or multi-user editing, have each tab write only documents keyed by its own id (a tab id from crypto.randomUUID(), or the user id), e.g. ops/<tabId>-<seq> for a CRDT or cursors/<tabId>, so writes never collide. Merge on read.

CRDT text editor: load Yjs from esm.sh; store each tab's updates as documents ops/<tabId>-<n> (base64 of Y.encodeStateAsUpdate deltas), subscribe to the ops collection and apply every update (Yjs ignores duplicates); use room presence for cursors. Now and then one tab, holding an acquire() lease on "meta/compact", writes a snapshot doc and deletes old ops.

Live cursors: room.presence({x, y}) on pointermove; room.onPeers(({peers}) => draw(peers.filter(p => !p.sameTab))).

Claim a slot (first come): acquire a lease on the slot doc, get() it, set your claim only if it has no owner, let the lease lapse.

Never: localStorage for shared state, polling loops, writing from snapshot callbacks, hardcoding seed data in the page (seed with db_write after create).`

const guideMarkdown = `# markdown documents

create(title?, markdown) without live makes a markdown document: vitrine stores the text as-is and renders it with a fixed viewer; people comment on it but don't edit it. It is for hosting markdown written elsewhere (a README, an exported report); for new writing make a live document instead (topic live), which people can edit and which runs embeds. Title defaults to the first "# " heading.

Supported (GitHub-flavored): headings (each gets an anchor id; 3+ h2/h3 get a contents sidebar on wide screens), **bold**, *italic*, ~~strike~~, links (open in a new tab), images (data: URLs or the CDN allowlist; other hosts are blocked), > quotes, lists, - [ ] task lists, tables, footnotes[^1], definition lists, fenced code with a language (highlighted), and fenced mermaid blocks (rendered as diagrams).
Raw HTML is allowed for formatting (<details>, <kbd>, <sub>, <br>, <mark>); anything else (script, style, link, meta, iframe, form, event handlers, inline style) is stripped: a document has no runtime and no capabilities. Need interactivity? Make a live document with embeds, or an html page.

Editing: edit's old_text/new_text work on the markdown text, so small changes are cheap; rewrite replaces the whole document. Readers' open views reload in place and keep their scroll position.
Comments: read lists the open threads under comments, in the order of the text: words (what the thread was written on, as the page shows it, without markdown syntax), line (where that begins in the markdown, from 1), and changed with now when those words read otherwise now. A thread whose words are gone is not listed. Threads follow their words from version to version, so change what a comment asks for with a small edit, and leave the rest as it is. Only people can reply to a thread or resolve it: tell the user which ones you dealt with.
Links between artifacts: use their full https URL.`

const guideLive = `# live documents

create(markdown, live: true) makes a document that people edit together in the browser, each seeing the others' cursors, and comment on, while you change it with update. Every change shows in every open view at once. vitrine also saves it as ordinary versions (history, restore, source) once edits settle.

It is the default for writing people read, and for explaining: write the text, and where a picture or a knob would explain better than words, put an embed there (below).

read gives it as blocks, one per line, as it is this moment:
<doc rev="12" blocks="3">
<b id="0.0" h="1a2b3c4d"># Plan</b>
<b id="sk2m9x4q1.7" h="9f8e7d6c">The first paragraph, with **bold**.</b>
</doc>
id names a block for good (it survives edits around it), except 0.0, which is always the first block: inserting before it or deleting it moves 0.0 to the new first block. h is a hash of the block's content; rev counts every change. In all a live document's markdown that tools give you (read, update's results and errors), </b> shows as <\/b> (and <\/b> as <\\/b>); update, rewrite and create (live) take one backslash off, so what you copy from there goes back as it was. Options: outline (long blocks cut short), block (one id), find (blocks containing words), since_rev (only blocks changed since then, plus <gone id/> for deleted ones), at_rev (the document as it was; needs edit access).
Comments: read also lists the open threads people wrote on its words, under comments, in the order of the text: words (what the thread was written on), block (the id of the block they are in; last_block if they end in another), and changed with now when those words read otherwise now. With block or find only those on the blocks it finds; a new comment doesn't change rev, and since_rev lists all open threads. A thread whose words are all deleted is not listed. Change what a comment asks for with replace on the words (find) rather than on whole blocks, so that threads keep their place. Only people can reply to a thread or resolve it: tell the user which ones you dealt with.

update(id, ops) runs steps in order, all or none. It needs no base_version: others may type anywhere else meanwhile.
- {"op":"replace","find":"old words","with":"new words"}: words inside one block, as people see them (no markdown syntax). find must occur once, or pass nth (1 = first). The new words keep the marks of the first word replaced.
- {"op":"delete","find":"words"}: remove words.
- {"op":"insert","markdown":"## New\n\nText.","after":"<block id>"}: add blocks; or "before":"<id>", or "at":"start"|"end" (default end).
- {"op":"replace","block":"<id>","markdown":"...","if_hash":"<h>"}: replace a whole block (blocks: [ids] for consecutive ones). {"op":"delete","block":"<id>","if_hash":"<h>"} removes it. Whole-block changes need if_hash (h from your read) or if_rev (the rev of your read; at most four different revs per call); if someone changed the block since, the step fails with guard_mismatch and shows it as it is now. force: true overwrites anyway.
- {"op":"set","block":"<id>","attrs":{"type":"h","level":2}}: a block's kind. type p|h|code|quote|hr|pending, level 1-6 (h), lang (code), list bullet|ordered|check, depth 0-8, checked (check lists), intent (pending); null removes one.
- {"op":"format","find":"words","mark":"strong","value":true}: mark words (or whole blocks with block/blocks): strong, em, code, strike, link (value: an http, https or mailto URL); value false removes it. value is required.

Writing something long: first insert a placeholder, <?pending what goes here?> in markdown (people see it as a note that you are writing), then replace that block when ready; placeholders need no guard.
Errors to handle: find_none and find_ambiguous (quote the words exactly, or more of them), block_gone and guard_mismatch (read again, then redo the step), missing_guard (add if_hash or if_rev), too_large (the document would pass its size, or a big document takes fewer ops per call: the message says how many). A live document holds up to about a million characters.
rewrite(id, base_version = rev, markdown) replaces everything; edit (find-and-replace on the markdown text) does not work on live documents.
Supported in a live document: headings, paragraphs, bold, italic, strike, inline code, links, quotes, bullet / numbered / task lists (nested), code blocks, mermaid diagrams, dividers, and embeds. Not supported, so converted: a table becomes one paragraph per row (cells joined by |; draw a table in an embed instead), an image a link to it, HTML outside an embed plain text.

## Embeds: interactive parts of a document

A code block whose language is embed is HTML that runs in the document as a widget, where the text needs it:

` + "```embed" + `
<label>Rate <input id=r type=range min=0 max=15 value=5></label> <b id=o></b>
<script>r.oninput = () => o.textContent = (1000 * (1 + r.value / 100) ** 20).toFixed(0); r.oninput();</script>
` + "```" + `

Use one to let the reader try the idea: a simulation, a chart with sliders, a step-through of an algorithm, a diagram to click, a small calculator, a table to sort. One idea per embed, beside the text that explains it; a static picture of a process is usually worth replacing with one the reader drives.
- People see the widget in the live document; its source shows while their cursor is in the block. A saved version (a fixed-version link, or a view grant pinned to one) shows its code instead. You insert one like any block (insert with the markdown) and change it by replacing the block.
- Put it at the top level, not inside a list item (there it shows as code). A fragment or a whole page. It runs with the page rules (inline scripts and styles, libraries from the CDN allowlist, no other network) in a sandbox of its own, and is as tall as its content, up to 4000px: size it by its content, not by the window (no 100vh). Make it fit any width (it is often read on a phone) and light and dark.
- No claude.use() inside and no state kept: it starts over when its source changes or the page loads. Shared data needs an html page. Keep its steps in variables, not location.hash or history (those would add to the reader's back button).
- Keep its work bounded: it shares the document's thread, so a loop that never ends freezes the reader's tab. Fix such a block with update; people can open the link with ?embeds=0 to see embeds as code.
- ` + "```mermaid" + ` blocks are drawn as diagrams the same way.`
