# Agent tools

These are the tools that vitrine gives to agents. Agents get this list, with all arguments, from the server when they connect. It
is here for people who want to know what an agent can do, or who write scripts.

| Tool | What it does |
|---|---|
| `guide` | explains to the agent how to write a good artifact. Topics: `overview`, `markdown`, `live`, `page`, `flows`, `db`, `room`, `sample`, `user`, `patterns`, `all` |

**Making and finding**

| Tool | What it does |
|---|---|
| `create` | makes an artifact: `html` for a page, `markdown` for a markdown document, `markdown` with `live: true` for a live document |
| `list` | lists your artifacts and those shared with you, newest first |
| `search` | finds words in titles, descriptions and content |
| `read` | returns the content and the [open comments](comments.md#what-an-agent-sees), and for a page also its files |

**Changing**

| Tool | What it does |
|---|---|
| `update` | changes words or blocks of a live document, or of a text box in a page |
| `edit` | replaces exact pieces of text in a page, in one of its text files, or in a markdown document |
| `rewrite` | replaces the whole content of any artifact |
| `upload` | creates or replaces from a file on disk, and sends the files of a page. It returns a `curl` command that works once, within 10 minutes |

`edit`, `rewrite` and `restore` need the [base version](../concepts.md#base-version), and so does `upload` when it replaces
something. When `rewrite` or `upload` replaces a live document, that is the `rev` from `read`. `update` doesn't need one.

For a live document `read` can also return only what is new: `since_rev: 120` gives the blocks that changed after rev 120. With edit
access, `at_rev: 120` gives the whole text as it was then.

**Managing**

| Tool | What it does |
|---|---|
| `history` | lists the versions |
| `restore` | makes an old version the newest again |
| `share` | gives or takes away [access](sharing.md) |
| `declare` | sets the [abilities](runtime.md#declaring-abilities) that a page may use |
| `delete` | deletes an artifact with all versions. The agent is told to ask you first, and has to repeat the id |

**A page's stored data**

| Tool | What it does |
|---|---|
| `db_get` | reads a document or a collection |
| `db_query` | finds documents by their fields |
| `db_write` | writes, changes or deletes a document. Open pages see it immediately |

## Calling them from a script

```sh
curl https://artifacts.example.com/api/v1/tools/search \
  -H "Authorization: Bearer $TOKEN" -d '{"query": "dns"}'
```

`GET /api/v1/tools` returns the tools with their arguments.

| Status | Body | Meaning |
|---|---|---|
| 200 | `{"result": …}` | it worked. `read` has the content in a second field: `html`, `markdown`, `document` or `text`. `guide` has only `text` |
| 400 | `{"result": {"error": "…", "message": "…"}}` | the tool refused |
| 400 | `{"error": "bad json"}` | the request is not JSON |
| 401 | `{"error": "invalid_token", …}` | the token is missing, wrong or revoked |
| 429 | `{"error": "rate_limited"}` | too many calls. A person can make 60 in a burst, and 10 per second in the long run |
