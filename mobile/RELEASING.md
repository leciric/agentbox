# Releasing the phone app

There are two ways out: an **update over the air**, for a change that is only JavaScript, and a
**new APK**, built here with `scripts/build-apk.sh`, for anything native. Both are published to our
own server ([`mobile-updates/`](../mobile-updates/README.md)) with `npm run updates`. Store builds,
further down, go through EAS (`eas.json`).

Nothing secret is in this repository: keys live on the publisher's computer and in EAS credentials,
and `.gitignore` blocks the usual files.

## What publishing needs

- **The signing key** for updates, at `~/.config/agentbox-mobile/updates-signing.key`, or wherever
  `$AGENTBOX_MOBILE_UPDATES_KEY` says. Its certificate, `updates.crt`, is in the APK, and the app
  refuses anything not signed with it. **Back it up.** If it is lost, no installed app can ever be
  updated over the air again, nor told that it must be: make a new key and certificate, build a new
  APK, and get everybody to install it by hand. If it leaks, whoever has it and the bucket can run code on
  every phone: do the same, at once.
- **`$CLOUDFLARE_API_TOKEN`**: an API token of the AgentBox account with *Workers R2 Storage: Edit*.
  It can write to the server but can't sign, so on its own it can't change what phones run.
- For an APK, the **keystore** and the Android SDK (`scripts/build-apk.sh` says which), and
  `$ANDROID_HOME`.

Every command takes `--channel production` or `--channel preview`, prints what it will do, and has
`--dry-run`. `npm run updates -- --help` lists them all.

## An update over the air

```bash
git checkout main && git pull
npm run updates -- publish --channel production -m "Faster chats" --dry-run
npm run updates -- publish --channel production -m "Faster chats"
npm run updates -- status  --channel production
```

It installs the lock file's packages, bundles the JavaScript, uploads what is new, checks that it is
served, and then makes it visible in one write. Phones look when the app opens and when it comes back to
the front (at most every 10 minutes), download it in the background, and run it at the next cold
start, or when the user taps Restart.

**Which phones get it** is decided by the **runtime version**: a fingerprint of the app's config,
plugins and native modules (`fingerprint.config.js`). An update only runs on an APK with the same
one, so JavaScript never meets native code it doesn't match. A change of JavaScript keeps it, and so does
a new `versionCode`; a new or updated native module, a permission or a plugin moves it. `publish` says so
when the published APK has another one: then a new APK is needed, and until phones have it they only
get updates published from a commit with the old runtime version.

**`--force`** makes phones on that runtime version take it before they go on: a full-screen
"Updating…", and a restart. `policy set --min-update` requires the update already published. Phones
wait while a message is being sent, dictated or typed. One that can't get it (no network, the server is
down, the update crashes) lets the user in, with a way to try again, so this is a push, not a lock.

**When an update is bad**: publish a fixed one, or

```bash
npm run updates -- rollback --channel production
```

which sends phones on this checkout's runtime version (or `--runtime`) back to what came in their APK.
A phone on which an update crashes at start goes back by itself to the version before it, and doesn't take that update again.

## A new APK

1. Raise `android.versionCode` in `app.json` and commit it. Android refuses one that isn't higher.
2. Build and publish it:

   ```bash
   scripts/build-apk.sh
   npm run updates -- apk android/app/build/outputs/apk/release/app-release.apk --channel production
   ```

   It is then at <https://mobile-updates.useagentbox.dev/agentbox.apk>, always the newest.
3. If phones must have it (the daemon dropped something the old one needs, say):

   ```bash
   npm run updates -- policy set --channel production --min-version-code 6 \
     --notice-en "This one is needed for AgentBox 0.40." --notice-pt "Esta é necessária para o AgentBox 0.40."
   ```

   Older ones then show "Update required", with a button that downloads the APK in the browser and what to
   do when Android won't install it from there. The script refuses to require an APK that isn't published.
   For iOS it is `--min-build <n> --store-url <its App Store page>`.

`policy clear` requires nothing again, and phones held back get in at their next check.

## Trying it first

The `preview` channel is apart from `production`, down to the runtime version: an update for one
never runs on the other's APK. For a test build use a throwaway key too:

```bash
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=test" -keyout /tmp/test.key -out /tmp/test.crt \
  -addext keyUsage=critical,digitalSignature -addext extendedKeyUsage=critical,codeSigning
export AGENTBOX_MOBILE_CHANNEL=preview AGENTBOX_MOBILE_UPDATES_CERT=/tmp/test.crt AGENTBOX_MOBILE_UPDATES_KEY=/tmp/test.key
scripts/build-apk.sh
npm run updates -- publish --channel preview -m "Trying it"
```

`EXPO_PUBLIC_*` variables are written into the JavaScript, so publish with the ones the APK was built with.

# Store builds

## One-time setup

1. `npm i -g eas-cli`, `eas login`, then from `mobile/`: `eas init`. It writes the real project ID over
   `REPLACE_WITH_EAS_PROJECT_ID` in `app.json` (`extra.eas.projectId`); commit that.
