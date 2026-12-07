-- A Device is reached by one of its connections, so when it was last reached
-- is that connection's: its SSH can be used daily and its Web never. The
-- Device's own last_accessed_at goes; which connection it was cannot be
-- told, so each starts with none.
ALTER TABLE device_connections ADD COLUMN last_accessed_at INTEGER;
ALTER TABLE devices DROP COLUMN last_accessed_at;
