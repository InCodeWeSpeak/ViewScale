-- Jump Server is Off or Allow. Prompt asked the person at the Jump Server to
-- carry each connection, and a Jump Server is usually a box nobody sits at.
-- A Policy left on Prompt goes to Off, the safe side, and its hash is cleared
-- so the app server works it out again at start.
UPDATE policies SET jump_server = 'off', hash = '' WHERE jump_server = 'prompt';
