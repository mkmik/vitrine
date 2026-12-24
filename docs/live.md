# Live documents

A live document is a markdown document that several people edit at the same
time in the browser, while agents change it through MCP. Everyone sees the
others' changes and cursors as they happen. It is a third kind of artifact,
next to pages (`html`) and documents (`markdown`): `create` with
`live: true`.

This page explains how it works, what it promises, and where its limits are.
The code is in `live_model.go` and `web/live_model.js` (the document and its
operations, the same rules in both languages), `live.go` (the server's copy,
storage, the WebSocket messages, checkpoints), `live_md.go` (markdown in and
out), `live_ops.go` (an agent's `update` steps as operations),
`web/live_core.js` (the browser's copies, sync and editing) and `web/live.js`
(the editor's page: toolbar, embeds, cursors, comments).

An HTML page can hold live texts too, in boxes the agent places: they use all
of this but `web/live.js`. See `docs/flows.md`.

## The document

A live document is one long list of **items**. An item is either one
character, or a **block marker** that starts a block (a paragraph, a heading,
a list item, a code block…) and holds that block's attributes. The text of a
block is the characters between its marker and the next one. The first
marker, `0.0`, is always there.

Every item has an id, `<session>.<counter>`: the browser tab (or agent call)
that wrote it, and a number it counts up. An id never changes and is never
reused, so it keeps naming the same character however much text is added or
removed around it. Deleted items stay in the list, hidden (tombstones), so an
id never stops meaning a place.

Characters carry marks: `strong`, `em`, `strike`, `code`, `link` (an http,
https or mailto URL).

## Operations

Every change is one of four operations:

| op | what it does |
|---|---|
| `ins {id, after, items}` | puts new items right after the item `after`; they get ids `id`, `id+1`, … |
| `del {spans}` | hides items (spans of consecutive ids) |
| `fmt {spans, mark, val}` | sets or removes a mark on characters |
| `set {id, attrs}` | changes a block's attributes (`null` removes one) |

Operations name items by id, never by position. That is what lets an edit
made on an older copy still land in the right place: "after the `y` of
*Friday*" stays true when someone else typed a paragraph above.

An insert goes right after its `after` item, so when two inserts name the
same item, the one applied later ends up first. Every copy applies the
operations in the same order (the server's, below), so every copy ends up
with the same list.

Some combinations can't be drawn as they are, so readers see them adjusted
(`effAttrs`): a divider in a list shows as a paragraph, a task list item that
is a heading shows as a bullet, a list item can be at most one level deeper
than the one before it. The stored attributes don't change; only what
readers see does. Both languages apply the same rules, and a test runs the
JavaScript model against the Go one on the same random operations.

## Who decides the order

The server keeps the one copy that counts, and puts every operation in an
order: rev 1, 2, 3… A browser keeps two copies:

- **confirmed**: the server's document as of the last rev it has seen;
- **local**: confirmed, plus its own operations the server has not confirmed
  yet (pending). The editor shows this one.

When a person types, the editor works out the operations (by comparing its
new content with the local copy), applies them to local, and sends them.
When operations come back from the server, in rev order, the browser applies
them to confirmed, drops its own from pending as they arrive, and rebuilds
local as confirmed plus what is still pending. Because operations name ids,
a pending operation still means the same thing on top of a newer confirmed
copy, and nothing needs rewriting.

The server applies each operation as it gets it. It refuses only those that
can't apply at all (an insert after an item it never had, a bad attribute)
or would pass a cap, and tells only the sender, which drops it.

One edit can take several operations: replacing a word is an insert and a
delete. They are sent together with the same group (the sequence number of
the first), and the server applies them all or none: it tries them on a
copy and checks the caps on where the edit ends, not on the way (a
replacement adds the new text before it deletes the old). So a replacement
whose new text no longer fits (someone else used the room first) does not
end up as a bare delete, nor as half its new text. The editor keeps an
edit's operations in one message unless they alone pass 500 operations or
1 MB; for such a
big edit, once the server refuses a part it refuses the parts after it, and
the editor drops them all, but parts the server took before stay. An agent's `update`, a restore and a rewrite are
each one such edit.

Each operation carries its session and a sequence number. The server
remembers the highest number it applied per session, so an operation sent
twice (a reply lost to a dropped connection) applies once.

To catch bugs rather than hide them, a browser that has received changes
sends a hash of its confirmed copy (at most every 20 seconds); if the
server's differs, the browser loads the document again.

### Prior art

This is server reconciliation: a central server orders operations, and
clients rebase their unconfirmed ones on top. It is how
[Figma's multiplayer](https://www.figma.com/blog/how-figmas-multiplayer-technology-works/)
works, and it is ProseMirror's own
[collaborative editing](https://prosemirror.net/docs/guide/#collab) model
(a central authority, steps rebased on top). Matthew Weidner's
[Architectures for Central Server Collaboration](https://mattweidner.com/2024/06/04/server-architectures.html)
describes the approach and its trade-offs. Naming characters by id rather
than position comes from list CRDTs such as RGA; here it only has to make
rebasing trivial, because the server, not the ids, decides the final order.
Google Docs also has a server that orders every change, but transforms
positions (operational transformation) instead of naming characters.

A peer-to-peer CRDT (Yjs, Automerge) would let browsers merge without the
server. vitrine always has a server, and keeping the order there makes
permissions, rejecting bad operations, agents' edits and storage simple.

## Storage and versions

Every applied operation is stored (`live_ops`), with a snapshot of the whole
list every 500 revs (`live_snaps`), so the document at any rev can be
rebuilt. The server keeps the newest 2000 operations (at most 8 MiB of them)
in memory for browsers catching up after a short drop; one that missed more
gets the whole state.

The artifact's ordinary versions are checkpoints: once nobody has typed for
20 seconds (or changes are 5 minutes old), the server writes the document as
markdown as a new version. History, restore, source, search, copy as
markdown, duplicate and pinned shares all work from those versions. A
restore or a `rewrite` becomes operations that change only what differs
(`live_diff.go`): the server compares the document's blocks with the new
markdown's (blocks alike in both but moved across others, as a "---"
moved above a paragraph, are compared with them, not kept at the
paragraph's cost; so are blocks kept across the words of an open thread
that all the old text and all the new hold once, unless a thread is on
them),
then, in each changed stretch, keeps first the words of an open
thread that the old text and the new each hold once, as they were (whatever else the two
share: "New York" in "New Jersey, New York and Old York"; whole words once
as whole words: "Paris" in "Parisian food. Visit Paris"; not "file" of "One
file, two file", which may be either for "One file, two files"; words that
are not once keep their place if the text of their paragraph is once in
both: a paragraph moved), then compares
the characters on either side of them (Myers' diff;
block by block when the stretch has as many blocks on both sides), so
words that stay keep their ids, and the threads on them. Text alike at the
start and end of a stretch is kept without a diff, from the end first when
that keeps more ("Go" in "Get Go"), and all of the shorter of the old and
new text is kept where the longer holds it once ("New York" in "New Jersey
and New York City", either way round). Where what the start and end keep
meets inside some words, and the longer text holds those words once between
them, those are kept whole ("from New York are" for "from New Jersey, New
York and Old York are", either way round).
Fewer than four characters in a row
shared by old and new text are chance, not the same words, and are
replaced, unless they are all of an old block's text (a short list item)
or whole words in both ("Go" between line breaks made spaces); a letter or
a "." that "Ship." and "Stop." share is not. An agent's `update` replace
(`find`/`with`) keeps a thread's words and shared ends by the same rules, and the editor does
the same with what someone types or pastes over a selection: "nests"
typed over "Penguins" is new text, not Penguins' "n" kept. A thread that
goes on past what is replaced (the found words, a selection, changed
blocks) keeps its part of it if the new text has that part at that end
("Paris" for "Parisian artists met in Paris", with a thread on "Paris
today"). An `update` that replaces whole blocks
with markdown keeps what stays as a rewrite does.
A thread whose first or last character was deleted is matched by the
characters still there. Past a few
thousand differences a stretch is replaced whole, and a rewrite that would
take more operations than an agent's `update` may (applying each one scans
the document, and copies the text it cuts) replaces the whole document. Open editors show it at once. Operations the server writes itself (an
agent's `update`, a restore, a rewrite) are tried on a copy first: they
apply all together or not at all: every check a single operation must pass
(the size and history caps included) is run on the copy for the whole batch.
Edits stored but not yet in a version when the server stops are written at
shutdown, or when the document is next opened. A version write that fails
fails the restore or rewrite that asked for it.

Deleted text is history. People with edit access can see it (versions,
`at_rev`); viewers get the document with deleted text blanked out. Viewers
who aren't pinned to a version may also read the newest version, so any
change to a live document's sharing (revoking a pin can leave a broader
grant) first writes its unsaved edits as a version (loading it if needed,
and holding it until the grant is written): what was deleted before the
change is not in it.

A browser's delete or format must name items the document has (deleted ones
count), and an operation is stored with only the fields of its kind: the
server stores and sends every operation, so anything else would cost space
and time for nothing. The server remembers each browser session's owner and
last operation number (to refuse others' writes and skip resends); its own
sessions (16 characters, browsers' are 10) are not remembered, as nothing
resends them.

## Markdown

Agents read and write markdown, and checkpoints are markdown, so a live
document turns into markdown and back. Writing it out is careful: the
markdown must read back as the same document. Where emphasis markers would
otherwise join up wrongly (`**a***b*`), it puts an empty HTML comment
`<!---->` between them, which every markdown reader ignores. An empty
paragraph between others (Enter pressed twice) is written as that comment
on a line of its own, which reads back as an empty paragraph; empty ones at
the start or end are left out. A property test writes thousands of random
documents out and reads them back.

Supported: headings, paragraphs, bold, italic, strikethrough, inline code,
links, quotes, bullet / numbered / task lists (nested), code blocks with a
language, dividers, embeds and mermaid diagrams (below), and a placeholder block (`<?pending what goes here?>`)
that shows people an agent is writing there. Not supported, so converted
when a markdown document comes in: a table becomes a paragraph per row, an
image a link to it, raw HTML plain text.

## Embeds

A code block whose language is `embed` is HTML that runs in the document: a
chart, a calculator, a small game an agent wrote. In markdown it is a plain
fenced block (` ```embed `), so nothing about the document's model,
operations or versions changes; only the editor shows it differently.

The editor (`embedView` in `web/live.js`) draws the widget, and the code
below it only while the cursor is in the block (and the editor, not the
widget, has the focus) or after the `</>` button (always shown on touch
screens). The arrow keys step into the code, which the browser's own caret
would pass by while it is hidden, and past an embed that starts or ends the
document they make a paragraph there, as a click below a last embed does.
Backspace and Delete (every key the base keymap binds to them) don't join
words into an embed's code or its code into words: they step into or out of
it, and take only an empty paragraph beside it.
The toolbar's ⧉ button makes the current block one. An embed in a list item
shows as code. One pasted or dropped in stays an embed only if it was
copied, cut or dragged in this editor: HTML copied from another page can
hold one, unseen, that would run for every reader; it comes in as code. Words in an embed's code can't be commented on, nor a
selection across one (the model's blocks decide, so with `?embeds=0` too):
the code hides when the comment box takes the focus, and would be in the
quote. A thread on words that became an embed's code
shows beside the widget.

A `mermaid` block is drawn the same way, as a diagram (the editor wraps it in
HTML that loads mermaid from jsdelivr, so that CDN must be in the allowlist).

The HTML runs in a frame of `/c/embed`, a fixed page that holds nothing: it
asks the editor for its HTML, writes it into itself, and posts back its
height (at most 4000px; a change that only follows the frame's own height,
as content sized by the window does, is left out). That page has the CSP of
pages (inline scripts, the CDN allowlist, no other network) and a sandbox of
its own, so an embed can't reach the editor or the document, nor another
embed's code (it can post it messages, as any frame can, which only that
embed's own code would act on).
It also has the pages' hardening (`harden.js`): the page writes it first, on
its own, so the embed's HTML goes through its `document.write` (no frames, no
declarative shadow roots) and WebRTC is gone before the embed's code runs.
The editor passes its links to the shell, as its own, only while the
reader's focus is in the frame: they pressed in it or tabbed into it (the
shell counts a click or key anywhere in the tab as the reader's). The press
is the embed page's word: with each frame's HTML the editor sends a random
key, and the page, before it writes the embed's code, listens for the
browser's own `pointerdown` (first, so the code can't stop it) and posts the
key back; the key stays in that listener, so the code can't post it. An
embed takes the focus only on the reader's press in it: the page also writes
a gate on `focus()`, `select()`, `showModal()` and `window.focus()` before
its code, letting them through only during a real press in the frame, or
once it has the focus. If one takes it anyway (a label's `click()` moves the
focus too), the editor takes it back (for the editor, a comment box or the
link field) unless the reader pressed in it or tabbed to it; any press, key
or focus in the editor ends that. Embeds run once the
server's copy of the document is in (or after 3 seconds, if not connected), so one this
browser kept from an earlier visit, since removed or fixed, doesn't run first. The page is asked for each time (a 304 until the server restarts,
which may bring a new CSP). Forms work as in pages: the editor's sandbox allows them,
`form-action` stays `'none'`, so a submit handler runs and the submission
goes nowhere; downloads too (as in pages, of `blob:` and `data:` URLs the
embed made). The editor's own CSP lets it frame `/c/embed` and nothing
else. The page has no `frame-ancestors`: the editor is a sandboxed frame, an
opaque origin that no source matches.

Typing in the code redraws the widget 0.6 seconds after the last key, in a
new frame (a new `src` would add to the tab's history), so the widget's
state starts over; if the editor had the focus, a `focus()` in the new
widget doesn't keep it. Saved versions show an embed as its code (and a
mermaid block as a diagram, as any markdown document does).

An embed shares the editor's thread (browsers run frames of one site
together), so one that never yields freezes the document, and in Firefox and
Safari the whole tab. Reloading runs it again. `?embeds=0` on the document's
link (`/a/<id>?embeds=0`, in a new tab once the stuck one is closed) shows
every embed as code, to fix or delete the block (the shell keeps it while
moving between versions; Copy link gives the plain link); an agent can also fix it
with `update`, or a version be restored.

`read` shows a block's `</b>` as `<\/b>` (the blocks are `<b>` elements), and
one backslash more on what already has some; so does all else that shows
agents a live document's markdown (`update`'s results and errors, a saved
version). `update`, `rewrite` and `create` (live) take one off, so what an
agent copies from there goes back as it was.

## Agents

`read` on a live document gives one line per block with its id and a hash
of its content, and the current rev. `update` takes steps: replace or delete
words (found by their text, as people see it), insert markdown before or
after a block, replace or delete whole blocks (guarded by the block's hash
or the rev of the read, so an agent doesn't overwrite what a person just
typed), set a block's kind, and format words. All steps apply or none do.
Block ids stay with their block, except `0.0`, the marker every document
starts with: it is always the first block, so inserting before the first
block or deleting it moves `0.0` to the new first block.
For long writing an agent first inserts a placeholder, then replaces it.
Each agent edit shows its own cursor for a few seconds. See the `live`
section of the `guide` tool.

## The editor

The editor is ProseMirror (`web/pm.js`, bundled by `tools/pmbundle`), with
one top-level node per block, so lists are flat blocks with a depth, like the
model. It runs in the same sandboxed frame as documents: no network, no
storage of its own. Its messages to the server and the copy it keeps on the
device go through the viewer around it (`shell.js`), over postMessage.
Everything but the toolbar, embeds, cursors and comments is in
`web/live_core.js`, which the live texts of pages use as well.

It has a toolbar, the usual keyboard shortcuts, markdown shortcuts while
typing (`# `, `- `, `1. `, `[] `, `> `, ` ``` `, `---`), undo that only undoes
your own changes, and others' cursors and selections. Others' edits reach
the editor by item id (not by comparing text), so undo knows which of two
identical letters was yours; two changes with text between them stay two,
so undo still finds what you typed in between; and formatting reaches it as
a change of marks, not new text, so undo still finds words of yours that
someone else made bold. An edit that would take the
document past a cap is refused whole in the editor, rather than sent and
refused in part (a replacement's delete taken, its insert not).

**Offline.** The browser keeps the document and its unconfirmed edits in
IndexedDB. If the connection drops, typing goes on, and the edits go out
when it comes back. A page reloaded while offline shows the kept copy, with
the unsent edits, read-only until the server answers: the service worker
does not keep the editor's frame, so a cold start with no network at all
does not open. The copy is written a second after typing stops (a quarter
second while offline), when the connection drops, and when the frame goes; the last quarter second of
offline typing can be lost if the whole tab closes. Once written, an edit
never changes again: another tab of the same browser may pick it up from the
record and send it. A tab replacing older tabs' records writes its own and
deletes theirs in one transaction, each only if it is still the copy it
read. A tab picks up the newest records left by other tabs, at most 60, as
long as their edits name at most 1023 sessions (a join asks about at most
1024); the rest wait for a later visit. One who can no longer edit sees the
document as it is, and the kept edits wait for a visit when they can. If
the device refuses to store the copy (no room), the status says so. When the
connection opens, the viewer checks who is signed in and their access: if
either changed since the page was made, it reloads the page before anything
is sent, so edits typed by one account are never sent as another's.

## Comments

People with commenter access or more comment on a live document as on a
markdown one (`docs/comments.md`): select words, write, reply, resolve.
What differs is how a thread stays on its words.

A thread on a live document names its words' first and last character by
their ids (`a`, `b`, stored with the comment). Characters keep their ids for
good, and items never move, so a thread needs no versions: its words are
whatever lies between those two characters now, in the document's order.

- **Text typed inside the words** is in them: the highlight grows, and the
  card says the text changed and what it was.
- **Text typed right before or after them** is not.
- **Deleted words** leave the thread "gone": none of its characters is left
  between the two. Its card stays beside where they were, with what it was
  written on. Undo brings the text back as new characters, so the thread
  stays gone.
- **A rewrite or restore** keeps the ids of words that stay (see above),
  so the threads on them stay.

The server checks a new thread's two characters (both there and not
deleted, the first not after the second) and writes the words it was
written on itself; the editor sends a new thread only once its own edits
have reached the server, so the ids are there. The editor places every
thread itself, on every change: the server only lists them. A saved copy
(a version) of a live document shows no comments.

## Limits

- **One replica.** The live copy is held in one server process, like rooms.
  A second replica would refuse to write (revs are unique per artifact) and
  reload, but its views would not see edits made through the other.
- **Size.** A live document holds up to 1,048,576 characters (or the
  server's version size limit, if lower), and an estimate of its markdown
  may be at most the version size limit: the text, each block's attributes,
  a character's marks (a link's address) where they change or start
  again after a line break, 84 bytes for each line break in a block (the
  indentation of the deepest list), plus a little for syntax. Escapes are
  not counted, so a version can be larger than the limit, up to about 3.5
  times for text that is all spaces and punctuation; creating, copying or
  rewriting a live document takes markdown up to four times the limit, as
  long as the estimate fits. The server keeps an upper bound of the
  estimate as operations arrive, and measures it after every format and
  when the bound gets near the limit.
- **Operations and deleted items are kept forever.** No compaction yet: a
  long-lived, busy document grows its `live_ops`, and its state keeps every
  deleted character. To bound memory, a document refuses new text once it
  holds four times the size limit in items, deleted ones included; copying
  it into a new document starts afresh.
- **Pieces.** The items are kept as runs (consecutive items alike), and every
  operation scans them, so a document refuses edits that would cut it into
  more than 200,000 runs. Copying it into a new document starts afresh.
- **Rates.** Edits are counted per operation (100 a second, bursts of
  1000) per person, cursors and joins separately; all live messages together
  are capped at 100 a second per person (per address for anonymous viewers).
  The server remembers every browser session that ever wrote to a document,
  so a person can start new ones only in a burst of 64, then one every ten
  seconds; edits of a session not let in yet wait in the browser and go
  again a little later. That bounds how fast the list grows, not its size;
  keeping it in a table would bound it, if that ever matters.
- **Line breaks at the end of a paragraph** (Shift+Enter with nothing after)
  are dropped from versions, because markdown has no way to write them.
  Headings take no line breaks (Shift+Enter does nothing there, and a
  paragraph made a heading turns its breaks into spaces); one pasted in
  becomes a space in versions.
- **Line ends inside inline code** read from markdown become spaces, as
  CommonMark shows them.
- **Big documents.** Some steps scan the whole run list (O(n) per
  operation), which is fine for documents of tens of thousands of
  characters; the caps above keep the rest bounded. A tree of runs would
  lift them.
- **Agents' updates on big documents.** Each step of an `update` is
  planned over the whole document while it is locked, so one call may do at
  most about 4 million characters' worth of steps (100 steps on a 40,000
  character document, 4 on a million): the error says how many fit. Planning
  on a copy outside the lock would lift it.
- **Threads are placed on every change** by reading the document from its
  start for each one (`notesWhere` in `live.js`): many threads on a long
  document would make typing slow. An index of ids would lift it.
- **Pasting** keeps blocks, marks, links and nested lists; tables and images
  in pasted HTML come in as text.
- **Links** must be `http(s)` with a host (and a port up to 65535), or
  `mailto:` with an address, at most 2048 bytes, without control
  characters or backslashes. The browser and the server run the same check
  (a test feeds both the same list). Addresses with `<` or `>` are written
  with `%3C` and `%3E` in versions, so a restore changes them that way (they
  still work).
- **A link on spaces only** (say, just the space between two words) is
  dropped from versions: markdown has no plain way to write a link whose
  text is blank.
- **`if_rev` guards** in one `update` call may name at most four different
  revs (each one rebuilds the document as it was); a fifth fails as a
  `guard_mismatch`. Use `if_hash`, or the rev of one read.
- **Link reference definitions** (`[a]: https://…` on a line of its own)
  written as text read back as a definition; they are rare in prose.
