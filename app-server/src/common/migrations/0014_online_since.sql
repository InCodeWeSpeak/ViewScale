-- Whether a Device is reachable is when it last came online and when it last
-- went offline, written when either happens and never on a heartbeat.
ALTER TABLE devices RENAME COLUMN last_online_at TO online_since;
ALTER TABLE devices RENAME COLUMN last_offline_at TO offline_since;
