# Configure

Everything is environment variables (on an exe.dev VM: `/etc/vitrine/env`).
Each one also has a flag, which wins over it: `VITRINE_BASE_URL` is
`--base-url`; `vitrine --help` lists them all. A variable set to nothing
counts as unset. Lists are comma-separated lowercase entries with no
spaces, and URLs have no trailing `/`: vitrine refuses to start otherwise.

```
VITRINE_BASE_URL=https://artifacts.example.com   # the public URL: OAuth metadata, cookies, CSP and WebSocket checks use it
VITRINE_ADDR=0.0.0.0:8787       # default 127.0.0.1:8787; if unset and PORT is set (Cloud Run): 0.0.0.0:$PORT
VITRINE_DB=/var/lib/vitrine/vitrine.db   # a SQLite file, or postgres://user:pass@host/db (one replica until the event bus lands)
VITRINE_AUTH=                   # required: exedev | oidc | proxy | dev (below)
VITRINE_ALLOW_SIGNIN=           # emails/@domains allowed to sign in; empty = anyone the sign-in method accepts
VITRINE_ALLOW_GROUPS=           # groups allowed to sign in (oidc claim or proxy header); empty = any
VITRINE_CREATORS=you@example.com   # who may create artifacts; empty = anyone signed in
VITRINE_REQUIRE_SIGNIN=          # true: every page needs a signed-in user; "public" links then open only after sign-in
VITRINE_DISABLE_PUBLIC_SHARING=  # true: no "anyone with the link" sharing, only people, everyone who can sign in, and everyone who can sign in and has the link; public grants made earlier stop working
VITRINE_ORG_NAME=               # e.g. "Example Corp": the share dialog then says "Anyone at Example Corp" for everyone who can sign in
VITRINE_TRUSTED_PROXIES=        # addresses/CIDRs of proxies in front, or * when the platform guarantees one (Cloud Run; * only covers rate limits: proxy sign-in then needs a secret or a signed JWT)
VITRINE_LOGOUT_URL=             # where the browser goes after sign-out (the proxy's or IdP's sign-out page)
VITRINE_SESSION_TTL=720h        # how long a browser stays signed in (Go duration: 12h, 168h, ...)
VITRINE_LLM_URL=                # Anthropic Messages endpoint for the page `sample` capability; empty = off
VITRINE_LLM_HEADER=             # e.g. "x-api-key: ..." for api.anthropic.com
VITRINE_MODEL_QUICK / _DEFAULT / _COMPLEX
VITRINE_MAX_VERSION_BYTES=16777216   # one version of a page or document
VITRINE_MAX_FILES_BYTES=67108864     # the files next to one HTML page, together
VITRINE_MAX_FILES_HISTORY_BYTES=536870912 # the files of all versions of one page, together: old versions keep theirs, so a file counts again each time it changes
VITRINE_METRICS_ADDR=           # e.g. 0.0.0.0:9090: Prometheus metrics at /metrics on this separate address; empty = off
```

## Metrics

With `VITRINE_METRICS_ADDR` set, vitrine serves Prometheus metrics on that
address (keep it off the public ingress). Labels never hold user names,
emails or artifact ids.

| metric | what |
| --- | --- |
| `vitrine_http_requests_total{route,code}` | requests by route pattern (`GET /a/{id}`) and status |
| `vitrine_http_request_duration_seconds{route}` | request latency |
| `vitrine_tool_calls_total{tool,via,result}` | agent tool calls; `via` is `mcp` or `api` |
| `vitrine_live_connections` | open viewer WebSockets |
| `vitrine_sign_ins_total` | browser sign-ins |
| `vitrine_artifacts{kind}` | artifacts stored, `html` or `markdown` |
| `vitrine_users` | users known |
| `vitrine_active_owners{window}` | people whose artifacts changed in the last `1d`, `7d`, `30d` |

## Sign-in

Sign-in is pluggable (`auth.go`). Whatever the method, vitrine then keeps its
own session, and agents connect through vitrine's own OAuth server (or personal
tokens), which sends the user through the same sign-in. vitrine refuses to
start with a configuration that would let anyone sign in as anyone.

| `VITRINE_AUTH` | Use it for | Needs |
|---|---|---|
| `exedev` | an exe.dev VM | nothing: exe.dev's proxy sets `X-ExeDev-UserID`/`-Email` and strips them from clients. Only safe when the server is reachable solely through that proxy. |
| `oidc` | any OpenID Connect provider: Google, Entra ID, Okta, Keycloak, Dex | `VITRINE_OIDC_ISSUER`, `VITRINE_OIDC_CLIENT_ID`; redirect URI `<base>/auth/callback`. `VITRINE_OIDC_CLIENT_SECRET` for a confidential client; leave it empty for a public client (PKCE only). Optional `VITRINE_OIDC_SCOPES`, `VITRINE_GROUPS_CLAIM` (default `groups`). |
| `proxy` | an authenticating proxy in front: oauth2-proxy, Pomerium, Cloudflare Access, Teleport, an ingress with auth | either plain headers plus `VITRINE_TRUSTED_PROXIES` (real addresses, not `*`) and/or `VITRINE_PROXY_SECRET`, or a signed JWT header (below) |
| `dev` | tests | refuses any non-loopback address |

`proxy` mode reads identity only at `GET /auth/proxy`: that is the one path the
proxy must protect (and set the headers on). Everything else must pass through
unauthenticated, because agents reach `/mcp`, `/api/v1/*`, `/.well-known/*` and
`/oauth/*` with their own tokens, public links need no account, and a page's
files (`/c/*`) are asked for without cookies: the page is sandboxed, so the
browser leaves them out. That holds for any proxy in front that wants its own
cookie: with `/c/` behind it, pages show but their files don't load. The address
of a file has a key in it instead: whoever gets it can open that page's files
without signing in, until the person it came from signs out or loses access.

A proxy should also pass the `Host` header on as it came. Then vitrine's own
pages run only vitrine's scripts; otherwise they accept any from this address.

Files that an agent uploads for a page wait in the temporary folder (`TMPDIR`,
else `/tmp`) while they arrive, so vitrine needs one it can write to.

```
# plain headers (oauth2-proxy defaults shown)
VITRINE_PROXY_EMAIL_HEADER=X-Forwarded-Email
VITRINE_PROXY_USER_HEADER=X-Forwarded-User
VITRINE_PROXY_NAME_HEADER=X-Forwarded-Preferred-Username
VITRINE_PROXY_GROUPS_HEADER=X-Forwarded-Groups
VITRINE_TRUSTED_PROXIES=10.0.0.0/8      # requests to /auth/proxy from elsewhere are refused
VITRINE_PROXY_SECRET="X-Proxy-Secret: <random>"   # optional extra check, or instead of addresses
VITRINE_PROXY_LOGIN_URL=/oauth2/start?rd={rd}     # optional: the proxy's start page; {rd} = return URL

# or a signed JWT header, checked against the proxy's published keys
VITRINE_PROXY_JWT_HEADER=Cf-Access-Jwt-Assertion  # or X-Goog-Iap-Jwt-Assertion, X-Pomerium-Jwt-Assertion
VITRINE_PROXY_JWT_JWKS=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs
VITRINE_PROXY_JWT_ISSUER=https://<team>.cloudflareaccess.com
VITRINE_PROXY_JWT_AUDIENCE=<application audience tag>
```

`VITRINE_TRUSTED_PROXIES` also decides whose `X-Forwarded-For` counts for rate
limits; on exe.dev everything arrives through its proxy, so it is trusted there.
