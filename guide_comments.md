# comments — a place in your layout for what people say

People with interact access comment on the words of a `<live-text>` and on any element. By default
the threads show in a panel of the viewer, beside the page. Put `<live-comments></live-comments>` in
the HTML and they show there instead: you choose where, how big, and when. You write no script
for it. People read, write, answer and resolve right there.

It is a place, not content: the viewer draws the threads over it, and your scripts can't read or
change them. Leave it empty. Style the element itself (position, size, padding, background, border,
shadow) with any CSS except transforms that rotate. Read the threads with `read`, not from the page.

**When it shows.** The element takes no room until there is something to show. Then it has attributes,
which your CSS can use on it and, with `:has()`, on the rest of the page:
- `data-count="3"`: how many threads show. Absent when there are none, or the reader hid them.
- `data-active`: a thread is open, one is being written, or the reader pressed the Comments button.
`live-comments:not([data-active]) { display: none }` makes one that comes only when it is needed;
`body:has(live-comments[data-count]) main { margin-right: 320px }` makes room for it.
Where your CSS hides it, the commented words are still marked and the viewer's panel opens instead.

**How the threads lie in it:** the `layout` attribute.
- none: one below the other. As high as they are; with a `max-height` or a fixed height they scroll.
- `layout="margin"`: each beside the words or element it is on, as in a word processor. Give it a
  column as tall as the text, right next to it.
- `layout="row"`: side by side, scrolling sideways.

**Pick by the page:**
- Something to read (article, report, story, magazine page): a margin, about 280px wide. The best
  default when there is room beside the text.
- Dashboard, app, wide canvas: a sidebar that stays in sight, or an overlay in a corner if every pixel is taken.
- Slides, a poster, a map: an overlay, or a shelf at the bottom.
- A phone: no room for a margin. Hide it there (the viewer's panel does it), or make it a shelf.
If the user says how they want comments to look, do that. One element is enough; with several, the
first one that is visible is used, so a page can have one for wide and one for narrow screens.

Margin:

    <div class="sheet"><live-text flow="story"></live-text><live-comments layout="margin"></live-comments></div>
    .sheet { display: grid; grid-template-columns: minmax(0, 680px) 280px; gap: 40px; justify-content: center }
    .sheet:not(:has(live-comments[data-count], live-comments[data-active])) { grid-template-columns: minmax(0, 680px) }
    @media (max-width: 900px) { .sheet { display: block } live-comments { display: none } }

(Don't set `align-items: start` on that grid: the place has to be as tall as the text.)

Shelf at the bottom (last in the body):

    live-comments { position: sticky; bottom: 0; max-height: 300px; padding: 12px 16px; background: #fff; border-top: 1px solid #ddd }
    <live-comments layout="row"></live-comments>

Sidebar that stays in sight (in a grid or flex row next to the content):

    live-comments { position: sticky; top: 16px; align-self: start; width: 300px; max-height: calc(100dvh - 32px) }
    @media (max-width: 900px) { live-comments { display: none } }

Overlay, only while a thread is open:

    live-comments { position: fixed; right: 16px; bottom: 16px; width: min(320px, calc(100vw - 32px)); max-height: 60dvh;
      padding: 12px; border-radius: 14px; background: #fff; box-shadow: 0 8px 40px rgb(0 0 0 / .25) }
    live-comments:not([data-active]) { display: none }

**Colours and type.** The threads take the element's font, font size (13 to 19px) and text colour, and
the colour behind it. A font the page loads is not available to them: they use the next one in
your font-family, so name a good fallback. To tune them, set on the element:
`--comment-background`, `--comment-color`, `--comment-border`, `--comment-accent` (buttons, the open
thread), `--comment-radius`, `--comment-gap` (lengths in px). Text that could not be read on its
background is drawn in black or white.

**Size.** At least 180px wide and 60px high, or the viewer's panel is used; 260 to 340px reads best, and
a shelf needs about 300px of height to answer in.

Anything of yours with a background that is drawn over the place (a dialog, a bar that stays at the top)
covers the threads too, if its `z-index` puts it above the element.
