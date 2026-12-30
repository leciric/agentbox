# AgentBox Connect: the service

The sign-in service behind [AgentBox Connect](../docs/connect.md), at `connect.useagentbox.dev`.
It is a Cloudflare Worker with a D1 database, on the AgentBox Cloudflare account. It is never in
the data path: phones and computers talk to each machine over the machine's own Cloudflare Tunnel, and
to a hub on the account at the hub's own address.

```bash
npm ci
npm test          # vitest inside workerd (miniflare), with D1 and the migrations
npm run typecheck
npx wrangler dev  # local, with secrets in .dev.vars
```

`src/index.ts` explains the design, `src/crypto.ts` the message formats, and `src/hubs.ts` how the
service calls a hub, which is at an address a user typed. The machine's side of
those formats is `internal/connect` in the Go module, and
`internal/connect/testdata/vectors.json` keeps the two in step: each side checks messages the
other made.

## Deploying

You need a Cloudflare login (`npx wrangler login`) on the AgentBox account
(`921780c2498e69b5713d09caf10566a3`), which holds the zone `useagentbox.dev`.

1. **GitHub OAuth app**: open github.com → Settings → Developer settings → OAuth Apps → New OAuth
   App.
   - Homepage URL: `https://connect.useagentbox.dev`
   - Authorization callback URL: `https://connect.useagentbox.dev/auth/github/callback`

   Copy the Client ID, then generate a client secret.
