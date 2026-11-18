# ViewScale

Self-hosted remote access to your Windows and Linux devices, for people and AI agents.

## Run

```bash
docker run -d -p 8080:8080 -e ADMIN_EMAIL=you@example.com -e ADMIN_PASSWORD=change-me -v viewscale:/data ghcr.io/incodewespeak/viewscale:latest
```

Open `https://localhost:8080`.

## Settings

| Variable | Purpose |
| --- | --- |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | Owner account, made when there are no accounts. |
| `TLS_CERT`, `TLS_KEY` | Your certificate. Default: self-signed. |
| `PROXY_IP_HEADER` | Header holding the caller's address behind a proxy. |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD`, `SMTP_FROM` | Mail for 2FA codes. |
| `STUN_URLS` | STUN servers for direct connections. |

## Data

Everything lives in `/data`. Back it up whole.

| Path | What |
| --- | --- |
| `app-server.db` | Database. |
| `server.key` | Encrypts SSO and TOTP secrets in the database and signs device updates. Lose it and every device must be reinstalled and every TOTP enrolled again. |
| `tls/` | Self-signed certificate, when you give none. |

Each device keeps its own folder: `/var/lib/viewscale/<id>/` on Linux, `%ProgramData%\ViewScale\<id>\` on Windows.

| Path | What |
| --- | --- |
| `config.json` | The device: app server, ID, its private key, the server's public key, its Policy and the Policy updates switch. |
| `appliances/<id>/config.json` | Each appliance it routes: address, port, protocol, its Policy and its SSH host key. Policy updates off keeps these Policies too. |
| `appliances/<id>/profile/` | A web appliance's browser profile, its sign-ins in it. |
| `audit.log` | What was done on the device. Uninstalling removes the rest and keeps this. |

## Hardening

Every route checks its own credentials: members sign in (password or SSO, then 2FA), devices use their keys, MCP clients use OAuth and guests use their invite link.

### Routes

| Feature | Routes |
| --- | --- |
| Web app | `/`, `/devices`, `/groups`, `/segments`, `/policy`, `/instructions`, `/team`, `/audit`, `/agents`, `/docs`, `/profile`, `/connect/*`, `/js/*`, `/css/*`, `/api/*` |
| Sign-in | `/login`, `/api/sign-in*`, `/oauth/callback` (SSO) |
| Devices | `/daemon/*` |
| MCP clients | `/mcp/*`, `/.well-known/*` |
| Guest invites | `/guest/*`, `/api/devices*`, `/js/*`, `/css/*` |

### Harden public routes

Block every route behind your proxy's sign-in, such as a Cloudflare Access application on the whole hostname. Then bypass only the routes of the features used from outside:

| Feature used from outside | Bypass |
| --- | --- |
| Devices | `/daemon/*` |
| Cloud MCP clients (Claude.ai, ChatGPT) | `/mcp/*`, `/.well-known/*` |
| Guest invites | `/guest/*`, `/api/devices*`, `/js/*`, `/css/*` |

Members pass the proxy's sign-in, then ViewScale's.

Devices accept any certificate, so anyone on the network path can impersonate the server to them.

## License

Copyright (C) 2026 InCodeWeSpeak. [AGPL-3.0](LICENSE). Contributions need the [CLA](CLA.md); see [CONTRIBUTING.md](CONTRIBUTING.md).
