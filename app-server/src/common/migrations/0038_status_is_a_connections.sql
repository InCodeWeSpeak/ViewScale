-- Only a connection has a status: a Device can have its SSH up and its Web
-- down at once, so a Device's own online_since and offline_since, worked out
-- from its connections', said less than they do and could drift from them.
-- Each connection keeps its own, and a Device is shown as its connections.
ALTER TABLE devices DROP COLUMN online_since;
ALTER TABLE devices DROP COLUMN offline_since;
