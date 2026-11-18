-- Every number in the settings is a limit or a wait, and 0 is none. Never
-- archiving a Device for being offline was a NULL; it is 0, like the rest.
UPDATE settings SET archive_inactive_days = 0 WHERE archive_inactive_days IS NULL;
-- Whether members may install Devices of their own at all.
ALTER TABLE settings ADD COLUMN personal_devices INTEGER NOT NULL DEFAULT 1;
