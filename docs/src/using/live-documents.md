# Live documents

A live document is a text that people and agents edit at the same time.

## Writing

If you have edit access, click into the text and type. Every key press goes to the server right
away, so there is no save button. When somebody else has the document open, you see their cursor
and their words as they type. An agent has a cursor too, for a few seconds after each change.

Formatting is in the toolbar and on the usual keyboard shortcuts. Markdown at the start of a line
works as well:

| Type | Get |
|---|---|
| `# ` | a heading (`## ` for a smaller one) |
| `- ` | a bullet list |
| `1. ` | a numbered list |
| `[] ` | a checkbox |
| `> ` | a quote |
| ```` ``` ```` | a code block |
| `---` | a dividing line |

Undo takes back your own changes, and never somebody else's.

## Without a connection

If the connection drops, keep the document open and keep typing. The browser stores your changes on your
device, and sends them when the connection is back.

Don't reload while you are offline: the page can't load the editor without the server. Your changes are
still on the device then. They are sent when you open the document again with a connection.

## Versions

vitrine saves a version after 20 seconds without a change, or every 5 minutes if people keep typing.
**History** lists these versions, and you can restore each of them.

Search and shared fixed versions also use the saved version. They can be that much behind the text you
see.

## Interactive parts

An **embed** is a small piece of HTML that runs inside a live document, such as a slider or a chart. It is
written as a code block with the language `embed`. This text about compound interest has a slider for the
rate:

````markdown
Put 1,000 in the bank at 5%, and after 20 years you have 2,653. Try other rates:

```embed
<label>Rate <input id=r type=range min=0 max=15 value=5></label> <b id=o></b>
<script>
  r.oninput = () => o.textContent = (1000 * (1 + r.value / 100) ** 20).toFixed(0);
  r.oninput();
</script>
```
````

Readers see the slider, and not the code. Click `</>`, or move the cursor into the block, to see and change the code.

An embed can't read the document around it, and can load things only from
[the sites that the server allows](pages.md#libraries). It remembers nothing: after a reload it starts
over.

A bug in an embed can freeze the whole document, because the browser runs both together. If that happens,
close the tab and open the link with `?embeds=0` at the end. All embeds then show as code, and you can fix
or delete the bad one.

A code block with the language `mermaid` shows a [Mermaid](https://mermaid.js.org) diagram.

## What it can't hold

Tables and images. If an agent sends markdown with a table, each row becomes a paragraph, and an image
becomes a link. A table can go in an embed. A text with many of them is better as a [markdown
document](markdown-documents.md).

The limit is about a million characters.

## How an agent changes it

An agent reads the document as a list of blocks. A block is a paragraph, a heading or a list item, and each
one has an id. With the `update` tool the agent then sends steps:

```json
[{"op": "replace", "find": "2,653", "with": "2,653.30"},
 {"op": "insert", "after": "sk2m9x4q1.7", "markdown": "The *rate* matters more than the time."}]
```

Everything that the steps don't mention stays as it is, including what people typed since the agent read the
document.

To replace a whole block, the agent must also say what it read: a checksum of the block, or the
[rev](../concepts.md#live-changes) of its read. If somebody changed the block since, vitrine refuses, and shows
the agent the block as it is now. An agent can overwrite it anyway, but only by asking for that (`force`).

How vitrine combines edits that are made at the same time is explained in [Live documents, inside](../internals/live.md).
