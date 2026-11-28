-- A join code goes with its Segment or its Policy: deleting either deletes
-- the codes naming it, since a code that seats nowhere, or under no Policy,
-- lets nothing join. A column's reference changes only by the table being
-- made again.
CREATE TABLE join_codes_rebuilt (
  code        INTEGER PRIMARY KEY,
  label       TEXT,
  segment_id  TEXT NOT NULL REFERENCES segments(id) ON DELETE CASCADE,
  policy_id   TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  issuer_id   TEXT REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL DEFAULT 'temporary' CHECK (kind IN ('temporary', 'permanent')),
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL
);
INSERT INTO join_codes_rebuilt (code,label,segment_id,policy_id,issuer_id,kind,created_at,expires_at)
  SELECT join_codes.code,join_codes.label,join_codes.segment_id,join_codes.policy_id,
    join_codes.issuer_id,join_codes.kind,join_codes.created_at,join_codes.expires_at
  FROM join_codes;
DROP TABLE join_codes;
ALTER TABLE join_codes_rebuilt RENAME TO join_codes;
CREATE INDEX join_codes_issuer ON join_codes (issuer_id);
