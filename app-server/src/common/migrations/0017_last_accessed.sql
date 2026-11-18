-- When a person or agent last opened the Device, not when the Device itself
-- last connected.
ALTER TABLE devices RENAME COLUMN last_connected_at TO last_accessed_at;
