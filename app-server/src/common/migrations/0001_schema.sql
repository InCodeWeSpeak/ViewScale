-- ViewScale — the schema. Binding.
--
-- One installation is one organisation: there is no tenant above these tables.
--
-- THIS IS NOT A SUGGESTION. A rebuild uses SQL, and uses this schema: these
-- tables, these columns, these names, these types, this nullability, these
-- constraints. Not a document store, not an ORM's idea of the same thing, not
-- a renamed column because another name reads better.
--
-- Deviating is allowed only for a reason that is presented and agreed before
-- the change is made, and only two kinds of reason count: it is insecure as
-- written, or it is measurably too slow. "Cleaner", "more idiomatic", "the
-- library prefers it" are not reasons. A silent deviation is a defect, however
-- well it works, because every other file here describes behaviour that reads
-- and writes exactly these rows.
--
-- This file is app-server/src/common/migrations/0001_schema.sql, which is what
-- actually ships. A change is made to both.

CREATE TABLE users (
  id            TEXT PRIMARY KEY,                 -- usr_...
  email         TEXT NOT NULL UNIQUE,
  name          TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  last_login_at INTEGER,
  -- A password sign-in: its argon2id hash, or NULL for an account with none.
  password_hash    TEXT,
  -- A sign-in between its password and its last step, one at a time, each
  -- replaced by the next and cleared by the statement that spends it: step_hash
  -- is the token the browser holds, hashed, good for ten minutes; code_hash the
  -- emailed code, hashed with the address. code_tries counts the tries at the
  -- step, TOTP and emailed alike; the fifth wrong one spends it.
  code_hash            TEXT,
  code_expires_at      INTEGER,
  code_tries           INTEGER NOT NULL DEFAULT 0,
  step_hash            TEXT,
  step_expires_at      INTEGER,
  -- Two-factor. totp_secret is sealed with a key derived from the app server's
  -- own, server.key, and NULL for a person without TOTP. totp_pending is a secret being set up,
  -- sealed the same way, until a first code confirms it. totp_used_step is the
  -- last 30-second step a code was accepted for: nothing at or before it is
  -- accepted again. email_codes is 1 for a person who turned email codes on.
  totp_secret          TEXT,
  totp_pending         TEXT,
  totp_used_step       INTEGER,
  email_codes          INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE identities (
  id           TEXT PRIMARY KEY,                  -- idn_...
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider     TEXT NOT NULL CHECK (provider IN ('sso')),
  provider_uid TEXT NOT NULL,                      -- issuer|sub
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  UNIQUE (provider, provider_uid)
);

-- The installation's own settings: one row, id 1, made at first start with
-- name "ViewScale", a Default Policy and a Default Segment.
CREATE TABLE settings (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  name               TEXT NOT NULL,
  default_segment_id TEXT REFERENCES segments(id),
  -- The Policy a personal Machine joins with when its code names none: it is in
  -- no Segment, so no Segment's default applies. Never NULL once the app server has
  -- written the row.
  personal_policy_id TEXT REFERENCES policies(id),
  -- How many Machines of their own each member may have. Lowering it archives
  -- nothing; it stops new ones.
  personal_limit     INTEGER NOT NULL DEFAULT 5,
  agent_prompt       TEXT,
  person_prompt      TEXT,
  -- Days of activity kept, 1 to 3650; set to 3 when the row is made.
  retention_days     INTEGER NOT NULL DEFAULT 1,
  -- Which ways in open a Session: password, sso or both, space-separated.
  sign_in            TEXT NOT NULL DEFAULT 'password',
  -- What a password sign-in has to get past. Single sign-on skips it: the
  -- provider handles it.
  two_factor         TEXT NOT NULL DEFAULT 'off' CHECK (two_factor IN ('off','totp','email','either')),
  -- The installation's own OpenID Connect provider. The secret is sealed with
  -- a key derived from the app server's own, server.key, and never read back
  -- out.
  sso_issuer         TEXT,
  sso_client_id      TEXT,
  sso_client_secret  TEXT
);

/* Who is in, and what they may do. Adding somebody makes their user row, so
   a member points at a user from its first moment and the role is theirs from
   its first moment -- there is nothing to accept and nothing to expire. Whether
   they have ever signed in is users.last_login_at. The first owner comes from
   the ADMIN_EMAIL setting at first start; ownership moves between members. */
CREATE TABLE members (
  user_id     TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  role        TEXT NOT NULL CHECK (role IN ('owner','admin','power','operator','limited')),
  added_by_id TEXT REFERENCES users(id),
  created_at  INTEGER NOT NULL,
  disabled_at INTEGER,
  -- The access time frame: when a Power User, an Operator or a Limited member
  -- may use the app server at all, in unix seconds (UTC). NULL is no bound. Outside
  -- it every request is refused, "Access expired." or "Access starts <date>.",
  -- and nothing is revoked. An Admin and the Owner never have one: promoting
  -- somebody clears it.
  active_from  INTEGER,
  active_until INTEGER,
  -- Whether every Segment, and every Policy, made from now on is given to this
  -- member, by the data layer. A Limited member is added with neither.
  new_segments INTEGER NOT NULL DEFAULT 1,
  new_policies INTEGER NOT NULL DEFAULT 1
);

-- A label kept on Machines. It decides nothing: who reaches a Machine is its
-- Segment, what may be done to it is its Policy.
CREATE TABLE groups (
  id           TEXT PRIMARY KEY,                    -- grp_...
  name         TEXT NOT NULL UNIQUE,
  description  TEXT,
  person_prompt TEXT,                               -- shown once, alongside the Policy's and the Machine's own
  agent_prompt TEXT,                                -- a standing instruction; agents must accept it
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);

CREATE TABLE segments (
  id            TEXT PRIMARY KEY,                    -- seg_...
  name          TEXT NOT NULL UNIQUE,
  description   TEXT,
  person_prompt TEXT,
  agent_prompt  TEXT,                                -- a standing instruction; agents must accept it
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  -- The Segment's default Policy: what a Machine joining it takes when its code
  -- names none, and what a personal Machine takes from the default Segment.
  -- Never NULL once the app server has written the row; the app server holds the rule.
  policy_id     TEXT REFERENCES policies(id)
);

-- Which Segments a member was given. With policy_memberships it decides which
-- Machines in a Segment they reach: one whose Segment and Policy were both
-- given. Given none is none reached.
CREATE TABLE segment_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  segment_id TEXT NOT NULL REFERENCES segments(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, segment_id)
);

