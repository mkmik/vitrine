# Comments on pages

Comments on documents follow words. On an HTML page a script often draws most of what you see, and there may be no words at
all. A comment on a page therefore belongs to an *element*, such as a button or a chart.

(The text boxes of a page do have words. For those see [Live text in pages](flows.md#comments).)

Code: `htmlanchor.go`, `web/pick.js` (in the frame), and the part "comments (pages)" of `web/static/shell.js`.

## The idea

The page itself says where its comments are. The comment's id is written into the element, in the page's HTML:

```html
<section data-vitrine-comment="c_x1 c_y2">
```

If an agent moves this section, the attribute moves with it. Nothing has to be guessed.

## Picking an element

When you click on an element, the server has to find the same one in the HTML text. For that, both sides need a common name
for it.

1. Before the server sends the page, it numbers every element: `data-vitrine-at="7"`. The numbers are in the HTML that the
   browser gets, so the browser and the server agree on which one is number 7.
2. You click, and the viewer sends the number.
3. The server writes the comment's id into tag number 7 of the newest version.

The server finds tags with a simple reader, and a browser builds its tree by more complicated rules. In rare places, such as
inside SVG, they see different tags. To be sure, the server reads the numbered page again with a full HTML parser, and
removes every number that didn't end up on an element of its own.

A page with more than 50,000 elements, or with more than 512 inside each other, gets no numbers. You can't comment on it, and
the viewer says so.

While you pick, the page doesn't notice your click. The picker listens on the window before the page's scripts do.

## Elements that a script made

These aren't in the HTML, so they have no number. The comment's id then goes on the nearest element around it that has one.
In addition the comment stores

- the way down from there, as a CSS selector: `g:nth-child(3) > text:nth-child(2)`;
- the words that the element showed.

When the page is shown again, the viewer follows the selector. If it finds an element with the same words, the mark goes
there. If not, the script drew something else, and the mark goes on the outer element. The panel then says that the comment
may have moved. That is found out in the frame, so agents don't see it.

Elements whose number occurs twice, because a script copied them, are handled in the same way. The contents of a `<template>`
get no numbers for that reason.

## Items with a name

A selector describes a position. If the script draws its items in another order, the position is that of another item.

A script can avoid that by naming what it draws, from its data:

```html
<g data-vitrine-key="kubectl">…</g>
```

If an item has several parts, they all get the same key. Pointing at one outlines all of them, and the comment stores the key.
It is then on whatever has this key, wherever the script draws it. The `guide` asks agents to set keys, and to keep them.

## A comment makes a version

Writing an id into the page changes the page, so it makes a new version, with the note `comment`. Such a version is treated
differently from others:

- **Access.** A person with *interact* access can't change a page, but may cause this change. The server makes it, and it is
  only this attribute.
- **Open pages.** Loading the new version would make everybody's page lose its state. Viewers are told that only a comment was
  added, and keep the page they have.
- **Agents.** Each comment would make an agent's base version old. An `edit` that is behind only by such versions is accepted.

Adding an attribute doesn't change the order of the tags, so the numbers stay right. You can comment on a version that is
behind only by comments. If more changed, the element may be another one, and you have to pick again.

Each comment stores the whole page again. For this reason comments are limited per page and per person, depending on the page's
size. Only one comment at a time is written into a page.

If an agent changes the page while you pick or write, the new version waits. If your element turns out to be from an older page,
the viewer loads the new one and you pick again. What you typed stays.

## Finding a comment

On any version, a comment is on the first element that has its id. If there is none, it is gone, and shows with the words it was
about. Nothing searches for the text.

Comments are numbered in the order they were made. Resolved ones keep their number, so the others don't change. The mark on the
page and the card in the panel show the same number.

## Agents

`read` lists the open comments of a page with their words. For elements that a script made it also gives the selector (`inside`)
or the `key`.

An agent that changes a commented element should keep the attribute, and move it along when it rebuilds that part. If it drops it,
`edit` and `rewrite` say which comments lost their place, so the agent can put them back.

## Why the words are not in the page

Only ids are written into the page. What people say is in the database:

- Replying, resolving and deleting make no versions.
- A deleted comment is really gone, and isn't in an old version.
- The page's scripts can't read what people say.

The scripts do run in the same frame as the picker, so they could send its messages. The viewer therefore treats those as hints.
You write every comment in the viewer's own panel, and the server checks the element.

That stays so when a page has [a place of its own](placed-comments.md) for its comments: the viewer draws them over the page.

## Loose ends

- Deleting a comment leaves its id in the page. `read` doesn't list it, and agents may remove it.
- If the id is written but storing the comment fails, the id stays without a comment. You try again, and get a new one.
- Titles in SVG and similar elements are plain text for the server's reader and get no number. They are found by a selector.
