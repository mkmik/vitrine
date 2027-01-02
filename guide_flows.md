# flows — text people edit together, inside your page

`<live-text flow="story"></live-text>` is a box of editable text. Put as many as you
like anywhere in the page. Boxes with the same `flow` are one text: it fills the first box
(in the order of the HTML), goes on in the second, and so on. People edit it together, select
across boxes and comment on it. You write no script for any of that. Editors can write in it;
everyone else who sees the page reads it as it changes.

You own the layout, they own the words. Never put the text in the HTML: pass it as markdown.
- `create(html, flows: {"story": "# Title\n\nFirst paragraph…"})`: the page and its first words.
- `read(id)`: the HTML, and a list of its flows. `read(id, flow: "story")`: the words now, one line
  per block with its id, as a live document reads, with the open comments on them.
- `update(id, flow: "story", ops: […])`: changes words while people type, with the steps of a live
  document (topic live). `rewrite(id, flow: "story", markdown, base_version = the rev you read)`
  replaces them all; what stays the same keeps its comments.
- `edit` and `rewrite` without flow change the HTML only: text, comments and people's edits stay.
  The page people have open is changed for the new one at their next pause in typing.
- A new flow starts, empty, when the HTML names it: fill it with `update`.
- If you take a flow's last box out of the HTML, its words are kept but show nowhere (the answer
  says so, and read lists it as `unplaced`). Put a box with that name back to show them again.
- A name is 1 to 48 letters, digits, - and _ , the first a letter or digit; a page has at most 50 flows.
Don't design for exact words: people will change them.

**A box is a block element: place and style it with any CSS.** Grid, flex, absolute,
`transform`, padding, background, `column-count` (and `column-span: all` on a headline).
- A box with a height that doesn't depend on its text (`height`, `max-height`, `aspect-ratio`,
  a fixed grid row, `position: absolute` with top and bottom, 100% of a parent that has one)
  takes what fits, down to the last line that does. Text stays inside the padding. The box
  clips: put what sticks out (a balloon's tail, a badge) on an element around it.
- A box with no height grows, so it takes all the text that is left; its columns end at one
  height. Make the last box one of those, or some text may fit nowhere (the last box then
  says "+ 120 words", and scrolls while someone is at them).
- A box with `display: none` takes no text.
- Rule of thumb: 280 × 420px inside the padding holds about 110 words at 16px with line-height
  1.5. At twice the font size, a quarter of that. A circle holds about 70% of its square.
- People read the boxes in the order of the HTML, so let that match what the eye does: left to
  right, top to bottom. If the layout is irregular, number the boxes or draw a line between them.

**You decide what starts a box, by CSS:** `live-text h2 { break-before: page }` starts a new box
at each h2 (good for slides). `.headline :is(h1, h2, p) { break-after: page }` on a box without a
height makes a box that holds only the first block, usually the title, however long it is.
Without such rules a box ends at any line, and a heading always stays with the text after it.

**Style the text through its tags:** `live-text h1`, `h2`, `h3`, `p`, `blockquote`, `pre`, `code`,
`a`. Font and colour are inherited; margins are the browser's until you set them, and the
first block in a box has no top margin. A list item is a `p.li` that draws its own marker and
indent (with padding), so `live-text p` styles it too. `.dark h2` styles what is in that box; a
paragraph that goes over two boxes takes each one's style there. For `hyphens: auto` set `lang`,
and turn it off for headings. Selectors see the whole text, not the box: `live-text h1 + p` is
the paragraph after the title, wherever it lands, and `live-text h1 + p::first-letter` is a drop
cap. A paragraph that goes on in the next box gets no second indent or drop cap.

**Your own elements can sit inside a box,** before the text. Floats make the text run round them:
`<live-text flow="story"><figure class="round">…</figure></live-text>` with
`.round { float: right; shape-outside: circle() }`. To fill a round box with text, start it with
`<i class="l"></i><i class="r"></i>` and give it no padding, `border-radius: 50%` and this. The
height of the two is the height inside the box's border, in px (Firefox ignores 100% here):

    .l, .r { width: 50%; height: 400px }
    .l { float: left; shape-outside: polygon(0 0, 100% 0, 80% 1%, 61% 4%, 40% 10%, 20% 20%, 6% 33%, 0 50%, 6% 67%, 20% 80%, 40% 90%, 61% 96%, 80% 99%, 100% 100%, 0 100%) }
    .r { float: right; shape-outside: polygon(100% 0, 0 0, 20% 1%, 39% 4%, 60% 10%, 80% 20%, 94% 33%, 100% 50%, 94% 67%, 80% 80%, 60% 90%, 39% 96%, 20% 99%, 0 100%, 100% 100%) }

**Phones:** under about 700px either let the first box grow (`height: auto`) and hide the others,
or keep the boxes, make each fit 340px, and let the last one grow.

**Boxes the text doesn't reach** match `live-text[empty]`. Hide them, or what is around them:
`.slide:has(live-text[empty]) { display: none }`. They come back when there is text for them.
The first box is never empty, so there is always a place to write.

**More room when needed:** when text fits nowhere, an `overset` event bubbles from the last box.
Add one box per event; it comes again while text is left over (up to 20 times without a gain):
`deck.addEventListener('overset', e => { if (e.detail.words) deck.append(newSlide()) })`
(make the new slide from HTML, don't clone one that has text in it).

**What the text can hold:** what a live document can (headings, lists, tasks, quotes, code, links,
bold and so on), but no tables, pictures or embeds. Put those in the page, in or between the boxes.

**Several texts:** use several flow names (`story`, `sidebar`, `caption`). `order="2"` on a box
puts it elsewhere in its chain than its place in the HTML.

Everything else in the page is ordinary HTML: images, SVG, canvas, controls, scripts, inside a
box too. A script may move, resize, add or remove boxes, and the text follows. It must not read
or change the text itself. Your own keyboard shortcuts don't hear what is typed in a box. What the
page must remember goes in `db`, as in any page: a new version loads the page again.
