-- Routing is the Device's own, whoever the connection it carries is for: it
-- says whether Routed Devices can be added through a Device on this Policy.
ALTER TABLE policies RENAME COLUMN person_route TO route;
UPDATE policies SET hash = NULL;
