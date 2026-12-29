# Text people can edit

On an HTML page the agent writes everything, including the words. To fix a typo you would have to ask the agent.

A **box** changes that. The agent puts it in the page where the text should be:

```html
<h1>Our trip</h1>
<live-text flow="story"></live-text>
```

People with edit access can write in the box, several at once, as in a [live document](live-documents.md). Everybody else sees
the text change, and can comment on it with *interact* access.

The text itself is not in the HTML. The agent passes it separately, as markdown:

```json
{"title": "Our trip",
 "html": "<h1>Our trip</h1><live-text flow='story'></live-text>",
 "flows": {"story": "We left on **Monday**."}}
```

vitrine keeps the two apart. When the agent replaces the HTML with a new design, the text and its comments stay. If somebody is
typing at that moment, the new design waits until they pause.

## One text in several boxes

`flow` is the name of the text. Boxes with the same name share one text: it fills the first box and goes on in the next.

```html
<live-text flow="story" style="height: 300px"></live-text>
<img src="photo.jpg">
<live-text flow="story"></live-text>
```

Where the text breaks depends on the screen. On a phone the first box holds fewer words, and more of them move to the second.

The second box has no height, so it grows with the text. If the last box does have a height and the text is too long, it shows
how much is left, for example "+ 120 words". Click that to read the rest.

If a new design has no box for a text, the text is not deleted. It shows again when a box with its name is back.

## What the text can hold

The same as a live document, but no embeds. Images, charts and tables go in the page around the boxes.

## For agents

The `guide` tool explains boxes to agents under the topic `flows`. It covers sizes, columns, slides, phones, and text in round
shapes. How the text gets from box to box is in [Live text in pages](../internals/flows.md).
