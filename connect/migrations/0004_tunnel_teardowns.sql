-- Tunnels whose computer was unlinked, or whose account was deleted, until
-- Cloudflare has removed them: a removal that fails is tried again every hour.
-- Only Cloudflare's own ids, nothing of whose they were.
CREATE TABLE tunnel_teardowns (
  tunnel_id     TEXT PRIMARY KEY,
  dns_record_id TEXT NOT NULL DEFAULT '',
  tried_at      INTEGER NOT NULL DEFAULT 0
);