CREATE TABLE policies (
  id                        TEXT PRIMARY KEY,      -- pol_...
  name                      TEXT NOT NULL UNIQUE,
  description               TEXT,
  -- What a Machine holding this Policy holds, its rules and its Scripts,
  -- hashed by the app server whenever any of that changes. Not its name or
  -- description. NULL until first worked out: a Policy the app server finds
  -- NULL is hashed the first time it is handed to a Machine.
  hash                      TEXT,
  -- Every setting is one level, held once for people and once for agents:
  -- off refuses, prompt asks the person at the computer on the Machine's
  -- approval card (an Allow holds for the session, for that audience), and
  -- allow goes ahead with no question. There are no command patterns. All of
  -- them are in the hash.
  --
  -- Connect: opening a channel at all, the gate before every other setting,
  -- chat included. It replaces Access approval, and runs on temporary
  -- sessions too.
  person_connect            TEXT NOT NULL DEFAULT 'allow' CHECK (person_connect IN ('off','prompt','allow')),
  agent_connect             TEXT NOT NULL DEFAULT 'allow' CHECK (agent_connect IN ('off','prompt','allow')),
  -- Commands: a command on a channel, an agent's run, the terminal. A Script
  -- is not held to it: it runs because its Policy names it.
  person_commands           TEXT NOT NULL DEFAULT 'prompt' CHECK (person_commands IN ('off','prompt','allow')),
  agent_commands            TEXT NOT NULL DEFAULT 'prompt' CHECK (agent_commands IN ('off','prompt','allow')),
  -- Screen View: watching, the list of screens, and the computer's sound.
  person_screen_view        TEXT NOT NULL DEFAULT 'prompt' CHECK (person_screen_view IN ('off','prompt','allow')),
  agent_screen_view         TEXT NOT NULL DEFAULT 'prompt' CHECK (agent_screen_view IN ('off','prompt','allow')),
  -- Screen Control: pointer and keyboard, choosing a screen, the clipboard.
  -- Never above Screen View for the same audience: the app server refuses it,
  -- "Screen Control cannot exceed Screen View.". Off for agents unless
  -- somebody turns it on.
  person_screen_control     TEXT NOT NULL DEFAULT 'prompt' CHECK (person_screen_control IN ('off','prompt','allow')),
  agent_screen_control      TEXT NOT NULL DEFAULT 'off' CHECK (agent_screen_control IN ('off','prompt','allow')),
  -- Files: listing, taking, sending and deleting, one decision. It was four
  -- -- none, download, upload, both -- and the two directions do not separate
  -- in practice: listing a directory is how a caller that may only write
  -- finds out whether what it wrote landed, and anything that can write into
  -- a folder on a Machine running as SYSTEM can arrange to read from it.
  -- People's alone: an agent reaches no files, and works on them through
  -- commands.
  person_files              TEXT NOT NULL DEFAULT 'prompt' CHECK (person_files IN ('off','prompt','allow')),
  -- Elevate: raising this Machine to administrator for the session. prompt
  -- is Windows' own UAC prompt someone at the computer answers, not the
  -- approval card, and is not kept for the session; allow is that, or an
  -- administrator's name and password from the viewer. A Policy that lets a
  -- person elevate does not let their agent.
  person_elevate            TEXT NOT NULL DEFAULT 'prompt' CHECK (person_elevate IN ('off','prompt','allow')),
  agent_elevate             TEXT NOT NULL DEFAULT 'off' CHECK (agent_elevate IN ('off','prompt','allow')),
  person_prompt             TEXT,
  agent_prompt              TEXT,
  updated_at                INTEGER NOT NULL
);

