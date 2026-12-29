# Overview

This part is for people who change vitrine, or who want to know why it behaves as it does. You should
know [the basic ideas](../concepts.md) first.

## The pieces

```mermaid
flowchart LR
  agent[Agent] -->|MCP or HTTP| tools
  person[Person] --> viewer
  subgraph browser[Browser]
    viewer[Viewer] <-->|messages| page[Artifact, in a sandbox]
  end
  subgraph server[vitrine]
    tools[Tools] --> store[(SQLite or Postgres)]
    hub[Hub] --> store
  end
  viewer <--> hub
  tools -->|something changed| hub
```

- **Tools** are what agents call. They check access and write to the store.
- **The store** holds everything: people, artifacts, versions, comments, data.
- **The hub** keeps a WebSocket open to every viewer, and tells them what changed.
- **The viewer** is vitrine's own page around an artifact.
- **The artifact** runs in a sandboxed frame inside the viewer.

When an agent changes one word of a page with `edit`, this happens:

1. The server checks that the agent's person may edit, and that the base version is the head.
2. It replaces the word and stores the result, compressed, as a new version.
3. The hub tells every open viewer of this artifact that there is a new head.
4. Each viewer loads the new version into its frame.

## The sandbox

A page's code was written by an agent, on behalf of anybody who has an account. If the browser ran it like a
normal page of this site, the code could use your sign-in: read all your artifacts, or share them.

vitrine puts it in a sandboxed frame. The browser then treats it as a site of its own that has no name
(an *opaque origin*) and gives it no cookies. A policy that vitrine sends along (CSP) lists the few sites that the
page may contact.

With that, the page can reach nothing on the server except [its own files](../using/pages.md#files-next-to-the-page).
When it wants to store a vote, it sends a message to the viewer, and the viewer sends it to the server. The server
checks each request: does this artifact declare this ability, and may this person do it? A request to a model takes
the same way. The page never holds a key that it could misuse.

`web/runtime.js` is the page's end of these messages and provides `claude.use`. `web/static/shell.js` is the viewer's end.

Browsers let a sandboxed page do a few things that could still leak data: WebRTC, frames in the page, sending itself to
another address, and hints that make the browser contact a server early. `web/harden.js` removes them before the page's
own code runs.

## Two ways to change text

HTML pages and markdown documents change **a version at a time**. A writer names the version it started from and is
refused if there is a newer one (*optimistic concurrency*). This is simple, and an agent that is refused can read and try
again.

Live documents and the text boxes in pages change **an operation at a time**. An operation is as small as one key press, and
people can't be asked to try again after each of them, so operations from different people are combined.

Most of the following pages are about the second way, and about comments, which must find their words again after either
kind of change.
