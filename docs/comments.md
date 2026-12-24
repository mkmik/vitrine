# How comments stay on their words

A comment is written on some words of one version of a document. People
read it on later versions, after agents have edited or rewritten the
document. This page explains how vitrine decides where a comment belongs on
each version, what it promises, and where its limits are. The code is in
`anchor.go` (versions and deltas), `doctext.go` (page text and markdown)
and `comments.go` (storage and API).

This page is about markdown documents. On a live document, characters keep
their ids for good, so a thread simply names its words' first and last
character: see "Comments" in `docs/live.md`. So does a thread on words of a
live text in a page (`docs/flows.md`).

## The model

A document is a list of versions v1, v2, … vN. Each version is a whole
markdown text, and versions never change once written.

**A delta** says how one version's markdown became the next one's. It is a
list of changes, each one meaning "these bytes of the old text became these
bytes of the new text", with equal text between changes. On top of that, a
delta lists blocks that moved: "this paragraph of the old text is that
paragraph of the new text", with a word-level delta inside it.

**A thread** is pinned to the version it was written on and to a span of
that version's markdown (byte offsets). Neither ever changes.

**To show a thread on version m**, vitrine takes its span on version k and
carries it through the deltas of k+1, k+2, … m, one at a time. It then finds
where that markdown shows on version m's page.

Carrying a position through one delta follows these rules:

- **Text that didn't change:** the position moves by however much text was
  added or removed before it.
- **Text inserted right at the edge of a span:** it stays outside the span.
  A span's start sticks to the text after it, and its end to the text before
  it.
- **Text inserted inside a span:** the span grows to include it.
- **Text in a block that moved:** the position goes with the block, through
  the word-level delta inside the block.
- **Text that was replaced:** the position goes to the text that took its
  place. A span over rewritten words therefore covers their replacement, and
  the card says "The text changed since. It was: …".
- **Text that was deleted, with nothing in its place:** the span shrinks to
  a point at the place where the text was. The thread is then "gone": it
  keeps its card, placed at that point, with the words it was written on.
  On a narrow screen, where only the open thread shows (as a sheet at the
  bottom), a gone thread has no words to tap: a small pin at that point
  opens it.

A click on highlighted words opens their thread (again, the next thread on
them). On a link there, it opens the next thread, not the link; a click while
the last of their threads is open, or a Ctrl- or Cmd-click, opens the link.

Nothing searches the document for the quoted words. A thread goes where its
text went, or it is gone. It never jumps to other text that happens to say
the same thing.

## How a delta is worked out

Agents write whole versions: `edit` is find-and-replace and `rewrite` sends
the whole new document. So vitrine works out each delta by comparing two
versions (`diffSource`):

