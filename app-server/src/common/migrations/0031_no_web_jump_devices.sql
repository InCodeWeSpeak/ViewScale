-- Web is no longer a Jump Device protocol: SSH and RDP are the two left.
-- Every Web Jump Device is deleted, as Delete deletes a Device, with its
-- activity and whatever points at it, and protocol's CHECK narrows to ssh and
-- rdp. The migration runs with foreign keys off, so what a cascade would take
-- is taken here: its memberships, its invites and the guests' Connections
-- they opened, and those Connections' MCP sessions; what would be set to NULL
-- is set here too.
CREATE TEMP TABLE web_jump_devices AS SELECT devices.id FROM devices WHERE devices.protocol='web';
CREATE TEMP TABLE web_jump_device_invites AS SELECT device_invites.id FROM device_invites
  WHERE device_invites.device_id IN (SELECT web_jump_devices.id FROM web_jump_devices);
CREATE TEMP TABLE web_jump_device_guests AS SELECT sessions.id FROM sessions
  WHERE sessions.invite_id IN (SELECT web_jump_device_invites.id FROM web_jump_device_invites);
DELETE FROM mcp_sessions WHERE mcp_sessions.session_id IN (SELECT web_jump_device_guests.id FROM web_jump_device_guests);
UPDATE mcp_sessions SET held_device_id=NULL, held_channel_id=NULL
  WHERE mcp_sessions.held_device_id IN (SELECT web_jump_devices.id FROM web_jump_devices);
UPDATE mcp_sessions SET instructions_device_id=NULL
  WHERE mcp_sessions.instructions_device_id IN (SELECT web_jump_devices.id FROM web_jump_devices);
DELETE FROM sessions WHERE sessions.id IN (SELECT web_jump_device_guests.id FROM web_jump_device_guests);
DELETE FROM device_invites WHERE device_invites.id IN (SELECT web_jump_device_invites.id FROM web_jump_device_invites);
DELETE FROM device_memberships WHERE device_memberships.device_id IN (SELECT web_jump_devices.id FROM web_jump_devices);
DELETE FROM audit WHERE audit.device_id IN (SELECT web_jump_devices.id FROM web_jump_devices);
UPDATE devices SET jump_server_id=NULL WHERE devices.jump_server_id IN (SELECT web_jump_devices.id FROM web_jump_devices);
DELETE FROM devices WHERE devices.id IN (SELECT web_jump_devices.id FROM web_jump_devices);
DROP TABLE web_jump_device_guests;
DROP TABLE web_jump_device_invites;
DROP TABLE web_jump_devices;

-- protocol's CHECK lives in the column, so narrowing it rebuilds the table,
-- as 0028 did; every column, default and index is as it stood after 0029.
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
  protocol           TEXT CHECK (protocol IN ('ssh','rdp')),
  os                 TEXT NOT NULL DEFAULT 'other' CHECK (os IN ('windows','macos','linux','other')),
  join_code          INTEGER,
  desktop            INTEGER
);
INSERT INTO devices_rebuilt (id,name,hostname,os_version,arch,vsmachine_version,public_key,installed,run_as,policy_id,policy_hash,
    owner_id,segment_id,group_id,person_notes,agent_notes,person_instruction,agent_instruction,public_ip,local_ips,online_since,
    offline_since,last_accessed_at,created_at,archived_at,jump_server_id,address,port,protocol,os,join_code,desktop)
  SELECT devices.id,devices.name,devices.hostname,devices.os_version,devices.arch,devices.vsmachine_version,devices.public_key,
    devices.installed,devices.run_as,devices.policy_id,devices.policy_hash,devices.owner_id,devices.segment_id,devices.group_id,
    devices.person_notes,devices.agent_notes,devices.person_instruction,devices.agent_instruction,devices.public_ip,devices.local_ips,
    devices.online_since,devices.offline_since,devices.last_accessed_at,devices.created_at,devices.archived_at,devices.jump_server_id,
    devices.address,devices.port,devices.protocol,devices.os,devices.join_code,devices.desktop
  FROM devices;
DROP TABLE devices;
ALTER TABLE devices_rebuilt RENAME TO devices;
CREATE INDEX devices_live        ON devices (archived_at, name);
CREATE UNIQUE INDEX devices_name ON devices (name) WHERE archived_at IS NULL;
CREATE INDEX devices_policy      ON devices (policy_id, archived_at);
CREATE INDEX devices_segment     ON devices (segment_id);
CREATE INDEX devices_owner       ON devices (owner_id, archived_at);
CREATE INDEX devices_jump_server ON devices (jump_server_id) WHERE jump_server_id IS NOT NULL;
