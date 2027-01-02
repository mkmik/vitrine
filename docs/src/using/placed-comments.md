# A place for comments

Comments on an HTML page normally show in a panel of the viewer, beside the page. A page can also have a place for them in its own
layout:

```html
<div class="sheet">
  <live-text flow="story"></live-text>
  <live-comments layout="margin"></live-comments>
</div>
```

You read, write, answer and resolve comments right there, and the panel stays closed. The place takes no room while there are no
comments.

The agent decides where the place is and how it looks, and you can tell it what you want:

- "Put the comments in the margin, next to the text they are about."
- "Show them on a shelf at the bottom."
- "Only show a comment when I click on the highlighted words."

## Showing and hiding

Commented words and elements are marked in the page. Click one to open its thread. **✕** and the **Comments** button hide the comments
and the marks, and the button brings them back.

Some pages have no room for comments on a phone and hide their place there. Then you get the panel, as on any other page.

## For agents

The `guide` tool explains this under the topic `comments`, with the CSS for a margin, a shelf, a sidebar and an overlay. How it works
is in [A page's own place for its comments](../internals/placed-comments.md).
