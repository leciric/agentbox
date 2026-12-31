#!/usr/bin/env bash
# Builds a signed release APK of the phone app locally (no EAS, no Metro needed:
# the JS bundle is embedded). Output: mobile/android/app/build/outputs/apk/release/app-release.apk
#
# Needs a JDK 17+ (JAVA_HOME or `java` on PATH) and the Android SDK (ANDROID_HOME,
# default ~/android-sdk; missing parts are downloaded by Gradle once the licenses are accepted).
# Signing: $AGENTBOX_MOBILE_KEYSTORE, default ~/.config/agentbox-mobile/mobile-release.jks (password in mobile-release.pass beside it),
# generated on first run and kept outside git.
# Keep it: only an APK signed with the same key installs over an earlier one.
#
# Updates over the air (RELEASING.md): the APK takes them from the production channel,
# signed with the key of updates.crt. For a test build, $AGENTBOX_MOBILE_CHANNEL=preview and
# $AGENTBOX_MOBILE_UPDATES_CERT=<a throwaway certificate> (app.config.js reads both).
# Push needs Firebase's google-services.json: $GOOGLE_SERVICES_JSON, default
# ~/.config/agentbox-mobile/google-services.json. Without it the APK works, and gets no push.
# $AGENTBOX_MOBILE_ABIS limits the processors built for (x86_64 is enough for an emulator).
set -euo pipefail
cd "$(dirname "$0")/.."

export ANDROID_HOME="${ANDROID_HOME:-$HOME/android-sdk}"
KEYSTORE="${AGENTBOX_MOBILE_KEYSTORE:-$HOME/.config/agentbox-mobile/mobile-release.jks}"
PASSFILE="${KEYSTORE%.jks}.pass"
firebase="${GOOGLE_SERVICES_JSON:-$HOME/.config/agentbox-mobile/google-services.json}"
if [ -f "$firebase" ]; then export GOOGLE_SERVICES_JSON="$firebase"; else unset GOOGLE_SERVICES_JSON; echo "no $firebase: this APK gets no push notifications" >&2; fi
# It is given out by hand, and updates itself from our server: never for Google Play.
export AGENTBOX_MOBILE_DISTRIBUTION=sideload
ABIS="${AGENTBOX_MOBILE_ABIS:-arm64-v8a,x86_64}"

if [ ! -d "$ANDROID_HOME/licenses" ]; then
  sdkmanager="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"
  [ -x "$sdkmanager" ] || { echo "Android SDK not found at $ANDROID_HOME (set ANDROID_HOME)" >&2; exit 1; }
  yes | "$sdkmanager" --licenses >/dev/null || true
fi

if [ ! -f "$KEYSTORE" ]; then
  mkdir -p "$(dirname "$KEYSTORE")"
  umask 077
  openssl rand -hex 16 > "$PASSFILE"
  keytool -genkeypair -v -keystore "$KEYSTORE" -alias agentbox -keyalg RSA -keysize 2048 \
    -validity 10000 -dname "CN=AgentBox, O=AgentBox" \
    -storepass "$(cat "$PASSFILE")" -keypass "$(cat "$PASSFILE")" >/dev/null
  echo "generated $KEYSTORE (password in $PASSFILE): back both up"
fi

npm ci
# What publishing computes, from a tree nothing was built in yet.
runtime="$(npx expo-updates runtimeversion:resolve --platform android | node -p 'JSON.parse(require("fs").readFileSync(0, "utf8")).runtimeVersion')"
# prebuild rewrites the android/ios scripts in package.json; restore it afterwards.
cp package.json /tmp/agentbox-mobile-package.json.$$
npx expo prebuild --platform android --clean --no-install
cp /tmp/agentbox-mobile-package.json.$$ package.json && rm /tmp/agentbox-mobile-package.json.$$

# Sign the release build with our keystore instead of the debug one prebuild generates.
init="$(mktemp --suffix=.gradle)"
trap 'rm -f "$init"' EXIT
cat > "$init" <<GRADLE
allprojects {
  afterEvaluate { p ->
    if (p.plugins.hasPlugin('com.android.application')) {
      def pass = new File('$PASSFILE').text.trim()
      p.android.signingConfigs {
        release {
          storeFile new File('$KEYSTORE')
          storePassword pass
          keyAlias 'agentbox'
          keyPassword pass
        }
      }
      p.android.buildTypes.release.signingConfig = p.android.signingConfigs.release
    }
  }
}
GRADLE
(cd android && ./gradlew --init-script "$init" assembleRelease "-PreactNativeArchitectures=$ABIS")

apk="$PWD/android/app/build/outputs/apk/release/app-release.apk"
# What makes the APK take updates, read back from the APK itself: an APK without it, or with a
# runtime version that publishing wouldn't compute, could never be updated over the air.
node --disable-warning=MODULE_TYPELESS_PACKAGE_JSON --disable-warning=ExperimentalWarning scripts/check-apk.mjs "$apk" "$runtime"
ls -l "$apk"
echo "$apk"