-- Which Policies a member was given: with segment_memberships, which Machines
-- in a Segment they reach, and for a power user the Policies they may set on a
-- Machine or name on a join code. Owners and admins set any.
CREATE TABLE policy_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  policy_id  TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, policy_id)
);

CREATE TABLE machines (
  id                 TEXT PRIMARY KEY,             -- mch_...
  name               TEXT NOT NULL,
  hostname           TEXT NOT NULL,
  -- 'macos' is still allowed here and refused at join: narrowing it means
  -- rebuilding the table every other one points at, to refuse a value no row
  -- holds. It is where macOS comes back first.
  os                 TEXT NOT NULL CHECK (os IN ('windows','macos','linux')),
  os_version         TEXT,
  arch               TEXT NOT NULL,
  vsmachine_version  TEXT,
  public_key         TEXT NOT NULL,                -- Ed25519, base64url. Public half only.
  -- 0 is a temporary session: owned by whoever issued its code, in no Segment,
  -- and counted toward no limit. Install, from its Connect page, makes it 1 and
  -- puts it in a Segment or in somebody's own list. Read as `session`
  -- (installed = 0) by MACHINE_FROM.
  installed          INTEGER NOT NULL DEFAULT 0,
  run_as             TEXT NOT NULL DEFAULT 'user' CHECK (run_as IN ('system','user')),
  policy_id          TEXT REFERENCES policies(id),
  -- The hash of the Policy the Machine says it holds, written when it changes.
  -- Whether that is its Policy is worked out wherever the Machine is read, by
  -- the app server's machine reads, and never stored.
  policy_hash        TEXT,
  -- The member whose own Machine this is; NULL is one in a Segment. A personal
  -- Machine is reached by its owner and by owners and admins, and by nobody
  -- else whatever Segments they are in. It moves to a Segment, never back. A
  -- session's is whoever issued its code, so it is reached the same way.
  owner_id           TEXT REFERENCES users(id) ON DELETE CASCADE,
  -- The Segment the Machine is in. A personal Machine is in none, and so is a
  -- session.
  segment_id         TEXT REFERENCES segments(id),
  -- A session's: the Segment its code named. It does not put the session in
  -- it: it picked the session's Policy when the code named none, and is the
  -- Destination Install starts on. NULL once installed.
  session_segment_id TEXT REFERENCES segments(id) ON DELETE SET NULL,
  group_id           TEXT REFERENCES groups(id),
  person_notes       TEXT,
  agent_notes        TEXT,
  person_prompt      TEXT,
  agent_prompt       TEXT,
  -- Where its connection came from, as the app server saw it: the network's
  -- public address, not the computer's own.
  public_ip          TEXT,
  -- The computer's own addresses, one per interface, comma-separated.
  local_ips          TEXT,
  last_online_at     INTEGER,
  last_offline_at    INTEGER,
  -- When a channel to it last opened, of any kind: written by the connect gate
  -- once per channel, never per message.
  last_connected_at  INTEGER,
  created_at         INTEGER NOT NULL,
  archived_at        INTEGER,
  -- The code it joined with. A temporary code's row is gone once redeemed;
  -- this is how the dialog that made it sees the Machine arrive.
  join_code          TEXT,
  CHECK ((owner_id IS NULL) <> (segment_id IS NULL))
);

