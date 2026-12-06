-- Existing agents created from the Writer/Operator presets have an explicit
-- allowlist that predates relay.mail.prepare. Add the draft-only tool to any
-- allowlist that can already create posts; it cannot send mail by itself.
UPDATE agents
SET tool_permissions_json = json_set(tool_permissions_json, '$.allow',
    json_insert(json_extract(tool_permissions_json, '$.allow'), '$[#]', 'relay.mail.prepare'))
WHERE json_valid(tool_permissions_json)
  AND json_type(tool_permissions_json, '$.allow') = 'array'
  AND EXISTS (
    SELECT 1 FROM json_each(json_extract(tool_permissions_json, '$.allow'))
    WHERE value = 'relay.post.create'
  )
  AND NOT EXISTS (
    SELECT 1 FROM json_each(json_extract(tool_permissions_json, '$.allow'))
    WHERE value = 'relay.mail.prepare'
  );

UPDATE space_agents
SET tool_permissions_json = json_set(tool_permissions_json, '$.allow',
    json_insert(json_extract(tool_permissions_json, '$.allow'), '$[#]', 'relay.mail.prepare'))
WHERE json_valid(tool_permissions_json)
  AND json_type(tool_permissions_json, '$.allow') = 'array'
  AND EXISTS (
    SELECT 1 FROM json_each(json_extract(tool_permissions_json, '$.allow'))
    WHERE value = 'relay.post.create'
  )
  AND NOT EXISTS (
    SELECT 1 FROM json_each(json_extract(tool_permissions_json, '$.allow'))
    WHERE value = 'relay.mail.prepare'
  );
