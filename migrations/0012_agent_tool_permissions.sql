-- Per-agent default tool permissions. Space-level space_agents.tool_permissions_json
-- still overrides this when set.
ALTER TABLE agents ADD COLUMN tool_permissions_json TEXT NOT NULL DEFAULT '{}';
