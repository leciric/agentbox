export interface Env {
  DB: D1Database;
  PUBLIC_URL: string;
  MACHINE_DOMAIN: string;
  CF_ACCOUNT_ID: string;
  CF_ZONE_ID: string;
  ORIGIN_PORT: string;
  MAX_MACHINES: string;
  ALLOWED_EMAILS: string;
  // For local development only: another Cloudflare API, such as a fake one
  // (README, "Running it locally"). Unset is the real one.
  CF_API_URL?: string;
  GITHUB_CLIENT_ID: string;
  GOOGLE_CLIENT_ID: string;
  // Secrets.
  GITHUB_CLIENT_SECRET: string;
  GOOGLE_CLIENT_SECRET: string;
  CF_API_TOKEN: string;
  SIGNING_KEY: string;
}
