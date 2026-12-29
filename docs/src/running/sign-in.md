# Sign-in

vitrine has no passwords. It asks another system who somebody is, and then remembers that
browser for 30 days ([`VITRINE_SESSION_TTL`](settings.md#sign-in)).

Agents need no setup of their own. When you connect one, it opens your browser, and you sign
in the same way as always.

Pictures of people come from [Gravatar](https://gravatar.com). When you open the list of your artifacts, your browser asks that
site for your picture, and sends it a hash of your email address and your initials. There is no setting to turn this off.

`VITRINE_AUTH` chooses the method. There is no default.

| `VITRINE_AUTH` | Choose it when |
|---|---|
| `oidc` | you have a login service: Google, Entra ID, Okta, Keycloak, Dex |
| `proxy` | something in front of vitrine already signs people in |
| `exedev` | you run on an exe.dev VM |
| `dev` | you try vitrine on your own computer |

vitrine checks this setting when it starts. It refuses `dev` on an address that others can
reach, and `proxy` with headers that anybody could fake.

## A login service (OIDC)

1. Register vitrine as an application at your login service. It asks for a redirect
   address. Use `https://artifacts.example.com/auth/callback`.
2. It gives you a client ID, and usually a client secret.
3. Set:

```sh
VITRINE_AUTH=oidc
VITRINE_OIDC_ISSUER=https://accounts.google.com
VITRINE_OIDC_CLIENT_ID=...
VITRINE_OIDC_CLIENT_SECRET=...   # leave it out if your service gave you none
```

## A proxy that signs people in

oauth2-proxy, Pomerium, Cloudflare Access and Teleport sign people in before a request gets
through. The proxy then tells vitrine in a header who it is.

Anybody can send a header, so vitrine has to know that this one came from the proxy.

**Plain headers.** You say where the proxy is, and vitrine refuses these headers from
anywhere else:

```sh
VITRINE_AUTH=proxy
VITRINE_TRUSTED_PROXIES=10.0.0.0/8
```

Instead of that, or on top of it, the proxy can add a secret that only it knows:

```sh
VITRINE_PROXY_SECRET="X-Proxy-Secret: <random>"
```

The header names are those of oauth2-proxy. If yours are different, change them:

```sh
VITRINE_PROXY_EMAIL_HEADER=X-Forwarded-Email
VITRINE_PROXY_USER_HEADER=X-Forwarded-User
VITRINE_PROXY_NAME_HEADER=X-Forwarded-Preferred-Username
VITRINE_PROXY_GROUPS_HEADER=X-Forwarded-Groups
```

**A signed header.** Some proxies sign what they say. vitrine checks the signature
with the proxy's public keys, so it doesn't matter where the request came from. For
Cloudflare Access:

```sh
VITRINE_AUTH=proxy
VITRINE_PROXY_JWT_HEADER=Cf-Access-Jwt-Assertion
VITRINE_PROXY_JWT_JWKS=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs
VITRINE_PROXY_JWT_ISSUER=https://<team>.cloudflareaccess.com
VITRINE_PROXY_JWT_AUDIENCE=<application audience tag>
```

Google's proxy uses the header `X-Goog-Iap-Jwt-Assertion`, and Pomerium
`X-Pomerium-Jwt-Assertion`.

### Protect one path only

vitrine reads these headers at one address: `/auth/proxy`. The proxy must ask for
sign-in **there and nowhere else**, because these requests come without the proxy's cookie:

| Path | Who sends them |
|---|---|
| `/mcp`, `/api/v1/*`, `/oauth/*`, `/.well-known/*` | agents, with their own tokens |
| `/a/*` | people who open a public link |
| `/c/*` | the files of a page. The page is in a sandbox, so the browser sends no cookies |

If the proxy guards `/c/`, pages show without their images and scripts. This is true for any
proxy in front that wants its own cookie, whatever `VITRINE_AUTH` is.

vitrine itself checks access on these paths. For the files under `/c/`, the address
has a key in it that stands for the person who opened the page.
Whoever gets such an address can open that page's files, until that person signs out
or loses access.

If the proxy has a start page for signing in, vitrine can send people there. `{rd}`
becomes the address to come back to:

```sh
VITRINE_PROXY_LOGIN_URL=/oauth2/start?rd={rd}
```

## exe.dev

`VITRINE_AUTH=exedev` needs nothing else. The proxy of exe.dev sets the headers and
removes any that a visitor sends. vitrine can't check that a request came through that proxy,
so make sure that the server can't be reached in another way.

## Your own computer

With `VITRINE_AUTH=dev` you type any email and are signed in. It works only on a
loopback address such as `127.0.0.1`.

## Who may sign in

A login service may know more people than you want to let in. Google, for example, knows
everybody with a Google account. Two lists narrow it down, and if you set both, a person must
pass both.

```sh
VITRINE_ALLOW_SIGNIN=@example.com,friend@other.org   # emails, or whole domains
VITRINE_ALLOW_GROUPS=engineering,design              # groups from the login service
```

A third list says who may *make* artifacts. Others can still open what is shared with
them:

```sh
VITRINE_CREATORS=@example.com
```
