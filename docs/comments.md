# How comments stay on their words

A comment is written on some words of one version of a document. People
read it on later versions, after agents have edited or rewritten the
document. This page explains how vitrine decides where a comment belongs on
each version, what it promises, and where its limits are. The code is in
`anchor.go` (versions and deltas), `doctext.go` (page text and markdown)
and `comments.go` (storage and API).

This page is about markdown documents. On a live document, characters keep
their ids for good, so a thread simply names its words' first and last
character: see "Comments" in `docs/live.md`.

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
