# Releasing the phone app

Builds and store submissions go through EAS (`eas.json`). Nothing secret is in this
repository: keys live in EAS credentials, and `.gitignore` blocks the usual files.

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
`production`. Bump `version` by hand for a new store release.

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

- **App Privacy (Apple)** and **Data safety (Google)**: the app talks only to the user's own AgentBox
  daemon (local network or their tunnel) and stores its pairing token on the device (Keychain / Keystore).
  It has no analytics, ads or tracking and sends nothing to us. Answer "no data collected", "no tracking",
  and for Data safety, data encrypted in transit: **no** for the local-network HTTP case, so describe it in
  the notes (the tunnel is HTTPS). The app registers an Expo push token with the user's own daemon (not with us); declare it as device ID / notification token handling in both forms, not linked to identity. Re-answer both if crash reporting or analytics are added.
  `ios.privacyManifests` in `app.json` matches this.
- Camera is used only to scan the pairing QR code; local network is used to reach the daemon.
- Export compliance: `ITSAppUsesNonExemptEncryption` is false (HTTPS only).
- **Privacy policy URL: we still need one.** Both stores require it before review; add it to App Store
  Connect and Play Console, and decide where it is hosted.

## Deep links

`agentbox://pair?origin=<url-encoded daemon origin>&secret=<secret>` is accepted by `parsePairingLink`
alongside the `http(s)://…/#pair=…` link. The daemon still prints the http form, so a camera-app scan of
today's QR opens the browser; generating the `agentbox://` form (or universal links) is follow-up work.
