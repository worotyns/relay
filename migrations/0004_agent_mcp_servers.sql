-- Per-agent selection of configured outbound MCP servers.
ALTER TABLE agents ADD COLUMN mcp_servers_json TEXT NOT NULL DEFAULT '[]';
