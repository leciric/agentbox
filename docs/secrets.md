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
