# Chatting from your phone

You can read your chats and answer them from a phone's browser, on the same network as the computer
AgentBox runs on, or from anywhere through a Cloudflare Tunnel: the project's chat and each agent's, live, with the messages you send, the
permission requests an agent makes, and a stopped agent started again to chat with. Nothing else of
AgentBox is reachable from the phone. No hub is involved: the phone talks to your own daemon.

It's off until you turn it on.

## Turning it on and pairing a phone

In the app: **Settings → Computers**, turn on **Chat from your phone**. A QR code appears; scan it with
the phone's camera and open the link. The phone is paired, and shows your chats.

From the command line:

```bash
agentbox phone on        # turn it on, and print a QR code to scan
agentbox phone pair      # a new QR code, for another phone
agentbox phone           # whether it's on, where, and which phones are paired
agentbox phone list
agentbox phone revoke "Pixel 8"   # by name or by id
agentbox phone off       # close the port; paired phones stay paired
```

A QR code pairs one phone, within ten minutes. A phone that isn't paired sees only how to pair
itself. Unpairing a phone, from Settings, `agentbox phone revoke` or the phone itself, cuts it off at
once, open chat included.

### What a paired phone may do

Each paired phone has its own switches in **Settings → Computers**, under its name:

- **Read**: projects, chats, the review, pull requests with their checks and labels, and each
  project's todo list.
- **Chat**: send messages, start, pause and stop an agent, and manage a chat's sessions: rename, pin,
  move, group, snooze, close and reopen them. Deleting one stays on the computer.
- **Answer questions**: agents' questions and permission requests; mark work reviewed or ask for
  changes.
- **Keep todos**: add, check off, reorder and delete a project's todos. Starting one, which
  creates an agent, takes the last switch below. So does changing the text of, or reopening, a todo
  marked to [run when there's quota to spare](tokens.md), since that decides what its agent does. A
  phone never marks one or changes that plan.
- **Merge and label pull requests**: off until you turn it on. Merge a pull request, at once or when
  its checks pass, each merge confirmed on the phone too; and put labels on it or take them off.
- **Create agents and change schedules**: off until you turn it on. Create an agent from a task or a
  todo, choosing its model and nothing else about it; and add, edit, run, pause and delete a
  project's schedules, except for a schedule's precheck command, which only the computer sets.

A new phone gets everything but merging and creating agents. A phone paired before **Keep todos** existed doesn't have
it until you turn it on.

The phone connects to port 7780 (`agentbox phone on --port <port>` moves it). If a firewall runs on
the computer, it has to let that port in from the local network.

AgentBox runs in a VM, whose network a phone can't reach: AgentBox opens the port on the computer
itself, on Linux, on a Mac and on Windows alike, and passes what the phone sends on to the VM.

- **On Windows**, the app opens it, so a phone reaches AgentBox while the app is open. The first time,
  Windows Firewall asks whether to allow `agentbox.exe`: allow it on private networks. If it was
  turned down, or the computer is on a network Windows calls public, **Settings → Computers** says so and
  what to allow (Windows Security → Firewall & network protection → Allow an app through firewall).
- **On a Mac**, if the firewall is on (System Settings → Network → Firewall), macOS may ask whether
  `agentbox` may accept incoming network connections: allow it. **Settings → Computers** says when the
  firewall blocks it.

## From anywhere

The simplest way is [AgentBox Connect](connect.md): sign the computer in under **Settings →
Connect**, then sign in to the same account in the AgentBox app on your phone, with nothing to pair.
The rest of this section is for doing it without an account.

On the local network only, the phone stops working once you leave the house. **Reach from anywhere**
puts the same page on an https address on the internet, through a
[Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/)
that AgentBox runs itself. No port is opened on your computer or your router: AgentBox connects out
to Cloudflare, and Cloudflare brings the phone's requests back through that connection.

In the app: **Settings → Computers**, turn on **Reach from anywhere**. The first time, AgentBox downloads
Cloudflare's `cloudflared` (about 40 MiB, checked against the release's published checksum). Once
the tunnel is up, the QR code carries its https address; pair the phone with it as usual.

### Which way the app goes

You never pick a route. A paired computer tells the AgentBox app every address it is reached at: its
local network (and tailnet) addresses, its tunnel, AgentBox Connect, a hub. The app keeps them and
uses the first that works, in that order. At home it switches to the local network by itself; out
of the house it falls back to the tunnel or Connect, and moves back up when the faster way answers
again. **Settings** in the app shows which one it is using.

Before the app sends its token to an address, the computer there has to prove that it is the one
the phone paired with. An address that now belongs to some other machine gets nothing.

