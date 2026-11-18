-- Route Hosts is gone. Whether a Device carries connections to Routed Devices
-- is a level like any other, for people alone, since an agent never connects
-- to a Routed Device. A Policy that reached anything reaches as it did.
ALTER TABLE policies ADD COLUMN person_route TEXT NOT NULL DEFAULT 'off' CHECK (person_route IN ('off','prompt','allow'));
UPDATE policies SET person_route = 'allow' WHERE policies.route_hosts <> '';
ALTER TABLE policies DROP COLUMN route_hosts;
UPDATE policies SET hash = NULL;
