-- A hub (agentbox-hub) registered on an account, so that the account's
-- computers can place agents on its pools. The hub is reached at its own URL,
-- with no tunnel made for it. Its name, address and Ed25519 key are all that is
-- kept: never a pool token, which the hub gives each computer directly. One hub
-- may be on several accounts, an entry each.
CREATE TABLE hubs (
  id         TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  url        TEXT NOT NULL,
  public_key TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  UNIQUE (account_id, url)
);

-- A computer of the account asking to register the hub at url, until the hub's
-- admin allows it on a page of the hub, or it expires. Whoever has the code can
-- see which account asked, and claim the entry once.
CREATE TABLE hub_links (
  code_hash  TEXT PRIMARY KEY,
  account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  url        TEXT NOT NULL,
  name       TEXT NOT NULL,
  computer   TEXT NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX hub_links_account ON hub_links (account_id);
