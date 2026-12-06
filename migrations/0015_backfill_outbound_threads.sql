-- Old outbound messages were not always registered in mail_threads. Recover
-- their Message-ID → post/comment mapping from mail_outbox headers so replies
-- to previously delivered notifications/manual mail still land in the thread.
INSERT OR IGNORE INTO mail_threads (message_id, post_id, comment_id, created_at)
SELECT
    lower(trim(replace(replace(json_extract(o.headers_json, '$.Message-ID'), '<', ''), '>', ''))),
    p.id,
    c.id,
    o.created_at
FROM mail_outbox o
JOIN posts p ON p.id = json_extract(o.headers_json, '$.X-Relay-Post-Id')
LEFT JOIN comments c ON c.id = json_extract(o.headers_json, '$.X-Relay-Comment-Id')
WHERE json_valid(o.headers_json)
  AND json_extract(o.headers_json, '$.Message-ID') IS NOT NULL
  AND length(trim(json_extract(o.headers_json, '$.Message-ID'))) > 2
  AND json_extract(o.headers_json, '$.X-Relay-Post-Id') IS NOT NULL;
