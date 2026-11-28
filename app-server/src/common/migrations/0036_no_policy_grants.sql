-- A Policy decides what is done on a Device, never who reaches it: a member
-- reaches the Devices in the Segments they were given and the Devices
-- assigned to them, and a Power User may set any Policy. Nobody is given a
-- Policy any more, nor every Policy made from now on.
DROP TABLE policy_memberships;
ALTER TABLE users DROP COLUMN new_policies;
