# Quick start

You will start vitrine on your own computer, write a document together with an agent, and see
both sides' changes arrive. The document is stored in a file on your computer. What the agent
reads and writes also goes to its model.

## 1. Start the server

You need [Go](https://go.dev/dl/).

```sh
git clone https://github.com/mkmik/vitrine
cd vitrine
go build .
VITRINE_AUTH=dev ./vitrine
```

`VITRINE_AUTH=dev` lets anybody sign in with any email and no password. vitrine therefore
refuses to start in this mode on an address that other computers can reach.

The data is in `vitrine.db`, in the current folder. Delete the file to start over.

## 2. Connect an agent

With Claude Code, in a second terminal:

```sh
claude mcp add --transport http artifacts http://127.0.0.1:8787/mcp
```

Start `claude`, enter `/mcp`, and choose to sign in to `artifacts`. Your browser opens. Type
`me@example.com` as your email, and approve.

[Connect an agent](connect-agent.md) has the commands for others. An agent that runs on
somebody else's servers, such as Claude on the web, can't reach `127.0.0.1`.

## 3. Have it write something

Ask the agent:

> Write a short live document in vitrine about how DNS works, and give me the link.

Open the link. You are signed in as the same person, so you own the document.

## 4. Change it yourself

Click into the text and change a sentence. For example, add "My laptop asks the router first."

There is no save button. When the toolbar says **Saved**, the server has your change.

## 5. Let the agent go on

Keep the document open in the browser, and tell the agent:

> I changed the document. Tell me what I added, and explain it in one more paragraph below.

The agent reads the document again and finds your sentence. Its new paragraph appears in the
open page, at the same link, next to what you wrote.

## Without an agent

An agent's tools are also plain HTTP addresses. This does step 3 by hand:

```sh
TOKEN=$(./vitrine token --email me@example.com --name first --create)

curl http://127.0.0.1:8787/api/v1/tools/create \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"live": true, "markdown": "# DNS\n\nIt turns names into addresses."}'
```

The answer contains the link:

```json
{"result": {"id": "ad566dkzns", "kind": "live", "title": "DNS", "version": 1,
            "url": "http://127.0.0.1:8787/a/ad566dkzns", …}}
```

The token stands for `me@example.com`. Whoever has it can do what this person can do.
