-- An identity is a single sign-on one, the only provider there is, so it is
-- its issuer|sub alone. A column in a UNIQUE goes only with a rebuilt table.
CREATE TABLE identities_rebuilt (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider_uid TEXT NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);
INSERT INTO identities_rebuilt (id,user_id,provider_uid,created_at,last_used_at)
  SELECT identities.id,identities.user_id,identities.provider_uid,identities.created_at,identities.last_used_at FROM identities;
DROP TABLE identities;
ALTER TABLE identities_rebuilt RENAME TO identities;
CREATE INDEX identities_user ON identities (user_id);
