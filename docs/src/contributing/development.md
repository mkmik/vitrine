# Development

vitrine is one Go program. The files for the browser are in `web/`. They are ordinary JavaScript and CSS without a build step,
and are compiled into the program. [Where things are](code-map.md) lists the files and the server's addresses.

## Run it

```sh
VITRINE_AUTH=dev go run .
```

With [just](https://just.systems) there is a shorter way that also gives you an agent to test with:

```sh
just serve    # in one terminal: a server on port 28787
just claude   # in another: Claude Code, connected to it (or: just codex)
```

Sign in as `me@example.com` to see what the agent made. `just port=9000 serve` takes another port.

## Test it

```sh
go vet ./...
go test ./...
```

The store tests run twice: on SQLite and on a real Postgres. You don't have to install Postgres.
[embedded-postgres](https://github.com/fergusstrange/embedded-postgres) downloads it the first time and keeps it in
`~/.cache/embedded-postgres-go`. To use a server you already have, set
`VITRINE_TEST_PG_URL=postgres://user:pass@host:port/`.

Tests in real browsers are described in [End-to-end tests](e2e.md). They use `go run ./cmd/pgtest serve` to keep a Postgres
running, and `pgtest fresh -db NAME` to empty a database between suites.

## Work on this book

The book is made with [mdBook](https://rust-lang.github.io/mdBook/). The text is in `docs/src`.

```sh
mdbook serve docs --open
```

It is published when a change reaches the main branch. A test fails if a setting or an agent tool is missing from it.

When you write for it:

- Start with the case that the reader has in front of them, and add one idea at a time.
- Give the reason for each rule, or an example of what goes wrong without it.
- Explain a term where it is first used, and then always use the same one.
- Don't explain by analogy. Do say how something differs from a tool that the reader knows.
- Leave out sentences that only announce the next one.
- When something doesn't work, say so there, and add it to [What is missing](../status.md).
