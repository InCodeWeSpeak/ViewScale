-- Scripts are gone. A Policy's hash held its Scripts, so one that asked for
-- any is worked out again the first time it is read, from its rules alone.
UPDATE policies SET hash = NULL WHERE policies.id IN (SELECT policy_scripts.policy_id FROM policy_scripts);
DROP TABLE policy_scripts;
DROP TABLE scripts;
