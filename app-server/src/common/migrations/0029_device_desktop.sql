-- Whether an installed Device has a desktop to show, as it says with every
-- connect: 1 or 0, NULL until it has said and on a Jump Device, whose protocol
-- decides. 0 is a computer with no display server installed, whose Connect
-- page offers the Shell alone.
ALTER TABLE devices ADD COLUMN desktop INTEGER;
