# ViewScale

A self-hosted app server that lets any MCP client (Claude, ChatGPT, Claude Code, Cursor) or a signed-in person run commands on devices you own. The devices dial out, so nothing opens a port, and they never talk to each other. One installation is one organization.

## The interface

`web/` is already written and already calls the API, so whatever it calls must exist and answer in the shape it expects.

## Run it

Needs Go. Node 20+ is only for `web/check-ui.mjs`. The app server is its own module in `app-server/`, which serves the pages in `web/` from disk:

```bash
cd app-server
go run . -data ../.tmp/data -web ../web -dl ../vsmachine/dl -admin-email you@example.com
```

It is at `https://localhost:8080`, on a self-signed certificate it makes, so the browser warns once. It answers at any address that reaches it, always over https. `-admin-email` is required at first start: that address is the first owner. `ADMIN_PASSWORD` is their password; left blank, one is generated and written to the log once, as `first password`. Both are read only at first start. Everybody else is added by an Admin, with a password: there is no signing up. With no `SMTP_HOST`, mail goes to its output, for your eyes only: whoever reads that log holds every 2FA code. `-data` and `-web` move its files, for running from source, and are flags alone. Every other flag can be an environment variable of the same name, and secrets are only environment variables.

The database is `app-server.db` in the data folder. The migrations in `app-server/src/common/migrations/` are applied at start and tracked in a `migrations` table. Delete the file, and its `-wal` and `-shm`, to start over.

## Deploy

ViewScale runs in Docker. Copy `app-server/compose.yml.example` to `app-server/compose.yml`, which git ignores, fill it in, then from `app-server/`:

```bash
docker compose up -d --build
```

The image build compiles everything from source: the app server and the daemon's four builds (Windows and Linux, amd64 and arm64), so the host needs nothing but Docker. To update, `git pull` and run the same command. Everything it keeps stays on the `viewscale` volume. The build tools stay in Docker's build cache, which `docker builder prune` clears. `go run` works for development.

**Files.** The paths are fixed in the image: `/data/app-server.db`, `/data/tls/`, `/data/seal.key`, `/data/server.key`, the pages in `/web/` and the daemon's builds in `/dl/`. `seal.key` is made at first start and is what the single sign-on client secret and each person's TOTP secret are sealed with, so it stays with the database. `server.key` is made at first start too and is this app server's own key, which its daemon builds are signed with (see Releases). Back both up with the database: a lost `server.key` means every Device refuses the next update and has to be installed again.

**TLS.** The app server always serves https, and there is no plain HTTP listener: a proxy in front connects to it over https, and passes on the Host it was asked for, since same-origin checks read it. `TLS_CERT` and `TLS_KEY` are a certificate of your own. With neither, it makes a plain self-signed certificate, valid for 10 years, as `/data/tls/cert.pem` and `key.pem`. It is reissued only when it is missing or expired.

**Devices do not verify.** The daemon and the join scripts accept any certificate, on every server. The owner chose this, and it means anyone on the network path can stand in for the app server to a Device.

## Configuration

**Passwords.** A person sets a password in Profile. The first owner starts with `ADMIN_PASSWORD`, or the one in the log. Somebody locked out with no mail is given one on the server: `echo 'the password' | app-server set-password -email ADDRESS`, with `-db FILE` for a database that is not `/data/app-server.db`.

**Email.** Mail is only 2FA codes. They go out through the server `SMTP_HOST` names, on `SMTP_PORT` (587 by default), as `SMTP_USER` with `SMTP_PASSWORD`, from the address `SMTP_FROM` names, which is required with `SMTP_HOST`. Port 465 means TLS from the start, and any other port STARTTLS when the server offers it. `SMTP_PASSWORD` is environment only. With no `SMTP_HOST`, mail is written to the log, and the `email` and `either` 2FA settings are refused.

**STUN.** `STUN_URLS` names the STUN servers a direct path uses, comma separated. Blank is no STUN, so a direct path is tried on the local network alone. `compose.yml.example` fills it with Cloudflare's.

**Behind a proxy.** Only `/daemon/*` and `/mcp/*` have to be reachable from the internet; the rest can sit behind the proxy's own sign-in.

**Releases.** A release is the repository's `VERSION`: bump it with any change the daemon or the app server makes, and rebuild the image. The version is baked into the app server and every daemon build. At each start the app server describes the builds in `/dl` in `manifest.json` and signs it with its `server.key`, into `/data/release/`. A Device is given the server key's public half as it joins and keeps it in its `credentials.json`; told a different version as it connects, it fetches the manifest, takes it only if that key signed it, and the build only if its hash matches. So each installation releases to its own Devices and no other, and nothing depends on anybody else's key. A Device that joined before keys were given takes the key from its next connect.

## No development bypass

The app server never returns a sign-in link to its caller, and there are no token-gated development routes. Both existed once and both were doors that only had to be found. Signing in locally means a real password, and where 2FA asks for one a real code, sent or read from the app server's own output.

## License

Copyright (C) 2026 InCodeWeSpeak.

ViewScale is free software: you can redistribute it and/or modify it under
the terms of the GNU Affero General Public License as published by the Free
Software Foundation, version 3. It is distributed in the hope that it will be
useful, but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See [LICENSE](LICENSE)
for the full text. Contributions are accepted under the
[Contributor License Agreement](CLA.md); see [CONTRIBUTING.md](CONTRIBUTING.md).