-- The Machines in a Segment assigned to a member, any role: each reached
-- whatever its Segment and Policy, and nothing else of theirs with it. Machines
-- in a Segment only.
CREATE TABLE machine_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  machine_id TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, machine_id)
);

-- A temporary code is six digits, single use, dead fifteen minutes after
-- issue, and only ever starts a session. A permanent code is nine digits,
-- never expires, is spent by nobody, and only ever installs -- it seats a
-- whole fleet. segment_id and policy_id are what the Machine is pre-assigned
-- instead of the defaults; any left null fall back the way /api/daemons
-- already falls back. A session is in no Segment: the one its code names picks
-- its Policy and is where its Install starts.
CREATE TABLE join_codes (
  code        TEXT PRIMARY KEY,                    -- '123-456' or 9 digits
  label       TEXT,
  segment_id  TEXT REFERENCES segments(id),
  policy_id   TEXT REFERENCES policies(id),
  -- Its issuer, when a temporary code was issued from My Machines: it names no
  -- Segment, so the session's Install starts on My Machines. NULL names
  -- segment_id, or the default.
  owner_id    TEXT REFERENCES users(id) ON DELETE CASCADE,
  -- Who issued it. A temporary code is listed to its issuer and cancelled by
  -- them alone, and the session it starts is theirs; a permanent one is listed
  -- to every member.
  issuer_id   TEXT REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL DEFAULT 'temporary' CHECK (kind IN ('temporary', 'permanent')),
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL                      -- created_at + 15 min; unused by 'permanent'
);
-- A temporary code is deleted the moment it is redeemed. Keeping the row said
-- which Machine it seated, which the Machine's own row and the trail's
-- machine.joined already say, and left a spent code to sweep later.

/* One authenticated connection. A browser's cookie is vs_session.

   An agent's Session also carries its sign-in: the client it was lent to,
   its scopes, the one-time code until it is exchanged, and its one pair of
   tokens, token_hash being the access token. One pair at a time, so columns
   rather than a table, and they go when the Session goes.

   A guest's Connection is a Session too: kind 'guest', opened by 'link' when a
   guest link is opened, with no user and the invite it came from. Its cookie
   is vs_guest, never vs_session, so it never meets a member's sign-in in the
   same browser, and only the Connect channel of its invite's Machine takes
   it. */
