# Live text in pages

An HTML page can have boxes with text that people edit together:

```html
<live-text flow="story"></live-text>
```

[Text people can edit](../using/live-text.md) shows what it is for. The mechanism below builds on [Live
documents](live.md).

Code: `flows.go` (storage and versions), `live.go` (the server's copy), `web/live_core.js` (the text and its
editor), `web/flow.js` (the boxes), `web/static/shell.js` (the viewer's part).

## Words

- A **flow** is one text. It is the same as a live document: characters with ids, and operations that the
  server puts in order.
- A **box** is one `<live-text>` element. It shows a part of a flow.
- **Overset** text is what is left over when all boxes are full.

Boxes with the same `flow` name show one text, in the order of the HTML, or of their `order` attributes. A
name has 1 to 48 letters, digits, `_` and `-`, and starts with a letter or digit. Without a name it is `text`.
A page can have 50 flows.

## Rules

1. **The page owns the layout, the flow owns the words.** They are stored apart. An agent can replace the
   HTML, and the words and comments stay.
2. **Where a box ends is never stored.** Each screen works it out. A phone and a wide screen break the same
   text in different places.
3. **A box with a height takes what fits. A box without one takes all the text that is left.**
4. **Text that fits nowhere is announced.** The last box says "+ 120 words". The page gets an `overset` event
   and can add a box.

## Storage

A flow is stored like a live document, under the key `<artifact id>/<flow>`. Artifact ids have no slash, so the
two can't be mixed up.

A **version** of a page is its HTML, plus the words of each flow as markdown. A new one is saved at quiet
moments, as for a live document, and right before new HTML. In most of these versions only words changed:

- **Space.** Such a version stores no HTML. It uses that of the version before it (`htmlVersion`). And the
  `flows` table has a row only if that flow changed.
- **Agents.** An agent that read version 5 may want to change the HTML while people typed versions 6 and 7.
  That is no conflict, so the change is accepted. To replace a flow's *words*, an agent has to name the rev it
  read, as for a live document.

**Restore** brings back the HTML and the words together, or nothing if something fails. The words change by
operations, so those that are the same keep their ids and comments. A flow that the old version didn't have
keeps its words.

**A flow starts** with the first version that has a box for it. `create` can give it its first words.

**A flow is never deleted** as long as its page exists. If a new version has no box for it, it is *unplaced*:
it shows nowhere, and only people who may edit can read it. The agent is told, and the History panel links to
its words. When a box with its name comes back, so does the text. A page can have used 500 names in total.

Search finds a page by the words in its placed flows. Duplicate copies the words of the version that is shown.
Giving more people access saves the unsaved edits as a version first, for the [same reason as with live
documents](live-storage.md#who-may-see-deleted-text).

## From box to box

The text has to stop where a box is full, and go on in the next one. Where that is depends on fonts, line heights,
hyphenation and images in the box, and only the browser knows it. `flow.js` lets the browser find the place, with a
feature that already splits text: CSS columns.

1. Each box is made a container with columns, and only its first column can be seen.
2. All the text from the end of the last box on is put in.
3. The browser moves what doesn't fit into the second column, out of sight.
4. The first character in the second column is where the box ends. Finding it takes about a dozen
   measurements (a binary search).
5. The next box starts there.

Floats, shapes, rotated boxes and several columns need no code of their own, because the browser does the splitting.

Line breaks (`<br>`) are an exception. Chrome always says that they are in the first column. So a break counts
as being on the line of the letter before it, and each break after that as one more line.

When someone types, the work starts at the box before the change. It stops at the first box that still ends
where it did.

## One editor in several boxes

A flow has one state (ProseMirror), so there is one text, one selection and one undo history. It has one view for
each box. Every view has the *whole* text and hides all but its own part. The words really are inside each box, and the
page's CSS applies to them.

For the browser, each box is a text field of its own. `flow.js` adds what is missing
between them: arrow keys, Backspace and Delete across a break, selecting from one box to another, and typing or
pasting over such a selection.

Browsers behave in ways here that `flow.js` has to work around:

- **Half a paragraph disappears.** A paragraph that is cut in two is whole in both boxes, with a part hidden in
  each. If you press Backspace next to the hidden part, Chrome and Safari delete it too. An empty image without a size
  stands between the two (`fence`), and there the browser stops.
- **Input methods** (for Chinese or Japanese, for example) have the same problem with a selection over several
  boxes. That selection is deleted before the input method starts.
- **The last letter of a box.** Firefox also deletes the line break, and Safari does nothing. There `flow.js` does
  the work itself, in the text and not in the page (`erase`, `lineEnd`).

For people who can't edit, the boxes are not text fields. Selecting and copying is then left to the browser.

The page's own keyboard shortcuts don't hear what is typed in a box. The page's CSS wins over the built-in styles
of a box, except for the few that the measuring needs.

## Before the connection is there

The server puts the words of the version shown into the page, along with the editor script (`flowJS` in
`views.go`, about 75 KB compressed). These words show until the connection is up, in old versions, and on the bare
page.

## New HTML while someone types

If only words changed, nothing has to load. The words have already arrived live, and the viewer just counts up the
version.

New HTML has to load, and loading a page would throw away the cursor and the last key presses. The viewer
therefore prepares the new page before it removes the old one (`loadNext` in `shell.js`):

1. It loads the new version in a second frame that can't be seen. The old page goes on working.
2. When the new page has its texts, the viewer asks the old one four times a second whether it can go (`park`).
3. The old page says yes when the server has confirmed all edits, and nobody has typed for 1.2 seconds or is
   using an input method. From then on it takes no edits. It also says where the cursor is, by the ids of the
   letters.
4. The viewer swaps the frames, and the new page puts the cursor back.

No key press is lost. The undo history does start again, and so does everything the page kept in its own
variables.

What can go wrong:

- **The new page doesn't load.** A page that works says hello to the viewer first. If there is no hello, it is the
  browser's error page. The old page stays, and the viewer tries again, waiting longer each time.
- **The new page doesn't get its texts** in ten seconds, or **the old one doesn't answer** for five. Then the viewer
  doesn't wait any longer.
- **An even newer version comes** while the old page is making room. The viewer tells the old page to go on
  (`unpark`).
- **Someone types without a break.** After a minute the viewer shows "New version", and a click loads it.

While the new page can't be seen, its `claude.use()` waits. The frame is `inert`, so it can't take the focus. In
Firefox a script still could, so there it is also `visibility: hidden`.

## Offline

This works as for a live document: edits are kept on the device and sent later, and a line at the bottom of the page says
so. It differs in this:

- When the page opens again, the text always comes from the server. From the stored copy only the unsent edits are
  used. The copy doesn't contain what deleted words said.
- People who can only read get no stored copy. A page's script could put edits into it, and they would be sent if
  that person got edit access later.

## Comments

A comment on the words of a flow stores the ids of its first and last letter, [as in a live
document](live-comments.md), plus the name of the flow. It can start in one box and end in another. It stays
when the words move to another box or the layout is replaced. While the flow is unplaced it shows as gone.

You write the comment in the viewer's panel and not in the page. The page only says which letters are selected. The
server reads the words itself. If they are not the ones that the page showed in the panel, the server refuses the
comment and the panel shows the right ones. Otherwise a page could make you comment on words that you didn't see.

While your comments panel is open, commented words are highlighted, and a click on them opens the thread. Others see
no highlights until they open theirs.

You can also comment on the box itself, [like on any element](page-comments.md).

## What the page's script can do

The boxes are next to the page's own scripts. Somebody with edit access wrote those, and vitrine doesn't trust them.

| The page's script | Why |
|---|---|
| can read the flows of the page | so can everyone who sees the page. It gets no unplaced flows. (An old version that an editor has open keeps the flows it has boxes for.) |
| gets no deleted text | it gets the ids of deleted letters, and not the letters |
| gets no names | another person's cursor has a colour and a random id. Names come only if the page declared `user` with `profile`. An agent's cursor says "Agent" |
| can edit the flows of this page as the person looking | if that person may edit. It is the same with stored data. The edits count as that person's |
| can't write comments | only the viewer can. The page can ask for a comment on some words, but not while someone is writing one |
| can fill the browser's storage for vitrine | the same is true for stored data |

## Limits

- Everything in [Limits](live-limits.md) holds for each flow.
- **Phones are tested least.** The tests use desktop browsers. Phone keyboards change text in their own ways, and
  selecting by touch stops at the edge of a box.
- **Screen readers** read a paragraph that is cut in two as two text fields. The boxes are labelled "part 2 of 5". If
  `order` puts a box elsewhere than its place in the HTML, it is read at the wrong place.
- **No tables, pictures or embeds** in the text. A picture in the page can't move along with a paragraph.
- **Boxes are not balanced.** The first box is filled before the second. (Columns in one box do end at the same
  height.)
- **Long texts in many boxes get slow,** because every view takes every change. With 12,000 words in 90 boxes, a key
  press takes 30 to 50 ms.
- **Agents can't see whether the text fits.** That depends on the screen.
- **A saved copy has no words.** `/a/<id>/source?download=1` gives the HTML, and `/a/<id>/source?flow=<name>` the
  words of one flow.
- **Printing** was not looked at.

## Tests

- `flows_test.go`: storage, versions, access, and what a page's frame gets.
- `e2e/flow_engine_test.py`: the boxes, with a simulated viewer and server. Two people make random edits. After every
  few rounds the test checks that both copies are the same as the server's, that each letter shows in exactly one box,
  and that the fast layout gives the same result as one from the start.
- `e2e/flows_test.py`: the real viewer and server.
