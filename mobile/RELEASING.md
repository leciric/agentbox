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
  updated over the air again, nor told that it must be: [replace it](#replacing-the-signing-key), build a new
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
   scripts/build-apk.sh     # with push, if google-services.json is in ~/.config/agentbox-mobile/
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
   Builds from the stores have their own requirements, below.

`policy clear` requires nothing again, and phones held back get in at their next check.

### The app's ID changed: `dev.agentbox.mobile` is another app

Since December 2026 the app is `dev.useagentbox.mobile`, on Android and iOS. To Android the old one is a
different app: a new APK **doesn't update it, it installs beside it**, and has to be paired again. Tell whoever
has an old one to install the new APK, pair it, and uninstall the old: while both are there, both answer
`agentbox://` links, such as the one signing in to Connect comes back by.

Nothing offers the new APK to an old install: it takes no update over the air (another runtime version), and
the APK that a policy requires is now written in a field old apps don't read (`sideload`, with the app's ID;
theirs was `android`). Don't bring `android` back. Those installs also trust the signing certificate from before
30 December 2026, whose key is lost, so nothing published now could reach them.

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

EAS builds them (`eas.json`), and they differ from the APK above in three ways:

- **They update through their store.** A build knows which it is from `AGENTBOX_MOBILE_DISTRIBUTION`
  (`store` in every EAS profile, `sideload` in `build-apk.sh`), written in its Android manifest
  (`plugins/distribution.js`). A Google Play build never offers the APK, which Play forbids: "Update required"
  opens its Play page, and on iOS the App Store's.
- **They share the JavaScript updates.** `npm run updates -- publish --channel production` reaches the APK and the
  Play build alike, as their native code and runtime version are the same. iPhones are published to with
  `--platform ios`. Both stores allow updates to interpreted code that don't change what the app is for:
  a new feature that would need review goes through the store.
- **They have a version code of their own**, and so their own requirement:

  ```bash
  npm run updates -- policy set --channel production --min-play-version-code 12
  npm run updates -- policy set --channel production --min-build 12 --store-url https://apps.apple.com/app/id<its number>
  ```

  Set it only once that build is released to everybody in the store: nothing can check that.

**Updates come from our server, not EAS Update.** EAS writes its own channel into a build only when the app's
update URL is Expo's (`u.expo.dev`), so `channel` in `eas.json` is a label: what the app takes is
`AGENTBOX_MOBILE_CHANNEL`, which each profile sets to the same name. `development` and `preview` builds are on `preview`.
EAS computes the runtime version on your computer and on its builder, and stops the build if they differ;
it is the one `publish` computes, from the same commit. `google-services.json` and `eas.json` don't count in it.

## Checklist, from no accounts to both stores

`npm run check:store` lists what is still missing, and `npm run check:store -- --platform android` (or `ios`) what
is for one store: they can go in either order. Each step says **where**, **what**, and **where it goes**.
Nothing marked secret is ever committed.

### Before the first store build

1. [x] **The key that signs updates.** Replaced on 30 December 2026, the first one being lost before anything was
   published with it. The new certificate is `updates.crt`; its key is at `~/.config/agentbox-mobile/updates-signing.key` on the
   publisher's computer. **Back that file up**: a store build trusts one certificate for good. `npm run check:store`
   says whether the computer it runs on has the key.
2. [x] **Expo project.** <https://expo.dev>, organization `linting-dev`, project `agentbox`. Its ID,
   `2fd35530-4f46-441d-9cd2-7ec5bae82abc`, and `owner` are in `app.json`; neither is secret.
3. [ ] **EAS on your computer**: `npm i -g eas-cli`, then `eas login` with an account of `linting-dev`. From `mobile/`,
   `eas project:info` should name the project.

### Push on Android (Firebase)

4. [x] **Android app in Firebase.** <https://console.firebase.google.com>, project `agentbox-d981f` → Project settings →
   General → Your apps → Add app → Android. Package name: `dev.useagentbox.mobile`. Download
   **`google-services.json`** and keep it at `~/.config/agentbox-mobile/google-services.json`, where `build-apk.sh`
   looks: a sideloaded APK built without it gets no push.
5. [x] **The same file at EAS**, as the file variable `GOOGLE_SERVICES_JSON` of all three environments. It holds no secret, only what
   every APK carries. To replace it:

   ```bash
   eas env:set --name GOOGLE_SERVICES_JSON --type file --visibility plaintext \
     --environment production --environment preview --environment development \
     --value ~/.config/agentbox-mobile/google-services.json
   ```
6. [x] **FCM V1 key** (secret), which Expo sends push with. Firebase → Project settings → Service accounts → Generate new
   private key. It goes to EAS: `eas credentials -p android` → production → Google Service Account → Push Notifications
   (FCM V1) → upload the JSON. Delete the download.

### Google Play

7. [ ] **Play Console account.** <https://play.google.com/console/signup>, as an organization, with its D-U-N-S number;
   US$25, once.
8. [ ] **The app.** Play Console → Create app: name `AgentBox`, app, free. The ID is taken from the first upload.
9. [x] **Upload keystore** (secret), which signs what is uploaded. EAS has it. Keep a copy: `eas credentials -p android` →
   production → Keystore → Download existing keystore.
10. [ ] **First build.** `npm run check:store -- --platform android`, then `eas build -p android --profile production`.
    To try a build without Play, `--profile preview` makes an APK.
11. [ ] **First upload, by hand**, which Google requires. Download the `.aab` from the build's page at expo.dev, and in Play
    Console → Testing → Internal testing → Create release, upload it. Accept Play App Signing. Add yourself as a tester.
