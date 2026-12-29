# Deploy

A vitrine for other people needs a place for its data, HTTPS, and a way for people to sign in.

**Data.** By default everything is in one SQLite file, so a folder that survives a restart is enough. Postgres works too.

**HTTPS.** vitrine speaks plain HTTP. A proxy in front of it, a Kubernetes ingress or a cloud platform has to add HTTPS.

**Sign-in.** Usually this is Google or your company's login service. The example below uses Google. [Sign-in](sign-in.md) has the
other ways.

## With Docker

Every change on the main branch is published as an image for amd64 and arm64, `ghcr.io/mkmik/vitrine:latest`. The program in it
runs as user 65532, so first create a volume that this user may write to:

```sh
docker run --rm -v vitrine-data:/data busybox chown 65532 /data
```

Register vitrine at Google to get a client id and a client secret. [A login service](sign-in.md#a-login-service-oidc) says what to
enter there. Then start vitrine:

```sh
docker run -d --name vitrine --restart unless-stopped \
  -p 127.0.0.1:8787:8787 -v vitrine-data:/data \
  -e VITRINE_BASE_URL=https://artifacts.example.com \
  -e VITRINE_ADDR=0.0.0.0:8787 \
  -e VITRINE_DB=/data/vitrine.db \
  -e VITRINE_AUTH=oidc \
  -e VITRINE_OIDC_ISSUER=https://accounts.google.com \
  -e VITRINE_OIDC_CLIENT_ID=your-client-id \
  -e VITRINE_OIDC_CLIENT_SECRET=your-client-secret \
  -e VITRINE_ALLOW_SIGNIN=@example.com \
  -e VITRINE_TRUSTED_PROXIES=172.17.0.1 \
  ghcr.io/mkmik/vitrine:latest
```

Don't leave out `VITRINE_ALLOW_SIGNIN`. Without it, everybody with a Google account can sign in and create artifacts.

`172.17.0.1` is the usual address of Docker's own network on the host. `docker network inspect bridge` shows yours, as `Gateway`.
[What the proxy must do](#what-the-proxy-must-do) says what it is for.

vitrine now listens on port 8787 of this machine, and only for programs on the same machine. A proxy there takes the requests from
the internet and passes them on. With [Caddy](https://caddyserver.com), which also gets the HTTPS certificate, this is the whole
configuration:

```text
artifacts.example.com {
    reverse_proxy 127.0.0.1:8787
}
```

To check, open `https://artifacts.example.com/healthz`. It answers `ok`.

Each commit also has an image, with the commit's hash as the tag. Use one of those instead of `latest` to decide yourself when to
upgrade.

## Without a container

Build the program and start it with the same settings. `VITRINE_ADDR` can stay at its default, `127.0.0.1:8787`. The folder of
`VITRINE_DB` must exist, and the user that runs vitrine must be able to write to it:

```sh
go build -trimpath -o vitrine .

export VITRINE_BASE_URL=https://artifacts.example.com
export VITRINE_DB=/var/lib/vitrine/vitrine.db
export VITRINE_AUTH=oidc
export VITRINE_OIDC_ISSUER=https://accounts.google.com
export VITRINE_OIDC_CLIENT_ID=your-client-id
export VITRINE_OIDC_CLIENT_SECRET=your-client-secret
export VITRINE_ALLOW_SIGNIN=@example.com
./vitrine
```

## On an exe.dev VM

[exe.dev](https://exe.dev) takes care of HTTPS and sign-in. This script builds vitrine, installs it as a system service and sets up
a daily backup:

```sh
deploy/install.sh
```

After the first time, set `VITRINE_BASE_URL` and `VITRINE_CREATORS` in `/etc/vitrine/env` and restart:

```sh
sudo systemctl restart vitrine
```

## The public address

`VITRINE_BASE_URL` must be exactly what people have in their browser. vitrine gives it to the login service and to agents as the
address to come back to, and accepts live connections only from pages at that address. If it is wrong, sign-in ends in an error,
agents can't connect, or pages open but never update.

## What the proxy must do

- **Let WebSockets through.** Live changes use them.
- **Keep the `Host` header.** vitrine tells the browser the exact address of the scripts that its own pages may run. It can do that
  only if the request arrives with the host name from `VITRINE_BASE_URL`. Otherwise it allows all scripts from this server.
- **Accept large requests.** A page can be 16 MB, and its files 64 MB together. Many proxies stop at 1 MB unless you change it.
- **Not ask for sign-in itself**, except [in one place](sign-in.md#protect-one-path-only).

Caddy does the first three without further settings.

Set `VITRINE_TRUSTED_PROXIES` to the address from which the proxy's requests arrive at vitrine. Without it, vitrine takes the
proxy for the visitor. Everybody without an account, and every agent that is signing in, then counts as one person for the rate
limits. With the proxy on the same machine this is `127.0.0.1`, or the `Gateway` address from above if vitrine runs in Docker.

## Only one copy

Run one vitrine, and not two behind a load balancer. A change goes from one browser to the others through the server's memory, so
people on two different copies wouldn't see each other's changes. Postgres doesn't solve this. During an upgrade, stop the old one
before you start the new one.

## Temporary files

Files that agents upload wait in the folder `TMPDIR`, or `/tmp`, while they arrive. If your container has a read-only file
system, give it a writable `/tmp`.