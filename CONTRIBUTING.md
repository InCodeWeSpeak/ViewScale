# Contributing

ViewScale is free software under the GNU Affero General Public License,
version 3; see [LICENSE](LICENSE).

Before a pull request can be merged, its author signs the
[Contributor License Agreement](CLA.md). The CLA check asks for it on your
first pull request: post the comment it gives, and that signature covers
every pull request after. The
agreement lets InCodeWeSpeak publish your contribution under the AGPL and in
a commercial edition of ViewScale, while you keep your copyright.

## Develop

```bash
cd app-server
OWNER_PASSWORD=change-me go run . -data ../.tmp/data -web ../web -downloads ../vsmachine/downloads -owner-email you@example.com
```

Bump `VERSION` with every change to the daemon or app server.
