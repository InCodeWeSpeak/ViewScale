-- A Web connection says which it speaks, http or https, rather than the Jump
-- Server probing its port for TLS, and may open at a path on its host. A Web
-- connection on port 80 or 8080 becomes http, any other https. The table is
-- built again for its CHECK; the migration runs with foreign keys off.
CREATE TABLE device_connections_new (
  id                 TEXT PRIMARY KEY,
  device_id          TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  name               TEXT NOT NULL,
  protocol           TEXT NOT NULL CHECK (protocol IN ('daemon','http','https','ssh','rdp')),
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
  path               TEXT,
  jump_server_id     TEXT REFERENCES devices(id) ON DELETE CASCADE,
  policy_hash        TEXT,
  online_since       INTEGER,
  offline_since      INTEGER,
  created_at         INTEGER NOT NULL,
  CHECK ((protocol = 'daemon') = (public_key IS NOT NULL)),
  CHECK ((protocol = 'daemon') = (jump_server_id IS NULL))
);
INSERT INTO device_connections_new (id,device_id,name,protocol,hostname,os,os_version,arch,desktop,vsmachine_version,public_key,
    installed,run_as,public_ip,local_ips,address,port,jump_server_id,policy_hash,online_since,offline_since,created_at)
  SELECT id,device_id,name,
    CASE WHEN protocol<>'web' THEN protocol WHEN port IN (80,8080) THEN 'http' ELSE 'https' END,
    hostname,os,os_version,arch,desktop,vsmachine_version,public_key,
    installed,run_as,public_ip,local_ips,address,port,jump_server_id,policy_hash,online_since,offline_since,created_at
  FROM device_connections;
DROP TABLE device_connections;
ALTER TABLE device_connections_new RENAME TO device_connections;
CREATE UNIQUE INDEX device_connections_daemon ON device_connections (device_id) WHERE protocol='daemon';
CREATE INDEX device_connections_jump_server ON device_connections (jump_server_id) WHERE jump_server_id IS NOT NULL;
