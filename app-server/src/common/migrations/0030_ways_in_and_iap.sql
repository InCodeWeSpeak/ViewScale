-- Sign-in takes several ways in at once, each with its own switch, and a
-- third: an identity-aware proxy in front of the app server. The way in that
-- was on stays the one on, a provider is kept whether it was on or not, and
-- the proxy starts off.
UPDATE settings SET value=json_object(
    'password',json_object('enabled',json(CASE WHEN json_extract(settings.value,'$.method')='sso' THEN 'false' ELSE 'true' END)),
    'sso',json_object(
      'enabled',json(CASE WHEN json_extract(settings.value,'$.method')='sso' THEN 'true' ELSE 'false' END),
      'issuer',COALESCE(json_extract(settings.value,'$.sso.issuer'),''),
      'client_id',COALESCE(json_extract(settings.value,'$.sso.client_id'),''),
      'client_secret',COALESCE(json_extract(settings.value,'$.sso.client_secret'),'')),
    'iap',json_object('enabled',json('false'),'header','','keys_url','','issuer','','audience','','email_claim','email'))
  WHERE settings.key='sign_in';

-- A Session can be opened by the proxy: sessions.via takes 'iap'. The table
-- is rebuilt as 0024 left it but for that, every row, column, comment and
-- index kept.
-- The migration runs with foreign keys off, so the tables that name a Session
-- are left as they are and name the new one.
CREATE TABLE sessions_rebuilt (
  id             TEXT PRIMARY KEY,
  user_id        TEXT REFERENCES users(id) ON DELETE CASCADE,  -- NULL for a guest alone
  kind           TEXT NOT NULL CHECK (kind IN ('person','agent','api_key','guest')),
  -- An API key's, as its member named it.
  name           TEXT,
  token_hash     TEXT,
  ip             TEXT,
  -- Shown on the Connections list as the browser it names, and in full on the
  -- Connection itself: it is what answers "is this one mine".
  user_agent     TEXT,
  created_at     INTEGER NOT NULL,
  last_used_at   INTEGER,                           -- also what the idle lapse is measured from
  expires_at     INTEGER NOT NULL,
  revoked_at     INTEGER,
  -- The way in it was opened by. An agent's and an API key's is the person's
  -- who made it. Narrowing the sign_in setting revokes what it no longer
  -- takes. A guest's is 'link', which sign_in never names, so narrowing it
  -- leaves guests alone.
  via            TEXT NOT NULL DEFAULT 'password' CHECK (via IN ('password','sso','iap','link')),
  -- An agent's only: the app it signed in through.
  client_id        TEXT,
  scopes           TEXT,                            -- space-separated
  token_expires_at INTEGER,                         -- the access token in token_hash
  refresh_hash     TEXT,
  code_hash        TEXT,                            -- until it is exchanged
  code_challenge   TEXT,
  code_redirect    TEXT,
  code_expires_at  INTEGER,
  -- A guest's invite. Ending the invite revokes the guest's Connections, and
  -- deleting it deletes them.
  invite_id      TEXT REFERENCES device_invites(id) ON DELETE CASCADE,
  CHECK ((kind = 'guest') = (user_id IS NULL)),
  CHECK ((kind = 'guest') = (invite_id IS NOT NULL)),
  CHECK ((kind = 'api_key') = (name IS NOT NULL))
);
INSERT INTO sessions_rebuilt (id,user_id,kind,name,token_hash,ip,user_agent,created_at,last_used_at,expires_at,revoked_at,via,
    client_id,scopes,token_expires_at,refresh_hash,code_hash,code_challenge,code_redirect,code_expires_at,invite_id)
  SELECT sessions.id,sessions.user_id,sessions.kind,sessions.name,sessions.token_hash,sessions.ip,sessions.user_agent,
    sessions.created_at,sessions.last_used_at,sessions.expires_at,sessions.revoked_at,sessions.via,
    sessions.client_id,sessions.scopes,sessions.token_expires_at,sessions.refresh_hash,sessions.code_hash,sessions.code_challenge,
    sessions.code_redirect,sessions.code_expires_at,sessions.invite_id
  FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_rebuilt RENAME TO sessions;
CREATE INDEX sessions_refresh ON sessions (refresh_hash) WHERE refresh_hash IS NOT NULL;
CREATE INDEX sessions_code    ON sessions (code_hash)    WHERE code_hash IS NOT NULL;
CREATE INDEX sessions_invite  ON sessions (invite_id)    WHERE invite_id IS NOT NULL;
CREATE INDEX sessions_token  ON sessions (token_hash);
CREATE INDEX sessions_user   ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);
