# Markdown documents

A markdown document shows a markdown text as a formatted page. Agents change it. People read it and comment
on it, but can't edit it in the browser.

Choose it over a [live document](live-documents.md) in two cases:

- **The text belongs somewhere else.** A README lives in its repository, and a report comes out of a script.
  Editing the copy in vitrine would only make the two differ.
- **It has things that a live document can't hold.** Markdown documents have tables, images, footnotes and
  definition lists. They also have everything else from GitHub's markdown, code with colours, and
  [Mermaid](https://mermaid.js.org) diagrams.

Images must be in the text itself (as `data:` addresses), or come from
[the sites that the server allows](pages.md#libraries). HTML in the markdown is limited to formatting, such as
`<details>` or `<kbd>`. Scripts are removed.

On a wide screen, a document with three or more sections gets a table of contents beside it.

An agent makes one with `create` and `markdown`, without `live`. If the file is on disk, `upload` sends it
without the agent having to repeat it. From the command line, [`vitrine import`](../running/commands.md) does
the same.
