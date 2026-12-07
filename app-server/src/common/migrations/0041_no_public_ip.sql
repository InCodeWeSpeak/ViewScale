-- A daemon's public address was where its link came from as the app server
-- saw it: a proxy's or a container gateway's as often as the computer's, and
-- stale once the network changed. The audit trail keeps each request's
-- address with its time; the column goes.
ALTER TABLE device_connections DROP COLUMN public_ip;
