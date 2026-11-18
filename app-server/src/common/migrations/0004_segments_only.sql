-- Every Device is in a Segment, a personal one and a session included, and is
-- reached by its Segment and Policy alone. A personal Device is one with an
-- owner. There is no default Segment for a join to fall back to and no Policy
-- kept for personal Devices: every code names a Segment.
--
-- SQLite drops neither a CHECK nor a column a foreign key is on, so devices,
-- join_codes and settings are rebuilt. The migration runs with foreign keys
-- off, so dropping devices leaves the rows pointing at it alone.

-- What fell back to the default Segment is put in it as it is copied, so
-- nothing is left in none: a personal Device, a session (in the Segment its
-- code named), and a code naming no Segment. An installation whose default is
-- gone falls back to its oldest Segment. Copying is where it happens because
-- the old table's CHECK refuses a personal Device a Segment.
CREATE TEMP TABLE fallback AS SELECT COALESCE(
    (SELECT default_segment_id FROM settings WHERE id = 1 AND default_segment_id IN (SELECT id FROM segments)),
    (SELECT id FROM segments ORDER BY created_at, id LIMIT 1)) AS segment_id;

CREATE TABLE devices_rebuilt (
  id                 TEXT PRIMARY KEY,
  name               TEXT NOT NULL,
  hostname           TEXT NOT NULL,
  os_version         TEXT,
  arch               TEXT NOT NULL,
  vsmachine_version  TEXT,
  public_key         TEXT NOT NULL,
  installed          INTEGER NOT NULL DEFAULT 0,
  run_as             TEXT NOT NULL DEFAULT 'user' CHECK (run_as IN ('system','user')),
  policy_id          TEXT REFERENCES policies(id),
  policy_hash        TEXT,
  owner_id           TEXT REFERENCES users(id) ON DELETE SET NULL,
  segment_id         TEXT NOT NULL REFERENCES segments(id),
  group_id           TEXT REFERENCES groups(id),
  person_notes       TEXT,
  agent_notes        TEXT,
  person_prompt      TEXT,
  agent_prompt       TEXT,
  public_ip          TEXT,
  local_ips          TEXT,
  last_online_at     INTEGER,
  last_offline_at    INTEGER,
  last_connected_at  INTEGER,
  created_at         INTEGER NOT NULL,
  archived_at        INTEGER,
  join_code          TEXT,
  route_id           TEXT REFERENCES devices(id) ON DELETE SET NULL,
  address            TEXT,
  port               INTEGER,
  protocol           TEXT CHECK (protocol IN ('ssh','web')),
  os                 TEXT NOT NULL DEFAULT 'other' CHECK (os IN ('windows','macos','linux','other'))
);
INSERT INTO devices_rebuilt (id,name,hostname,os_version,arch,vsmachine_version,public_key,installed,run_as,policy_id,policy_hash,
    owner_id,segment_id,group_id,person_notes,agent_notes,person_prompt,agent_prompt,public_ip,local_ips,last_online_at,last_offline_at,
    last_connected_at,created_at,archived_at,join_code,route_id,address,port,protocol,os)
  SELECT id,name,hostname,os_version,arch,vsmachine_version,public_key,installed,run_as,policy_id,policy_hash,
    owner_id,COALESCE(segment_id,session_segment_id,(SELECT segment_id FROM fallback)),group_id,person_notes,agent_notes,person_prompt,agent_prompt,
    public_ip,local_ips,last_online_at,last_offline_at,last_connected_at,created_at,archived_at,join_code,route_id,address,port,protocol,os
  FROM devices;
DROP TABLE devices;
ALTER TABLE devices_rebuilt RENAME TO devices;
CREATE INDEX devices_live    ON devices (archived_at, name);
CREATE UNIQUE INDEX devices_name ON devices (name) WHERE archived_at IS NULL;
CREATE INDEX devices_policy  ON devices (policy_id, archived_at);
CREATE INDEX devices_segment ON devices (segment_id);
CREATE INDEX devices_owner   ON devices (owner_id, archived_at);
CREATE INDEX devices_route   ON devices (route_id) WHERE route_id IS NOT NULL;

CREATE TABLE join_codes_rebuilt (
  code        TEXT PRIMARY KEY,
  label       TEXT,
  segment_id  TEXT NOT NULL REFERENCES segments(id),
  policy_id   TEXT REFERENCES policies(id),
  owner_id    TEXT REFERENCES users(id) ON DELETE CASCADE,
  issuer_id   TEXT REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL DEFAULT 'temporary' CHECK (kind IN ('temporary', 'permanent')),
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL
);
INSERT INTO join_codes_rebuilt (code,label,segment_id,policy_id,owner_id,issuer_id,kind,created_at,expires_at)
  SELECT code,label,COALESCE(segment_id,(SELECT segment_id FROM fallback)),policy_id,owner_id,issuer_id,kind,created_at,expires_at FROM join_codes;
DROP TABLE join_codes;
ALTER TABLE join_codes_rebuilt RENAME TO join_codes;
CREATE INDEX join_codes_owner  ON join_codes (owner_id);
CREATE INDEX join_codes_issuer ON join_codes (issuer_id);

CREATE TABLE settings_rebuilt (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  name               TEXT NOT NULL,
  personal_limit     INTEGER NOT NULL DEFAULT 5,
  agent_prompt       TEXT,
  person_prompt      TEXT,
  retention_days     INTEGER NOT NULL DEFAULT 1,
  sign_in            TEXT NOT NULL DEFAULT 'password',
  two_factor         TEXT NOT NULL DEFAULT 'off' CHECK (two_factor IN ('off','totp','email','either')),
  sso_issuer         TEXT,
  sso_client_id      TEXT,
  sso_client_secret  TEXT
);
INSERT INTO settings_rebuilt (id,name,personal_limit,agent_prompt,person_prompt,retention_days,sign_in,two_factor,sso_issuer,sso_client_id,sso_client_secret)
  SELECT id,name,personal_limit,agent_prompt,person_prompt,retention_days,sign_in,two_factor,sso_issuer,sso_client_id,sso_client_secret FROM settings;
DROP TABLE settings;
ALTER TABLE settings_rebuilt RENAME TO settings;

DROP TABLE fallback;
