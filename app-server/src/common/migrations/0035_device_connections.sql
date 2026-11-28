-- A Device is the record: its name, Segment, Policy, members, notes and
-- activity. What it is reached through is its connections: at most one
-- daemon, the ViewScale Machine software on it, and any number of Web, SSH
-- and RDP connections, each carried by a Jump Server, a Device whose daemon
-- reaches it. A Jump Device is a Device with no daemon.
--
-- Each connection keeps what is its own: a daemon its key and what it says
-- about its computer; a Web, SSH or RDP connection where it answers and which
-- Device carries it; both the hash of the Policy held for it, by the daemon
-- or by the Jump Server, and when it came online and went offline. The
-- Device's online_since and offline_since are worked out from its
-- connections': online while any one is.
--
-- Each Device's one connection today becomes its first: a daemon named
-- Daemon, or a Jump Device's named for its protocol. Its id is the Device's
-- with con_ in place of mch_. The migration runs with foreign keys off.
CREATE TABLE device_connections (
  id                 TEXT PRIMARY KEY,
  device_id          TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  name               TEXT NOT NULL,
  protocol           TEXT NOT NULL CHECK (protocol IN ('daemon','web','ssh','rdp')),
  hostname           TEXT,
  os                 TEXT CHECK (os IN ('windows','macos','linux','other')),
  os_version         TEXT,
  arch               TEXT,
  desktop            INTEGER,
  vsmachine_version  TEXT,
  public_key         TEXT,
  installed          INTEGER,
  run_as             TEXT CHECK (run_as IN ('system','user')),
  public_ip          TEXT,
  local_ips          TEXT,
  address            TEXT,
  port               INTEGER,
  jump_server_id     TEXT REFERENCES devices(id) ON DELETE CASCADE,
  policy_hash        TEXT,
  online_since       INTEGER,
  offline_since      INTEGER,
  created_at         INTEGER NOT NULL,
  CHECK ((protocol = 'daemon') = (public_key IS NOT NULL)),
  CHECK ((protocol = 'daemon') = (jump_server_id IS NULL))
);
INSERT INTO device_connections (id,device_id,name,protocol,hostname,os,os_version,arch,desktop,vsmachine_version,public_key,
    installed,run_as,public_ip,local_ips,policy_hash,online_since,offline_since,created_at)
  SELECT 'con_'||substr(devices.id,5),devices.id,'Daemon','daemon',devices.hostname,devices.os,devices.os_version,devices.arch,
    devices.desktop,devices.vsmachine_version,devices.public_key,devices.installed,devices.run_as,devices.public_ip,
    devices.local_ips,devices.policy_hash,devices.online_since,devices.offline_since,devices.created_at
  FROM devices WHERE devices.protocol IS NULL;
INSERT INTO device_connections (id,device_id,name,protocol,address,port,jump_server_id,policy_hash,online_since,offline_since,created_at)
  SELECT 'con_'||substr(devices.id,5),devices.id,CASE devices.protocol WHEN 'web' THEN 'Web' ELSE upper(devices.protocol) END,
    devices.protocol,devices.address,devices.port,devices.jump_server_id,devices.policy_hash,devices.online_since,
    devices.offline_since,devices.created_at
  FROM devices WHERE devices.protocol IS NOT NULL;
CREATE UNIQUE INDEX device_connections_daemon ON device_connections (device_id) WHERE protocol='daemon';
CREATE UNIQUE INDEX device_connections_name ON device_connections (device_id, name);
CREATE INDEX device_connections_jump_server ON device_connections (jump_server_id) WHERE jump_server_id IS NOT NULL;

CREATE TABLE devices_rebuilt (
  id                 TEXT PRIMARY KEY,
  name               TEXT NOT NULL,
  policy_id          TEXT REFERENCES policies(id),
  owner_id           TEXT REFERENCES users(id) ON DELETE SET NULL,
  segment_id         TEXT REFERENCES segments(id),
  group_id           TEXT REFERENCES groups(id),
  person_notes       TEXT,
  agent_notes        TEXT,
  person_instruction TEXT,
  agent_instruction  TEXT,
  online_since       INTEGER,
  offline_since      INTEGER,
  last_accessed_at   INTEGER,
  created_at         INTEGER NOT NULL,
  join_code          INTEGER
);
INSERT INTO devices_rebuilt (id,name,policy_id,owner_id,segment_id,group_id,person_notes,agent_notes,person_instruction,
    agent_instruction,online_since,offline_since,last_accessed_at,created_at,join_code)
  SELECT devices.id,devices.name,devices.policy_id,devices.owner_id,devices.segment_id,devices.group_id,devices.person_notes,
    devices.agent_notes,devices.person_instruction,devices.agent_instruction,devices.online_since,devices.offline_since,
    devices.last_accessed_at,devices.created_at,devices.join_code
  FROM devices;
DROP TABLE devices;
ALTER TABLE devices_rebuilt RENAME TO devices;
CREATE UNIQUE INDEX devices_name ON devices (name);
CREATE INDEX devices_policy  ON devices (policy_id);
CREATE INDEX devices_segment ON devices (segment_id);
CREATE INDEX devices_owner   ON devices (owner_id);

-- An agent's window holds a connection of the Device it holds: the one its
-- channel is on.
ALTER TABLE mcp_sessions ADD COLUMN held_connection_id TEXT;
