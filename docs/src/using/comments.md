# Comments

To comment you must be signed in and have the commenter, interactor or editor level. People with only the viewer level don't see
comments.

**On text**, select some words and click **Comment**. This works in live documents, in markdown documents and in the text boxes
of a page.

**On a page**, open the comments panel and click **Comment on an element**. The element under the pointer gets an outline. Press ↑
to choose the larger element around it, ↓ to go back, and Esc to stop. Click, and write your comment in the panel.

A page can also [show its comments in its own layout](placed-comments.md), for example in a margin beside the text. The panel then
stays closed.

A comment and its replies are a **thread**. Everybody who may comment sees it immediately. The person who started a thread, and
people with edit access, can **resolve** it. It is then hidden, and **Show resolved** brings it back.

If you click commented words, their thread opens. If several threads are on them, click again for the next one. When the words are
also a link, Ctrl-click or Cmd-click opens the link.

## When the text changes

You comment on "Penguins are fast", and then the text around it is rewritten. vitrine follows your words through each change, so
that the comment stays with them and doesn't jump to the same words elsewhere. How well that works depends on the kind of
artifact.

**In a live document** vitrine knows every character. If a paragraph is added above, your comment moves down with its words. If
somebody adds a word in the middle, it is included. If somebody deletes "Penguins are fast", the thread is marked as removed,
and shows the words it was about. If an agent rewrites the whole document and your words are in the new text too, the comment
stays on them, as long as it is clear which words they are.

**In a markdown document** an agent sends a new text, and vitrine compares it with the old one. If the paragraph moved, the comment
moves with it. If the words were replaced, the comment is on the new words and says what the old ones were. If the paragraph is
gone, the thread is marked as removed. Where the same paragraph occurs twice, vitrine can take one for the other.

**On a page** the comment belongs to an element. The element carries the comment's id in the page's HTML, and agents are told to
keep it there. If an agent removes the element, vitrine tells the agent which comments lost their place.

## What an agent sees

When an agent reads an HTML page, it gets the open comments with it, except those whose element or words are gone. You can comment
on five things in a dashboard and then tell the agent to go through the comments. An agent of somebody who may only view the page
doesn't get them.

This doesn't work for documents yet. There you have to tell the agent what the comments say, or edit the text yourself.
