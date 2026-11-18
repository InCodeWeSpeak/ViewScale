-- A trail row names its Device by a plain id, with no reference, and by the
-- Device's name copied when it happened, as actor_email and actor_name are:
-- the trail is never rewritten when a Device changes or goes. session_id is
-- connection_id, the Connection it came on. A reference is dropped only by a
-- rebuilt table.
CREATE TABLE audit_rebuilt (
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
INSERT INTO audit_rebuilt (id,ts,connection_id,device_id,device_name,ip,actor_type,actor_email,method,path,status,payload,actor_name)
  SELECT audit.id,audit.ts,audit.session_id,audit.device_id,devices.name,audit.ip,audit.actor_type,audit.actor_email,
    audit.method,audit.path,audit.status,audit.payload,audit.actor_name
  FROM audit LEFT JOIN devices ON devices.id=audit.device_id;
DROP TABLE audit;
ALTER TABLE audit_rebuilt RENAME TO audit;
CREATE INDEX audit_path       ON audit (path, ts);
CREATE INDEX audit_connection ON audit (connection_id, ts) WHERE connection_id IS NOT NULL;
CREATE INDEX audit_device     ON audit (device_id, ts) WHERE device_id IS NOT NULL;
CREATE INDEX audit_ts         ON audit (ts);
