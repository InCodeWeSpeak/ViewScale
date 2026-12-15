-- Allowed Policies: the Policies a member may put on a Device, on a join
-- code or at Install. They decide nothing about reach, which stays with a
-- member's Segments and Devices. Like Segments, a member can take every
-- Policy made from now on. Everyone but a Limited member starts with every
-- Policy there is, so nobody loses what they could pick before.
CREATE TABLE policy_memberships (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  policy_id  TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, policy_id)
);
CREATE INDEX policy_memberships_policy ON policy_memberships (policy_id);
ALTER TABLE users ADD COLUMN new_policies INTEGER NOT NULL DEFAULT 1;
UPDATE users SET new_policies = 0 WHERE role = 'limited';
INSERT INTO policy_memberships (user_id, policy_id, created_at)
  SELECT users.id, policies.id, unixepoch() FROM users JOIN policies WHERE users.role <> 'limited';
