# Commands

`vitrine` without anything else runs the server. The same program has these commands:

| Command | What it does |
|---|---|
| `vitrine token --email you@example.com --name laptop` | creates a token for a person, and prints it. With `--create` it also creates the person, if they never signed in |
| `vitrine import --owner you@example.com page.html doc.md` | makes an artifact from each HTML or markdown file |
| `vitrine backup -o copy.db` | [copies a SQLite database](operate.md#backups) |
| `vitrine migrate-store --from … --to …` | [copies everything to another database](operate.md#moving-between-sqlite-and-postgres) |
| `vitrine version` | prints the version |

All but the last two need `VITRINE_DB`, the same as the server has. The server can keep running.

`deploy/install.sh` also installs `vitrinectl`. It is the same program, run with the settings of the installed server:

```sh
vitrinectl token --email you@example.com --name laptop
```
