# Saving and rewriting

vitrine stores every single change of a live document. The numbered versions in **History** are
something else: copies of the text, saved when typing pauses. Both are explained here, and then what
happens when an agent replaces the whole text at once.

Code: `live.go` (storage), `live_md.go` (markdown), `live_diff.go` (rewrites).

## Every operation is stored

The server writes each operation to a table, `live_ops`. To open a document it could run all
of them from the start, but that gets slower with every edit. Every 500 revs it also stores the
whole document, a **snapshot** (`live_snaps`). To open the document it then needs the last snapshot
and at most 500 operations.

Any older state can be rebuilt in the same way, from the snapshot before it. Agents get one with
`read` and `at_rev`.

The server keeps the newest 2000 operations (8 MB at most) in memory. A browser that lost
its connection for a moment gets what it missed from there. If it missed more, it gets the
whole document.

## Versions are checkpoints

History, restore, search, source and shared fixed versions work on ordinary versions, which are
the same for all kinds of artifacts. For a live document the server makes them: when nobody has
changed anything for 20 seconds, or when the oldest unsaved change is 5 minutes old, it writes the
document as markdown and stores that as a new version.

If the server stops before that, it does it while shutting down, or the next time the
document is opened.

## Markdown, there and back

A document that is turned into markdown and read again must be the same document. Markdown makes
that difficult in places. A bold `a` followed by an italic `b` would be `**a***b*`, which markdown reads
as something else. In such places vitrine writes an empty HTML comment
between them, `<!---->`, which every markdown reader ignores.

An empty paragraph between two others is written the same way, as such a comment on its
own line. Empty paragraphs at the start and end are left out.

A test writes thousands of random documents as markdown and reads them back.

A live document can hold headings, paragraphs, bold, italic, strikethrough, inline code,
links, quotes, nested lists of all three types, code blocks, dividing lines and
placeholders. Other things are converted when they come in: a table becomes a paragraph
for each row, an image a link, and raw HTML plain text.

## Rewrites keep what stays

A `rewrite` by an agent, or a restore, replaces the whole text. The simple way would be to
delete everything and insert the new text. Then every character would have a new id, and all
comments would lose their words.

Instead, the server works out what is really different, and makes operations only for that. Words that
are in both texts keep their ids, and their comments.

It goes from big to small:

1. **Blocks.** It compares the old and new blocks. Those that are the same stay. A block
   that moved, such as a dividing line that is now above a paragraph, doesn't make the
   paragraph count as changed.
2. **Commented words.** In each part that changed, it first looks for the words of open
   comments. If they occur once in the old text and once in the new, they are kept,
   whatever is around them.
3. **Characters.** What is left on both sides of those words is compared character by
   character (Myers' algorithm).

### Chance matches

Comparing characters has a weak point. `Ship.` and `Stop.` share an `S`, a `p` and a `.`,
but one is not a changed version of the other. If these letters were kept, a comment on `Ship.` would
end up on three loose characters.

Fewer than four shared characters in a row therefore count as chance, and are replaced. Whole words, such
as `Go`, are kept, and so are characters that are all the text of a short block.

### Which one is it?

If commented words occur more than once, vitrine can't know which one is meant:

- `file` in "One file, two file" could be either one in "One file, two files". It is not
  kept in step 2.
- `Paris` in "Parisian food. Visit Paris" is clear, because only one of them is a whole
  word.
- Words that occur more than once are still kept if their whole paragraph occurs once in
  both texts. Then the paragraph moved.

### Shared start and end

Often only the middle of a text changes. The start and end that are the same are kept
without comparing further. Some cases need care:

- From `Get Go` to `Go`: matching from the start would keep the `G` of `Get`. Matching
  from the end keeps `Go`. The end goes first when that keeps more.
- From `New York` to `New Jersey and New York City`: the shorter text is in the longer one
  as a whole, once, so that is what is kept.
- When the matching start and end meet in the middle of some words, and the longer text
  has those words once in between, they are kept whole.

### The same rules elsewhere

An agent's `update`, and the editor when you type or paste over a selection, use the same
rules. If you type `nests` over `Penguins`, that is new text. The `n` of `Penguins` is not
kept.

A comment may reach beyond the part that was replaced. If the comment is on "Paris today"
and "Parisian artists met in Paris" is replaced by "Paris", the comment keeps its `Paris`,
because the new text has it at that end.

If the first or last character of a comment was deleted, the characters that are left are
used to find it.

### When it is too much

Comparing takes time. A changed part with more than 500 differences, or more than 20,000 characters (old and
new together), is replaced as a whole. If a rewrite would need more operations than one `update` may have, the whole
document is replaced.

A rewrite is one group of operations: all of it is applied, or nothing. If saving the
version fails, the rewrite fails.

## Who may see deleted text

Deleted characters stay in the document, so they are still there to be read. People who may
edit can see them: they can read old versions anyway. Everyone else gets the document with
the deleted text blanked out.

Versions need the same care. People with view access may read the newest version, and it can
be a little older than the live text. If you delete a sentence and share the document right
after, the sentence would still be in that version. To prevent this, the server saves the current text
as a version before it changes who has access.

## What is checked

The server stores and forwards every operation, so it is strict about them. A delete or
format must name items that exist (deleted ones count). Of each operation, only the known
fields are stored.

For every browser session it remembers whose it is and its last sequence number. That lets
it refuse edits in someone else's name, and skip what is sent twice.
