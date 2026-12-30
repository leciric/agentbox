// What a store build can't go without, asked by app.config.js, which stops
// the build, and by `npm run check:store`, which lists it all beforehand.
// CommonJS, as app.config.js is.
const { existsSync, readFileSync } = require('node:fs');
const path = require('node:path');

const read = (file) => JSON.parse(readFileSync(path.join(__dirname, file), 'utf8'));

// projectIdProblem is why the EAS project can't be told, or undefined.
const projectIdProblem = (id) =>
  typeof id === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id)
    ? undefined
    : `extra.eas.projectId in app.json is ${JSON.stringify(id ?? null)}, not a project ID: run \`eas init\`, which writes it.`;

const ascAppIdProblem = (eas = read('eas.json')) => {
  const id = eas.submit?.production?.ios?.ascAppId;
  return typeof id === 'string' && /^\d+$/.test(id)
    ? undefined
    : `submit.production.ios.ascAppId in eas.json is ${JSON.stringify(id ?? null)}, not an app's number: copy it from App Store Connect → the app → App Information → Apple ID.`;
};

// firebaseProblem is why file isn't the Firebase configuration of this app.
function firebaseProblem(file, packageName) {
  if (!file) return 'GOOGLE_SERVICES_JSON is not set: it is the path of google-services.json, from the Firebase console, and without it an Android phone gets no push.';
  if (!existsSync(file)) return `GOOGLE_SERVICES_JSON is ${file}, which doesn't exist.`;
  let packages;
  try {
    packages = JSON.parse(readFileSync(file, 'utf8')).client.map((c) => c.client_info.android_client_info.package_name);
  } catch {
    return `${file} is not a google-services.json.`;
  }
  return packages.includes(packageName) ? undefined : `${file} is for ${packages.join(', ') || 'no app'}, not ${packageName}: add an Android app with that package name to the Firebase project, and download the file again.`;
}

// buildProblems is what stops the store build being configured now. EAS
// evaluates the app's config twice: on the publisher's computer, which can't
// see a secret file kept at EAS nor which platform it is for, and on the
// builder (EAS_BUILD), which knows both. iOS alone needs ascAppId, and
// Android alone the Firebase file, so one store can go before the other.
function buildProblems(config, env, eas) {
  const problems = [projectIdProblem(config.extra?.eas?.projectId)];
  if (env.EAS_BUILD === 'true') {
    if (env.EAS_BUILD_PLATFORM !== 'android') problems.push(ascAppIdProblem(eas));
    if (env.EAS_BUILD_PLATFORM !== 'ios') problems.push(firebaseProblem(env.GOOGLE_SERVICES_JSON, config.android.package));
  }
  return problems.filter(Boolean);
}

module.exports = { ascAppIdProblem, buildProblems, firebaseProblem, projectIdProblem, read };
