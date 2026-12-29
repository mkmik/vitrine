# Backups, upgrades and metrics

## Backups

With SQLite, all data is in one file. Copying that file while vitrine runs can give you a broken copy. This makes a good one, and
vitrine can keep running:

```sh
VITRINE_DB=/var/lib/vitrine/vitrine.db vitrine backup -o copy.db
```

Set `VITRINE_DB` to the file that your server uses. If you leave it out, the command looks for `vitrine.db` in the current folder.

On an exe.dev VM the timer `vitrine-backup.timer` does this every day. The copies are
`/var/lib/vitrine/backups/vitrine-YYYY-MM-DD.db`, and are deleted after 14 days. To see when it last ran, or to make a copy now:

```sh
systemctl list-timers vitrine-backup.timer
vitrinectl backup -o /var/lib/vitrine/backups/now.db
```

To restore a backup:

1. Stop vitrine.
2. Put the copy where `VITRINE_DB` points. Delete the files next to it that have the same name with `-wal` or `-shm` at the end:
   they belong to the old data.
3. Start vitrine.

With Postgres, use the backups of the database.

## Upgrades

Make a backup, replace the program or the image, and restart. vitrine updates the database when it starts.

On an exe.dev VM, run `deploy/install.sh` again. It keeps your settings.

## Moving between SQLite and Postgres

`migrate-store` copies everything, in either direction:

```sh
vitrine migrate-store --from vitrine.db --to postgres://user:pass@host/db
vitrine migrate-store --from postgres://user:pass@host/db --to copy.db
```

Stop vitrine first, or changes made during the copy are lost. The destination must be empty. Afterwards, set `VITRINE_DB` to the new
place and start vitrine.

## Metrics

vitrine has metrics for [Prometheus](https://prometheus.io). They are on an address of their own, which you choose:

```sh
VITRINE_METRICS_ADDR=0.0.0.0:9090
```

They are then at `/metrics` there. Don't open this address to the internet, because it asks for no password. The metrics contain no
names, emails or artifact ids.

| Metric | What it counts |
|---|---|
| `vitrine_http_requests_total{route,code}` | requests, by path pattern (`GET /a/{id}`) and status |
| `vitrine_http_request_duration_seconds{route}` | how long they took |
| `vitrine_tool_calls_total{tool,via,result}` | calls from agents. `via` is `mcp` or `api`, `result` is `ok` or `error` |
| `vitrine_live_connections` | open viewers |
| `vitrine_sign_ins_total` | sign-ins in a browser |
| `vitrine_artifacts{kind}` | stored artifacts: `html`, `markdown` or `live` |
| `vitrine_users` | people known to vitrine |
| `vitrine_active_owners{window}` | people whose artifacts changed in the last `1d`, `7d` or `30d` |
