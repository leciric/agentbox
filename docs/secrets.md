# Secrets

A secret is a name and a value you give a project (every agent of it) or one agent: Settings →
Secrets, or `agentbox secrets set`. AgentBox stores the value encrypted, and nothing reads it back.

## How a secret reaches the agents

Each secret says how it gets to the agents. By default, its value doesn't go into their machines:

- **Added to requests to a host.** For an API key: give the HTTPS host its requests go to and the
  header that carries it (`api.openai.com`, `Authorization`, `Bearer `). AgentBox adds it to the
  agents' requests to that host from outside their machines, so the key never sits in them. In the
  machine, `$NAME` holds the stand-in `agentbox-proxied`, which an SDK sends and AgentBox replaces.
  Known keys (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, `STRIPE_SECRET_KEY` and a
  few others) start mapped to their service.
- **Environment variable.** The value itself is `$NAME` in the agents' shells, where anything they
  run can read it, print it or send it anywhere. Off for every secret until you turn it on for that
  one: for a token a tool reads by itself, like `NPM_TOKEN`.
- **Neither.** The secret is stored and no agent gets it.

```bash
agentbox secrets deliver pawly OPENAI_API_KEY --host api.openai.com --header Authorization --prefix 'Bearer '
agentbox secrets deliver pawly NPM_TOKEN --env
agentbox secrets list pawly          # the DELIVERED column says how each one gets there
```

A secret an agent asked for with `request_credential` goes into the environment, as it asked,
unless AgentBox knows its host.

## Sharing a secret with another project

A project's secret can be shared with other projects: the share button on its row in Settings →
Secrets. It is a link to the secret, not a copy. The other project's agents get it with the same value
and delivery, and every later change reaches them too. They lose it when you stop sharing it, remove
it, or remove either project.

- The project it comes from lists it as "Shared with …". The other one lists it as "from …", read-only.
- An agent gets the narrowest secret of a name: its own, then its project's, then one shared with the
  project, then a global one.
- A project gets one shared secret of each name. Sharing a second one is refused until the first stops.
- An export or a sync of a project leaves out the secrets shared with it.

## What the project's lead can do

The lead sees the names of the project's secrets and how they are delivered, never a value. It can
also ask to:

- share one of the project's secrets with another project;
- get a secret of another project, by name. It isn't told which secrets that project has: only the
  card you answer says whether there is one;
- change where a secret goes: another host or header, the environment, or being managed by the lead.

Each of these waits for you on a card in its chat, whatever its permission mode. The card shows the
secret, the projects, the host and header and, for a change, before and after. Refuse it, and nothing
changes. You can answer it from your phone, but a paired AgentBox can't. Without asking, the lead can
stop a share, and take a host, the environment or its own management away from a secret.

The lead's own shell runs on your machine as you, and the cards don't restrict it. Keep a permission
mode that asks before running commands if you want to see those too.

## What the proxy does, and doesn't

Inside a machine, `/etc/hosts` sends each mapped host to `127.10.0.1:443`, which AgentBox relays
to the daemon on a socket of that agent's own. The daemon ends TLS with a certificate from its own
CA, which only agents' machines trust, sets the header and sends the request on to the real host.
A host no secret is mapped to is never relayed.

- Only HTTPS on port 443, to the host by name. A key sent in a URL (`?key=`), over plain HTTP, or
  to a program with its own DNS resolver isn't added.
- Node, Python's requests, curl, Go and OpenSSL trust the CA (`NODE_EXTRA_CA_CERTS`,
  `REQUESTS_CA_BUNDLE`, `SSL_CERT_FILE` point at it). A client that pins its own certificates
  refuses the proxy.
- The agent can still *use* the key: whatever it sends to that host goes out with it. If the
  service echoes the header back, the agent can read it.
