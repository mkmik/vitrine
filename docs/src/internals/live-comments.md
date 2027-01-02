# Comments on live documents

[Every character has an id](live.md#step-2-give-each-character-an-id) that never changes, and deleted characters keep their
place. A comment stores two of these ids: the first and the last character of its words. Its words are what is between the two
now.

- Text typed **between** them belongs to the comment. The highlight grows, and the card says that the
  text changed and what it was.
- Text typed **right before or after** does not.
- If **all the words are deleted**, the comment is gone. Its card stays where the words were. Undo brings the text back, but as new
  characters, so the comment stays gone.
- If somebody **replaces the words**, it depends on the new text. When "Go" is replaced by "Get Go", its characters stay,
  and the comment with them. When it is replaced by "Stop", all characters are new, and the comment is gone. A rewrite by an agent
  and a restore work the same way. The rules are in [Rewrites keep what stays](live-storage.md#rewrites-keep-what-stays).

When you add a comment, the editor first waits until your own edits have reached the server. The server
then knows both characters. It checks that they are there and in the right order, and copies the words
itself, so nobody can claim that a comment was about other words.

In the browser the editor, and not the server, finds the place of every comment again after every change. A
saved version of a live document shows no comments.

For an agent the server does it. `read` lists the open comments with the words they were written on, the id of the block
they are in, and the words as they are now if they changed. The agent can name that block in `update`. If `read` is asked for one
block, or for blocks with some words, it lists only the comments on those. With `since_rev` it lists all of them, because a new comment
doesn't change the rev. With `at_rev` it lists none: the comments are about the text as it is now.

Code: `notesWhere` in `web/live.js`, `liveThreads` in `comments.go`.
