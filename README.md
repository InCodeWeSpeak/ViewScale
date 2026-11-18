# ViewScale

Self-hosted server that lets MCP clients (Claude, ChatGPT, Cursor) and signed-in people run commands on devices you own. Devices dial out, so no ports open on them.

## Run

```bash
docker run -d -p 8080:8080 -e ADMIN_EMAIL=you@example.com -v viewscale:/data ghcr.io/incodewespeak/viewscale:latest
```

Open `https://localhost:8080`. The certificate is self-signed unless you give your own. With no `ADMIN_PASSWORD`, the first password is written to the log once.

To build from source instead, copy `app-server/compose.yml.example` to `app-server/compose.yml`, then run `docker compose up -d --build` from `app-server/`.

## Settings

| Variable | Purpose |
| --- | --- |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | First owner. Read at first start only. |
| `TLS_CERT`, `TLS_KEY` | Your certificate. Default: self-signed. |
| `PROXY_IP_HEADER` | Header holding the caller's address behind a proxy. |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD`, `SMTP_FROM` | Mail for 2FA codes. Unset: codes go to the log. |
| `STUN_URLS` | STUN servers for direct connections. Blank: local network only. |

A proxy in front must connect over https and pass the Host header. Only `/daemon/*` and `/mcp/*` need to be public.

## Back up

`/data`: the database, `seal.key` (encrypts secrets) and `server.key` (signs device updates). Losing `server.key` means every device must be reinstalled.

Locked out: `echo 'new password' | docker exec -i CONTAINER /app-server set-password -email ADDRESS`.

## Develop

```bash
cd app-server
go run . -data ../.tmp/data -web ../web -dl ../vsmachine/dl -admin-email you@example.com
```

Bump `VERSION` with every change to the daemon or app server.

## License

Copyright (C) 2026 InCodeWeSpeak. [AGPL-3.0](LICENSE). Contributions need the [CLA](CLA.md); see [CONTRIBUTING.md](CONTRIBUTING.md).