CREATE TABLE sessions (
  id             TEXT PRIMARY KEY,
  user_id        TEXT REFERENCES users(id) ON DELETE CASCADE,  -- NULL for a guest alone
  kind           TEXT NOT NULL CHECK (kind IN ('person','agent','guest')),
  token_hash     TEXT,
  ip             TEXT,
  -- Shown on the Connections list as the browser it names, and in full on the
  -- Connection itself: it is what answers "is this one mine".
  user_agent     TEXT,
  created_at     INTEGER NOT NULL,
  last_used_at   INTEGER,                           -- also what the idle lapse is measured from
  expires_at     INTEGER NOT NULL,
  revoked_at     INTEGER,
  -- The way in it was opened by. An agent's is the person's who lent it.
  -- Narrowing settings.sign_in revokes what it no longer takes. A guest's is
  -- 'link', which sign_in never names, so narrowing it leaves guests alone.
  via            TEXT NOT NULL DEFAULT 'password' CHECK (via IN ('password','sso','link')),
  -- An agent's only: the app it signed in through. An API key has none, which
  -- is what tells the two apart.
  client_id        TEXT,
  scopes           TEXT,                            -- space-separated
  token_expires_at INTEGER,                         -- the access token in token_hash
  refresh_hash     TEXT,
  code_hash        TEXT,                            -- until it is exchanged
  code_challenge   TEXT,
  code_redirect    TEXT,
  code_expires_at  INTEGER,
  -- A guest's invite. Ending the invite revokes the guest's Connections, and
  -- deleting it deletes them.
  invite_id      TEXT REFERENCES machine_invites(id) ON DELETE CASCADE,
  CHECK ((kind = 'guest') = (user_id IS NULL)),
  CHECK ((kind = 'guest') = (invite_id IS NOT NULL))
);
CREATE INDEX sessions_refresh ON sessions (refresh_hash) WHERE refresh_hash IS NOT NULL;
CREATE INDEX sessions_code    ON sessions (code_hash)    WHERE code_hash IS NOT NULL;
CREATE INDEX sessions_invite  ON sessions (invite_id)    WHERE invite_id IS NOT NULL;

/* One MCP session: one chat window of an agent's, on its Connection. Made by
   initialize, whose answer names it in Mcp-Session-Id, and named by every
   request after. Two windows signed in with one token share the Connection,
   its access and its revocation, and each holds its own Machine on rules it
   agreed itself.

   The hold: the Machine the window has taken up and the rules it agreed to,
   one Machine at a time. Cleared when the window connects elsewhere, when the
   rules change, or when the Machine goes. The channel is the window's to that
   Machine, open there while the hold lasts; NULL when the Machine was offline
   as the rules were agreed. The row goes when the client ends it (DELETE),
   when the sweep finds it idle and its hold, or the row itself, older than an
   hour, and with its Connection. */
CREATE TABLE mcp_sessions (
  id               TEXT PRIMARY KEY,                -- mcs_...
  session_id       TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  held_machine_id  TEXT REFERENCES machines(id) ON DELETE SET NULL,
  held_prompt_hash TEXT,
  held_agreed_at   INTEGER,
  held_channel_id  TEXT,
  created_at       INTEGER NOT NULL,
  last_used_at     INTEGER NOT NULL
);
CREATE INDEX mcp_sessions_session ON mcp_sessions (session_id);
CREATE INDEX mcp_sessions_held    ON mcp_sessions (held_machine_id) WHERE held_machine_id IS NOT NULL;

/* One more member, or a guest with no account, let onto one Machine by
   somebody connected to it: the host. Only a person on a Machine's Connect
   page invites, so host_session_id is always a person's Connection, and it is
   the lifeline: an invite has no time limit and lasts while that Connection
   has a channel open to the Machine. When its last one closes and it does not
   come back within a minute, the Machine's object sets ended_at on its open
   invites there and closes the invitees' channels, "Host disconnected.";
   Remove ends one the same way. The Machine going offline ends nothing. A
   member invite is reach: an open one lets that member, and their agents, onto
   the Machine as a Segment would. A guest invite is a link, /web/guest/<token>,
   shown once; only the token's hash is kept. It opens once: the first browser
   claims it and comes back by its cookie, and any other is refused. */
