-- A Machine is a Device now: a switch or a server reached through another Device
-- is one too, and "Machine" stopped being true of them. Ids keep their mch_
-- prefix: an id says nothing, and every reference to one would have to move.
DROP INDEX audit_machine;
DROP INDEX machines_live;
DROP INDEX machines_name;
DROP INDEX machines_policy;
DROP INDEX machines_segment;
DROP INDEX machines_owner;
DROP INDEX machine_memberships_machine;
DROP INDEX machine_invites_user;
DROP INDEX machine_invites_host;
DROP INDEX machine_invites_machine;
DROP INDEX machine_invites_by;
DROP INDEX mcp_sessions_held;

ALTER TABLE machines RENAME TO devices;
ALTER TABLE machine_memberships RENAME TO device_memberships;
ALTER TABLE machine_invites RENAME TO device_invites;
ALTER TABLE device_memberships RENAME COLUMN machine_id TO device_id;
ALTER TABLE device_invites RENAME COLUMN machine_id TO device_id;
ALTER TABLE mcp_sessions RENAME COLUMN held_machine_id TO held_device_id;
ALTER TABLE audit RENAME COLUMN machine_id TO device_id;

CREATE INDEX audit_device   ON audit (device_id, ts) WHERE device_id IS NOT NULL;
CREATE INDEX devices_live    ON devices (archived_at, name);
CREATE UNIQUE INDEX devices_name ON devices (name) WHERE archived_at IS NULL;
CREATE INDEX devices_policy  ON devices (policy_id, archived_at);
CREATE INDEX devices_segment ON devices (segment_id);
CREATE INDEX devices_owner   ON devices (owner_id, archived_at);
CREATE INDEX device_memberships_device ON device_memberships (device_id);
CREATE INDEX device_invites_user    ON device_invites (user_id, device_id) WHERE user_id IS NOT NULL;
CREATE INDEX device_invites_host    ON device_invites (host_session_id);
CREATE INDEX device_invites_device ON device_invites (device_id, ended_at);
CREATE INDEX device_invites_by      ON device_invites (invited_by_id);
CREATE INDEX mcp_sessions_held    ON mcp_sessions (held_device_id) WHERE held_device_id IS NOT NULL;

UPDATE sessions SET scopes = replace(scopes, 'machines:', 'devices:') WHERE scopes LIKE '%machines:%';
