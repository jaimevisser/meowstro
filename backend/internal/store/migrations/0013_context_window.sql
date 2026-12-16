-- The model's context window (Copilot: maxPromptTokens of its session log); 0 = unknown, clients assume a default.
ALTER TABLE session ADD COLUMN context_window INTEGER NOT NULL DEFAULT 0;
