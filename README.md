# ViewScale

Work together: remote access for AI agents and people. Self-hosted.

<a href="https://buymeacoffee.com/incodewespeak"><img src="https://cdn.buymeacoffee.com/buttons/v2/default-yellow.png" alt="Buy me a coffee" height="50"></a>

## Run

Save this as `compose.yaml`, set your email and password, then run `docker compose up -d`.

```yaml
name: viewscale
services:
  app-server:
    image: ghcr.io/incodewespeak/viewscale:latest
    ports:
      - "8080:8080"
    environment:
      # Owner Credentials: Required for first setup, creates the owner when there are no existing users.
      OWNER_EMAIL: you@example.com
      OWNER_PASSWORD: change-me

      # TLS Cert: Optional, set a custom TLS certificate here. If not provided, a self signed cert will be generated.
      TLS_CERT: ""
      TLS_KEY: ""

      # Proxy IP header: Optional, only if using a proxy like NGINX or Cloudflare
      PROXY_IP_HEADER: ""

      # STUN URL: Optional, only if using this across the internet
      STUN_URLS: stun:stun.cloudflare.com:3478
    volumes:
      - viewscale:/data
    restart: unless-stopped

volumes:
  viewscale:
    name: viewscale
```

Open `https://localhost:8080`. To update, run `docker compose pull` and `docker compose up -d` again.

## Deployment Examples

### Example 1: LAN only

```yaml
STUN_URLS: ""
```

Restrict to your network:

| Feature | Restrict |
| --- | --- |
| App Server | `/*` |

### Example 2: Cloudflare Access with Remote Devices

```yaml
PROXY_IP_HEADER: CF-Connecting-IP
STUN_URLS: stun:stun.cloudflare.com:3478
```

Require a sign-in on the App Server, or restrict it to your network or VPN:

| Feature | Restrict |
| --- | --- |
| App Server | `/*` |

Then allow only the features used from outside:

| Feature | Make Public |
| --- | --- |
| Device daemon | `/api/daemon*`, `/join.sh`, `/join.ps1` |
| MCP clients | `/api/mcp*`, `/.well-known/*` |
| Guest invites | `/guests/*`, `/js/*`, `/css/*`, `/api/guests/*` |
| Join page | `/join*`, `/js/*`, `/css/*`, `/api/daemon*` |

## License

Copyright (C) 2026 InCodeWeSpeak. [AGPL-3.0](LICENSE). Contributions need the [CLA](CLA.md); see [CONTRIBUTING.md](CONTRIBUTING.md).