CREATE TABLE machine_invites (
  id              TEXT PRIMARY KEY,                       -- inv_...
  machine_id      TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
  host_session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, -- the lifeline
  invited_by_id   TEXT NOT NULL REFERENCES users(id)    ON DELETE CASCADE, -- the host, as a person
  user_id         TEXT REFERENCES users(id) ON DELETE CASCADE, -- a member; NULL for a guest
  name            TEXT,                                   -- a guest's name, as typed; NULL for a member
  token_hash      TEXT UNIQUE,                            -- a guest link's secret, hashed; NULL for a member
  created_at      INTEGER NOT NULL,
  ended_at        INTEGER,                                -- the host gone, or Remove
  claimed_at      INTEGER,                                -- a guest link opened, by the one browser that keeps it
  CHECK ((user_id IS NULL) <> (token_hash IS NULL)),
  CHECK ((token_hash IS NULL) = (name IS NULL))
);

/* A client that registered itself for an agent's sign-in. It has no Session
   yet, so it is a table of its own; read only while the app is being
   connected, so it is kept an hour and swept as new ones arrive. */
CREATE TABLE oauth_clients (
  id            TEXT PRIMARY KEY,                   -- cli_...
  name          TEXT NOT NULL,
  redirect_uris TEXT NOT NULL,                      -- a JSON array
  secret        TEXT,
  created_at    INTEGER NOT NULL
);
CREATE INDEX oauth_clients_created ON oauth_clients (created_at);

/* The trail: the requests, and nothing else. Every write that arrived over the
   API, and every channel opened -- a screen, a chat, files: a WebSocket
   upgrade, a GET that does something -- is a row, recorded after it
   was answered. The method and path say what it was, so there is no second
   vocabulary kept by hand beside them. Other reads are not recorded: the
   console polls, and a trail of that says nothing about what anybody did. No
   command text, no matched pattern, no verdict, ever. */
CREATE TABLE audit (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  ts            INTEGER NOT NULL,
  -- The Session it came on, as a plain id: the trail keeps its own identity
  -- and is never rewritten when a Session goes, so a Connection's own rows
  -- still list by it. Who it was is the email below, copied at the time.
  session_id    TEXT,
  machine_id    TEXT REFERENCES machines(id) ON DELETE SET NULL,
  ip            TEXT,
  -- user, system, anon or guest: who the request came in as. A guest's row
  -- has the name the guest was invited under in actor_name and no email.
  actor_type    TEXT,
  -- Copied at the time rather than joined later, so removing somebody does not
  -- rewrite what happened.
  actor_email   TEXT,
  method        TEXT NOT NULL,
  path          TEXT NOT NULL,                     -- kept to 200 characters
  status        INTEGER NOT NULL,
  -- The body as it was sent, capped. A channel's row is the connect gate's,
  -- the same for every kind, and its payload the kind of client that opened
  -- it: {"client":"browser"}, "api" or "agent". A tool call on /api/mcp is kept as
  -- the tool, the Machine and the argument names, never a command, chat text
  -- or a file's content. A secret is withheld by name.
  payload       TEXT,
  -- The name the actor went by when it happened, kept beside actor_email
  -- because a display name can be changed by anyone and says nothing alone.
  -- Null when none was set, or the actor was not a person.
  actor_name    TEXT
);
CREATE INDEX audit_path ON audit (path, ts);

-- No rate_limits table. The app server counts in memory. See 3.rate-limits.md.

/* A Script is a command a Machine runs on its own schedule. Not a command
   somebody sent: nobody is there when it runs. It is handed down with each
   Policy that asks for it and kept on the Machine; nothing about a run comes
   back. */
