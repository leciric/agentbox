-- A linked computer can reach the account's other computers as a client
-- (GET /v1/machine/machines, POST /v1/machine/machines/{id}/bootstrap) with a
-- P-256 key of its own: its thumbprint, so that unlinking the computer ends
-- the sessions it holds on the others.
ALTER TABLE machines ADD COLUMN client_jkt TEXT NOT NULL DEFAULT '';