1. **Blocks.** Both texts are cut into blocks: runs of non-blank lines, such
   as a paragraph, a list or a table, each with the blank lines after it.
   Blocks that are equal in both versions and in the same order are kept
   (Myers' diff over blocks).
2. **Pairs.** Each block that went is paired with a block that came if the
   two share at least half their words (Dice's coefficient). A pair is the
   same block, either changed in place or moved. The best pairs are chosen
   first, and each block is used once. A block shorter than 16 bytes is only
   paired in its own place, never across the document, so a lone "Yes." or
   "---" can't follow a thread somewhere unrelated.
3. **Words.** Each pair is compared word by word. A word that is still there
   keeps its place even if the spaces or line breaks around it changed, so
   re-wrapping a paragraph moves nothing.
4. **Leftovers.** A block that went and has no pair was replaced as a whole.
   A position in it goes to the unpaired new text of the same change: the
   first run of it, so that a block paired with something else is never
   part of it. If there is none, the text is gone.

A delta is worked out the first time a comment needs it, and then stored
(the `deltas` table). From then on it is part of the document's history.
That has three effects:

- Every reader sees a thread in the same place, whichever version they came
  from and whenever they look.
- Improving the diff later changes no thread that is already placed.
- Only one version is rendered per request: the one being shown. Old
  versions are never re-rendered.

## Page text and markdown

People select words on the rendered page, not in the markdown. The page's
text is the text of `#doc`, read the same way by `textIndex` in `web/md.js`
and by `docMap` in `doctext.go`, down to the UTF-16 unit. To know where each
character of the page came from, the server renders the document a second
time with invisible marks in its text. Before each piece of markdown text, a
mark says where in the markdown that piece starts and ends; an empty mark
closes it. A mark starts with a key that only the server knows, so text in
a document can never be read as one.

The marks go through the sanitizer like any other text, and are taken out
when the text is read. What remains is exactly the page's text, and each
character now knows its bytes of markdown. A test checks this on a document
that uses every feature: tables, footnotes, raw HTML, entities, escapes,
autolinks and diagrams.

When a thread is written, its page span becomes a markdown span. When it is
shown, its markdown span becomes a page span. Characters the renderer
writes itself, such as a footnote's number, have no markdown. They can sit
inside a span but never start or end one.

## What is promised

- **Determinism.** Where a thread lands on version m depends only on the
  versions, the stored deltas and the thread's span on its own version. It
  does not depend on who reads it, when, or which version they read before.
- **Surviving words keep their threads.** Say all the words a thread was
  written on are still in the document, in a row, and each version on the
  way kept at least half the words of the block they were in. If that block
  moved, it must also be at least 16 bytes long. Then the
  thread is on exactly those words. This holds through any number of
  versions, with words, paragraphs and moves added and removed on the way.
  `TestSpanFollowsWords` checks it against generated histories where every
  word is unique, so which word is which is known.
- **No jumping.** A thread whose words are all gone is either gone, or on
  the new text that replaced them. It is never on other words that were
  already in the document. The same test checks this.
- **Writing during a new version.** A thread written on version k while
  version k+1 is being published is placed by the same rule as any other.
  The viewer also holds a new version back while someone is typing, so they
  see the text they are writing about. Only editors can open old versions,
  so others may comment on one, or list its threads, only for 15 minutes
  after a newer one came: whether a quote matches, or where threads are,
  would otherwise tell them what old versions said.
- **A thread keeps its words.** Everyone who may comment sees the words a
  thread was written on, even after they left the document. Like the
  comment itself, they are part of the conversation.

## What is not promised

- **Heavy rewrites.** A block that keeps less than half its words counts as
  replaced. A thread in it covers the block's new text and is marked as
  changed.
- **Identical text.** Two identical blocks, or identical words, can't be
  told apart. When text is added or removed next to a copy of itself, a
  thread may move to the other copy. It still sits on the same words.
- **Restore.** Restoring an old version is a new version like any other. A
  thread that lost its words before the restore stays gone.
- **Very large changes.** Past these sizes, changes are treated as whole
  replacements:
  - more than 1000 changed blocks between two versions (then blocks are
    only paired, as in step 2, with none kept in place first);
  - more than 1000 changed words within one block;
  - more than 250000 candidate pairs, after which only unchanged blocks are
    followed when they move.
- **Version compaction.** Dropping old versions would also need their
  deltas merged.

## Comments on pages

An html page is the agent's own HTML, and often its scripts draw most of
what shows. There are no words to follow through versions, so a thread on a
page is on an element, and the page itself says which: the thread's id is
in an attribute of the element, written into the page's source. (The live
texts in a page do have words to follow: `docs/flows.md`.)

    <section data-vitrine-comment="c_x1 c_y2">

The code is in `htmlanchor.go`, `web/pick.js` (in the frame) and the
"comments (pages)" part of `web/static/shell.js`.

**Picking.** The frame serves every element start tag of the source with its
ordinal, `data-vitrine-at="7"`, counted the way the Go HTML tokenizer reads
the source (script, style and textarea contents are text, as in browsers).
Since vitrine writes the attribute into the bytes the browser parses, the
browser's element 7 is the source's start tag 7 by construction. The
tokenizer is not the browser's tree builder, though: in svg, say, CDATA is
text, and it may see a tag there. So the tagged page is parsed again with
Go's html parser, which builds the tree as browsers do, and an ordinal that
no element has as its own attribute is left out (and the check repeated,
since that can change what follows). The server takes a thread only on an
element the frame has an ordinal for. A page with more than 50000 elements,
or too deep for the parser (512 open elements), gets none, and takes no
threads: the viewer says so.

In pick mode the frame outlines the element under the pointer, as a
browser's inspector does. The up arrow outlines the element around it, the
down arrow goes back. An element a script made has no ordinal, and neither
has the source's place for it: its thread's id goes on the nearest element
around it that has one, and the thread also keeps the way down from there
as a CSS selector, `g:nth-child(3) > text:nth-child(2)` (in the comment's
`a`), and the words the element showed (the quote). The mark is drawn on
the element that selector finds if it still shows those words. If not, the
script drew something else in its place: the mark goes on the element with
the id, and the panel says the thread may have moved. Agents read the
selector as `inside`. An element whose ordinal is on other elements too is
treated the same way: copies (`cloneNode`, `innerHTML` used again) carry
it, and a `<template>`'s contents get none for that reason. The click, and
on a phone the tap, never reaches the page: the picker's listeners are the
first on the window, before the page's scripts run.

Each thread has a number, in the order threads were started, resolved
ones included so numbers don't shift. Its mark on the page and its card in
the panel show the same number; a mark on an element with several threads
shows all their numbers.

**Items a script draws.** A selector follows places, so it breaks when the
script draws in another order or another structure. The script can name
what it draws instead: `data-vitrine-key="kubectl"` on each piece of one
item (its box, its title, its caption, even in different layers), taken
from the item's data. Pointing at any piece outlines the whole item, named
by its key; the arrows still go to the elements around it. Its thread keeps
the key (the comment's `b`), and its mark covers every element with that
key, wherever the script draws them next time. The guide asks agents to set
keys from the data and to keep them when they redraw; `read` shows a
thread's `key`. Without a key the selector and its check above apply. The
thread's id still goes on the nearest element of the source, where agents
see it and the server can tell when it is dropped.

**Adding a thread.** The viewer sends the version it shows, the ordinal, the
selector and the key if any, and the element's text (shown as the thread's
quote). The server writes the
new thread's id into that start tag of the latest version, as a new version
with the note `comment`, by the person commenting. That needs only interact
access: the server writes the change, and it is only that attribute.
Attributes don't change the order of tags, so ordinals in a version stay
right in a `comment` version after it. A reader on an older version can
still comment as long as only `comment` versions came since; otherwise the
element may have moved and they pick again (409).

Viewers on the version before a `comment` version take it as shown without
loading the frame again (the `head` event says `anchor`): the page they have
is that version, but for the attribute, and nobody loses what they did in
it. For the same reason an agent's `edit` whose `base_version` is older only
by `comment` versions applies to the latest page instead of being refused.

Each thread stores the whole page again, so threads on pages are limited
per page and per person, weighted by the page's size, on top of each
person's limit on comments. One
thread at a time goes into a page.

While someone picks or writes a comment, a new version waits (as on
documents). When they pick with a newer version waiting, or their element
turns out to be in a page an agent has replaced since, the viewer loads the
new version and they pick again there; the words they typed stay.

**Where a thread is.** On version n, a thread is on the first element whose
`data-vitrine-comment` lists its id. With none, it is gone, shown with its
quote. Nothing searches for its text.

**Agents.** `read` on a page lists its open threads under `comments`, with
their words, and the guide asks agents to keep the attribute on its element
when they change it, and to move it along when they move or rebuild what it
shows. An agent that drops it orphans the thread: `edit` and `rewrite` then
say which threads it took off the page, so it can put them back.

**Threads stay out of the page.** Only ids go in. The words stay in the
comments table: replies, edits, resolving and deleting then never write
versions, a deleted comment is gone from history too, and the page's
scripts, which anyone with edit access writes, can't read what people said
unless they are shown it. They can post the frame's messages, so the viewer
takes what the frame says as hints: the person writes every comment in the
viewer's panel, and the server checks the element.

Changing your own words in a thread on a page works as on a document: it
changes the row, not the page, so no version is made.

What is not done: deleting a thread leaves its id in the page (read does
not list it; an agent may drop it); a thread whose row fails to store after its id went in leaves the id alone in
the page (the person tries again, with a new id). Elements of svg titles
and the like, which the tokenizer reads as text, have no ordinal: like
elements a script made, they are reached by a selector. Whether a thread
may have moved is worked out in the frame, so agents don't see it.

## Why not a CRDT

A CRDT gives every character a permanent identity, and it merges edits that
several writers make at the same time without a server choosing an order.
With a CRDT, comments would point at character identities (like Yjs
relative positions) and edits would be operations on characters.

vitrine doesn't need the merging part. The server already puts versions in
one order: a write must name the version it was based on, and is refused if
that version is no longer the latest. Comments don't edit the text either,
so there is nothing of theirs to merge.

The identity part is what comments need. For a history that is one straight
line, carrying a position through a list of deltas gives exactly what a CRDT
gives. A CRDT doesn't remove the guessing, though. Agents write text, not
character operations, so feeding their versions to a CRDT would run the same
diff, just at write time. The deltas give the same result without
per-character identities, deleted-character records or a CRDT library in
both Go and JavaScript. Versions also stay plain markdown that agents read
and write.

A CRDT becomes worth it if people or agents edit the same document live, at
the same time, character by character, as in Google Docs. Edits would
already be operations then. The stored deltas could seed that CRDT: a
straight-line history replays into one as operations.

Possible refinement: `edit` knows exactly which text it replaced. Recording
that instead of diffing would make a heavily edited paragraph's threads more
precise, but only inside the replaced text. Everything else is already
exact.
