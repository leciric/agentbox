# AgentBox Connect

AgentBox Connect lets you reach the computers running AgentBox from your phone and your other
computers, from anywhere. You sign in to one AgentBox account. You don't need a hub of your own or
a QR code, and you don't open anything on your router.

- **Your account**: sign in with GitHub or Google. If both use the same email address, they sign in
  to the same account.
- **Your computers**: each computer you sign in gets its own address, such as
  `https://ab-1a2b3c4d5e.useagentbox.dev`. AgentBox makes it a Cloudflare Tunnel.
- **Your devices**: a phone or another computer signed in to the same account reaches every computer
  on it.

The sign-in service at `connect.useagentbox.dev` only introduces your devices to your computers.
Your chats go straight from the device to the computer, through the computer's own address. The
service never sees them, and it never holds a session that could read them.

## Signing a computer in

**In the app**: open **Settings → Places** and click **Sign in**. A page opens in your browser.
Sign in, check that the page shows the same code as the app, and approve the computer.

**From a terminal**:

```bash
agentbox connect                    # prints a link and a code, and waits for you to approve
agentbox connect status             # signed in or not, the address, and whether it is up
agentbox connect logout             # signs this computer out
```

`agentbox connect` opens your browser if it can. On a machine without one, such as one you reach
over SSH, open the link on any device, or go to `https://connect.useagentbox.dev/link` and type the
code.

Only approve a code that you see on your own computer's screen. Whoever runs a computer you approve
can reach anything a device signed in to your account sends it.

Once you approve it, AgentBox starts the computer's tunnel. The address works while AgentBox runs on
that computer.

## Signing in on your phone

In the AgentBox app on your phone, tap **Sign in with GitHub or Google** above the QR code scanner,
and sign in with the same account. The app lists every computer on the account and connects to each
by itself. Tap a computer to open it, and **Settings → Switch computer** to go back to the list.

- A computer that is off, or isn't running AgentBox, says so. Tap it to try again.
- A computer that requires approval for new devices shows a code next to it. Approve that code on
  the computer (see below), and the phone connects as soon as you do.
- **Settings → Sign out of AgentBox Connect** removes the phone from every computer on the account
  and signs it out.

Your phone gets a session on each computer, like the one pairing with a QR code gives. It is listed
under **Settings → Places → This computer → Paired phones**. A phone that came through Connect has the same
permissions as a paired phone, and you change them there the same way. If you remove it there, it
connects again the next time it lists your computers, unless that computer requires approval for new
devices. To keep a device out, sign it out on your account page (see below).

## Opening your other computers from the app

On a computer signed in to Connect, **Settings → Places → Where agents can run** lists the other
computers on the same account. Open one there, or from the list of places at the foot of the
sidebar, and the window switches to it: its projects, chats and agents, in the same views as this
computer's. **This computer** switches back.

You don't have to switch to see an agent of another computer: one your project's chat started there,
or one of a project synced with it, sits in the project's list here with an **on <computer>** badge,
and opens like any other agent, with its chat, terminal, files, desktop and review. In a synced
project, the other computer's chat sessions are tabs of the project's chat too.

A minute after that computer stops answering, its sessions leave the tabs, and they return when it is
back. Until then they are in the chat's **History**, marked as being on a computer that is off, and
open there as last synced, read-only. One you are reading when it goes off stays on screen until you
leave it. You can also **close** another computer's tab: that hides it on this computer only, leaving
it open on the other one, until you reopen it from **History**.

A minute after that computer stops answering, its agents leave the lists, the counts and what is ready
to review, and they return when it is back. Until then they are in **Work**, under **On computers that
are off**, where an agent of a synced project can be carried on with **Continue here**.

**Remove from this computer**, there or in an agent's right-click menu, takes an agent of another
computer out of this one's lists. Its machine, branch and work on the other computer aren't touched,
and it shows here again if it does something new there. **Drop** in the review also applies only to the
computer you drop it on: the agent is back to review once it finishes new work.

The computer you open from is a device of that computer, as a phone is. It is listed there under
**Settings → Places → This computer → Paired phones**, with its own name, and it asks for approval if that computer
requires it. Signing the computer you open from out of Connect ends its sessions on the others.

## Requiring approval for new devices

By default, any device signed in to your account can connect. If you turn on **Require approval for
new devices** in **Settings → Places**, a new device has to wait. It shows a short code, and it
connects only after you approve that code on the computer:

- in **Settings → Places**, where the waiting device is listed with its code, or
- with `agentbox connect approve <code>`.

Each computer remembers the devices you approved, so a device is asked only once per computer. To
make a device ask again, forget it under **Settings → Places**, or run
`agentbox connect forget <key>` with the key `agentbox connect status` shows. Forgetting a device
also ends its sessions on that computer.

This protects you even if someone takes over the sign-in service. A device you never approved can't
connect, whatever the service says.

## Signing out and revoking

- **Sign a device out**: on your account page at `https://connect.useagentbox.dev`, choose **Sign
  out** next to the device. Every computer on the account ends that device's sessions.
- **Unlink a computer**: choose **Unlink** next to it on your account page, run
  `agentbox connect logout` on it, or click **Sign out** in its **Settings → Places**. Its address
  is removed. The phones and computers that came through Connect lose their sessions there.
- **QR code phones are not affected**: a phone paired with a QR code stays paired when you sign a
  computer out of Connect.

## Deleting your account

