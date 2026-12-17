-- ViewScale - the schema. Binding.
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
-- This is the initial database. A change to it from here on is a migration of
-- its own, numbered after this one.

-- ---- People ----

CREATE TABLE users (
  id               TEXT PRIMARY KEY,                    -- usr_...
  email            TEXT NOT NULL UNIQUE,
  created_at       INTEGER NOT NULL,
  last_login_at    INTEGER,
  -- A password sign-in: its argon2id hash, or NULL for an account with none.
  password_hash    TEXT,
  -- A sign-in between its password and its last step: code_hash the emailed
  -- code, step_hash the token the browser holds, each cleared by the
  -- statement that spends it.
  code_hash        TEXT,
  code_expires_at  INTEGER,
  code_tries       INTEGER NOT NULL DEFAULT 0,
  step_hash        TEXT,
  step_expires_at  INTEGER,
  -- TOTP: the secret, encrypted with server.key; one being enrolled; and the
  -- last step taken, so a code is never taken twice.
  totp_secret      TEXT,
  totp_pending     TEXT,
  totp_used_step   INTEGER,
  role             TEXT NOT NULL CHECK (role IN ('owner','admin','power','operator','limited')),
  added_by_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
  disabled_at      INTEGER,
  active_from      INTEGER,
  active_until     INTEGER,
  -- Whether a Segment or Policy made from now on is this member's too.
  new_segments     INTEGER NOT NULL DEFAULT 1,
  first_name       TEXT NOT NULL DEFAULT '',
  last_name        TEXT NOT NULL DEFAULT '',
  new_policies     INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX users_added_by ON users (added_by_id);

-- An SSO account, by the provider's own id for it.
CREATE TABLE identities (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider_uid TEXT NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);
CREATE INDEX identities_user ON identities (user_id);

-- ---- Policies, Segments, Groups ----

CREATE TABLE policies (
  id                    TEXT PRIMARY KEY,               -- pol_...
  name                  TEXT NOT NULL UNIQUE,
  description           TEXT,
  -- What a Device holding this Policy holds, hashed by the app server
  -- whenever any of it changes; not its name or description. NULL until
  -- first worked out.
  hash                  TEXT,
  -- Every setting is one level, once for people and once for agents: off
  -- refuses, prompt asks the person at the computer (an Allow holds for the
  -- session, for that audience), allow goes ahead with no question.
  --
  -- Connect: opening a channel at all, the gate before every other setting.
  person_connect        TEXT NOT NULL DEFAULT 'allow' CHECK (person_connect IN ('off','prompt','allow')),
  agent_connect         TEXT NOT NULL DEFAULT 'allow' CHECK (agent_connect IN ('off','prompt','allow')),
  -- Commands: a command on a channel, an agent's run, the terminal.
  person_commands       TEXT NOT NULL DEFAULT 'prompt' CHECK (person_commands IN ('off','prompt','allow')),
  agent_commands        TEXT NOT NULL DEFAULT 'prompt' CHECK (agent_commands IN ('off','prompt','allow')),
  -- Screen View: watching, the list of screens, and the computer's sound.
  person_screen_view    TEXT NOT NULL DEFAULT 'prompt' CHECK (person_screen_view IN ('off','prompt','allow')),
  agent_screen_view     TEXT NOT NULL DEFAULT 'prompt' CHECK (agent_screen_view IN ('off','prompt','allow')),
  -- Screen Control: pointer and keyboard, choosing a screen, the clipboard.
  -- Never above Screen View for the same audience.
  person_screen_control TEXT NOT NULL DEFAULT 'prompt' CHECK (person_screen_control IN ('off','prompt','allow')),
  agent_screen_control  TEXT NOT NULL DEFAULT 'off' CHECK (agent_screen_control IN ('off','prompt','allow')),
  -- Files: listing, taking, sending and deleting. People's alone: an agent
  -- works on files through commands.
  person_files          TEXT NOT NULL DEFAULT 'prompt' CHECK (person_files IN ('off','prompt','allow')),
  -- Elevate: raising the Device to administrator for the session. prompt is
  -- Windows' own UAC prompt.
  person_elevate        TEXT NOT NULL DEFAULT 'prompt' CHECK (person_elevate IN ('off','prompt','allow')),
  agent_elevate         TEXT NOT NULL DEFAULT 'off' CHECK (agent_elevate IN ('off','prompt','allow')),
  person_instruction    TEXT,
  agent_instruction     TEXT,
  updated_at            INTEGER NOT NULL,
  -- Jump Server: whether a Device holding it carries Jump Devices.
  jump_server           TEXT NOT NULL DEFAULT 'off' CHECK (jump_server IN ('off','prompt','allow'))
);

CREATE TABLE segments (
  id                 TEXT PRIMARY KEY,                  -- seg_...
  name               TEXT NOT NULL UNIQUE,
  description        TEXT,
  person_instruction TEXT,
  agent_instruction  TEXT,                              -- a standing instruction; agents must accept it
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL
);

CREATE TABLE groups (
  id                 TEXT PRIMARY KEY,                  -- grp_...
  name               TEXT NOT NULL UNIQUE,
  description        TEXT,
  person_instruction TEXT,
  agent_instruction  TEXT,                              -- a standing instruction; agents must accept it
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL
);

-- Which Segments and Policies a member may use.
CREATE TABLE segment_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  segment_id TEXT NOT NULL REFERENCES segments(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, segment_id)
);
CREATE INDEX segment_memberships_segment ON segment_memberships (segment_id);

