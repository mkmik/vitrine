# Embeds

An embed is a widget in a live document, such as a slider that changes a chart. For the document it is an ordinary
code block with the language `embed`. Storage, operations and versions know nothing about it. Only the editor shows it
in another way.

`mermaid` blocks work the same: the editor wraps the diagram in HTML that loads Mermaid from jsDelivr. If that site is
not on the server's list, diagrams show as code.

Code: `embedView` in `web/live.js`, and the page `/c/embed`.

## Its own sandbox

The HTML of an embed was written by somebody else, and must not reach the document or the viewer. Each embed runs in a
frame of its own:

1. The editor makes a sandboxed frame with the address `/c/embed`. This is always the same, almost empty page.
2. The page asks the editor for the HTML, and writes it into itself.
3. It reports its height, and the editor makes the frame that high, up to 4000 pixels.

The frame has the rules of an HTML page: only sites on the server's list, and the same
[hardening](overview.md#the-sandbox). An embed can send messages to other embeds, as any frame can, but can't read their
code.

Content that is as high as its window would grow forever: the frame gets higher, so the content does, so the frame does.
The page doesn't report changes that only follow the frame's own height.

## Waiting for the server

Embeds don't start until the server's copy of the document has arrived. The copy that the browser kept from the last visit
may hold an embed that somebody removed or fixed since. Without a connection they start after 3 seconds.

## Editing the code

The code is hidden unless the cursor is in the block or somebody clicked `</>`. On touch screens that button is always
visible.

The browser's cursor jumps over hidden text, which would make the code unreachable by keyboard. The editor handles these
keys itself:

- The arrow keys step into the code. If the document starts or ends with an embed, they make an empty paragraph there.
- Backspace and Delete never join text with an embed's code. They step into or out of the code, and remove only an empty
  paragraph next to it.

While somebody types, the widget is drawn again 0.6 seconds after the last key, and starts over. It gets a new frame each
time, because a new address in the old frame would add a step to the browser's back button.

An embed in a list item shows as code, and so does one in a saved version. The words of an embed's code can't be commented
on.

## Pasting

HTML copied from another website can contain an embed that you don't see. If it were pasted as an embed, it would run for
everybody who reads the document. Only what was copied in this editor stays an embed. From elsewhere it comes in as code.

## Keyboard focus

If an embed could take the keyboard focus while you write, your next letters would go to the embed. But if you click a
slider in an embed, you do want to move it with the arrow keys.

The rule is that an embed gets the focus only when the reader presses in it or tabs into it. Before the embed's code runs,
the page `/c/embed` replaces `focus()` and similar functions with versions that work only during a real press, or while the
frame has the focus. If the embed gets the focus in another way, such as the `click()` of a label, the editor takes it back.

The embed's code could claim a press that never happened. To rule that out, the editor sends a random key along with the
HTML. Before the embed's code runs, the page sets up a listener for the browser's own `pointerdown` event, and only this
listener knows the key. On a real press it sends the key to the editor. The embed's code never sees it.

Links in an embed are opened by the viewer, and only while the reader's focus is in the frame.

## An embed that never stops

Browsers run the embeds and the editor in one thread. An endless loop in an embed freezes the document, and in Firefox and
Safari the whole tab. Loading the page again runs the loop again.

With `?embeds=0` in the address every embed shows as code. This needs a new tab, after closing the stuck one. An agent can
also fix the block with `update`, or somebody can restore a version.

## Headers

The editor's policy lets it frame `/c/embed` and nothing else. `/c/embed` has no `frame-ancestors` rule: the editor is itself
in a sandboxed frame without a name, and no rule could name it. The browser asks for the page each time and usually hears "not
changed". After a restart of the server the policy may be another one, and the browser then gets it.
