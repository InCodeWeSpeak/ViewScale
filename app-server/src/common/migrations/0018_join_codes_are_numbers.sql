-- A join code is a number: six digits from 100000 for a temporary code, nine
-- from 100000000 for a permanent one, so none has a leading zero. The web app
-- shows it in groups of three. A code that started with a zero cannot be its
-- number, so it is dropped: a temporary one dies in fifteen minutes anyway,
-- and a permanent one is made again.
CREATE TABLE join_codes_rebuilt (
  code        INTEGER PRIMARY KEY,
  label       TEXT,
  segment_id  TEXT NOT NULL REFERENCES segments(id),
  policy_id   TEXT NOT NULL REFERENCES policies(id),
  issuer_id   TEXT REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL DEFAULT 'temporary' CHECK (kind IN ('temporary', 'permanent')),
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL,
  personal    INTEGER NOT NULL DEFAULT 0
);
INSERT INTO join_codes_rebuilt (code,label,segment_id,policy_id,issuer_id,kind,created_at,expires_at,personal)
  SELECT CAST(REPLACE(join_codes.code,'-','') AS INTEGER),join_codes.label,join_codes.segment_id,join_codes.policy_id,
    join_codes.issuer_id,join_codes.kind,join_codes.created_at,join_codes.expires_at,join_codes.personal
  FROM join_codes WHERE join_codes.code NOT LIKE '0%';
DROP TABLE join_codes;
ALTER TABLE join_codes_rebuilt RENAME TO join_codes;
CREATE INDEX join_codes_issuer ON join_codes (issuer_id);

-- The code a Device joined with, the same number. A column changes its type
-- only by being made again.
ALTER TABLE devices ADD COLUMN join_code_number INTEGER;
UPDATE devices SET join_code_number=CAST(REPLACE(devices.join_code,'-','') AS INTEGER) WHERE devices.join_code IS NOT NULL;
ALTER TABLE devices DROP COLUMN join_code;
ALTER TABLE devices RENAME COLUMN join_code_number TO join_code;
