-- A Device with no software, reached through another Device, is a Jump Device,
-- and the Device it is reached through is its Jump Server. Whether a Device on
-- a Policy can be a Jump Server is that Policy's jump_server level.
ALTER TABLE devices RENAME COLUMN route_id TO jump_server_id;
DROP INDEX devices_route;
CREATE INDEX devices_jump_server ON devices (jump_server_id) WHERE jump_server_id IS NOT NULL;
ALTER TABLE policies RENAME COLUMN route TO jump_server;
UPDATE policies SET hash = NULL;
