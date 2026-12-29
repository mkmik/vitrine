# The editor, and working offline

The editor is [ProseMirror](https://prosemirror.net), a library for text editors in the browser. It
is bundled into `web/pm.js` by `tools/pmbundle`.

Every block of the document is one node at the top level, lists too: a list item is a block with a
depth. That is the same shape as [the document itself](live.md#step-3-blocks), so translating between
them is simple.

`web/live.js` has the toolbar, embeds, cursors and comments. Everything else is in
`web/live_core.js`, because [live text in pages](flows.md) uses it as well.

## Others' edits, and undo

Undo must take back your own last change, and leave alone what others did in between. For that the
editor has to know exactly what was changed by whom.

Comparing the text before and after is not enough. When someone inserts an `l` next to your `l`, the two
look the same. Changes from others therefore come in by id:

- It is always clear which of two equal letters is yours.
- Two changes with text between them stay two changes. Undo still finds what you typed in between.
- Making a word bold comes in as a change of its marks, and not as new text. Undo still finds your
  word.

If an edit would make the document too big, the editor refuses all of it before sending. Otherwise the
server could take the delete of a replacement, and not its insert.

## The frame and the viewer

The editor runs in a sandboxed frame, like every artifact. It has no network and no storage. It sends
messages to the viewer around it (`shell.js`), and the viewer talks to the server and keeps the copy
on the device.

## Offline

The viewer keeps the document, and the edits that the server has not confirmed, in the browser's
database (IndexedDB).

- **The connection drops.** You keep typing. The edits go out when it is back.
- **You reload, or open the document, without a network.** This doesn't work, because the editor's own
  frame is not kept on the device. Your unsent edits are. They are sent when you open the document
  again with a network.
- **You reload, and only the live connection fails.** The editor loads, and shows the stored copy with
  your unsent edits. You can't type until the connection is back.

The copy is written one second after you stop typing (a quarter of a second when offline), when the
connection drops, and when the page closes. If the whole tab is closed while offline, the last quarter
of a second can be lost.

### Several tabs

You type offline in one tab and close it. Its edits are still in the browser's database. The next tab
that opens the document picks them up and sends them.

Two tabs might do this at the same time. To keep that safe, a stored edit never changes. When a tab
takes over the records of older tabs, it writes its own and deletes theirs in one step, and only if
they are still what it read.

A tab takes the newest 60 records at most, and only as long as they come from no more than 1023
sessions. The rest waits for the next visit.

### Another account

You type offline, and before the connection is back you sign in as someone else. Your edits must not
be sent in the other person's name. When the connection opens, the viewer first checks who is
signed in and what they may do. If that changed, it reloads the page before it sends anything.

If you may no longer edit, you see the document as it is on the server. Your edits stay on the device,
in case you get access again.

If the device has no room for the copy, the status line says so.
