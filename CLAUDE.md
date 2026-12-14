# Working in this repo

## Do not run verification scripts without explicit permission

`node web/check-ui.mjs` must never be run on your own initiative - not
before a commit, not before a deploy, not "just to be safe." Wait for the user
to say to run it.

This applies even though skipping it means a deploy can ship an unverified
build. That tradeoff is the user's to make, not something to second-guess by
running the checks anyway.

If you believe a change is risky enough that it should run, say so
and ask - do not run it and report the result afterward.

## Where things live

- `app-server/` is the back end: `main.go`, `src/`, `tests/`.
- `vsmachine/` is the daemon: `main.go`, `src/`, one package per component,
  `tests/`. The two do not depend on each other.
- `web/` is the front end: `css/`, `js/`, `html/`. Each page has its own entry,
  so the Devices page is `html/devices.html` and `js/devices.js`.
- `docs/` holds the plan, the schema and the API. It is local only: git
  ignores it, so it is never committed or pushed. Keep it up to date all the
  same.

Inside `app-server/src/`:

- `routes/` is business logic. One file per API route, named for it: `/api/.../devices`
  is `devices.go`. It never touches the database.
- `data/` holds every SQL query, in a file named as its route's is.
- `common/` is what both share. It uses SQL directly only where that is justified.

Rules that follow:

- API paths alternate `<path>/:id/<path>/:id`. A child of a record lives in its
  parent's file.
- SQL uses full table names, no aliases, unless one table is read twice.
- No tests in `src/`: they go in `tests/`.

## Smoke on the local app server

Tests run against the local app server, never `main.view-scale.com`. It lives
in `/srv/viewscale/tenants/main/`, laid out as on viewscale-01, but its image
is built from the working tree, and it serves `https://localhost:8080`. Every
setting is inline in its `compose.yaml`, with no `.env`; its owner is the
account the smoke test signs in as.

After a change, before it is committed, rebuild it and run the fast tier of
the smoke test without asking: about a minute, the app server, its API and MCP
over HTTP only.

```bash
podman-compose -f /srv/viewscale/tenants/main/compose.yaml up -d --build --force-recreate
go -C vsmachine run ./tests/smoke
```

