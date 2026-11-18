-- The settings are a row a key, each value as text, rather than one wide row.
-- What each key holds, its default and its range are the app server's
-- (common/settings.go), since the database checks none of them. The single
-- row's columns become rows; a column that is NULL or empty is no row, which
-- reads as the key's default. The SSO client secret is copied as it is,
-- sealed.
CREATE TABLE settings_rebuilt (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER
);
INSERT INTO settings_rebuilt (key,value,updated_at)
  SELECT pairs.key,pairs.value,CAST(strftime('%s','now') AS INTEGER) FROM (
    SELECT 'personal_devices' AS key,CAST(settings.personal_devices AS TEXT) AS value FROM settings
    UNION ALL SELECT 'personal_limit',CAST(settings.personal_limit AS TEXT) FROM settings
    UNION ALL SELECT 'retention_days',CAST(settings.retention_days AS TEXT) FROM settings
    UNION ALL SELECT 'archive_inactive_days',CAST(COALESCE(settings.archive_inactive_days,0) AS TEXT) FROM settings
    UNION ALL SELECT 'sign_in',settings.sign_in FROM settings
    UNION ALL SELECT 'two_factor',settings.two_factor FROM settings
    UNION ALL SELECT 'sso_issuer',settings.sso_issuer FROM settings
    UNION ALL SELECT 'sso_client_id',settings.sso_client_id FROM settings
    UNION ALL SELECT 'sso_client_secret',settings.sso_client_secret FROM settings
    UNION ALL SELECT 'person_instruction',settings.person_instruction FROM settings
    UNION ALL SELECT 'agent_instruction',settings.agent_instruction FROM settings
  ) AS pairs
  WHERE pairs.value IS NOT NULL AND pairs.value<>'';
DROP TABLE settings;
ALTER TABLE settings_rebuilt RENAME TO settings;
