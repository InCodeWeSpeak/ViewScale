-- A join code names where its Devices go and the Policy they take, never
-- whose they are: whose a Device is, is set on the Device. A Segment and a
-- Policy are separate: a Segment has no default Policy, so join_codes loses
-- owner_id and its policy_id is required, and segments loses policy_id.
--
-- SQLite drops no column a foreign key is on, so join_codes and segments are
-- rebuilt. The migration runs with foreign keys off, so dropping segments
-- leaves the rows pointing at it alone.

-- A code that named no Policy took its Segment's, so it is given that one
-- before Segments lose theirs; one whose Segment had none takes the oldest
-- Policy.
CREATE TABLE join_codes_rebuilt (
  code        TEXT PRIMARY KEY,
  label       TEXT,
  segment_id  TEXT NOT NULL REFERENCES segments(id),
  policy_id   TEXT NOT NULL REFERENCES policies(id),
  issuer_id   TEXT REFERENCES users(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL DEFAULT 'temporary' CHECK (kind IN ('temporary', 'permanent')),
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL
);
INSERT INTO join_codes_rebuilt (code,label,segment_id,policy_id,issuer_id,kind,created_at,expires_at)
  SELECT join_codes.code,join_codes.label,join_codes.segment_id,
    COALESCE(join_codes.policy_id,
      (SELECT segments.policy_id FROM segments WHERE segments.id = join_codes.segment_id AND segments.policy_id IN (SELECT policies.id FROM policies)),
      (SELECT policies.id FROM policies ORDER BY policies.updated_at, policies.id LIMIT 1)),
    join_codes.issuer_id,join_codes.kind,join_codes.created_at,join_codes.expires_at
  FROM join_codes;
DROP TABLE join_codes;
ALTER TABLE join_codes_rebuilt RENAME TO join_codes;
CREATE INDEX join_codes_issuer ON join_codes (issuer_id);

CREATE TABLE segments_rebuilt (
  id            TEXT PRIMARY KEY,                    -- seg_...
  name          TEXT NOT NULL UNIQUE,
  description   TEXT,
  person_prompt TEXT,
  agent_prompt  TEXT,                                -- a standing instruction; agents must accept it
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
INSERT INTO segments_rebuilt (id,name,description,person_prompt,agent_prompt,created_at,updated_at)
  SELECT id,name,description,person_prompt,agent_prompt,created_at,updated_at FROM segments;
DROP TABLE segments;
ALTER TABLE segments_rebuilt RENAME TO segments;
