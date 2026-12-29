# Limits

## One server

The current state of a document is in the memory of one server. A second copy of vitrine would not see
its edits. The database accepts each rev only once, so one of the two would be refused and would load the
document again. And people on different copies would not see each other type.

## Size

| Limit | Value |
|---|---|
| Characters | 1,048,576, or `VITRINE_MAX_VERSION_BYTES` if that is lower |
| Estimated size as markdown | `VITRINE_MAX_VERSION_BYTES` |
| Items, deleted ones included | four times the size limit |
| Runs (see below) | 200,000 |

**The estimate.** Writing the document as markdown after each key press would be too slow, so the server
estimates the size. It counts the text, each block's attributes, the marks (a link's address) where they
start or start again after a line break, 84 bytes for each line break inside a block (the indentation
of the deepest list), and a little for syntax. It keeps an upper bound while operations arrive, and
measures again after each format, and when the bound gets near the limit.

Backslashes that markdown needs in front of special characters are not counted. Text that is all spaces
and punctuation can come out about 3.5 times as big. Creating, copying or rewriting a live document
therefore accepts markdown up to four times the limit, if the estimate fits.

**Deleted items.** They are never cleaned up, and neither is the list of operations. A document that is
edited a lot for a long time keeps growing. When it reaches the limit, it takes no new text. Copying it
into a new document starts from zero.

**Runs.** Items that are next to each other and alike are stored together, as a run. Every operation looks
through all runs. Many small changes cut the document into many runs and make it slow, so there is a limit.
A copy starts from zero here too.

This is fine for documents of tens of thousands of characters. Keeping the runs in a tree would make big
ones faster.

## Speed of edits

| What | Limit for each person |
|---|---|
| Operations | 100 per second, 1000 at once |
| All live messages | 100 per second (visitors without an account: per address) |
| New sessions | 64 at once, then one every 10 seconds |

The server remembers every session that ever wrote to a document. That is why new ones are limited. Edits
from a session that has to wait stay in the browser and are sent a little later.

## Agents

- **Big updates.** Each step of an `update` looks through the whole document while the document is locked.
  One call can do about 4 million characters' worth of steps: 100 steps on a document of 40,000 characters,
  4 steps on a million. The error says how many fit.
- **`if_rev`.** One call can name four different revs, because the server has to rebuild the document for
  each. A fifth fails with `guard_mismatch`. Use `if_hash`, or the rev of a single read.

## Many comments

The editor looks through the document once for each comment, after every change. Many comments on a long
document make typing slow. An index of ids would solve it (`notesWhere` in `live.js`).

## What markdown can't express

These are lost or changed when the document is saved as a version:

- **Line breaks at the end of a paragraph** are dropped.
- **Line breaks in headings** become spaces. The editor doesn't let you type them.
- **Line ends in inline code** become spaces, as the CommonMark standard says.
- **A link on nothing but spaces** is dropped.
- **Link definitions** (`[a]: https://…` on a line of its own) typed as text are read back as a definition.
- **`<` and `>` in a link's address** become `%3C` and `%3E`. The link still works.

## Links

A link must be `http` or `https` with a host and a port up to 65535, or `mailto:` with an address. It can be
2048 bytes long, without control characters and backslashes. The browser and the server do the same check,
and a test gives both the same list.

## Pasting

Blocks, marks, links and nested lists are kept. Tables and images come in as text.
