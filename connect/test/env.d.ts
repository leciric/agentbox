import type { D1Migration } from 'cloudflare:test';
import type { Env as ConnectEnv } from '../src/env';

declare global {
  namespace Cloudflare {
    interface Env extends ConnectEnv {
      TEST_MIGRATIONS: D1Migration[];
    }
  }
}
