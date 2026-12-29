# Settings

vitrine reads its settings from environment variables. Each one is also a flag:
`VITRINE_BASE_URL` is `--base-url`. If both are there, the flag wins.
`vitrine --help` lists them.

A variable that is set to nothing counts as not set.

vitrine doesn't start, and says which setting is wrong, if

- a list has spaces or capital letters in it. Lists are separated by commas:
  `a@example.com,@example.org`. (`VITRINE_OIDC_SCOPES` is not a list in this sense. It has spaces.)
- `VITRINE_BASE_URL` or `VITRINE_LLM_URL` ends with `/`.

You always need `VITRINE_AUTH`. On a real server you also need `VITRINE_BASE_URL`, and
should choose where `VITRINE_DB` is.

## Basics

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_BASE_URL` | `http://127.0.0.1:8787` | the address people use to reach the server. Sign-in, agents and live updates [fail if it is wrong](deploy.md#the-public-address) |
| `VITRINE_ADDR` | `127.0.0.1:8787` | the address to listen on. If it is not set but `PORT` is (Cloud Run does that), `0.0.0.0:$PORT` |
| `VITRINE_DB` | `vitrine.db` | a SQLite file, or `postgres://user:pass@host/db` |
| `VITRINE_TRUSTED_PROXIES` | | addresses of the proxies in front, such as `10.0.0.0/8`. Without it, people without an account, and agents that sign in, all seem to come from the proxy and share one rate limit. `*` trusts every sender: use it only where the platform always has a proxy in front, such as Cloud Run. `*` is not enough for [sign-in with a proxy](sign-in.md#a-proxy-that-signs-people-in) |

## Sign-in

[Sign-in](sign-in.md) explains how these work together.

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_AUTH` | | `oidc`, `proxy`, `exedev` or `dev` |
| `VITRINE_SESSION_TTL` | `720h` | how long a browser stays signed in, in hours, minutes and seconds: `12h`, `1h30m` |
| `VITRINE_LOGOUT_URL` | | where to go after signing out, for example the sign-out page of your login service |
| `VITRINE_OIDC_ISSUER` | | the address of the login service |
| `VITRINE_OIDC_CLIENT_ID` | | what the login service calls vitrine |
| `VITRINE_OIDC_CLIENT_SECRET` | | its secret. Empty for a public client |
| `VITRINE_OIDC_SCOPES` | `openid email profile` | what to ask the login service for |
| `VITRINE_GROUPS_CLAIM` | `groups` | where the login service (or a signed proxy header) puts the groups |
| `VITRINE_PROXY_EMAIL_HEADER` | `X-Forwarded-Email` | the header with the email |
| `VITRINE_PROXY_USER_HEADER` | `X-Forwarded-User` | the header with the user id |
| `VITRINE_PROXY_NAME_HEADER` | `X-Forwarded-Preferred-Username` | the header with the name |
| `VITRINE_PROXY_GROUPS_HEADER` | `X-Forwarded-Groups` | the header with the groups |
| `VITRINE_PROXY_SECRET` | | `Header: value` that the proxy adds to prove itself |
| `VITRINE_PROXY_LOGIN_URL` | | the proxy's own start page. `{rd}` becomes the address to return to |
| `VITRINE_PROXY_JWT_HEADER` | | the header with the signed token, instead of plain headers |
| `VITRINE_PROXY_JWT_JWKS` | | where the proxy publishes its keys |
| `VITRINE_PROXY_JWT_ISSUER` | | who must have signed it |
| `VITRINE_PROXY_JWT_AUDIENCE` | | who it must be meant for |

## Who can do what

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_ALLOW_SIGNIN` | everyone | emails and `@domains` that may sign in |
| `VITRINE_ALLOW_GROUPS` | everyone | groups that may sign in |
| `VITRINE_CREATORS` | everyone signed in | emails and `@domains` that may make artifacts |
| `VITRINE_REQUIRE_SIGNIN` | `false` | `true`: every page needs a signed-in person, public links too |
| `VITRINE_DISABLE_PUBLIC_SHARING` | `false` | `true`: nobody can share with "anyone with the link". Public links made earlier stop working |
| `VITRINE_ORG_NAME` | | a name such as `Example Corp`. The share dialog then says "Anyone at Example Corp" |

## Agents

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_OAUTH_REDIRECT_HOSTS` | | more hosts that agents may send people back to after sign-in. Claude, ChatGPT and programs on the person's own computer always work |

## Pages and their limits

Sizes are in bytes.

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_CDNS` | cdnjs, jsDelivr, unpkg, esm.sh, Tailwind, Google Fonts | the sites that pages may load scripts, styles, fonts, images and data from. Setting it replaces the whole list. Keep `https://cdn.jsdelivr.net` in it: diagrams and the colours in code need it |
| `VITRINE_MAX_VERSION_BYTES` | `16777216` (16 MB) | one version of an artifact |
| `VITRINE_MAX_FILES_BYTES` | `67108864` (64 MB) | the files next to one page, together |
| `VITRINE_MAX_FILES_HISTORY_BYTES` | `536870912` (512 MB) | the files of all versions of one page, together |
| `VITRINE_MAX_DOC_BYTES` | `262144` (256 KB) | one document in a page's [stored data](../using/runtime.md#what-survives-a-new-version) |
| `VITRINE_MAX_DOCS` | `25000` | how many of those one artifact can have |

## AI in pages

Pages can [ask a model](../using/runtime.md#asking-a-model) if you connect one.
Without `VITRINE_LLM_URL` this is off.

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_LLM_URL` | | a server that speaks the Anthropic Messages API, such as `https://api.anthropic.com` |
| `VITRINE_LLM_HEADER` | | a header to send along, such as `x-api-key: ...` |
| `VITRINE_MODEL_QUICK` | `claude-haiku-5-5` | the model for pages that ask for a quick one |
| `VITRINE_MODEL_DEFAULT` | `claude-sonnet-5-5` | the model for pages that don't say |
| `VITRINE_MODEL_COMPLEX` | `claude-opus-5-5` | the model for pages that ask for a strong one |
| `VITRINE_SAMPLE_RPM` | `30` | questions per person per minute |

## Metrics

| Variable | Default | What it is |
|---|---|---|
| `VITRINE_METRICS_ADDR` | off | an address such as `0.0.0.0:9090` that serves [metrics](operate.md#metrics) |
