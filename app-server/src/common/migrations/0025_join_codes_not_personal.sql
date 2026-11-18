-- A join code no longer installs anybody's own Device: the one-use code that
-- Install handed a Linux session not running as root is gone, so nothing
-- writes personal any more.
ALTER TABLE join_codes DROP COLUMN personal;