```bash
agentbox phone tunnel on       # turn it on (and chatting from a phone), and print a QR code
agentbox phone tunnel          # whether it's on, and its address
agentbox phone tunnel off      # take the page off the internet; the local network still works
```

When this computer is connected to a hub (`agentbox remote connect`), it's the **hub's address** by
default: the hub gives this computer an address of its own on the hub's domain, which
stays the same across restarts, so a paired phone keeps working. The hub only hands out the address
and the tunnel's token: the phone's traffic goes through Cloudflare straight to this computer, never
through the hub, and phones still pair with a QR code from this computer, which the hub can't make.
Choose it in **Settings → Computers → This computer → Reach from anywhere → Stable address (via hub)**, or `agentbox phone tunnel on --hub`.
A hub gives out addresses only once whoever runs it gives it a Cloudflare zone (see the hub's
README); one that doesn't leaves you on a quick tunnel. A hub on Tailscale gives an address in
your tailnet instead, which only your devices reach, with Tailscale on: see
[Tailscale instead of Cloudflare](hub.md#tailscale-instead-of-cloudflare).

Otherwise it's a **quick tunnel**: no Cloudflare account, on a random `trycloudflare.com` address
that changes every time AgentBox starts. A phone's pairing belongs to the address it paired on, so
after a restart, pair the phone again with a new QR code.

For an address that stays, use a **named tunnel** of your own, on a domain you have in Cloudflare:

1. In Cloudflare's dashboard, under Networks → Tunnels, create a tunnel (cloudflared type).
2. Give it a public hostname, like `chat.example.com`, whose service is `http://localhost:7781`.
3. Copy its token: the long string after `cloudflared service install`.
4. In **Settings → Computers → This computer → Reach from anywhere → Use your own Cloudflare tunnel**, enter the hostname and paste the
   token; or run `agentbox phone tunnel on --hostname chat.example.com` and paste it when asked.

The token is stored encrypted, like your secrets, and never shown again. **Quick tunnel** switches
to a quick one and keeps it; `agentbox phone tunnel on --quick` switches and forgets it.

### What it exposes

Anyone who has the address can open the pairing page, so this is off until you turn it on, and
worth turning off when you don't need it. What protects the chats is the pairing: nothing works
without a QR code you made in the last ten minutes, and each code pairs one phone. Wrong codes and
unknown phones are counted by address, and an address that keeps getting them wrong is turned away
for a few minutes. Over the tunnel the connection is https all the way to the phone, and the phone's
pairing cookie is only ever sent over https. A paired phone still reaches only the chats.

## Keeping it on the home screen

Over the https address of **Reach from anywhere**, the phone page installs as an app of its own, with
AgentBox's icon, opening full screen without the browser's bars:

- **Android** (Chrome): the page offers **Install AgentBox**, at the bottom of the pairing page and of
  the chat list; or use Chrome's menu → **Add to Home screen**.
- **iPhone and iPad** (Safari): **Share → Add to Home Screen**.

An app installed on an iPhone doesn't share Safari's cookies, so it isn't paired even when Safari
was: open it, make a new QR code on the computer (**Pair a phone** in Settings → Computers, or
`agentbox phone pair`), and either tap **Scan the QR code**, which uses the phone's camera from inside
the app, or paste the pairing link (the computer shows it under the QR code, with a button that copies
it) into **Or paste the pairing link**. Android's installed app shares Chrome's pairing.

The app keeps its own copy of the page, its scripts, styles, fonts and icons (a service worker), so
it opens without a network and says when it can't reach AgentBox. Chats, pairing and everything else
the daemon answers always come from the daemon, never from that copy. When the app on the computer
updates, the daemon's page changes version and phones drop the old copy the next time they open it.

On the local network's plain HTTP, browsers don't install pages as apps (a service worker needs
https), and the phone's camera can't be used from the page either: the page says so, and pairing
works as before, by opening the QR code's link with the phone's own camera app.

## Plain HTTP

On the local network, the connection is plain HTTP, not encrypted: someone else on the same network could read the chats
as they pass. Use it on a network you trust, such as your home's. The phone's pairing is a cookie
the page can't read, sent only with AgentBox's own requests, and a paired phone can reach the chats
and nothing else — no terminals, secrets, settings or agents' machines.

## Where it works

- **Linux, AgentBox in its VM** (the default): the VM's supervisor, on your computer, opens the port
  on your network and passes each request to the daemon in the VM. The tunnel runs in the VM.
- **Linux, AgentBox on the machine itself**: the daemon opens the port.
- **Mac and Windows**: not on the local network yet; Settings says so when you turn it on. Reach
  from anywhere doesn't depend on it: the tunnel runs next to the daemon, in AgentBox's VM.

The page the phone is shown is the app's web version, which the desktop app puts in the daemon when
it connects: open the app once after installing or updating AgentBox.