CREATE TABLE scripts (
  id          TEXT PRIMARY KEY,                    -- scr_...
  name        TEXT NOT NULL UNIQUE,
  description TEXT,
  -- A body per operating system, and a Script runs only where it has one.
  -- Windows goes through powershell.exe and Linux through /bin/sh, so one
  -- body cannot be parsed by both. No fallback: guessing is worse than not
  -- running. At least one is required, which the app server enforces.
  -- macOS had a third and it was never run; it returns when the build does.
  script_windows TEXT,
  script_linux   TEXT,
  cron        TEXT NOT NULL,                        -- evaluated in the Machine's own local time
  timeout_ms  INTEGER NOT NULL DEFAULT 15000,        -- killed and recorded as a timeout past this
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);

-- Which Scripts a Policy asks its Machines for. A Machine runs the Scripts of
-- the Policy it is under and no others.
CREATE TABLE policy_scripts (
  policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  script_id TEXT NOT NULL REFERENCES scripts(id) ON DELETE CASCADE,
  PRIMARY KEY (policy_id, script_id)
);

-- Chat between an operator and a Machine's agent is held on the Machine, not
-- here: keeping it here would put a plaintext copy of an end-to-end message
-- somewhere the app server can read it. See 1.chat.md.

-- Lookups these tables are searched by. Without them each scanned the whole
-- table: a Session found by its cookie on every request, the expiry sweep on
-- every sign-in, and deleting a Session or Machine scanning audit once per row
-- removed. One Machine's and one Connection's Audit tabs read by machine_id or
-- session_id within the retention window, so those lead, then the time.
CREATE INDEX audit_session   ON audit (session_id, ts) WHERE session_id IS NOT NULL;
CREATE INDEX audit_machine   ON audit (machine_id, ts) WHERE machine_id IS NOT NULL;
CREATE INDEX audit_ts        ON audit (ts);
CREATE INDEX sessions_token  ON sessions (token_hash);
CREATE INDEX sessions_user   ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);
CREATE INDEX machines_live    ON machines (archived_at, name);
-- A name finds one Machine: unique among the live Machines, personal ones
-- included. An archived one keeps its name and holds nobody's back.
CREATE UNIQUE INDEX machines_name ON machines (name) WHERE archived_at IS NULL;
CREATE INDEX machines_policy  ON machines (policy_id, archived_at);
CREATE INDEX machines_segment ON machines (segment_id);
CREATE INDEX machines_owner   ON machines (owner_id, archived_at);
CREATE INDEX identities_user     ON identities (user_id);
CREATE INDEX segment_memberships_segment ON segment_memberships (segment_id);
CREATE INDEX policy_scripts_script ON policy_scripts (script_id);

-- The sign-in sweep: accounts never signed into, by age, and each table that
-- points at a user, so deleting one is a lookup rather than a scan.
CREATE INDEX users_never_signed_in ON users (created_at) WHERE last_login_at IS NULL;
CREATE INDEX join_codes_owner ON join_codes (owner_id);
CREATE INDEX join_codes_issuer ON join_codes (issuer_id);
CREATE INDEX policy_memberships_policy ON policy_memberships (policy_id);
CREATE INDEX members_added_by ON members (added_by_id);
CREATE INDEX machine_memberships_machine ON machine_memberships (machine_id);
CREATE INDEX machine_invites_user    ON machine_invites (user_id, machine_id) WHERE user_id IS NOT NULL;
CREATE INDEX machine_invites_host    ON machine_invites (host_session_id);
CREATE INDEX machine_invites_machine ON machine_invites (machine_id, ended_at);
CREATE INDEX machine_invites_by      ON machine_invites (invited_by_id);

-- A Segment or a Policy made is given to every member who takes new ones, and
-- a member added is given every Segment and Policy there is, where they take
-- new ones. The data layer does this, in the same transaction.
