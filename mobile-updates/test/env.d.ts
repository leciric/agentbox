import type { Env as UpdatesEnv } from '../src/index';

declare global {
  namespace Cloudflare {
    interface Env extends UpdatesEnv {}
  }
}
