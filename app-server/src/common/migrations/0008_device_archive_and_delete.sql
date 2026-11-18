-- How long an installed Device may be offline before it is archived (never
-- when NULL), and how long an archived Device is kept before it is deleted.
-- Archived Devices were kept as long as the activity trail, so they still are
-- until somebody changes it.
ALTER TABLE settings ADD COLUMN archive_inactive_days INTEGER;
ALTER TABLE settings ADD COLUMN delete_archived_days INTEGER NOT NULL DEFAULT 30;
UPDATE settings SET delete_archived_days = settings.retention_days;
