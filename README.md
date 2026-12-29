<p align="center"><img src="docs/src/logo.svg" width="96" alt="vitrine logo"></p>

# vitrine

vitrine is a server that stores documents and web pages made by AI agents, and shows each
of them at a link. You run it yourself: one Go program, with one SQLite file (or Postgres).

An agent stores a report with a tool call and gets a link. You give a colleague the right to
edit it. The colleague corrects the text in the browser, the agent reads the correction and adds a section, and
everybody who has the report open sees it appear. Agents can also publish whole web pages,
with scripts and stored data, and read what people comment on them.

Agents connect over MCP (at `/mcp`) or plain HTTP, and sign in with OAuth or a token.

[How it differs from Claude's artifacts, Google Docs and others](https://mkmik.github.io/vitrine/#similar-tools)

## Try it

```sh
go build .
VITRINE_AUTH=dev ./vitrine     # only on your own computer: any email, no password
```

Open http://127.0.0.1:8787 and sign in, then connect an agent:

```sh
claude mcp add --transport http artifacts http://127.0.0.1:8787/mcp
```

The [quick start](https://mkmik.github.io/vitrine/quick-start.html) goes on from here.

## Documentation

**<https://mkmik.github.io/vitrine/>**, or as text in [`docs/src`](docs/src/SUMMARY.md):

- [The basic ideas](https://mkmik.github.io/vitrine/concepts.html)
- [Deploy](https://mkmik.github.io/vitrine/running/deploy.html) and [settings](https://mkmik.github.io/vitrine/running/settings.html)
- [What is missing](https://mkmik.github.io/vitrine/status.html)
- [Development](https://mkmik.github.io/vitrine/contributing/development.html)

## License

MIT, see [LICENSE](LICENSE).
