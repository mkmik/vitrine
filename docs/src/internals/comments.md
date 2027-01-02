# Comments on markdown documents

A comment is written on some words of version 3. An agent then sends version 4, a whole new text, and doesn't say what it
changed. vitrine has to find out where the comment belongs in version 4.

(In a [live document](live-comments.md) this is easier, because characters have ids. A comment on an [HTML
page](page-comments.md) is on an element.)

Code: `anchor.go` (versions and deltas), `doctext.go` (page text and markdown), `comments.go` (storage and API).

## Why not search for the words?

The words may occur twice. They may have been changed a little, so that a search doesn't find them. Or they were deleted,
and the same words further down are about something else. The comment would then jump to a place it was never about.

vitrine never searches. It follows the words from one version to the next.

## The idea

The comment stays fixed to the version it was written on, and to a place in that version's markdown: from byte 120 to
byte 135, for example. That never changes.

For every two versions in a row, vitrine works out a **delta**: which parts of the old text became which parts of the
new one.

To show a comment from version 3 on version 6, it moves the place through three deltas: 3 to 4, 4 to 5, 5 to 6.

```mermaid
flowchart LR
  c([comment]) --- v3[version 3] -->|delta| v4[version 4] -->|delta| v5[version 5] -->|delta| v6[version 6] --- p([shown here])
```

## Moving a place through one delta

| What happened to the text | What happens to the comment |
|---|---|
| nothing, but text was added or removed before it | moves along |
| text was inserted right before or after the words | stays on its words, without the new text |
| text was inserted inside the words | grows to include it |
| the paragraph was moved | moves with it |
| the words were replaced | is on the new text, and says "The text changed since. It was: …" |
| the words were deleted | is **gone**. It keeps its card at that place, with the words it was about |

## Working out a delta

vitrine compares the two versions (`diffSource`), from large to small:

1. **Find the blocks that are the same.** Both texts are cut into blocks at blank lines: a paragraph, a list, a table.
   Equal blocks in the same order are kept.
2. **Pair up the others.** An old block and a new one are a pair if they share at least half of their words. Then they
   count as the same block, changed or moved. The best pairs are taken first, and each block is used once. A block of
   fewer than 16 bytes is paired only at its own place. Otherwise a lone "Yes." could take a comment to an unrelated one.
3. **Compare each pair word by word.** Words that are still there keep their place, even if spaces or line breaks around
   them changed. So wrapping a paragraph differently moves nothing.
4. **Handle the rest.** An old block without a partner was replaced. A comment in it goes to the new text at that place
   that has no partner either (the first run of it). If there is none, the text was deleted.

### Deltas are stored

A delta is worked out when a comment first needs it, and then stored in the `deltas` table. From then on it doesn't
change. Everyone sees a comment at the same place, whenever they look, and if the comparison gets better one day, comments
that already have a place don't move. It is also faster: only the version that is shown has to be rendered.

## From the page to the markdown

People select words on the *page*, but a comment stores a place in the *markdown*. `**bold**` in the markdown is `bold` on
the page.

To connect the two, the server renders the document a second time, with marks hidden in the text. Before each piece of
text, a mark says which bytes of the markdown it comes from. When the marks are taken out again, what is left is exactly
the page's text, and the source of each character is known.

A mark starts with a random key that only the server knows. So a document can't contain a fake one.

The browser and the server must agree on the page's text, down to the last character. `textIndex` in `web/md.js` and
`docMap` in `doctext.go` read it in the same way. A test checks that with a document that uses every feature.

Some characters are not in the markdown at all, such as the number of a footnote. A comment can include them, but not
start or end on one.

## What agents get

`read` lists the open comments that have a place in the version it returns. An agent sees the markdown and not the page, so each
comment comes with the line of the markdown where its words begin. The words are as on the page, without `**` and the like.
If they changed, the agent gets both the old and the new ones.

## What you can rely on

- **It doesn't depend on who looks.** The place of a comment depends only on the versions, the stored deltas and where it
  was written.
- **Words that survive keep their comment.** If all its words are still there in a row, the comment is on exactly those
  words, after any number of versions. This holds if each version kept at least half the words of the block. A
  block that moved must also have at least 16 bytes.
- **No jumping.** If all its words are gone, the comment is gone too, or on the text that replaced them. It is never on
  other words that were already there.
- **The words are kept.** Everyone who may comment sees what a comment was written on, even if it is no longer in the
  document.

`TestSpanFollowsWords` checks the second and third on random histories. In those every word occurs once, so the right
answer is known.

### Commenting while a new version arrives

A comment written on version 3 while version 4 is being saved is moved like any other. The viewer also holds a new
version back while you are writing, so you see the text you write about.

Only editors can open old versions. Others can still comment on an old version, or list its comments, for 15 minutes after
a newer one came. After that, the answers would tell them what old versions said.

## What you can't rely on

- **Heavy rewrites.** If a block keeps less than half of its words, it counts as replaced. The comment is then on the new
  block and marked as changed.
- **Text that occurs twice.** Two equal paragraphs can't be told apart. If one is added or removed next to the other, a
  comment may end up on the other one. The words are still the same.
- **Restore.** It is a new version like any other. A comment that was gone stays gone.
- **Very large changes** are treated as replacements:
  - with more than 1000 changed blocks, step 1 is left out;
  - with more than 1000 changed words in one block, the block counts as replaced;
  - with more than 250,000 possible pairs, only unchanged blocks are followed when they move.
- **Removing old versions** isn't possible yet. It would also have to merge their deltas.

## Why not ids here too?

Ids help when edits arrive as operations: insert this, delete that. But here an agent sends a whole new text. To give ids
to its characters, vitrine would first have to compare it with the old one, so it would do the same work and make the
same guesses.

Merging isn't needed. A writer names the version it started from, so versions come one after the other. For such a
straight line, moving a place through deltas gives the same result as ids. And versions stay plain markdown.

One thing could be better: `edit` knows exactly which text it replaced. Storing that instead of comparing would make
comments in the replaced text more precise.
