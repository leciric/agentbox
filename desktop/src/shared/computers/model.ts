// A saved computer: an AgentBox a client (the desktop app, the phone app)
// reaches on its own, modelled on T3 Code's environments
// (docs/internals/05_remote.md there): a stable identity, the computer's ID
// (api.LANComputer.id), and an ordered list of routes to it. The client
// connects over the first route that works and moves up to a better one when
// it comes back (supervisor.ts). Routes are hints, never trusted: a route
// gets a credential only once it has answered as this computer and proved it
// paired this client (hello.ts).
//
// Plain TypeScript with no imports beyond the API's types, so the phone app
// imports it as it does shared/api.ts.

// RouteKind is how a route reaches the computer, in the order they are tried:
// the local network (a tailnet address counts), a tunnel (quick, named, or the
// tailnet a hub gives), AgentBox Connect's relay, a hub.
export type RouteKind = 'lan' | 'tunnel' | 'connect' | 'hub';

export const routeKinds: readonly RouteKind[] = ['lan', 'tunnel', 'connect', 'hub'];

export interface Route {
  // url is the route's origin (scheme, host, port), and its key: a computer
  // has at most one route per origin.
  url: string;
  kind: RouteKind;
  // learned is a route the computer reported itself (api.LANComputer.routes):
  // saved with the credential it was reported over, and dropped when the
  // computer no longer reports it. A route the user saved (paired over, or
  // added) is never learned, and nothing but the user removes it.
  learned: boolean;
  // credential is the key of the computer's credential this route sends.
  credential: string;
}

// Credential is what a client proves itself with to a computer: a phone's
// token (api.LANSession.token), the same on every route of that computer.
export interface Credential {
  token: string;
  // phone is the ID the computer knows the token by (api.LANPhone.id), which
  // GET /lan/hello takes to prove it holds the token.
  phone: string;
}

export interface SavedComputer {
  // key is how this client knows the computer: made when it was saved, and
  // never changed. Two saved computers found to be one keep the older's.
  key: string;
  // id is the computer's own ID. "" for a pairing saved before computers had
  // one: the first route that proves itself (hello.ts) fills it in.
  id: string;
  name: string;
  routes: Route[];
  credentials: Record<string, Credential>;
  // connect is set for a computer saved from an AgentBox Connect account:
  // signing out of the account removes it.
  connect?: { machine: string };
  // Whatever else a client keeps with the computer, such as the phone app's
  // api.LANPhone: the store saves it as it is.
  extra?: Record<string, unknown>;
  // When it was saved, ms since the epoch: the oldest is listed first.
  added: number;
}

// newKey makes a computer's key: letters and digits only, as the phone's
// secure storage asks of the keys it is kept under.
export const newKey = () => `c${Date.now().toString(36)}${Math.random().toString(36).slice(2, 10)}`;
