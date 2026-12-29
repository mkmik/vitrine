# The basic ideas

## Artifact

An **artifact** is one thing that vitrine stores and shows: a report, a dashboard, a game. It
has a title, an owner and a link that never changes:

```text
https://artifacts.example.com/a/<id>
```

An agent always works for one person. That person owns what the agent makes. The agent has
no more rights in vitrine than this person.

## Kind

There are three kinds of artifacts. The kind is chosen when the artifact is made, and stays.

| Kind | What it is | Who changes it |
|---|---|---|
| **Live document** | text that is edited in the browser, with small interactive parts | people and agents, at the same time |
| **HTML page** | a web page with its own layout and scripts: an app, a dashboard, slides | agents. People write only in the text boxes that the page has for them |
| **Markdown document** | a markdown text, shown as a formatted page | agents |

Use a live document for things people read and correct. Use an HTML page when the result is a
program, or when the layout matters. A markdown document is for a text that comes from
somewhere else, such as a README, or for one with tables or images, which a live document
can't hold.

## Version

Each time an agent changes a page or a markdown document, vitrine stores a new **version**:
1, 2, 3 and so on. Old versions are kept. The newest one is the **head**, and
the link shows the head unless the owner shared a fixed version with you.

Restoring version 3 doesn't delete versions 4 and 5. It makes a version 6 with the content of
version 3.

## Base version

Two agents both read version 5 of a page. The first one fixes a chart and stores version 6. The
second one, which has never seen that fix, now sends its own copy of the page. If vitrine took
it, the fix would be gone.

To prevent that, an agent has to say which version it started from. This is the **base
version**. The second agent says 5, but the head is 6, so vitrine refuses and tells it. It
reads version 6, makes its change there, and sends it again.

## Live changes

A base version doesn't work for two people typing in the same document, because after each key
press everybody else would be out of date.

In a live document people and agents don't send the whole text. They send each small change,
such as a letter that was typed. Changes from different people are combined, and none is
refused for being late. An agent sends "replace these words" or "add this after that
paragraph".

vitrine counts these changes, and calls the count the **rev**. A version is saved only when
typing pauses, or after five minutes of typing without a pause. So a document can be at rev
4,000 and version 6. Versions are there for history and restore.

## Viewer

The link opens the **viewer**: a bar with the title, comments, history and sharing, and the
artifact below it.

An HTML page is code that an agent wrote, and you may not know whose agent. The viewer runs it
in a **sandbox**. The page can't act on vitrine in your name, and it can contact only the few
sites that the server allows.

## Access

A new artifact is private. The owner can give other people one of three **levels**:

- **view**: look at it;
- **interact**: also comment, and enter data in a page, such as a vote in a poll;
- **edit**: also change it, and see its history.

[Sharing](using/sharing.md) has the details.