CREATE TABLE policy_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  policy_id  TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, policy_id)
);
CREATE INDEX policy_memberships_policy ON policy_memberships (policy_id);

-- ---- Devices ----

CREATE TABLE devices (
  id                 TEXT PRIMARY KEY,                  -- mch_...
  name               TEXT NOT NULL,
  policy_id          TEXT REFERENCES policies(id),
  owner_id           TEXT REFERENCES users(id) ON DELETE SET NULL,
  segment_id         TEXT REFERENCES segments(id),
  group_id           TEXT REFERENCES groups(id),
  person_notes       TEXT,
  agent_notes        TEXT,
  person_instruction TEXT,
  agent_instruction  TEXT,
  created_at         INTEGER NOT NULL,
  join_code          INTEGER                            -- the code it joined with
);
CREATE UNIQUE INDEX devices_name ON devices (name);
CREATE INDEX devices_policy  ON devices (policy_id);
CREATE INDEX devices_segment ON devices (segment_id);
CREATE INDEX devices_owner   ON devices (owner_id);

-- A way to reach a Device: its daemon, or a Web, SSH or RDP connection a
-- Jump Server carries for it.
CREATE TABLE device_connections (
  id               TEXT PRIMARY KEY,                    -- con_...
  device_id        TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  name             TEXT NOT NULL,
  protocol         TEXT NOT NULL CHECK (protocol IN ('daemon','http','https','ssh','rdp')),
  -- The daemon's, as it reports them.
  hostname         TEXT,
  os               TEXT CHECK (os IN ('windows','macos','linux','other')),
  os_version       TEXT,
  arch             TEXT,
  desktop          INTEGER,
  vsdaemon_version TEXT,
  public_key       TEXT,
  installed        INTEGER,
  run_as           TEXT CHECK (run_as IN ('system','user')),
  local_ips        TEXT,
  -- A Jump Device's: where its Jump Server reaches it.
  address          TEXT,
  port             INTEGER,
  path             TEXT,
  jump_server_id   TEXT REFERENCES devices(id) ON DELETE CASCADE,
  policy_hash      TEXT,
  online_since     INTEGER,
  offline_since    INTEGER,
  created_at       INTEGER NOT NULL,
  last_accessed_at INTEGER,
  CHECK ((protocol = 'daemon') = (public_key IS NOT NULL)),
  CHECK ((protocol = 'daemon') = (jump_server_id IS NULL))
);
CREATE UNIQUE INDEX device_connections_daemon ON device_connections (device_id) WHERE protocol='daemon';
CREATE INDEX device_connections_jump_server ON device_connections (jump_server_id) WHERE jump_server_id IS NOT NULL;

-- A member a Device is shared with.
CREATE TABLE device_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device_id  TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, device_id)
);
CREATE INDEX device_memberships_device ON device_memberships (device_id);

