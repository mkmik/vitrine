# vitrine

vitrine is a server that stores documents and web pages made by AI agents, and shows each
of them at a link. You run it yourself.

An agent, in this book, is a program in which a language model can call tools: Claude Code,
Codex, the Claude app. vitrine has no model in it and writes nothing of its own. It gives
agents tools to store, read and change things. It gives people a page in the browser where
they can read those things, edit them and comment on them.

## The problem

You ask an agent to compare three databases for your team. It writes a report, and the
report is now a file on your laptop, or a long message in a chat.

To show it to a colleague you copy it into a wiki or a mail. The copy has no connection to
the agent any more. When your colleague corrects a number in it, the agent doesn't know. When
the agent writes a better version, your colleague doesn't have it. You carry changes back and
forth by hand.

If the agent made a web page instead, for example a chart with sliders, there is one more
problem: a mail or a wiki page can't run it.

## What vitrine does about it

The report stays in one place, and everybody works on it there.

1. The agent stores the report in vitrine as a *live document*, a text that can be edited in
   the browser. It gets a link back.
2. You open the link, give your colleague the right to edit, and send them the link.
3. Your colleague corrects the number in the browser.
4. You ask the agent for one more section. It reads the report again, with the corrected
   number in it, and adds the section. It sends only the new section, so the correction stays.
5. Your colleague still has the report open and sees the section appear.

A web page works a little differently, because it is code. Your colleague uses it in the
browser and comments on a part of it, such as one bar of the chart. The agent reads the
comment, changes the page, and the new version shows up at the same link.

The page's code runs in a sandbox, a closed-off frame in the browser. It can't use your
sign-in, or send data to a server of its choice.

## What it is not

- **It is not an agent.** You bring your own. It must support MCP, a standard way for agents to
  use tools on another server, or be able to send HTTP requests.
- **It is a small editor.** The documents that people edit together have no tables and no
  images yet.
- **It sends no email.** You see new comments when you open the document. If somebody asks for
  access, you see that the next time you open vitrine.
- **It is not finished.** For example, agents can read the comments on a web page, but not
  yet those on a document. [What is missing](status.md) has the list.

## Similar tools

This was written in December 2026, and these tools change quickly.

**Claude's artifacts** are the most similar. vitrine's web pages follow them closely, down to
the functions with which a page stores data or asks a model. Artifacts are a part of
Claude: they are kept on Anthropic's servers, and the people you invite need a Claude account.
vitrine is a program on your own server. Any agent can use it, and people sign in with your
company's login. If you only use Claude, and your data may be there, Claude's artifacts do the
same job without a server to run, and they include spreadsheets and slides.

**Google Docs and HackMD** are for people who write together. Their editors can do more than
vitrine's: they have tables and images, for example. Agents get in through an API or MCP, and
change a text in different ways:

- Google's API works with positions, such as "insert this at character 250". It can combine
  the change with what others typed in the meantime.
- HackMD's MCP tool replaces the whole note.
- In vitrine an agent names the words to change, or the paragraph. If somebody changed that
  paragraph after the agent read it, vitrine doesn't let the agent replace it, unless the agent
  explicitly asks to overwrite it.

vitrine also stores whole web pages with scripts, which is not what these two are for.

**GitHub Pages** and other static hosting put finished files on the web. This book is hosted
that way. Every change is a commit, readers can't comment or edit, and a page has nowhere to
store what its readers enter.

**[Artifact Server](https://github.com/plannotator/artifact-server)** has the same starting
point as vitrine: open source, on your own server, with MCP, versions and comments. It is built
around reviewing files that agents publish. Its documentation doesn't mention people and agents
editing a text at the same time, which is what most of vitrine's code is about.

## Where to go next

- [The basic ideas](concepts.md) explains the words that the rest of the book uses.
- [Quick start](quick-start.md) does the same on your own computer, with you as the only person.
- [Connect an agent](connect-agent.md) is for when somebody already runs a server for you.
- [Deploy](running/deploy.md) is for running one for others.
- [How it works inside](internals/overview.md) is for reading or changing the code.
