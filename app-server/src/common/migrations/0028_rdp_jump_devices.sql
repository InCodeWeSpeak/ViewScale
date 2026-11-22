-- RDP is a Jump Device's third protocol, beside SSH and Web: the Jump Server
-- shows the host's desktop on the Screen. protocol's CHECK lives in the
-- column, so allowing it rebuilds the table, as 0011 did; every column,
-- default and index is as it stood after 0027.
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
  person_instruction TEXT,
  agent_instruction  TEXT,
  public_ip          TEXT,
  local_ips          TEXT,
  online_since       INTEGER,
  offline_since      INTEGER,
  last_accessed_at   INTEGER,
  created_at         INTEGER NOT NULL,
  archived_at        INTEGER,
  jump_server_id     TEXT REFERENCES devices(id) ON DELETE SET NULL,
  address            TEXT,
  port               INTEGER,
  protocol           TEXT CHECK (protocol IN ('ssh','web','rdp')),
  os                 TEXT NOT NULL DEFAULT 'other' CHECK (os IN ('windows','macos','linux','other')),
  join_code          INTEGER
);
INSERT INTO devices_rebuilt (id,name,hostname,os_version,arch,vsmachine_version,public_key,installed,run_as,policy_id,policy_hash,
    owner_id,segment_id,group_id,person_notes,agent_notes,person_instruction,agent_instruction,public_ip,local_ips,online_since,
    offline_since,last_accessed_at,created_at,archived_at,jump_server_id,address,port,protocol,os,join_code)
  SELECT id,name,hostname,os_version,arch,vsmachine_version,public_key,installed,run_as,policy_id,policy_hash,
    owner_id,segment_id,group_id,person_notes,agent_notes,person_instruction,agent_instruction,public_ip,local_ips,online_since,
    offline_since,last_accessed_at,created_at,archived_at,jump_server_id,address,port,protocol,os,join_code
  FROM devices;
DROP TABLE devices;
ALTER TABLE devices_rebuilt RENAME TO devices;
CREATE INDEX devices_live        ON devices (archived_at, name);
CREATE UNIQUE INDEX devices_name ON devices (name) WHERE archived_at IS NULL;
CREATE INDEX devices_policy      ON devices (policy_id, archived_at);
CREATE INDEX devices_segment     ON devices (segment_id);
CREATE INDEX devices_owner       ON devices (owner_id, archived_at);
CREATE INDEX devices_jump_server ON devices (jump_server_id) WHERE jump_server_id IS NOT NULL;
