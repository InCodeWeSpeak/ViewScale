-- Add agent_files and rename Policy level 'off' to 'disabled'.
-- Migrate runs this with foreign keys off and rehashes every row left with hash NULL.

CREATE TABLE policies_new (
  id                    TEXT PRIMARY KEY,
  name                  TEXT NOT NULL UNIQUE,
  description           TEXT,
  hash                  TEXT,
  person_connect        TEXT NOT NULL DEFAULT 'allow'    CHECK (person_connect        IN ('disabled','prompt','allow')),
  agent_connect         TEXT NOT NULL DEFAULT 'allow'    CHECK (agent_connect         IN ('disabled','prompt','allow')),
  person_commands       TEXT NOT NULL DEFAULT 'prompt'   CHECK (person_commands       IN ('disabled','prompt','allow')),
  agent_commands        TEXT NOT NULL DEFAULT 'prompt'   CHECK (agent_commands        IN ('disabled','prompt','allow')),
  person_screen_view    TEXT NOT NULL DEFAULT 'prompt'   CHECK (person_screen_view    IN ('disabled','prompt','allow')),
  agent_screen_view     TEXT NOT NULL DEFAULT 'prompt'   CHECK (agent_screen_view     IN ('disabled','prompt','allow')),
  person_screen_control TEXT NOT NULL DEFAULT 'prompt'   CHECK (person_screen_control IN ('disabled','prompt','allow')),
  agent_screen_control  TEXT NOT NULL DEFAULT 'disabled' CHECK (agent_screen_control  IN ('disabled','prompt','allow')),
  person_files          TEXT NOT NULL DEFAULT 'prompt'   CHECK (person_files          IN ('disabled','prompt','allow')),
  agent_files           TEXT NOT NULL DEFAULT 'disabled' CHECK (agent_files           IN ('disabled','prompt','allow')),
  person_elevate        TEXT NOT NULL DEFAULT 'prompt'   CHECK (person_elevate        IN ('disabled','prompt','allow')),
  agent_elevate         TEXT NOT NULL DEFAULT 'disabled' CHECK (agent_elevate         IN ('disabled','prompt','allow')),
  person_instruction    TEXT,
  agent_instruction     TEXT,
  updated_at            INTEGER NOT NULL,
  jump_server           TEXT NOT NULL DEFAULT 'disabled' CHECK (jump_server           IN ('disabled','prompt','allow'))
);

INSERT INTO policies_new (
  id, name, description, hash,
  person_connect, agent_connect,
  person_commands, agent_commands,
  person_screen_view, agent_screen_view,
  person_screen_control, agent_screen_control,
  person_files, agent_files,
  person_elevate, agent_elevate,
  person_instruction, agent_instruction,
  updated_at, jump_server
)
SELECT
  id, name, description, NULL,
  CASE WHEN person_connect        = 'off' THEN 'disabled' ELSE person_connect        END,
  CASE WHEN agent_connect         = 'off' THEN 'disabled' ELSE agent_connect         END,
  CASE WHEN person_commands       = 'off' THEN 'disabled' ELSE person_commands       END,
  CASE WHEN agent_commands        = 'off' THEN 'disabled' ELSE agent_commands        END,
  CASE WHEN person_screen_view    = 'off' THEN 'disabled' ELSE person_screen_view    END,
  CASE WHEN agent_screen_view     = 'off' THEN 'disabled' ELSE agent_screen_view     END,
  CASE WHEN person_screen_control = 'off' THEN 'disabled' ELSE person_screen_control END,
  CASE WHEN agent_screen_control  = 'off' THEN 'disabled' ELSE agent_screen_control  END,
  CASE WHEN person_files          = 'off' THEN 'disabled' ELSE person_files          END,
  'disabled',
  CASE WHEN person_elevate        = 'off' THEN 'disabled' ELSE person_elevate        END,
  CASE WHEN agent_elevate         = 'off' THEN 'disabled' ELSE agent_elevate         END,
  person_instruction, agent_instruction,
  updated_at,
  CASE WHEN jump_server           = 'off' THEN 'disabled' ELSE jump_server           END
FROM policies;

DROP TABLE policies;
ALTER TABLE policies_new RENAME TO policies;
