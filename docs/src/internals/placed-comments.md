# A page's own place for its comments

With `<live-comments></live-comments>` a page says where its comments go. [A place for comments](../using/placed-comments.md) shows
what that is for.

Code: `web/place.js` (in the frame), and the part "the page's own place for its comments" of `web/static/shell.js`. The server adds
`place.js` to pages that name the element, or that have files (`placeJS` in `views.go`).

## The comments are not in the page

The page's scripts must not [read or write comments](page-comments.md#why-the-words-are-not-in-the-page). Anything inside the page
could be read by them. A frame inside the page could not, but pages may have no frames: each would bring back what the
[sandbox](overview.md#the-sandbox) takes away.

So the element stays empty. The viewer lays its own list over the frame, exactly where the element is. It is the same list that
the panel has (`#notesBody`), moved to another place.

```mermaid
sequenceDiagram
  participant P as page (place.js)
  participant V as viewer (shell.js)
  P->>V: I have a place
  V->>P: 3 threads, none open, 420 px high
  Note over P: sets data-count, makes room
  P->>V: it is here, this big, in these colours
  Note over V: draws the threads there
```

The page learns how many threads there are, whether one is open and how high they are. It knew about as much before, from the marks.

## Where it is

`place.js` measures the element after anything that may have moved it: each frame for half a second, and otherwise about twice a
second. It sends

- the room for the threads, and the part of it that can be seen: not what a scrolled box cuts off, or what an element with a
  background covers, such as a dialog;
- for `layout="margin"`, how far down the words or the element of each thread are;
- colours, font and sizes, worked out from the element's CSS.

A spacer in the element has the height of the threads, so the page's layout makes room for them.

The wheel over a thread goes to the viewer and not to the page. If there is nothing to scroll in the thread, the viewer passes it on.

## Panel or place

The viewer tells the page what there is to show, waits for the answer, and then decides:

- The element shows and is at least 180 × 60 px: the threads go there.
- It doesn't, and somebody asked for the comments: the panel opens.
- It doesn't, and nobody asked: only the marks show.

The open panel makes the page narrower. A page that has its place only when it is narrow would then get it, the panel would close,
the page would be wide again, and so on. So once the panel is open it stays, until it is closed or the window gets another width.

## What a page can't do

What the page sends is a hint, as everywhere. The viewer takes numbers and colours from it, and no CSS.

- **Hide words.** You should know what you answer to. The background is always solid, and a text colour that can't be read on it is
  replaced.
- **Steal a click.** A page could move its place under the pointer just when you press. Buttons don't react in the first quarter of a
  second after the place moved.
- **Leave its frame.** The threads are cut off at the frame's edge.

## Limits

- The threads follow a scrolling page a moment late, because the two are drawn apart. A place that stays where it is, such as a
  shelf, doesn't show this.
- Fonts that the page loads are not there for the threads.
- A rotated element gets threads that are not rotated.
- On a touch screen, a page scrolled with a finger on a thread stops when the finger lifts.
- Not tested on real phones, or with screen readers.

## Tests

`e2e/placed_comments_test.py`, and `TestPlaceJS` in `views_test.go`.
