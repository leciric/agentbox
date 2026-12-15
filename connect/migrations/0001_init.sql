-- AgentBox Connect's database. Times are Unix seconds. No secret is kept
-- in the clear: tokens and codes are stored as SHA-256 hashes, and a
-- machine's tunnel token only until the machine has collected it.

-- An account is one person, keyed by a verified email address: signing in
-- with GitHub or Google under the same address lands in the same account.
CREATE TABLE accounts (
  id         TEXT PRIMARY KEY,
  email      TEXT NOT NULL UNIQUE,
  name       TEXT NOT NULL DEFAULT '',
  avatar_url TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);

-- The sign-ins that lead to an account: provider is "github" or "google",
-- subject the provider's stable user id.
CREATE TABLE identities (
  provider   TEXT NOT NULL,
  subject    TEXT NOT NULL,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  login      TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (provider, subject)
);

-- The browser's session on connect.useagentbox.dev's own pages.
CREATE TABLE web_sessions (
  token_hash TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);

-- A computer running AgentBox, linked to an account. public_key is its
-- Ed25519 key (raw, base64url): it signs its requests and its answers.
-- Each has its own Cloudflare Tunnel and DNS record, hostname
-- ab-<id>.<MACHINE_DOMAIN>.
CREATE TABLE machines (
  id            TEXT PRIMARY KEY,
  account_id    TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name          TEXT NOT NULL,
  public_key    TEXT NOT NULL UNIQUE,
  hostname      TEXT NOT NULL,
  tunnel_id     TEXT NOT NULL DEFAULT '',
  dns_record_id TEXT NOT NULL DEFAULT '',
  version       TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  last_seen_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX machines_account ON machines (account_id);

-- `agentbox connect` asking to link a machine, until someone signed in
-- approves its code (or it expires). code_challenge is PKCE's: only the
-- daemon that asked can collect the answer.
CREATE TABLE link_requests (
  id             TEXT PRIMARY KEY,
  user_code      TEXT NOT NULL UNIQUE,
  code_challenge TEXT NOT NULL,
  name           TEXT NOT NULL,
  public_key     TEXT NOT NULL,
  version        TEXT NOT NULL DEFAULT '',
  status         TEXT NOT NULL DEFAULT 'pending', -- pending, approved, denied
  account_id     TEXT,
  machine_id     TEXT,
  tunnel_token   TEXT NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL,
  expires_at     INTEGER NOT NULL
);

-- A phone or another computer signed in to an account (PKCE sign-in). jkt
-- is the RFC 7638 thumbprint of its DPoP key: its token is useless without
-- that key, and machines bind the credentials they mint for it to the key.
CREATE TABLE devices (
  id           TEXT PRIMARY KEY,
  account_id   TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  jkt          TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX devices_account ON devices (account_id);

-- One-time authorization codes of the device sign-in, for a few minutes.
CREATE TABLE auth_codes (
  code_hash      TEXT PRIMARY KEY,
  account_id     TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  client_id      TEXT NOT NULL,
  redirect_uri   TEXT NOT NULL,
  code_challenge TEXT NOT NULL,
  device_name    TEXT NOT NULL,
  expires_at     INTEGER NOT NULL
);

-- Proof ids (jti) already seen, so a captured DPoP proof or machine
-- signature can't be replayed while it is still fresh.
CREATE TABLE nonces (
  jti        TEXT PRIMARY KEY,
  expires_at INTEGER NOT NULL
);
