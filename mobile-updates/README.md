# The phone app's update server

`mobile-updates.useagentbox.dev`: a Cloudflare Worker over an R2 bucket, on the AgentBox Cloudflare
account. The phone app (`mobile/`) takes its updates over the air from here, reads here what it must
have to be used, and downloads new APKs from here.

```bash
npm ci
npm test          # vitest inside workerd (miniflare), with R2
npm run typecheck
npx wrangler dev  # local, with an empty bucket
```

It only serves files. There is no write endpoint, no secret and no signing key: publishing is
`mobile/scripts/updates.mjs`, on the publisher's own computer, which signs everything and writes to
the bucket. How to publish is in [`mobile/RELEASING.md`](../mobile/RELEASING.md).

| Path | What |
| --- | --- |
| `GET /manifest` | [Expo Updates protocol](https://docs.expo.dev/technical-specs/expo-updates-1/), version 1, by the `expo-platform`, `expo-runtime-version` and `expo-channel-name` headers: a manifest, or the `noUpdateAvailable` or `rollBackToEmbedded` directive. 204 when nothing was ever published on the channel |
| `GET /policy?channel=` | `{body, signature}`: the signed policy (`mobile/src/features/updates/policy.ts`), or 204 when there is none |
| `GET /agentbox.apk?channel=` | sends to the channel's newest APK |
| `GET /assets/<sha256>.<ext>`, `GET /apk/<sha256>.apk` | files named by their content, cached for good; APKs in ranges too |

`channel` is `production` unless said; `preview` is for testing. `/manifest`, `/policy` and
`/agentbox.apk` are never cached.

## The bucket

| Key | What |
| --- | --- |
| `assets/`, `apk/` | the files, never changed once written |
| `channels/<channel>.json` | everything that changes about a channel: the signed manifest or directive of each platform and runtime version, the signed policy, the signed record of the newest APK |

A publish uploads its files, checks that this server serves them, and then writes the channel's one
object. Phones see all of it or none.

## Trust

An update is code that runs on a phone that controls a computer, so nothing here is trusted: the app
checks the signature of every manifest, directive and policy against the certificate in the APK
(`mobile/updates.crt`), and each file against the hash in the signed manifest. Somebody with this
Worker, the bucket or a Cloudflare token can keep updates from phones, but can't make one, change
one, or bring an old one back to a phone that has seen a newer one.

The Worker must never send `expo-manifest-filters`: that header isn't signed, and expo-updates lets
it overrule which update is newer. (Published manifests also have empty `metadata`, without which
the header does nothing.)

## Deploying

With a Cloudflare login (`npx wrangler login`) on the AgentBox account
(`921780c2498e69b5713d09caf10566a3`), which holds the zone `useagentbox.dev`:

```bash
npx wrangler r2 bucket create agentbox-mobile-updates   # once
npx wrangler deploy                                     # makes the custom domain and its DNS record too
```
