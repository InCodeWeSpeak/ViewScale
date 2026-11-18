-- A personal Device is in no Segment: its owner reaches it, and nobody else
-- but whoever they invite. Whether a Device is personal is chosen when it is
-- installed and never changed after. segment_id is NULL on one, which SQLite
-- allows only on a rebuilt table. An installed Device that had an owner was
-- tagged personal while sitting in a Segment; it becomes personal for good.
--
-- A one-use code from Install on Linux can install a personal Device too:
-- personal is 1 on such a code, which then names the session's Segment only
-- because the column cannot be empty.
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
  segment_id         TEXT REFERENCES segments(id),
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
    owner_id,CASE WHEN devices.installed = 1 AND devices.owner_id IS NOT NULL THEN NULL ELSE devices.segment_id END,
    group_id,person_notes,agent_notes,person_prompt,agent_prompt,public_ip,local_ips,last_online_at,last_offline_at,
    last_connected_at,created_at,archived_at,join_code,route_id,address,port,protocol,os
  FROM devices;
DROP TABLE devices;
ALTER TABLE devices_rebuilt RENAME TO devices;
CREATE INDEX devices_live    ON devices (archived_at, name);
CREATE UNIQUE INDEX devices_name ON devices (name) WHERE archived_at IS NULL;
CREATE INDEX devices_policy  ON devices (policy_id, archived_at);
CREATE INDEX devices_segment ON devices (segment_id);
CREATE INDEX devices_owner   ON devices (owner_id, archived_at);
CREATE INDEX devices_route   ON devices (route_id) WHERE route_id IS NOT NULL;

ALTER TABLE join_codes ADD COLUMN personal INTEGER NOT NULL DEFAULT 0;
