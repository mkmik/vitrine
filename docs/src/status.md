# What is missing

## Documents and pages

- **Tables and images in live documents.** Tables can go in an [embed](using/live-documents.md#interactive-parts).
- **Files next to a live document.** Only HTML pages have them.
- **Text boxes in pages** are not tested on real phones or with screen readers. Printing them was never looked at, and a saved copy
  of the page doesn't contain their text.
- **Comments in a page's own place** are not tested on real phones. They don't use fonts that the page loads, and follow a
  scrolling page a moment late.
- **Saving a page with its files.** Source saves the HTML only.
- **Removing old versions.** They are kept forever, and so are deleted words in live documents.

## Agents

- **Comments on documents** are not visible to agents. Those on HTML pages are.
- **Limited tokens.** A token can do everything that its owner can.

## People

- **Email.** vitrine sends none, neither for comments nor for access requests.

## Pages that come from Claude's artifacts

`db`, `room`, `user` and `sample` work as they do there, with these gaps:

- `sample` takes only text. Images and tools are refused.
- `artifact`, `assets` and `mcp` don't exist. `claude.use` returns `null` for them, and declaring them gives a warning.
- `sendToClaudeSession` answers with an error. In Claude, a page uses it to send a message to the session that it is shown next to.

## Running it

- **More than one copy at a time.** [Only one works](running/deploy.md#only-one-copy), with Postgres too.

## Tests

`go test ./...` covers the server on SQLite and Postgres. The [end-to-end tests](contributing/e2e.md) cover the rest in Chromium,
Firefox and WebKit. The vote check in `browser_test` sometimes fails, and the reason is not known. The tests of `sample` run only
if a model is connected.
