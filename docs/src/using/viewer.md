# The viewer and your list

## The bar above an artifact

- **All artifacts** goes to your list.
- **The title** opens a menu:
  - **Rename**
  - **Duplicate** makes a copy that you own. The data that a page has stored is not copied.
  - **Edit thumbnail** sets the picture in the list, from an image file or from what you see now.
  - **Copy link**, **Copy as Markdown**
  - **Source** shows the stored text.
  - **Open the bare page** shows the page alone in a tab, without the bar. Stored data, presence and AI don't work there.
  - **Delete** removes the artifact with all versions and data. There is no undo.
- **The star** adds it to your Starred list.
- **The dot** shows whether you are connected and get changes live.
- **Auto-refresh** loads new versions of a page as they come.
- **Comments**, **History** and **Share**

Buttons for things that you have no access to are not shown. History needs edit access, for example, and Share and Delete are
for the owner.

## Your list

The start page lists the artifacts that you own and those that others shared with you. You can filter it by kind, and search in
titles, descriptions and the text of the artifacts.

Folders and stars help you sort it. They are yours alone: other people don't see them, and moving an artifact into a folder
doesn't change who can open it.

An artifact that somebody shared "with the link" is not in your list, even after you opened it. Star it, and you find it under
**Starred**.

## Addresses

| Address | Shows |
|---|---|
| `/a/<id>` | the artifact |
| `/a/<id>/v/<n>` | version n, for people with edit access |
| `/a/<id>/raw` | the page alone |
| `/a/<id>/source` | the stored text (`?download=1` saves it as a file) |

To show an old version to somebody without edit access, [share that version](sharing.md#sharing-a-fixed-version). Sending the
`/v/<n>` address is not enough.
