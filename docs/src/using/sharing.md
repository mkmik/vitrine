# Sharing

A new artifact is private. Its owner can share it with the **Share** button, or have an agent do it.

## Levels

| Level | Can |
|---|---|
| **Viewer** | look at it |
| **Commenter** (documents) or **Interactor** (pages) | also comment, and enter data in a page, such as a vote |
| **Editor** | also change it, see its history and restore versions |

In tools and settings these levels are called `view`, `interact` and `edit`. Only the owner can share and delete.

## People

Add somebody by email address. They don't need to have signed in before. The access is there when they sign in with that
address.

## Everybody else

Under **General access** you choose who can open it besides the people you added:

| Choice | Who | In their list? |
|---|---|---|
| Restricted | nobody else | |
| Anyone who can sign in | everybody who can sign in to this server | yes |
| Anyone who can sign in with the link | the same people, once they have the link | no |
| Anyone with the link | everybody on the internet who has the link, without signing in | no |

The last group can get every level except editor. Without signing in, a person can only look, whatever level
you choose. Comments, stored data, presence and AI all need to know who somebody is. A poll that you share with "anyone with the
link" shows its question to everybody, but only people who sign in can vote.

The server's owner can turn off "anyone with the link", or require everybody to sign in.
[Settings](../running/settings.md#who-can-do-what) has both.

## Sharing a fixed version

Normally people see the newest version. While you work on something, you may want them to see the last good one. In the Share
dialog, next to the person or group, change **Live** to a version such as **v3**. The link stays the same, and those people keep
seeing version 3.

They can't comment on it. In a page, only the content is fixed: the data that it shows, such as votes, is the current one.

This doesn't work for editors, who always see the newest version. And somebody can have access in two ways, for example by email
and through "anyone who can sign in". Then the higher level counts, with the version that goes with it. If both are
the same level, and one of them shows the newest version, they see the newest version.

## Asking for access

If you open a link that you have no access to, vitrine first asks you to sign in. You then see that the artifact is private, but
not its title, and can ask for access. The owner sees the request in a corner of the next vitrine page that they open. There is
no email, so you may want to tell them.

## From an agent

The `share` tool takes `who` and `level`. `who` is an email address, `users` (anyone who can sign in), `link` (the same, with the
link) or `public` (anyone with the link). `level` is `view`, `interact`, `edit`, or `none` to take access away. `version` shares a
fixed version.