12. [ ] **Service account for later uploads** (secret). <https://console.cloud.google.com> → IAM → Service accounts → create
    one, with a JSON key, and turn on the *Google Play Android Developer API*. Play Console → Users and permissions →
    invite its email, with the permission to release the app. The JSON goes to EAS: `eas credentials -p android` →
    production → Google Service Account → Play Store Submissions.
13. [ ] **Store forms**, below: the listing, privacy policy, Data safety, content rating. They must be done before review.
14. [ ] **Submit.** `eas submit -p android --profile internal --latest` for testers;
    `eas submit -p android --profile production --latest` lands as a draft in Production: review it and send it from Play Console.

### App Store

15. [x] **Apple Developer Program.** <https://developer.apple.com/account>: the organization's enrolment, team `58SS63K942`
    (US$99 a year).
16. [x] **The app.** <https://appstoreconnect.apple.com> → Apps: `AgentBox: AI Coding Agents`, SKU `agentbox-mobile`, bundle ID
    `dev.useagentbox.mobile`. Its Apple ID, `6854181411`, and the team are in `eas.json`, under `submit.production.ios`; neither is secret.
17. [ ] **App Store Connect API key** (secret), which EAS signs in to Apple with. App Store Connect → Users and Access →
    Integrations → App Store Connect API → a team key with the *Admin* role, which making certificates needs. Keep the `.p8`
    outside the repository (it downloads once), and set these in the shell that runs `eas`:

    ```bash
    export EXPO_ASC_API_KEY_PATH=<the .p8> EXPO_ASC_KEY_ID=<its key ID> EXPO_ASC_ISSUER_ID=<the issuer ID>
    export EXPO_APPLE_TEAM_ID=58SS63K942 EXPO_APPLE_TEAM_TYPE=COMPANY_OR_ORGANIZATION
    ```

    Don't sign in with an Apple ID: eas-cli 28.5.0 crashes there ("first argument must be of type string… Received
    undefined"). For `eas submit`, give EAS the same key: `eas credentials -p ios` → production → App Store Connect: Manage
    your API Key.
18. [ ] **APNs key** (secret), which push needs. EAS can't make it with an API key, so make it by hand:
    <https://developer.apple.com/account/resources/authkeys/list> → + → *Apple Push Notifications service*, for sandbox and
    production. Then `eas credentials -p ios` → production → Push Notifications → add a new push key; say no to signing in to
    Apple and to generating one, and give the `.p8`, its key ID and the team.
19. [ ] **Build.** `npm run check:store -- --platform ios`, then `eas build -p ios --profile production`. With step 17's variables EAS
    makes the distribution certificate and the provisioning profile.
20. [ ] **Submit.** `eas submit -p ios --profile production --latest` puts it in TestFlight. Try it there, fill in the store forms,
    and send it for review from App Store Connect.

### Before sending either for review

21. [ ] **Push, on a real phone**: pair it, then the app's Settings → Send a test notification. If Expo, Apple or Google refuses
    it, the phone shows why, such as `InvalidCredentials` when step 6 or 18 is missing. Then lock the phone, have
    an agent finish, and tap the notification.
22. [ ] **An update over the air**: `npm run updates -- publish --channel production -m "First"`, and `--platform ios`; then the app's
    Settings → Check for updates.
23. [ ] **`npm run check:store`** shows nothing under "before submitting for review".

A production build stops with what it lacks: the project ID on your computer; on EAS's builder the Firebase file for
Android and `ascAppId` for iOS. An EAS `preview` build goes on without the Firebase file, and gets no push.

## Replacing the signing key

Do this if the key of `updates.crt` is lost or leaked. An app takes updates signed by the certificate it was built with
and no other: every APK already given out must be installed again by hand, and every store build stops
taking updates over the air until its user updates from the store.

```bash
mkdir -p ~/.config/agentbox-mobile && cd ~/.config/agentbox-mobile
ls updates-signing.key          # must not exist: move an old one away, don't write over it
(umask 077; openssl req -x509 -newkey rsa:2048 -nodes -days 7300 -subj "/CN=AgentBox phone updates" \
  -keyout updates-signing.key -out updates.crt \
  -addext keyUsage=critical,digitalSignature -addext extendedKeyUsage=critical,codeSigning)
```

1. **Back up `updates-signing.key`** somewhere that isn't this computer, such as a password manager. It is secret; the
   certificate isn't.
2. Copy `~/.config/agentbox-mobile/updates.crt` over `mobile/updates.crt` and commit it.
3. `npm run check:store` no longer mentions the key, and `npm run updates -- status --channel production` answers. If it says
   something there "was not signed with this key", it was published with the old one: delete
   `channels/production.json` and `channels/preview.json` from the R2 bucket `agentbox-mobile-updates` (Cloudflare →
   R2), which no app with the new certificate could use anyway.
4. The runtime version moves, so build a new APK and new store builds.

## Versions

`version` is in `app.json` and `package.json` and must match (1.0.0 now). Build number (iOS) and version
code (Android) are kept by EAS (`appVersionSource: remote`) and bumped by `autoIncrement` on `preview` and
`production`. Bump `version` by hand for a new store release. `android.versionCode` in `app.json` is the sideloaded
APK's, and EAS ignores it.

An APK and the Play build have the same ID and different signatures, so neither installs over the other: moving
from one to the other means uninstalling, and pairing again.

## After the first time

```bash
npm run check:store
eas build -p all --profile production
eas submit -p ios --profile production --latest
eas submit -p android --profile production --latest
```

`development` is a dev-client build (simulator on iOS, APK on Android); `preview` is an internal APK / ad-hoc
build for testers.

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
  same page, which deletes the AgentBox Connect account and its data. It is live. No workflow deploys Connect:
  after changing it, from `connect/`, `npm ci && npm run migrate`, then `npx wrangler deploy`, and check that
  the page still opens signed out.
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
