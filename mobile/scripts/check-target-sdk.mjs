// Fails when app.json's Android target SDK is missing or below what Google Play
// requires of new apps and updates (API 35 since 31 Aug 2025; raise MIN when
// Play does). Run by `npm run check:sdk` and before a release (RELEASING.md).
import { readFileSync } from 'node:fs';

const MIN = 35;
const app = JSON.parse(readFileSync(new URL('../app.json', import.meta.url), 'utf8'));
const props = app.expo.plugins.find((p) => Array.isArray(p) && p[0] === 'expo-build-properties')?.[1];
const target = props?.android?.targetSdkVersion;
const compile = props?.android?.compileSdkVersion;
if (!Number.isInteger(target) || target < MIN) {
  console.error(`android.targetSdkVersion is ${target}: Google Play needs at least ${MIN}`);
  process.exit(1);
}
if (!Number.isInteger(compile) || compile < target) {
  console.error(`android.compileSdkVersion (${compile}) must be at least targetSdkVersion (${target})`);
  process.exit(1);
}
console.log(`Android target SDK ${target}, compile SDK ${compile}: ok`);