2. Put the App Store Connect app's numeric ID in `eas.json` (`submit.*.ios.ascAppId`, `REPLACE_WITH_…`).
3. Credentials, stored by EAS (`eas credentials`, or let the first build prompt):
   - **iOS**: distribution certificate and provisioning profile (EAS makes them), an **App Store Connect API
     key** for `eas submit`, and the **APNs key** (`.p8`) under iOS → Push Notifications. Never commit the `.p8`.
   - **Android**: the upload keystore (EAS makes it) and a **Google Play service account JSON** for submit
     (Play Console → API access).
   - **Firebase** (for FCM push, which the app now uses through Expo push tokens): store `google-services.json` as an EAS file
     environment variable (`eas env:create --name GOOGLE_SERVICES_JSON --type file --visibility secret`), upload
     the FCM V1 service-account key under Android → Push Notifications, and reference the variable from
     `android.googleServicesFile` (needs an `app.config.js`) so Android builds can receive push. Expo's push service delivers the notifications (the daemon posts to it); no key of ours is needed for iOS beyond the APNs key above.

## Versions

`version` is in `app.json` and `package.json` and must match (1.0.0 now). Build number (iOS) and version
code (Android) are kept by EAS (`appVersionSource: remote`) and bumped by `autoIncrement` on `preview` and
`production`. Bump `version` by hand for a new store release. `android.versionCode` in `app.json` is the sideloaded
APK's, and EAS ignores it.

## Build and submit

```bash
npm run check:sdk                                  # Android target SDK is at Google Play's minimum or above
npx expo config                                    # inspect the resolved config
eas build -p all --profile production
eas submit -p ios --profile production --latest    # TestFlight; release from App Store Connect
eas submit -p android --profile production --latest  # lands as a draft on the production track
```

`development` is a dev-client build (simulator on iOS, APK on Android); `preview` is an internal APK / ad-hoc
build for testers. Google requires the very first Android upload to be made by hand in Play Console.

Android targets SDK 36 (pinned in `app.json` through `expo-build-properties`; `check:sdk` fails below 35,
Play's floor. Raise `MIN` in `scripts/check-target-sdk.mjs` when Play does).

## Store forms

- **Privacy policy URL**, for App Store Connect and Play Console (the app links to it too):
  - English: <https://github.com/leciric/agentbox/blob/main/docs/privacy-policy.md>
  - Brazilian Portuguese listing: <https://github.com/leciric/agentbox/blob/main/docs/privacy-policy.pt-BR.md>

  **It is a draft until its gaps are filled.** Don't submit while this prints anything:
  `grep -nE 'GAP|DRAFT|RASCUNHO' docs/privacy-policy*.md` (from the repository's root).
- **Account deletion URL**, for Play Console: <https://connect.useagentbox.dev/delete-account>. Apple wants
  deletion started inside the app (guideline 5.1.1(v)): **Delete account**, under the computers, opens the
  same page. **It works only once Connect is deployed**, which no workflow does: from `connect/`,
  `npm ci && npm run migrate`, then `npx wrangler deploy`. Before submitting, or answering Google's
  deletion questions with yes, check that the page opens signed out.
- **App Privacy (Apple).** Data is collected; none is used for tracking; every purpose is *App
  Functionality*. `ios.privacyManifests` in `app.json` says the same: change both together.

  | Type | Linked to the user | What it is |
  | --- | --- | --- |
  | Name, Email Address | Yes | The Connect account, from GitHub or Google |
  | User ID | Yes | The Connect account's ID, and the ID and user name at GitHub or Google |
  | Device ID | Yes | The phone as a device of the Connect account; the push token and installation ID Expo gets; the random ID (`EAS-Client-ID`) `expo-updates` sends our update server |
  | Crash Data | No | The error text `expo-updates` sends our update server after a crash (`Expo-Fatal-Error`) |

  Chats and photos go to the user's own computer, and we don't keep them, so they aren't "collected" in Apple's
  sense. The same goes for dictation, which is the phone's own service.
- **Data safety (Google).** Google counts whatever leaves the phone, so it takes more:
  - Collected, required for a Connect account, for *App functionality* and *Account management*: name,
    email address, user IDs.
  - Collected, for *App functionality*: device or other IDs, crash logs.
  - Collected, optional, processed ephemerally, for *App functionality*: photos, and other in-app
    messages. They go to the user's computer, through a Cloudflare Tunnel on our account when it is
    reached over Connect.
  - Shared: no. Expo and Cloudflare are service providers.
  - Encrypted in transit: **no**, since a computer on the local network is reached over plain HTTP.
  - Tracking, ads and analytics: none.
- Re-answer both, and the policy, when the app starts sending anything else.
- Permissions: the camera scans the pairing QR code and takes photos for a chat; photos are those the
  user picks; the microphone and speech recognition are for dictation, on the phone when it supports
  that, else by Apple's or Google's service; the local network is for reaching the daemon.
- Export compliance: `ITSAppUsesNonExemptEncryption` is false (HTTPS only).

## Deep links

`agentbox://pair?origin=<url-encoded daemon origin>&secret=<secret>` is accepted by `parsePairingLink`
alongside the `http(s)://…/#pair=…` link. The daemon still prints the http form, so a camera-app scan of
today's QR opens the browser; generating the `agentbox://` form (or universal links) is follow-up work.