CREATE TABLE join_codes (
  code       INTEGER PRIMARY KEY,
  label      TEXT,
  segment_id TEXT NOT NULL REFERENCES segments(id) ON DELETE CASCADE,
  policy_id  TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  issuer_id  TEXT REFERENCES users(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL DEFAULT 'temporary' CHECK (kind IN ('temporary', 'permanent')),
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX join_codes_issuer ON join_codes (issuer_id);

-- ---- Sessions ----

-- A person invited onto a Device's channel by its host: a member, or a guest
-- by link.
CREATE TABLE device_invites (
  id              TEXT PRIMARY KEY,                     -- inv_...
  device_id       TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  host_session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, -- the lifeline
  invited_by_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,    -- the host, as a person
  user_id         TEXT REFERENCES users(id) ON DELETE CASCADE,             -- a member; NULL for a guest
  name            TEXT,                                 -- a guest's name, as typed; NULL for a member
  token_hash      TEXT UNIQUE,                          -- a guest link's secret, hashed; NULL for a member
  created_at      INTEGER NOT NULL,
  ended_at        INTEGER,                              -- the host gone, or Remove
  claimed_at      INTEGER,                              -- a guest link opened, by the one browser that keeps it
  CHECK ((user_id IS NULL) <> (token_hash IS NULL)),
  CHECK ((token_hash IS NULL) = (name IS NULL))
);
CREATE INDEX device_invites_user   ON device_invites (user_id, device_id) WHERE user_id IS NOT NULL;
CREATE INDEX device_invites_host   ON device_invites (host_session_id);
CREATE INDEX device_invites_device ON device_invites (device_id, ended_at);
CREATE INDEX device_invites_by     ON device_invites (invited_by_id);

CREATE TABLE sessions (
  id               TEXT PRIMARY KEY,
  user_id          TEXT REFERENCES users(id) ON DELETE CASCADE, -- NULL for a guest alone
  kind             TEXT NOT NULL CHECK (kind IN ('person','agent','api_key','guest')),
  -- An API key's, as its member named it.
  name             TEXT,
  token_hash       TEXT,
  ip               TEXT,
  -- Shown on the Connections list as the browser it names: it is what
  -- answers "is this one mine".
  user_agent       TEXT,
  created_at       INTEGER NOT NULL,
  last_used_at     INTEGER,                             -- also what the idle lapse is measured from
  expires_at       INTEGER NOT NULL,
  revoked_at       INTEGER,
  -- The way in it was opened by. An agent's and an API key's is the person's
  -- who made it. Narrowing the sign_in setting revokes what it no longer
  -- takes; a guest's is 'link', which sign_in never names.
  via              TEXT NOT NULL DEFAULT 'password' CHECK (via IN ('password','sso','iap','link')),
  -- An agent's only: the app it signed in through.
  client_id        TEXT,
  scopes           TEXT,                                -- space-separated
  token_expires_at INTEGER,                             -- the access token in token_hash
  refresh_hash     TEXT,
  code_hash        TEXT,                                -- until it is exchanged
  code_challenge   TEXT,
  code_redirect    TEXT,
  code_expires_at  INTEGER,
  -- A guest's invite. Ending the invite revokes the guest's sessions, and
  -- deleting it deletes them.
  invite_id        TEXT REFERENCES device_invites(id) ON DELETE CASCADE,
  CHECK ((kind = 'guest') = (user_id IS NULL)),
  CHECK ((kind = 'guest') = (invite_id IS NOT NULL)),
  CHECK ((kind = 'api_key') = (name IS NOT NULL))
);
CREATE INDEX sessions_refresh ON sessions (refresh_hash) WHERE refresh_hash IS NOT NULL;
CREATE INDEX sessions_code    ON sessions (code_hash)    WHERE code_hash IS NOT NULL;
CREATE INDEX sessions_invite  ON sessions (invite_id)    WHERE invite_id IS NOT NULL;
CREATE INDEX sessions_token   ON sessions (token_hash);
CREATE INDEX sessions_user    ON sessions (user_id);
CREATE INDEX sessions_expiry  ON sessions (expires_at);

-- An MCP client's session: the Device it holds, and the instructions it read.
CREATE TABLE mcp_sessions (
  id                     TEXT PRIMARY KEY,              -- mcs_...
  session_id             TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  held_device_id         TEXT REFERENCES devices(id) ON DELETE SET NULL,
  held_channel_id        TEXT,
  created_at             INTEGER NOT NULL,
  last_used_at           INTEGER NOT NULL,
  instructions_device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
  instructions_hash      TEXT,
  instructions_at        INTEGER,
  held_connection_id     TEXT
);
CREATE INDEX mcp_sessions_session ON mcp_sessions (session_id);
CREATE INDEX mcp_sessions_held    ON mcp_sessions (held_device_id) WHERE held_device_id IS NOT NULL;

-- An app registered for OAuth.
CREATE TABLE oauth_clients (
  id            TEXT PRIMARY KEY,                       -- cli_...
  name          TEXT NOT NULL,
  redirect_uris TEXT NOT NULL,                          -- a JSON array
  secret        TEXT,
  created_at    INTEGER NOT NULL
);
CREATE INDEX oauth_clients_created ON oauth_clients (created_at);

-- ---- Settings and audit ----

CREATE TABLE settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER
);

CREATE TABLE audit (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  ts            INTEGER NOT NULL,
  connection_id TEXT,
  device_id     TEXT,
  device_name   TEXT,
  ip            TEXT,
  actor_type    TEXT,
  actor_email   TEXT,
  method        TEXT NOT NULL,
  path          TEXT NOT NULL,
  status        INTEGER NOT NULL,
  payload       TEXT,
  actor_name    TEXT
);
CREATE INDEX audit_path       ON audit (path, ts);
CREATE INDEX audit_connection ON audit (connection_id, ts) WHERE connection_id IS NOT NULL;
CREATE INDEX audit_device     ON audit (device_id, ts) WHERE device_id IS NOT NULL;
CREATE INDEX audit_ts         ON audit (ts);
