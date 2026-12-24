# Flows: live text inside a page

An HTML page can hold text that people edit together, comment on, and that
runs from one box of the page to the next. The agent that writes the page
decides where the boxes are and how they look. The people who read it write
the words.

    <live-text flow="story"></live-text>

This page explains how that works, what it promises, and where its limits
are. What an agent needs to know to use it is in `guide_flows.md` (the
`flows` topic of the `guide` tool). The code is in `flows.go` (storage and
versions), `live.go` (the server's copy, shared with live documents),
`web/live_core.js` (the text and its editor, also shared), `web/flow.js` (the
boxes) and `web/static/shell.js` (the viewer's side: messages, comments,
changing the page).

## Three words

- A **flow** is one text. It is the same thing as a live document
  (`docs/live.md`): a list of characters that each keep their id for good,
  and changes that the server puts in one order.
- A **box** is one `<live-text>` element. It shows a part of a flow.
- **Overset** text is what is left over when all boxes are full.

A page names its flows by the `flow` attribute: 1 to 48 letters, digits, `_`
and `-`, the first a letter or digit; without one the name is `text`. Boxes with the same name are one
text, in the order of the HTML, or of their `order` attributes. A page has at
most 50 flows.

## The rules

1. **The page owns the layout, the flow owns the words.** They are stored
   apart and change apart. An agent can replace the whole HTML, and the
   words, the comments and people's edits stay.
2. **Where a box ends is never stored.** Each screen measures it. A phone
   and a wide screen break the same text in different places.
3. **A box with a height takes what fits. A box without one takes all the
   text that is left.**
4. **Text that fits nowhere is announced.** The last box says "+ 120 words".
   A click there goes to them: the box scrolls for as long as someone is in
   that text. The page hears an `overset` event, and can add a box.

## Storage

A flow is stored as a live document is, in `live_ops` and `live_snaps`, under
the key `<artifact id>/<flow>`. Artifact ids have no slash, so the two can't
clash.

A **version** of a page is its HTML and the words of each flow, as markdown.
People's typing makes versions at the same quiet moments as on a live
document, and right before new HTML, so that a version has the words that were on
the page then. Two rules keep that cheap and out of the way:

- A version where only words changed has no HTML of its own (an empty blob in
  `versions`): it has the HTML of the version before it (`htmlVersion`). The
  `flows` table has a row only for the versions that changed that flow.
- Such a version doesn't make an agent's `base_version` stale: an `edit` or
  `rewrite` of the HTML based on a version since which only words changed is
  taken. (`rewrite` of a flow's words takes the rev of the read, as on a live
  document.)

A **restore** brings back the HTML and the words of that version, as one new
version: all of it, or nothing if something fails. The words are changed by operations, so those that are the same in
both keep their ids and their comments. A flow that the old version didn't have
keeps its words.

**A flow starts** with the first version whose HTML names it. `create` takes
the first words (`flows: {"story": "# Title…"}`). **It is never deleted** while
its page exists: when a later version has no box for it, it is *unplaced*. It
then shows nowhere and only people with edit access can read it. `edit`
and `rewrite` tell the agent, `read` lists it, and the viewer's History panel
has a link to its words. When a box with that name comes back, so does
the text. A page may have 50 flows at a time, and 500 names in all.

Search finds a page by the words of its placed flows. Duplicate copies the
words of the version shown. Making access wider first saves the unsaved edits as
a version, as for live documents, so that text deleted before that can't be
read in the newest version.

## In the page

The server adds the editor to pages that have a `<live-text>` in the version
shown (`flowJS` in `views.go`), with the words as that version has them. These
are what shows in an older version, on the bare page (`/raw`) and until the
connection is there. The script is about 75 KB compressed, written into the page.

`web/live_core.js` is what a flow and a live document share: the two copies of
the text (confirmed and local), sending and receiving, merging, the schema, the
keyboard and markdown shortcuts, undo, and what is kept on the device.
`web/live.js` puts one editor around it, with a toolbar and embeds.
`web/flow.js` puts one editor in each box.

### How the text gets from box to box

For each box, in order: show the text from where the last box ended, find the
first character that doesn't fit, and start the next box there.

Only the browser knows where lines break, so it is asked. CSS columns already
split text: each box is a column container with one column to see, and what
doesn't fit goes by itself into a second one, out of sight. The first
character found there is where the box ends (a binary search, about a
dozen measurements). So fonts, hyphenation, floats, shapes, rotation and columns in
the page's CSS work without code for each.

A line break (`<br>`) is not asked: Chrome says it is in the first column wherever
it is. It counts as being on the line of the letter before it, and each break after
that as one line more.

When someone types, the work starts at the box before the change, and stops at
the first box that ends where it ended before.

### One editor, several boxes

A flow has one editor state (ProseMirror) and one view for each box. Every
view has the whole text and hides all but its own part. So there is one text,
one selection and one undo history, and the words really are inside each box,
where the page's CSS reaches them.

The browser takes each box for an editor of its own. `flow.js` adds what is
missing between them: arrow keys, Backspace and Delete over a break, selecting
from box to box by mouse and keyboard, and typing, pasting or an input method
over such a selection.

A paragraph cut in two is whole in both boxes, with a part hidden in each. Next to a
hidden part Chrome and Safari delete that as well: one Backspace, and half a
paragraph is gone. So an empty picture without a size stands between the two
(`fence`), and they stop there. An input method over a selection of several boxes
starts with that selection already deleted, for the same reason.

At the last letter of a box each browser does something else: Firefox deletes the
line break too, Safari does nothing. There `flow.js` deletes and types itself, in
the text and not in the page (`erase`, `lineEnd`).

For who can't edit, the boxes are not text fields at all. Selecting and copying
over several boxes is then the browser's own.

What is typed in a box is not heard by the page's own keyboard shortcuts.
Styles of the element sit in a CSS layer, so any rule of the page beats them, but for
the few that make the measuring work.

### A new version while someone types

A version where only words changed loads nothing: the words came live, and
the viewer only counts up its version number.

A version with new HTML has to load. If the page shown has live texts, the viewer
loads the new one in a second frame, unseen, on top of the old, which goes on
working (`loadNext` in `shell.js`). When the new page has joined its texts, the
viewer asks the old one, four times a second, whether it can go (`park`). It
says yes once every edit is confirmed by the server and nobody has typed for
1.2 seconds, or used an input method. It then takes no more edits, and says where
the caret is, by the ids of the letters. The viewer swaps the frames and
the new page puts the caret back.

So no key is lost and the caret stays. The undo history is: it starts afresh
in the new page. What else the page had in its own variables is lost too, as
at any reload.

What can go wrong on the way:

- The new page doesn't load. It says hello to the viewer before anything else, so
  one that doesn't is the browser's error page. The old page stays, and the viewer
  tries again, after a longer time each time.
- Its texts aren't there after ten seconds, or the old page doesn't answer for
  five (its scripts are stuck). Then it isn't waited for any longer.
- A newer version comes while the old page is making place. The viewer tells the
  old page to go on (`unpark`).
- Someone types for a long time, or the page's scripts never say yes. After a minute
  the viewer shows "New version", and a click loads it. The new page's
  `claude.use()` waits for as long as it is unseen.

The unseen frame is `inert`, so that it can't take the focus. In Firefox
a script in such a frame still can, so there it is also `visibility: hidden`.

## Offline

As on a live document: edits are kept on the device, by the viewer, per flow, and
sent when the connection is back. A line at the bottom of the page says so.
The copy on the device goes to whatever version of the page is shown next, so it
is kept without what deleted words said. When the page opens again, the text comes
whole from the server, whatever the copy says: only the edits it had not sent yet are
used. Who can only read keeps no copy: a page's scripts could put edits into it, and
those would be sent once this person may edit.

## Comments

A comment on words of a flow holds on to its first and last letter, by their
ids, as on a live document (see "Comments" in `docs/live.md`), with the flow's
name in `comments.flow`. It can start in one box and end in another. It stays
on its words when they move to another box, when the layout is replaced, and while
the flow is unplaced (it shows as gone then).

The person writes it in the viewer's panel, not in the page: the frame only says
which letters are selected (`note`), and the server reads the words itself. The panel
shows the words as the frame gave them. If the server finds others, it refuses the
comment and the panel shows the right ones: nobody agrees to words they didn't see.
While the panel is open the page marks the words that have threads, with the CSS
Highlight API, and a click on them opens the thread. Other people's pages stay
unmarked until they open the panel.

The box as an element can have a comment too, as any element of a page
(`docs/comments.md`): picking anywhere in a box takes the box.

## Who may do what

People with edit access write. Everyone else who sees the page reads the words as
they change, and with interact access comments.

The boxes are in the page's own frame, next to the page's scripts. Whoever can edit
the page wrote those, and vitrine doesn't trust them. So:

- **They can read the page's flows.** Whoever sees the page can too. They get no
  others: not the unplaced ones either, when an editor is looking. (An older version
  that an editor still has open keeps the flows it has boxes for.)
- **They don't get deleted text**, whoever is looking: the frame gets the ids of
  deleted letters, not the letters. (The editor of a live document, which
  vitrine wrote, does get them for people who may edit.)
- **They don't get names.** Someone else's caret has a colour and a random id for
  that visit. The name is sent only to a page that declared `user` with the
  `profile` scope. An agent's caret says "Agent".
- **They can edit the flows as the person looking**, if that person may edit, as they
  already can write `db` documents. The server takes edits only for flows of
  this page.
- **They can't write comments.** Only the viewer around the frame can. A page can
  ask for a comment on some words, as its Comment button does, but not while
  someone is writing one.
- **They can fill the browser's storage** for vitrine with copies, as they can with
  `db` snapshots.

## Limits

- **One replica**, the size limits and the rates of live documents apply to each flow
  (`docs/live.md`).
- **Phones are the least tested part.** The tests use desktop browsers. Phone keyboards
  change text in their own ways, and the selection handles belong to one box, so
  selecting by touch stops at its edge.
- **Screen readers** hear a paragraph that is cut by a break as two text fields. The
  boxes are labelled "part 2 of 5". If `order` puts a box elsewhere than its place
  in the HTML, they hear it in the wrong place.
- **No tables, pictures or embeds** in the text. They go in the page, in or between the
  boxes. A picture can't move along with a paragraph.
- **Boxes aren't balanced.** The text fills them in order. (The columns in one box
  end at one height.)
- **Long texts in many boxes.** Every box's view takes every change, seen or not: in
  a text of 12,000 words in 90 boxes a key press takes 30 to 50 ms. Boxes out of sight could
  wait until the typing pauses.
- **Agents can't see the fit.** How much text is left over depends on the screen, and
  nothing tells the agent.
- **A saved copy** (`/a/<id>/source?download=1`) has the HTML without the words: each
  flow's markdown is at `/a/<id>/source?flow=<name>`.
- **Print** wasn't looked at.
- **Attribution.** Edits a page's script makes in someone's name are stored as that
  person's.

## Tests

- `flows_test.go`: storage, versions, permissions, what goes to a page's frame.
- `e2e/flow_engine_test.py`: the boxes, against a simulated viewer and server, by keys, mouse and
  random edits of two people. After every few rounds it checks that both copies equal the
  server's, that each letter shows in exactly one box, and that the quick layout ends where
  one from scratch does.
- `e2e/flows_test.py`: the real viewer and server: writing together, versions,
  changing the page while someone types, readers, comments, offline, unplaced flows.
