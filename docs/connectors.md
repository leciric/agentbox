# Connectors: remote MCP servers for agents

[← back to the index](README.md)

A **connector** is a remote MCP server — Notion, Linear, Sentry, anything that speaks MCP's
streamable HTTP transport — that a project's agents, and its chat, get as tools. You sign in once,
in your own browser; AgentBox keeps the sign-in and adds it to every request an agent makes to the
server. **No token is ever written into an agent's machine**, and an agent never sees one.

On Linux and Windows, a connector can also be [a program on your computer](#a-program-on-your-computer), like
Roblox Studio's MCP server.

## Adding one

In the app, open a project's **Settings** tab, then **Connectors**, and pick Notion, Linear, Sentry
or Figma, or give the address of any other server. Connecting opens your browser at the server's sign-in page; once
you approve AgentBox there, the browser comes back to `http://127.0.0.1:7777/connectors/callback`
and the connector shows as connected. That address is on your own machine, and it reaches AgentBox
wherever AgentBox runs, its VM included, the same way agents' previews do.

From the command line:

```bash
agentbox connector add pawly notion --url https://mcp.notion.com/mcp
agentbox connector connect pawly notion          # opens the browser, waits for the sign-in
agentbox connector list pawly
agentbox connector add pawly figma --url https://mcp.figma.com/mcp --secret FIGMA_TOKEN --header X-Figma-Token
agentbox connector disconnect pawly notion       # forgets the sign-in, keeps the connector
agentbox connector remove pawly/agent-01 linear
```

A connector's address must be `https`, on a server elsewhere: AgentBox refuses one on your own
machine, since agents' requests would go there.

## Who gets it

A connector belongs to a project, and every agent of it gets it, or to one agent. An agent's own
connector of the same name replaces its project's for that agent, the way an agent's own secret
does. The project's chat gets the project's connectors too.

When the chat creates an agent it can give it only some of the project's connectors, or none.

## How it signs in

- **Browser sign-in** (OAuth), the default, for servers that let AgentBox register itself with them:
  Notion, Linear and Sentry do. AgentBox renews the sign-in before it runs out; if the server stops
  accepting it, the connector says "needs connecting again".
- **A token you paste**, kept as one of the project's secrets (`agentbox secrets`) and sent in a
  header, for a server that won't let AgentBox register: Figma is one, and takes a personal access
  token in `X-Figma-Token`.
- **Nothing**, for a public server.

## A program on your computer

Some MCP servers are programs that have to run where your other programs do: Roblox Studio's, or
one that drives an app you have open. AgentBox can run such a server (a *stdio* one) on your
computer, outside its VM, and give it to agents as a connector.

**This gives agents control of a program that runs as you**, with your files and your session.
Add only programs you trust, and turn them on only in the projects that need them.

1. In **Settings → Connectors** (AgentBox's, or a project's) pick **Program on your computer**, and
   give its path, its arguments and any environment variables. Values are stored encrypted. Or
   **Import from your AI tools** lists the ones Claude Code, Codex, Cursor and the others have, with
   the exact command each runs.
2. **Approve it on your computer.** AgentBox shows exactly what would run and runs nothing before
   you approve it. After any change to the command, its arguments or its variables, you approve it
   again. A phone or a browser can't approve one: it takes the app, or a terminal, on the computer.
3. **Turn it on in a project**, in the project's Settings → Connectors. It is off everywhere until
   you do, and there is no switch for every project at once.

```bash
agentbox connector add --global roblox --command ~/.local/bin/roblox-studio-mcp
agentbox connector approve roblox          # in a terminal on your computer: shows it, and asks
agentbox connector check roblox            # starts it, and says whether it works
agentbox connector override pawly roblox on
agentbox connector add --global files --command npx --arg -y --arg some-mcp-server --env API_KEY
```

No agent and no project chat has a tool to add, change, approve or turn on one of these.

**When it runs.** It starts when an agent first uses it and stops a few minutes after the last chat
that has it closes, or after half an hour with nothing asked of it. All the agents share one running
copy. Each gets only its own answers, but anything the program itself remembers, such as a
selection made with one of its tools, is shared.

**A first start can be slow**, when it downloads what it runs, as `npx` does. After a minute you, or
the agent, are told it is still starting; it goes on for up to ten minutes, and the next try finds it
up.

**When it doesn't work**, because Roblox Studio is closed, say, the agent is told why, with the last
lines the program printed, and Settings → Connectors shows the same. Fix the cause and the agent's
next call starts it again; its chat doesn't need restarting. **Try it** in Settings starts it at
once. A program that keeps stopping is left alone for up to a minute between attempts.

**On Windows** it can be a Windows program, by its full path, or a program of AgentBox's Linux distro.
Windows programs run in your Windows home folder, and stopping one ends everything it started, but
not a Chrome or a Roblox Studio you opened yourself. In PowerShell:

```powershell
agentbox connector add --global roblox --command C:\Windows\System32\cmd.exe --arg /c --arg 'cd /d %LOCALAPPDATA%\Roblox && .\mcp.bat'
agentbox connector add --global chrome --command 'C:\Program Files\nodejs\npx.cmd' --arg -y --arg chrome-devtools-mcp@latest --arg --autoConnect
```

A `.cmd` or `.bat` can't be given `"` or `%` in an argument: run `cmd.exe` with `/c` and the whole line,
as Roblox's does.

**Where it works.** On a Linux or a Windows computer. A Mac and an AgentBox server refuse to add one, and
agents that run on a pool aren't given it. On Linux, after updating from a version without this, restart the
VM once (`agentbox vm stop`, then `agentbox vm start`).

## When an agent asks for one

An agent that needs a service it has no tools for can ask you for it. The request shows as a card in
the chat and at the top of the project's Settings → Connectors, with the server's address: **check that address**,
since the agent chose it. A preset's name, like Notion, only shows when the address is that
service's own. Adding and signing in from the card gives the agent the connector; you can refuse it
instead.

An AI tool reads its MCP servers when its session starts, so a connector connected while an agent
works reaches its tools with its next session. Until then the agent can use it from its shell
(`agentbox connector tools notion`, `agentbox connector call notion …`).

## What it can't do yet

- A session already running keeps the MCP servers it started with: a connector added, removed or
  turned off reaches an agent's AI tool at its next session (Claude Code's `/mcp` reconnects).
- A server that refuses to let AgentBox register, but would take a client ID registered by hand,
  has no way to be given one.
- Figma's remote server wasn't checked with a real personal access token.
- A program on your computer runs in your home folder, with your session's basic variables and the
  ones you give it: not with everything your shell's profile sets. Give a program that isn't found
  its full path.
- An export, and the sync between your computers, leave these programs out: add and approve them on
  each computer.
- If something else on your machine already listens on port 7777, the browser sign-in can't come
  back to AgentBox: use a token connector, or free the port.