2. **Google OAuth client**: open console.cloud.google.com → APIs & Services.
   - OAuth consent screen: External, scopes `openid`, `email` and `profile` only (none of them
     needs Google's verification), then Publish app.
   - Credentials → Create credentials → OAuth client ID → Web application. Authorized redirect
     URI: `https://connect.useagentbox.dev/auth/google/callback`

   Copy the client ID and secret.
3. **Cloudflare API token**: open dash.cloudflare.com → My Profile → API Tokens → Create Token →
   Custom token, with these permissions:
   - Account → Cloudflare Tunnel → Edit, on the AgentBox account
   - Zone → DNS → Edit, on the zone `useagentbox.dev`
4. **Database**: run `npx wrangler d1 create agentbox-connect`, and put the `database_id` it prints
   into `wrangler.jsonc`.
5. **Public client IDs**: in `wrangler.jsonc`, set `vars.GITHUB_CLIENT_ID` and
   `vars.GOOGLE_CLIENT_ID`. A provider whose ID or secret is empty is left off the sign-in page.
6. Run the migrations and deploy:

   ```bash
   npm run migrate             # wrangler d1 migrations apply agentbox-connect --remote
   npx wrangler deploy         # also makes the custom domain connect.useagentbox.dev
   ```

7. **Secrets**:

   ```bash
   npx wrangler secret put GITHUB_CLIENT_SECRET
   npx wrangler secret put GOOGLE_CLIENT_SECRET
   npx wrangler secret put CF_API_TOKEN
   node scripts/keygen.mjs | npx wrangler secret put SIGNING_KEY
   ```

   `SIGNING_KEY` is the service's Ed25519 key, which signs its requests to machines. Machines
   learn its public half when they link, and hubs when they are added. If you change it, every
   machine has to sign in again, and every hub has to be added again.
8. **Check it**:
   - `curl https://connect.useagentbox.dev/.well-known/agentbox-connect` answers.
   - `https://connect.useagentbox.dev` offers both sign-ins.
   - On a computer, `agentbox connect` links it, and `agentbox connect status` shows its address
     running.

To limit who may sign in, set `vars.ALLOWED_EMAILS` to a comma-separated list of addresses and
`@domains`.

## Deleting an account

`GET /delete-account` is the public page that explains it. The app stores have its address, so it must
not change. `POST /delete-account` deletes the account the browser is signed in to
(`src/deletion.ts`). It needs a sign-in from the last 10 minutes, so an open session or a device's token
isn't enough.

- **Everything in the database goes in one transaction**, so a failure leaves the whole account, to try
  again, or nothing. A new table that holds something of an account needs a line in
  `deleteAccountRows`; `test/deletion.test.ts` looks for what is left in every table.
- **Tunnels and DNS records** are removed after it. One that Cloudflare fails to remove stays in
  `tunnel_teardowns`, with nothing of whose it was, and the hourly cron tries again.
- **Computers and hubs** are sent `unlink`, with the reason `account_deleted`. One that is off is
  answered `unlinked` (404) when it next asks.
- **The apps** open the page with `account`, the account they are on, so that another one isn't deleted
  by mistake. The phone app adds `redirect` (`agentbox://…` or a loopback address, as when signing in) and `state`, and the browser comes back
  to it with `deleted=1&state=…`. They find the page in `account_deletion_endpoint` of
  `/.well-known/agentbox-connect`; a service without it can't delete accounts.
- **GitHub's and Google's grants aren't revoked**: that takes an access token, and the service drops
  each one as soon as it has read who signed in. The page links to where people remove them.

## Running it locally

`wrangler dev` runs the Worker against a local D1. GitHub and Google can't call back to it, and
tunnels can't be made without the real Cloudflare API, so a local run needs a web session put into
D1 by hand, and a fake Cloudflare API, which `CF_API_URL` points the Worker at:

```bash
printf 'SIGNING_KEY=%s\nGITHUB_CLIENT_SECRET=x\nGOOGLE_CLIENT_SECRET=x\nCF_API_TOKEN=x\n' "$(node scripts/keygen.mjs)" > .dev.vars
npx wrangler d1 migrations apply agentbox-connect --local
npx wrangler dev --port 8787 --local-upstream localhost:8787 \
  --var PUBLIC_URL:http://localhost:8787 --var CF_API_URL:http://127.0.0.1:8790 \
  --var GITHUB_CLIENT_ID:dev --var GOOGLE_CLIENT_ID:dev
```

- `--local-upstream` matters: without it, wrangler rewrites the `Origin` header to the route's
  host, and every form the pages post is refused as coming from another site.
- The fake Cloudflare API only has to answer `{success: true, result}`: an `id` for
  `POST …/cfd_tunnel` and `POST …/dns_records`, and a string for `GET …/token`.
- Sign a daemon in with `AGENTBOX_CONNECT_URL=http://localhost:8787`. Its tunnel's token is a fake
  one, so to reach it, run `cloudflared tunnel --url http://127.0.0.1:7783` and put the quick
  tunnel's hostname in both the `machines` row and the daemon's `connect_hostname` setting.
- The phone app takes the service's address from `EXPO_PUBLIC_AGENTBOX_CONNECT_URL`.

## The client API

This is for the phone app and other AgentBox clients. Every call after sign-in carries a
DPoP-bound token: `Authorization: DPoP <token>` and a fresh `DPoP` proof (RFC 9449, ES256). The
proof has `htm`, `htu` (the URL without its query), `iat`, a unique `jti`, and `ath`, which is
SHA-256 of the token, base64url. A proof is used once. A token is useless without the device's
key, so keep the key non-extractable (WebCrypto) or in the platform keystore.

### Sign in (OAuth 2.0 authorization code, PKCE)

1. Make a P-256 key for the device, once.
2. Open in a browser:
   `GET /oauth/authorize?response_type=code&client_id=<app>&redirect_uri=<uri>&code_challenge=<S256>&code_challenge_method=S256&state=<random>&device_name=<what the account page lists>`

   `redirect_uri` is one of:
   - `agentbox://…`, the phone app's scheme;
   - `http://127.0.0.1:<port>/…`, `http://localhost:<port>/…` or `http://[::1]:<port>/…`, for a
     desktop's loopback listener;
   - `https://connect.useagentbox.dev/oauth/done`, which shows the code for copying.

   The person signs in with GitHub or Google if they need to, then approves. The browser comes back
   to `redirect_uri?code=…&state=…`, or with `error=access_denied`.
3. Call `POST /oauth/token` with a DPoP proof and no `ath`. The body is JSON or form-encoded:
   `grant_type=authorization_code, code, code_verifier, redirect_uri, client_id`. The answer is
   `{access_token, token_type: "DPoP", device: {id, name}, account: {id, email, name, avatarUrl}}`.
   The token is bound to the proof's key and lasts until the device is signed out.

### Calls

| Call | Answer |
| --- | --- |
| `GET /v1/me` | `{account, device: {id, name, createdAt, lastUsedAt, current}}` |
| `GET /v1/machines` | `{machines: [{id, name, hostname, url, version, createdAt, lastSeenAt}]}`, the account's computers |
| `POST /v1/machines/{id}/bootstrap` | `{machine, credential, expiresAt, redeemUrl}`, plus `approvalRequired: true, approvalCode` when that computer needs this device approved |
| `DELETE /v1/machines/{id}` | 204: unlinks that computer |
| `GET /v1/devices` | `{devices: [{id, name, createdAt, lastUsedAt, current}]}` |
| `DELETE /v1/devices/{id}` | 204: signs that device out, this one included, and its sessions on every computer end |
| `GET /.well-known/agentbox-connect` | the endpoints, unauthenticated |

Errors are `{error, message}`, where `message` can be shown to the person:

- `invalid_token` (401): signed out, so sign in again.
- `invalid_dpop_proof` (401)
- `not_found` (404)
- `machine_offline` (503): the computer is off, or AgentBox isn't running on it.
- `machine_refused` (403 or 502)
- `bad_machine_reply` (502): the answer wasn't signed by that computer.

The API allows any origin (CORS) and takes no cookies.

### Reaching a computer

1. `POST /v1/machines/{id}/bootstrap` asks the computer, through the service, for a one-time
   credential bound to this device's key. It is valid for 2 minutes, or 10 while it waits for
   approval.
2. Redeem it with the computer directly: `POST {redeemUrl}`, which is
   `https://ab-<id>.useagentbox.dev/connect/redeem`.
   - Send a DPoP proof with `htu` set to that URL and no `ath`.
   - Send the body `{"credential": "…", "bearer": true}`.

   The answer is the same `LANSession` a QR code pairing gives: `{phone, token}`. From here on, the
   device uses the computer's phone API at `https://ab-<id>.useagentbox.dev` with
   `Authorization: Bearer <token>`, as `mobile/` does after pairing.
3. If the computer requires approval, the redeem answers 403 with
   `{error, approvalRequired: true, approvalCode}`. Show the code, and redeem the same credential
   again once someone approves it on the computer, before the credential expires.

The session is the computer's, and it lasts until revoked: on the computer, by signing the device
out on the account page, or by unlinking the computer. A client keeps it per computer and only asks
for a new credential when the computer answers 401. `GET https://ab-<id>.useagentbox.dev/connect/health`
answers `{machine}` when the computer is up.

### Machines (the daemon uses these)

| Call | Auth | Purpose |
| --- | --- | --- |
| `POST /v1/link` | none | `{name, publicKey, codeChallenge, version}` → `{linkId, userCode, verificationUri, interval, expiresIn}` |
| `POST /v1/link/token` | PKCE verifier | `authorization_pending` until approved, then once `{machine, account, tunnelToken, serviceKey, service}` |
| `POST /v1/machine/heartbeat` | machine signature | marks the machine seen, and answers `unlinked` (404) once it is gone |
| `GET /v1/machine/tunnel-token` | machine signature | the tunnel token again |
| `DELETE /v1/machine` | machine signature | unlinks itself |
| `GET /v1/machine/machines` | machine signature | `{machines}`: the account's other computers, as `GET /v1/machines` lists them |
| `POST /v1/machine/machines/{id}/bootstrap` | machine signature and a DPoP proof (no `ath`) | a credential for that computer, as `POST /v1/machines/{id}/bootstrap` gives a device, bound to the proof's P-256 key |

The last two let the desktop app open the account's other computers with no sign-in of its
own: the computer is the client, known to the others as `machine_<id>`. The service remembers its
key's thumbprint, so unlinking it tells the others to end the sessions they gave it.

### Hubs on an account

A hub (`agentbox-hub`) its owner put on an account is an entry of its own, reached at its own URL: no
tunnel is made for it. The service keeps its name, URL and Ed25519 key, and never a pool token.

| Call | Auth | Purpose |
| --- | --- | --- |
| `GET /v1/machine/hubs` | machine signature | `{hubs: [{id, name, url, createdAt}]}`, the hubs on the computer's account |
| `POST /v1/machine/hubs` | machine signature | `{url, name}` → `{approveUrl, url, name, expiresIn}`: asks to add the hub, which one of its admins allows at `approveUrl`, a page of the hub |
| `POST /v1/machine/hubs/{id}/bootstrap` | machine signature and a DPoP proof (no `ath`) | `{hub, credential, expiresAt, redeemUrl}`: a one-time credential for the hub, bound to the proof's key |
| `DELETE /v1/machine/hubs/{id}` | machine signature | takes the hub off the account |
| `POST /v1/hub/link` | the code | `{code}` → `{url, name, computer, account}`: whose account a request is for, for the hub's page |
| `POST /v1/hub/link/claim` | the code and the hub's signature | `{code, publicKey}` → `{hub, account, serviceKey, service}`, once |
| `GET /v1/hub/computers` | hub signature | `{computers: [{id, name}]}`, those that may use the hub; `unlinked` (404) once it is off the account |
| `DELETE /v1/hub` | hub signature | takes itself off the account |

1. A computer asks to add the hub. The service checks the address, and that a new enough hub answers
   there, and makes a code that lasts 15 minutes.
2. The hub's admin opens `approveUrl`. The hub asks whose account it is, shows it, and claims the entry
   once the admin allows it.
3. Any computer on the account asks for a credential. The service sends the hub a relay request at
   `<url>/connect/account/relay`, as it does a machine, with `aud` the hub's id. The hub answers with a
   credential signed with its key.
4. The computer spends the credential at `redeemUrl` (`<url>/connect/account/redeem`) with a DPoP proof
   and the body `{"credential": "…"}`, and gets `{token}`: a pool token of its own, which the service
   never sees.

Unlinking a computer sends each hub `revoke`, and removing a hub sends it `unlink`. Neither is sent
again: a hub that was off asks `GET /v1/hub/computers` as it starts, and every few minutes.

A hub signature is `Authorization: AgentBox-Hub <JWS>`, like a machine signature, with typ
`agentbox-hub-auth+jwt` and signed with the hub's key. `iss` is the hub's id, empty in the claim.

The service only calls a hub over `https`, at a public name that isn't its own or a machine's. It looks
the name up first and refuses one that points at a private address, follows no redirect, and gives up
after 10 seconds or 32 KB. Errors: `bad_hub_url` (400), `not_a_hub` (400), `hub_too_old` (409),
`hub_offline` (503), `hub_refused` (403 or 502).

### Signatures and relay requests

A machine signature is `Authorization: AgentBox-Machine <JWS>`. The JWS has typ
`agentbox-machine-auth+jwt` and is signed with the machine's Ed25519 key. Its claims are `iss`
(the machine's id), `aud` (the service's URL), `htm`, `htu`, `iat` and a single-use `jti`.

The service reaches a machine with `POST https://<hostname>/connect/relay`, whose body is a JWS
with typ `agentbox-relay+jwt` signed with `SIGNING_KEY`. Its claims are `iss`, `aud` (the machine
id), `sub` (the account), `op` (`mint`, `revoke` or `unlink`), `jti`, `iat`, `exp`, `device` and, for an `unlink` because
the account was deleted, `reason` (`account_deleted`).
The machine answers with a JWS with typ `agentbox-machine-reply+jwt`, signed with its own key, whose
`in_reply_to` is the request's `jti`.
