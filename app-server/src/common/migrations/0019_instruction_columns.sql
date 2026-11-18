-- A standing instruction is an instruction, not a prompt: prompt is a Policy
-- level, asking the person at the computer.
ALTER TABLE settings RENAME COLUMN person_prompt TO person_instruction;
ALTER TABLE settings RENAME COLUMN agent_prompt TO agent_instruction;
ALTER TABLE policies RENAME COLUMN person_prompt TO person_instruction;
ALTER TABLE policies RENAME COLUMN agent_prompt TO agent_instruction;
ALTER TABLE segments RENAME COLUMN person_prompt TO person_instruction;
ALTER TABLE segments RENAME COLUMN agent_prompt TO agent_instruction;
ALTER TABLE groups RENAME COLUMN person_prompt TO person_instruction;
ALTER TABLE groups RENAME COLUMN agent_prompt TO agent_instruction;
ALTER TABLE devices RENAME COLUMN person_prompt TO person_instruction;
ALTER TABLE devices RENAME COLUMN agent_prompt TO agent_instruction;