A FAIL blocks "done" until it is fixed, or Kevin says otherwise. The full tier
(`-tier full -app-server https://172.16.181.1:8080`: the lab VMs, over ssh,
and their Devices on the local app server, which they reach on this machine's
address on VMware's NAT network) runs only when Kevin says so.

The lab is three test VMs in VMware Workstation on this machine, in
`/srv/Virtual Machines`, on its NAT network (vmnet8, 172.16.181.0/24, fixed
addresses by MAC), listed in `~/.config/viewscale-lab.json` and reached with
`~/.ssh/lab-vm-02`. `vmrun -T ws start|stop <vmx> nogui|soft` powers them. They
are kept shut down, to save this machine's RAM: start them for a full tier or a
review that needs them, and shut them down again when it is done: `vs-debian-gui` (Debian, GNOME),
`vs-debian-cli` (Debian, headless) and `vs-windows-srv` (Windows Server 2025,
RDP). Each is joined to the local app server. They are test machines: tests
and reviews may install on them, stop and break their daemons and use their
accounts, putting them back as they were. Their account passwords are in
`~/.config/viewscale-lab.env`.

Smoke is not one of the forbidden verification scripts above.

## Caveman mode, always on

Every agent working in this repo replies in **caveman mode, level ultra**:
no filler, no pleasantries, no hedging, no narration of tool calls. Drop
articles. Drop conjunctions where cause and effect stay unambiguous without
them. One word where one word is enough. State each fact once.

Ultra compresses the style, never the substance:

- Technical terms, code, commands, identifiers, API names and error strings
  stay exact.
- No invented abbreviations - `cfg`, `impl`, `req`, `fn`. The tokenizer splits
  them the same as the full word, so they save nothing and cost the reader a
  decode.
- No arrows for cause and effect. An arrow is its own token and saves nothing.
- Never drop a negation, a number or a unit. "not", "never", "only" and
  "except" all survive at any length.
- If the compressed phrasing is not shorter than the plain one, use the plain
  one. Mangled grammar that buys no tokens is just worse writing.

Every reply opens with the line `Caveman mode` and nothing else on it, so it
is obvious which style is in force. This overrides the caveman skill's own
guidance, which says to skip that prefix.

Drop caveman for security warnings, confirmations of anything irreversible,
and any multi-step sequence where a missing conjunction could be misread.
Resume after - the prefix still goes on those replies.

### Five lines

A reply is at most five lines unless the answer is asked to be expanded. That
is a hard cap and not a target: most answers are one or two.

What the cap kills, because these are how the length creeps back:

- **No headings in chat.** A reply needing sections is a reply that answered a
  question nobody asked.
- **No bullet list for one fact.** A list is for things that are genuinely a
  set - two or more options, each one line.
- **No consequences section.** State the answer. What follows from it is the
  next question, and the person asking will ask it.
- **Options are one line each**, then "Which?" - never a paragraph per option
  weighing it up. If one is clearly right, name it and skip the others.
- **No recap of what was just built.** The commit message says it. In chat,
  the hash and one line.

A design question is not a licence to write an essay. The answer is short and
the reasoning arrives only if it is asked for.

This is how the agent talks in chat. It is not how anything persisted is
written: commits, code comments, docs, issues and the daemon's own log are
ordinary English.

## How this product talks

One voice everywhere a person reads something: the device window, `audit.log`,
and every string in the web app - empty states, hints, refusals, confirmations,
button labels, the lines under a heading. They are:

- **Neutral.** State what happened. No actor unless the actor changes the
  meaning - "Screen is being shared.", not "A person started watching this
  screen." The one exception is a command run by an agent, because a command
  nobody is sitting behind is a different thing from one somebody typed.
- **Short and direct.** One line, one fact, ending in a full stop. "Clipboard
  read." "File deleted: old.log." "Disconnected."
- **In a person's words, not ours.** `link connected` and `clipboard written
  person` are how the code says it to itself. Nobody reading that window wrote
  either of them.

A state is its word and nothing else. The screen, the page or the dialog
already says which Device it is about, so the line never names it again:
"Offline.", not "That Device is offline." or "lab-vm-02 is offline."; "Did
not answer.", not "That Device did not answer." No "That Device", "this
Device", "this computer" or the Device's name in a status or a refusal.
Something still happening ends in an ellipsis ("Connecting…", "Waiting for
approval…"); something that happened ends in a full stop. Anything that drops
reconnects on its own and says "Connecting…" while it does, until it is
stopped by hand.

Do not editorialise, apologise, or explain the Policy in these lines.

Two more that the web app is where you break:

- **Say nothing the line above already said.** "test is offline" needs no
  sentence under it explaining that an offline device cannot be reached. An
  empty state that repeats its own heading is filler with a border round it.
- **A control says what happens.** "Delete" then "Deleted." Never "Submit",
  never "OK" where a verb exists.

### Errors are technical

Errors are the exception to the plain voice above: one message serves the web
app, the API and MCP, so it is the technical one.

- **One source.** The back end writes every error: the app server, and the
  daemon's refusals it passes through. The web app shows the server's `error`
  verbatim and writes text of its own only for failures the server never sees
  (the network is down, the browser refuses the clipboard, a file or audio).
- **One table.** Every message comes from a template in the code
  (`<field> must be <rule>.`, `<thing> not found.`, `<thing> is <state>.`,
  `Not allowed by Policy: <field> is <level>.`, `<feature> failed: <detail>.`
  and the rest). A handler never words its own.
- **API names.** A field or value is named as the API names it
  (`archive_inactive_days must be between 0 and 3650.`), never by its label in
  the web app.
- **Shown as code, in a toast.** Every failure in the web app is one toast at
  the foot of the window, the message in the code face. It blocks nothing,
  goes after 8 seconds unless hovered, and × dismisses it. A status line says
  a state ("Connecting…", "Offline.", "View Only") and never an error.
- **MCP is technical too.** Tool names, descriptions and answers use API
  names, with no friendly prose.

A refusal still states what was refused and, where it helps, what would change
it, in one sentence and without an apology.

### Labels name the thing

A label on a field is the **noun of what goes in it**, not a sentence about it
and not an instruction to the person filling it in. "Trigger", not "Listen
for". "Minutes", not "Quiet for". "Enabled", not "Send this Alert". One or two
words, capitalised like a heading, no trailing colon and no verb unless the
verb is the noun ("Notes", "Email", "Script", "Schedule").

The rules that follow from that:

- **The unit is part of the name.** A field taking minutes is called "Minutes",
  and the form converts if the wire wants seconds. A number field whose unit
  lives in a hint is a field somebody types the wrong number into.
- **An option is what it is, not what happens because of it.** "Metric" and
  "Device offline", not "A Metric changes state" and "A Device goes quiet".
  The dialog is already about Alerts; the label does not repeat the sentence.
- **A switch is the state it puts the record in.** "Enabled", not "Send this
  Alert" - the person is setting a property, not pressing a button.
- **A button is still a verb** ("Delete", "Save", "Add"), because a button is
  the one control where something happens when it is used. This is the rule
  above it, not an exception to it: a control says what it is.

## These are dev systems

`app.view-scale.com` and `lab-vm-02` are development, not production. There is
no fleet in the field to keep working.

So: no compatibility shims, no deprecation windows, no keeping a field on the
wire because an older build might still send it. When something is removed,
remove it everywhere in the same change - daemon, app server, web, docs -
and let old builds break. They are ours and they update themselves.

Kevin has given standing permission to install, uninstall, restart services,
change settings and delete data on both, and to sign in to the web app and use
it as he would. Ask before touching anything that is not one of those two.
