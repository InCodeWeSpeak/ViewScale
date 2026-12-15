-- The software on a Device is the ViewScale Daemon, vsdaemon, and the
-- version it reports is named for it.
ALTER TABLE device_connections RENAME COLUMN vsmachine_version TO vsdaemon_version;
