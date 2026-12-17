-- Order of a cat's projects: the first of a Purrvisor is its primary project. Backfilled in project id order,
-- which is the order the API returned until now.
ALTER TABLE agent_project ADD COLUMN pos INTEGER NOT NULL DEFAULT 0;

UPDATE agent_project SET pos = (
  SELECT COUNT(*) FROM agent_project o WHERE o.agent_id = agent_project.agent_id AND o.project_id < agent_project.project_id
);
