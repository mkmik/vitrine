# Live documents

In a live document several people type at the same moment, while agents change it too.
All of them must end up with the same text, and nobody's words may get lost.

Code: `live_model.go` and `web/live_model.js` (the document, with the same rules in
both languages), `live.go` (the server's copy), `web/live_core.js` (the browser's
copies).

## Step 1: positions don't work

The obvious way to describe an edit is by its position: "insert `x` at position 10".
Now two people have the text `Meet on Friday`. Ann inserts `Please ` at the start. At
the same moment Bob inserts `!` at the end, at position 14. If Ann's edit arrives
first, position 14 is now right after `on`. Bob's `!` lands in the wrong place:
`Please Meet on! Friday`.

## Step 2: give each character an id

vitrine gives every character an id that never changes. Say the `y` of `Friday`
has the id `k3.14`. Bob's edit then says: "insert `!` after `k3.14`". It doesn't
matter what Ann did in front of it. `k3.14` is still the same `y`.

An id looks like `<session>.<counter>`: which browser tab (or agent call) wrote the
character, and a number that this tab counts up. Two tabs can never make the same id, and
don't have to ask the server for one.

What if Ann deletes the `y` before Bob's edit arrives? Then "after `k3.14`" would mean
nothing. For this reason a deleted character is not removed. It stays in the list, hidden (a
*tombstone*), and Bob's `!` finds its place.

## Step 3: blocks

Text also has paragraphs, headings and lists. The document is still one long list, but
with a second type of item: a **block marker**. It starts a block and holds what kind of
block it is. The text of a block is everything between its marker and the next one.

```text
[heading 1] P l a n [paragraph] M e e t …
```

A marker has an id, like a character. The first marker, `0.0`, is always there.

A character can also have marks: `strong`, `em`, `strike`, `code` and `link`.

## Step 4: four operations

An operation is one change to the list. There are only these:

| Operation | What it does |
|---|---|
| `ins {id, after, items}` | puts new items right after the item `after`. They get the ids `id`, `id+1` and so on |
| `del {spans}` | hides items |
| `fmt {spans, mark, val}` | sets or removes a mark on characters |
| `set {id, attrs}` | changes what a block is. `null` removes an attribute |

## Step 5: one order

Ann and Bob may both insert after the same character. It doesn't matter much whose text
comes first, as long as everybody sees the same.

The server decides. It puts all operations in one order and numbers them: rev 1, 2, 3 and
so on. Every browser applies them in that order. The same operations in the same order give
the same document.

(An insert goes directly after its `after` item. Of two inserts at the same place, the
later one therefore ends up in front.)

## Step 6: don't wait for the server

If a letter appeared only after the server answered, typing would feel slow. To avoid that,
each browser keeps two copies:

- **confirmed**: the document as the server has it, up to the last rev that arrived;
- **local**: confirmed, plus your own operations that the server hasn't confirmed yet.
  These are called **pending**. The editor shows this copy.

When you type:

1. The editor compares its new content with the local copy, and makes operations from
   the difference.
2. It applies them to the local copy, and sends them to the server.

When operations come from the server:

1. The browser applies them to the confirmed copy.
2. If one of them is its own, it is no longer pending.
3. It makes the local copy again: confirmed, plus what is still pending.

The pending operations never have to be rewritten for the new situation, because they
name ids and not positions.

```mermaid
sequenceDiagram
  participant A as Ann's browser
  participant S as Server
  participant B as Bob's browser
  A->>A: shows her edit at once (pending)
  A->>S: operation
  S->>S: gives it rev 7
  S-->>A: rev 7 (no longer pending)
  S-->>B: rev 7
```

## When the server says no

The server refuses an operation only if it can't work (it names an item that never
existed, for example) or if the document would get too big. It tells only the sender,
which drops the operation.

**An edit is all or nothing.** Replacing a word takes two operations: insert the new one
and delete the old one. If the server took only one of them, the text would be broken. The
operations of one edit are therefore sent as a group. The server tries the group on a copy, and
applies all of it or nothing. It checks the size at the end of the group, not on the way.

There is one exception. The editor sends an edit of more than 500 operations or 1 MB in
parts. If the server refuses one part, it refuses the ones after it, but the parts
before it stay.

An agent's `update`, a restore and a rewrite are always one group.

## When something is sent twice

If the connection drops, the browser may not know whether its last edit arrived. It sends
it again. Each operation has a sequence number, and the server remembers the highest one
from each session. An operation that comes twice is applied once.

## When there is a bug

Because of a bug, two copies that should be the same could differ without anybody noticing.
The browser sends a checksum of its confirmed copy from time to time (after changes, at most
every 20 seconds). If the server's is different, the browser loads the document again.

The rules exist twice, in Go and in JavaScript. A test runs both on the same random
operations and compares the results.

## Combinations that make no sense

Two correct operations can give something that can't be shown. One person makes a block a
list item, another makes it a dividing line. Refusing one of them would lose an edit. The
document keeps both, and only what is *shown* is adjusted (`effAttrs`):

- a dividing line in a list shows as a paragraph;
- a checklist item that is also a heading shows as a bullet;
- a list item is shown at most one level deeper than the one before it.

## How agents fit in

An agent doesn't see characters. `read` gives it one line for each block, with the
block's id and a hash of its content. `update` takes steps such as "replace these words",
and the server turns them into operations (`live_ops.go`).

An agent may need a minute between reading and writing. To replace a whole block it must
send the block's hash, or the rev it read. If a person changed the block since, the hash
is different and the step is refused. All steps of an `update` are applied, or none.

A block keeps its id for good, with one exception: `0.0` is always the *first* block. If
an agent inserts something before the first block, or deletes it, the id `0.0` moves to
the new first block.

To write something long, an agent first inserts a placeholder (`<?pending …?>`), which
shows people that something is coming, and replaces it later.

What an agent reads has blocks as `<b>` elements. If the text itself contains `</b>`, it is
shown as `<\/b>`, and a backslash is added to those that already have one. `update`,
`rewrite` and `create` take one backslash away, so copied text goes back as it was.

## Others who do it this way

A central server that puts operations in order, with clients that apply their unconfirmed
ones on top, is called *server reconciliation*.
[Figma](https://www.figma.com/blog/how-figmas-multiplayer-technology-works/) works like
this, and so does
[ProseMirror's collaborative editing](https://prosemirror.net/docs/guide/#collab). Matthew
Weidner compares the options in
[Architectures for Central Server Collaboration](https://mattweidner.com/2024/06/04/server-architectures.html).

Google Docs also has a server that orders all changes. But it uses positions, and
recalculates them when edits cross (*operational transformation*).

Libraries such as Yjs and Automerge (*CRDTs*) also give characters ids. They can merge
without a server. vitrine always has a server, and letting it decide makes permissions,
refusing bad edits, agents and storage simpler.
