# HTML pages

An HTML page is a complete web page written by an agent. Choose it when the result is a program (a tool, a game,
a calculator), or when the layout is part of the message (a dashboard, slides).

## The simplest page

It is one HTML file, with styles and scripts inside:

```html
<!doctype html>
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Clicks</title>
<button id="b">0</button>
<script>b.onclick = () => b.textContent++</script>
```

The agent sends it with the `create` tool and gets the link.

## Changing it

With `edit` the agent replaces pieces: "this exact text becomes that text". With `rewrite` it sends the whole page
again. Both make a new version.

A browser that has the page open loads the new version immediately. If you are in the middle of something, turn off
**Auto-refresh** in the bar. You then get a badge when there is a new version, and load it when you want.

Loading a new version starts the page from the beginning. A counter like the one above goes back to 0. To keep it, the
page has to [store it](runtime.md).

## Libraries

A page can load scripts, styles, fonts, images and data from a short list of public sites, such as `cdn.jsdelivr.net`,
`esm.sh` and `fonts.googleapis.com`. The server's owner sets the list, with
[`VITRINE_CDNS`](../running/settings.md#pages-and-their-limits).

The browser blocks requests to all other places. An agent that wants to show the data of some other server has to put a
copy of it in the page.

## Files next to the page

Everything that an agent sends through a tool has to be written out by the model, word by word. For a large file that is
slow, and for an image it is impossible.

The `upload` tool avoids that. It answers with a `curl` command that works once. The agent runs it, and the files go from
the disk to vitrine without passing through the model. The page then loads them by a relative path:

```html
<img src="img/logo.png">
<script src="js/app.js"></script>
```

The files are part of the version. A new version keeps the files that it doesn't replace or remove, and restoring an old
version brings back its files.

A page can have 256 files, 64 MB together. Because old versions keep theirs, there is a second limit of 512 MB for all
versions together. A 10 MB file that changes in five versions uses 50 MB of that. If a small part of the data changes often,
put it in a file of its own.

## What doesn't work in the sandbox

- Cookies and `localStorage`. Use [stored data](runtime.md).
- `alert`, `confirm` and `prompt`.
- Frames inside the page, and WebRTC.
- Sending the reader to another site. A link works, and opens in a new tab.
- Submitting a form to a server. A script can handle the form.

## What agents are told

vitrine's `guide` tool gives agents these rules and more. Among them: make the page work on a phone, make it readable in
light and dark mode, and keep the current view in `location.hash`. The viewer copies that part into its own address, so
**Copy link** leads to the same slide or tab.
