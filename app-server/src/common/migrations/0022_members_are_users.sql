-- With one organization a member and an account are one to one, so members
-- is merged into users: an account is a member, its role and the rest on its
-- own row, and removing a member deletes the account. An account that is no
-- member, left by a member removed, goes, with whatever still names it. The
-- migration runs with foreign keys off, so nothing cascades by itself.
DELETE FROM mcp_sessions WHERE session_id IN (SELECT sessions.id FROM sessions
  WHERE sessions.user_id IS NOT NULL AND sessions.user_id NOT IN (SELECT members.user_id FROM members));
DELETE FROM device_invites WHERE device_invites.invited_by_id NOT IN (SELECT members.user_id FROM members)
  OR (device_invites.user_id IS NOT NULL AND device_invites.user_id NOT IN (SELECT members.user_id FROM members))
  OR device_invites.host_session_id IN (SELECT sessions.id FROM sessions
    WHERE sessions.user_id IS NOT NULL AND sessions.user_id NOT IN (SELECT members.user_id FROM members));
DELETE FROM sessions WHERE sessions.user_id IS NOT NULL AND sessions.user_id NOT IN (SELECT members.user_id FROM members);
DELETE FROM identities WHERE identities.user_id NOT IN (SELECT members.user_id FROM members);
DELETE FROM segment_memberships WHERE segment_memberships.user_id NOT IN (SELECT members.user_id FROM members);
DELETE FROM policy_memberships WHERE policy_memberships.user_id NOT IN (SELECT members.user_id FROM members);
DELETE FROM device_memberships WHERE device_memberships.user_id NOT IN (SELECT members.user_id FROM members);
DELETE FROM join_codes WHERE join_codes.issuer_id IS NOT NULL AND join_codes.issuer_id NOT IN (SELECT members.user_id FROM members);
UPDATE devices SET owner_id=NULL WHERE devices.owner_id IS NOT NULL AND devices.owner_id NOT IN (SELECT members.user_id FROM members);

CREATE TABLE users_rebuilt (
  id               TEXT PRIMARY KEY,
  email            TEXT NOT NULL UNIQUE,
  name             TEXT NOT NULL,
  created_at       INTEGER NOT NULL,
  last_login_at    INTEGER,
  password_hash    TEXT,
  code_hash        TEXT,
  code_expires_at  INTEGER,
  code_tries       INTEGER NOT NULL DEFAULT 0,
  step_hash        TEXT,
  step_expires_at  INTEGER,
  totp_secret      TEXT,
  totp_pending     TEXT,
  totp_used_step   INTEGER,
  email_codes      INTEGER NOT NULL DEFAULT 0,
  role             TEXT NOT NULL CHECK (role IN ('owner','admin','power','operator','limited')),
  added_by_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
  disabled_at      INTEGER,
  active_from      INTEGER,
  active_until     INTEGER,
  new_segments     INTEGER NOT NULL DEFAULT 1,
  new_policies     INTEGER NOT NULL DEFAULT 1
);
INSERT INTO users_rebuilt (id,email,name,created_at,last_login_at,password_hash,code_hash,code_expires_at,code_tries,step_hash,step_expires_at,
    totp_secret,totp_pending,totp_used_step,email_codes,role,added_by_id,disabled_at,active_from,active_until,new_segments,new_policies)
  SELECT users.id,users.email,users.name,users.created_at,users.last_login_at,users.password_hash,users.code_hash,users.code_expires_at,users.code_tries,
    users.step_hash,users.step_expires_at,users.totp_secret,users.totp_pending,users.totp_used_step,users.email_codes,
    members.role,CASE WHEN members.added_by_id IN (SELECT members.user_id FROM members) THEN members.added_by_id END,
    members.disabled_at,members.active_from,members.active_until,members.new_segments,members.new_policies
  FROM users JOIN members ON members.user_id=users.id;
DROP TABLE members;
DROP TABLE users;
ALTER TABLE users_rebuilt RENAME TO users;
CREATE INDEX users_added_by ON users (added_by_id);
