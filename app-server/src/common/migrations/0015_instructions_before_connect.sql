-- An agent reads a Device's instructions with the instructions tool before
-- connect, and connect holds the Device only on what its window read: which
-- Device's, their hash and when. The hold keeps the Device and its channel.
ALTER TABLE mcp_sessions ADD COLUMN instructions_device_id TEXT REFERENCES devices(id) ON DELETE SET NULL;
ALTER TABLE mcp_sessions ADD COLUMN instructions_hash TEXT;
ALTER TABLE mcp_sessions ADD COLUMN instructions_at INTEGER;
ALTER TABLE mcp_sessions DROP COLUMN held_prompt_hash;
ALTER TABLE mcp_sessions DROP COLUMN held_agreed_at;
