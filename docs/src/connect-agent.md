# Connect an agent

Agents reach vitrine through **MCP**, a standard way for an agent to use tools on another
server. You give the agent one address: that of your vitrine, with `/mcp` at the end.

```text
https://artifacts.example.com/mcp
```

The agent asks the server which tools there are, and how to use them.

The **Settings** page of your vitrine shows this address and the commands below, ready to copy.

## Agents that can sign in

These agents open your browser once. You sign in to vitrine and approve the agent.

An agent that runs on somebody else's servers, such as Claude on the web or on a phone, can
only connect if your vitrine can be reached from the internet.

| Agent | What to do |
|---|---|
| Claude (web, desktop, mobile) | Settings → Connectors → Add custom connector, and paste the address |
| Claude Code | `claude mcp add --transport http artifacts https://artifacts.example.com/mcp` |
| Codex | `codex mcp add artifacts --url https://artifacts.example.com/mcp`, then `codex mcp login artifacts` |
| Gemini CLI | `gemini mcp add --transport http artifacts https://artifacts.example.com/mcp`, then `/mcp auth artifacts` inside Gemini |
| Pi | `pi install npm:pi-mcp-adapter`, then add `{"mcpServers": {"artifacts": {"url": "https://artifacts.example.com/mcp"}}}` to `~/.pi/agent/mcp.json` |

After you approve, vitrine sends your browser back to the agent. It does that only for
addresses it knows: Claude, ChatGPT, and programs on your own computer. For another agent on
the web you get an error about the redirect address, until the server's owner adds the
agent's host to [`VITRINE_OAUTH_REDIRECT_HOSTS`](running/settings.md#agents).

## Agents that only take a token

If an agent can't open a browser, create a **token** on the Settings page. It is a long secret
text that stands for you. The agent sends it with every request:

```text
Authorization: Bearer <token>
```

vitrine shows a token only once, when you create it.

## Scripts

Every tool is also a plain HTTP address, `/api/v1/tools/<name>`, that takes the tool's arguments
as JSON:

```sh
curl https://artifacts.example.com/api/v1/tools/list \
  -H "Authorization: Bearer $TOKEN" -d '{"limit": 5}'
```

## Taking access away

The Settings page lists your tokens and the agents you approved. **Revoke** stops one at once.

There are no limited tokens yet: each one can do everything that you can, including deleting
your artifacts.