Open **https://connect.useagentbox.dev/delete-account**, or start from an app: **Delete account** in the
desktop app's **Settings → Places**, or under your computers in the phone app. You sign in again, to
show it's you, and confirm. It happens at once and can't be undone.

- **What is deleted**: your account and its data on the service, the sign-in of every phone and
  computer on it, each computer's address, and the hubs on the account. Agents running on a hub's pool
  through the account end, and work they hadn't pushed is lost.
- **What stays**: AgentBox on your computers, with its projects, agents, chats and files; phones paired
  with a QR code; the hubs themselves; and your GitHub or Google account.

Each computer signs itself out. One that is off does as soon as AgentBox runs there again. An account on
a team's own hub is the hub's: whoever runs the hub deletes it.

## Without an account

AgentBox Connect is optional, and every other way to reach your computers keeps working without it:

- **On the same network**: pair a phone with a QR code. See [Chatting from your phone](phone.md).
- **Your own tunnel**: give the phone page an address through your own Cloudflare Tunnel, or a quick
  one.
- **A self-hosted hub**: connect your computers to your own hub.

Connect runs alongside all of these. If a computer is signed in to Connect and also uses a phone
tunnel or a hub, each keeps its own address.

## Your team's own hub

A hub (`agentbox-hub`) is an AgentBox Connect service too. Everything on this page works the same
with it; only the address you sign in to changes, and the accounts are the hub's: its users sign in
with Microsoft, GitHub, or a browser approved from a device already signed in.

- **A computer**: in **Settings → Places**, click **Add a hub**, type the hub's address (such as
  `https://hub.example.com`) and sign in. From a terminal:
  `agentbox connect --service https://hub.example.com`. The computer is then reached through the hub,
  at an address under it, instead of a Cloudflare Tunnel of its own.
- **Your phone**: under AgentBox Connect, type the hub's address and sign in. The hubs you signed in
  to before are listed there.

AgentBox's own service stays in the list: you choose which one to sign in to.

Before this, computers and the app signed in to a hub with a pairing code. Those that did keep
working: the app still lists the hubs it signed in to, and a computer connected to a hub as an
environment stays connected. To connect a new one, sign in through Connect as above.
`agentbox remote connect` now only takes an environment's token (`--token`).

This is about signing in *to* a hub. To let the computers on your AgentBox Connect account use a hub's
pools while they stay signed in where they are, put the hub on the account (below).

## A hub on your account

If you run a [hub](hub.md) with a pool, put it on your AgentBox Connect account. Every computer signed
in to the account, now or later, can then place agents on its pools, with no pool token to paste.

**In the app**: **Settings → Places → Hubs on your account**. Type the hub's address and click **Add
the hub**. **From a terminal**, on any computer signed in to the account:

```bash
agentbox connect hub add https://hub.example.com      # prints a page of the hub, and waits for you to allow it
agentbox connect hub list                             # the hubs on the account, and their pools here
agentbox connect hub remove hub.example.com           # takes one off, for every computer
```

A page of the hub opens. Signed in there as the hub's owner (or as any user, on a hub run with
`--everyone-admin`), check that it names your account, and allow it. A minute or two later the hub's
pools are places on every computer on the account, named after the hub (`--name` chooses the name).
The computer you added it from can be switched off.

- **The hub has to be on the internet**, at an `https` address with a name: AgentBox Connect asks it to
  let each computer in. A hub only your network or tailnet reaches can't be on an account; connect its
  pools with a [pool token](hub.md#an-agent-pool-on-kubernetes) instead.
- **Which projects use it**: a profile that allows every computer allows these pools too. New agents
  still go to the profile's default place, until you choose another. See [Where agents run](places.md).
- **Each computer has a pool token of its own**, which the hub gives it directly and lists under the
  computer's name. The token ends, and the agents placed with it, when you unlink the computer, sign it
  out, or take the hub off the account. If the hub is off at that moment, it finds out as it starts,
  before it lets any of the account's computers in.
- **A pool encrypted end to end** comes without its connect key, because the key must not go through the
  service or the hub. The pool says it needs its key: give it on each computer, in **Settings → Places**
  or with `agentbox pool key use <pool> <key file>`.
- **A hub that is off** shows as not answering, and everything else carries on.
- **Pools you connected by hand** keep working, and aren't listed a second time.
- **On a hub's account**: a computer signed in to a hub as its Connect service can't have hubs on that
  account; it takes an account on AgentBox Connect.

Update the hub and AgentBox on your computers first. An older hub is refused with a message saying to
update it; a computer with an older AgentBox doesn't show the account's hubs.

**If someone took over the sign-in service**, they could get themselves a pool token on a hub on your
account: they could run machines on its pools, and end your computers' tokens. They couldn't see your
agents there, their code or their credentials, act as the hub's admin, or read a token you have. They
could also list a hub of their own on your account, whose pools would show up among your places, so
look at a pool's hub before you send agents there. They can't move a hub you have: a computer keeps
using the address it got its token from, and says so when the service names another.

## What it costs and what is kept

Connect is free. An account can link up to 10 computers and 20 hubs. The service keeps:

- your email address and name;
- which GitHub or Google account you signed in with;
- your computers' names and addresses, and when each was last seen;
- the devices you signed in, and when each was last used;
- the name, address and public key of the hubs on your account, and when you added each. It never has a
  pool token.

It doesn't keep your chats, your files or the sessions your devices have on your computers.
