-- An archived Device is kept as long as the activity trail is, retention_days,
-- so it has no setting of its own.
ALTER TABLE settings DROP COLUMN delete_archived_days;
