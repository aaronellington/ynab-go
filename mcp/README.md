# MCP for YNAB

An MCP server that lets AI assistants work with YNAB budgets. Several people can share one server: each signs in to their own YNAB account and chooses read-only or read and write access.

> We are not affiliated, associated, or in any way officially connected with YNAB or any of its subsidiaries or affiliates. The official YNAB website can be found at <https://www.ynab.com>.

## Limits set by YNAB

Every operator needs their own YNAB OAuth application. YNAB [does not approve](https://api.ynab.com/#oauth-applications) applications that connect AI assistants, so yours stays in Restricted Mode: it can obtain 25 access tokens for users other than yourself. Every new connection uses at least one. A large public server is therefore not possible at the moment.

YNAB also allows 200 requests per hour for each access token.

## Deploy

1. In YNAB, open Account Settings, then Developer Settings, and create an OAuth application. Set the redirect URI to `https://<your host>/oauth/callback`. Do not enable default budget selection.
2. Copy [`compose.yaml`](./compose.yaml) and [`.env.example`](./.env.example) to the host, rename the latter to `.env`, and fill it in.
3. Point a reverse proxy with HTTPS at port 8080. If the server is reachable from the internet, set `ALLOWED_YNAB_USER_IDS` and add rate limiting in the proxy.
4. Run `docker compose up -d`.

Then add `https://<your host>/mcp` to an MCP client, for example:

```shell
claude mcp add --transport http ynab https://<your host>/mcp
```

Clients that run in the cloud can only use a server that is reachable from the internet.

To find a user ID for the allowlist, let the person try to sign in. The refusal names their ID, and so does the log.

Run one instance per database. Back up `ENCRYPTION_KEY` separately from the `/data` volume.

### Images

`ghcr.io/aaronellington/mcp-for-ynab` is published for amd64 and arm64:

- `latest`, `main` and `sha-…` for every merge to main
- `1.2.3`, `1.2` and `latest` for tagged releases

## Tools

| Tool | Purpose |
| --- | --- |
| `get_user` | ID of the signed-in user |
| `list_budgets` | Budgets and their currencies |
| `get_budget` | One month of a budget, by category |
| `get_budget_settings` | Date and currency format |
| `list_accounts`, `get_account` | Accounts and balances |
| `list_transactions` | Transactions, with filters |
| `create_account` | New account, only with write access |

## Security

- Clients get tokens from this server and never see YNAB's. YNAB tokens are encrypted in the database, and this server's own tokens are stored as hashes.
- Read-only access is enforced twice: the write tool is missing, and the YNAB token itself is read-only.
- Budget data is not stored. People can delete their sign-ins at `/disconnect`.

## Development

```shell
make lint test
```

To run locally, set `PUBLIC_URL=http://localhost:8080` and `DATABASE_PATH=./.config/tmp/mcp.db`, and register `http://localhost:8080/oauth/callback` as a redirect URI.
