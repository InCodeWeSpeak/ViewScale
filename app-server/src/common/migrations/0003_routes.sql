-- A Routed Device runs no software: another Device reaches it. route_id is that
-- Device, address and port where it answers, and protocol how. It is an ordinary
-- row, with its own Segment and Policy, and it has no operating system to report.
ALTER TABLE devices ADD COLUMN route_id TEXT REFERENCES devices(id) ON DELETE SET NULL;
ALTER TABLE devices ADD COLUMN address TEXT;
ALTER TABLE devices ADD COLUMN port INTEGER;
ALTER TABLE devices ADD COLUMN protocol TEXT CHECK (protocol IN ('ssh','web'));
CREATE INDEX devices_route ON devices (route_id) WHERE route_id IS NOT NULL;

ALTER TABLE devices ADD COLUMN os_kind TEXT NOT NULL DEFAULT 'other' CHECK (os_kind IN ('windows','macos','linux','other'));
UPDATE devices SET os_kind = os;
ALTER TABLE devices DROP COLUMN os;
ALTER TABLE devices RENAME COLUMN os_kind TO os;

-- What a Device holding this Policy may reach for others: one address, name or
-- CIDR range a line, with an optional :port. Empty reaches nothing. It is held
-- by the Device, so it is in the hash.
ALTER TABLE policies ADD COLUMN route_hosts TEXT NOT NULL DEFAULT '';
UPDATE policies SET hash = NULL;
