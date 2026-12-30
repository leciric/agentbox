# AgentBox privacy policy

*[Português (Brasil)](privacy-policy.pt-BR.md)*

> **DRAFT: not in force.** Each **[GAP n]** below is something the publisher still has to answer.
> Don't give this page to a store, or remove this notice, while any is left.

**Effective date:** **[GAP 1: the date this is published]**

This policy covers **AgentBox**: the **AgentBox phone app** (iOS and Android), the desktop app, the
command-line tool and daemon, and the online services behind them: **AgentBox Connect**
(`connect.useagentbox.dev`), the phone app's update server, the list of releases at
`downloads.useagentbox.dev`, and the update, usage and report service at `useagentbox.dev`.
[What AgentBox sends](privacy.md) lists every field the desktop side sends us.

## Who we are

AgentBox is published by **LEANDRO CIRIC DE SOUZA TECNOLOGIA DA INFORMACAO LTDA** (trade name
**Linting**, <https://linting.dev>), a company in Brazil, "we" below. We are the controller of the
personal data this policy says we receive.

- Privacy contact, for any question or request: **leandro@linting.dev**
- **[GAP 2: CNPJ and postal address, and the name of the person in charge of data protection
  (*encarregado*), if one is appointed]**

## In short

- Your projects, code and chats live on your own computers. The phone app talks to those computers.
- We receive data only for: an AgentBox Connect account, if you make one; delivering app updates and
  push notifications; anonymous usage stats; and error and problem reports.
- We have no ads, no advertising identifiers and no tracking across other companies' apps or
  websites, and nothing in the code sells personal data.
- The AI tools you connect get what you and your agents send them, under your own accounts with them.

## The phone app

### What stays between your phone and your computer

Messages, photos, answers and everything else you do in the app go to the AgentBox daemon on the
computer you paired or signed in to, and what you read comes from it. The route is your local
network, your own tunnel or hub, or AgentBox Connect. On a local network the connection may be plain
HTTP, which others on that network could read; the internet addresses AgentBox makes use HTTPS.

On the phone, the app keeps:

- the keys and tokens for your computers and your Connect account, and small preferences, in the
  iOS Keychain or in Android storage encrypted with the Android Keystore;
- a copy of recent chats and lists (up to 40 chats for each computer), messages not sent yet and images already
  seen, in the app's private cache.

Unpairing or signing out removes the tokens, and the app then deletes the chats kept for computers
it no longer knows. Uninstalling removes the app's files; on an iPhone, Keychain entries can outlive
the app, so sign out or unpair first.

### Permissions

| Permission | Used for |
| --- | --- |
| Camera | Scanning the pairing QR code, and taking a photo you send in a chat |
| Photos | Only the pictures you pick to send in a chat |
| Microphone and speech recognition | Dictating a message, only after you tap the microphone |
| Notifications | Telling you when an agent needs you, finishes or fails |
| Local network (iOS) | Reaching your computer |

Each is asked for by the system, and you can refuse it or take it back in the phone's settings.
The app doesn't ask for your location or contacts.

**Dictation** uses the phone's own speech recognition: Apple's on iOS, normally Google's on Android.
The app asks for recognition on the phone where the phone supports it. Where it doesn't, Apple or
Google may receive the audio to transcribe it, under their own policies. We never receive the audio.

### Push notifications

If you allow notifications, the app gives **Expo** (650 Industries, Inc.), the push service we use,
your phone's push token from Apple or Google, a random installation ID and the app's identifier.
Expo returns a token, which the app gives to your computer with your time zone, notification choices
and quiet hours. We don't receive that token.

Your computer sends each notification to Expo, which passes it to **Apple** or **Google** for
delivery. It holds a title and a short text, which can include the names of a project, agent or pull
request, and a line of what an agent said, asked or wants to run. To stop this, turn notifications
off in the phone's settings, or choose which kinds you get under **This phone** in the app.

### App updates

The app asks our server, `mobile-updates.useagentbox.dev`, for updates when it opens and when you
come back to it. The request carries a random ID made for that installation, the platform, the
app's runtime version, channel and current update, and, after a crash, up to 1,024 characters of
the crash's error text. The server's code doesn't store any of it in a database; request logs are
covered under [How long we keep it](#how-long-we-keep-it).

The phone app has no analytics of its own. What you do from it can be counted by your computer's
anonymous usage stats, described below.

## AgentBox Connect

Connect is optional. It lets your devices find your computers. You sign in with **GitHub** or
**Google**, whichever the sign-in page offers, and we receive and keep:

- your email address, name, profile picture address, and your ID and user name at that provider
  (we never see your password);
- for each computer: its name, public key, address, AgentBox version, when it was added and when it
  was last seen;
- for each signed-in device: its name, the fingerprint of its key, and when it was added and last
  used;
- for each hub you add: its name, address and public key.

Session and device tokens are stored only as hashes. The website part uses two cookies, both
needed to sign you in: one lasts 30 days, the other 10 minutes.

The service introduces your devices to your computers and never receives your chats. The traffic
between them does pass through a **Cloudflare** Tunnel that we create for each computer. Cloudflare
carries it for us, and ends and restarts its encryption on the way.

**Hubs.** A hub is a server that you or your organization runs. Whoever runs it is responsible for
the data on it: accounts, computers, devices and, for agents placed on it, their work. Ask them about it.

## The desktop app, the command-line tool and the daemon

These run on your computer and keep your projects, chats, settings and credentials there. They send us:

- **Update check**, on by default: a random installation ID, the AgentBox version, the operating
  system and the processor type. While it is on, AgentBox also reads our public list of releases at
  `downloads.useagentbox.dev` every hour, adding nothing about you to the request.
- **Anonymous usage stats**, on by default: that same ID and those fields, with counts of the
  features used and technical events, such as how long a turn took, how many tokens it used, how
  many projects and agents there are, the state of AgentBox's virtual machine, and errors with names,
  paths and addresses taken out. Each event also carries your computer's time zone, as whole hours
  from UTC, and our server records the country and the state or region it came from, worked out from
  the connection. They never hold your prompts, code or project names.
- **Error reports**, on by default: when AgentBox crashes or hits an unexpected error, the error,
  where it happened and technical details, with the same ID and fields. If the daemon stopped
  without explanation, that includes the end of its log and the system's out-of-memory messages.
  Tokens, email addresses and home folders are taken out first,
  automatically; other text in an error or a log line could still remain.
- **Problem reports**, only when you send one: your message and the logs you choose to include,
  which you see in full first.

Turn each of the first three off under **Settings → General** on your computer. `DO_NOT_TRACK=1`
turns off all three.

The random ID isn't your name or email, and we don't link it to a Connect account. Where the law
treats it as personal data, so do we.

## Why we use it, and on what legal basis

The bases are those of Brazil's LGPD (Law 13.709/2018, art. 7) and of the GDPR (art. 6).

| Purpose | Data | Legal basis |
| --- | --- | --- |
| Running your Connect account and reaching your computers | Connect data | Performing our contract with you |
| Delivering notifications you allowed | Push token, installation ID, notification text | Performing our contract with you; the permission is yours to withdraw |
| Delivering app updates and knowing one crashed | Update request data | Legitimate interest in a secure, working app |
| Update check, usage stats and error reports | As listed above | Legitimate interest in counting installations and in fixing and improving AgentBox; you can object by turning them off |
| Answering a problem report or a request | What you send us | Your consent, given by sending it; legal obligation for privacy requests |

We don't make automated decisions about you with this data.

## Who receives it

- **Cloudflare**: runs Connect, its database and tunnels, the phone app's update server, and
  `downloads.useagentbox.dev`, which AgentBox and its install scripts ask for the list of releases.
  **[GAP 3: confirm who hosts the update, usage and report service at `useagentbox.dev`, and any
  other provider that can see this data]**
- **Expo, Apple and Google**: push notifications, and Apple or Google for dictation, as above.
- **GitHub or Google**: signing in to Connect.
- **The AI providers you connect**: AgentBox runs Claude Code, Codex, OpenCode, Cursor, Gemini CLI
  and GitHub Copilot CLI on your behalf. Prompts, code, files and images you or your agents use go
  from your computer or its agents to the providers behind the tools you chose, under your account
  and their terms. If you add an OpenAI or ElevenLabs key for desktop dictation, your recording goes
  to that company. None of this comes to us.
- **Other services you connect**, such as GitHub or a connector, likewise.
- **Download servers**, such as GitHub's, see your IP address when AgentBox downloads something.
- **Authorities**, when the law requires it.

Like any online service, those that receive a request see the IP address it came from.

## How long we keep it

| Data | Kept |
| --- | --- |
| Connect: computers, devices and hubs | Until you unlink, sign out or remove them |
| Connect: account and sign-in identities | Until the account is deleted (see below) |
| Connect: website sessions | 30 days |
| Connect: sign-in codes and linking requests | Minutes; cleared within about two hours of expiring |
| Usage stats waiting on your computer | Until sent, at most 31 days |
| Problem and error reports we received | **[GAP 4: confirm 90 days]** |
| Usage stats, events and installation IDs we received | **[GAP 5: how long, and whether the IP address is stored]** |
| Request logs of our Cloudflare services | **[GAP 6: how long Cloudflare keeps them, and what they hold]** |
| Backups of any of these | **[GAP 7: whether there are any, and for how long]** |

Data on your own computers and phone stays until you delete it.

## Security

Our online services use HTTPS. Connect stores tokens as hashes and ties each to a key on your
device; a computer can require you to approve every new device. App updates are signed, and the app
refuses any that aren't. The phone keeps its tokens in the system's secure storage. No system is perfectly secure:
report a vulnerability as the [security policy](../SECURITY.md) says.

## Your rights

Under the LGPD (art. 18) you can ask us to confirm that we process your data; to give you access to
it, correct it, or move it to another provider; to anonymize, block or delete what is unnecessary or
processed unlawfully; to delete what you consented to; and to tell you whom we shared it with. You
can withdraw consent and object to processing. The GDPR gives people in the European Economic Area
and the United Kingdom similar rights, including restriction.

**To use them**, write to **leandro@linting.dev** from the email address of your Connect account. It's free. For usage stats
or reports, include your installation ID, since we have no other way to find them. We may ask for
what we need to confirm it's you. **[GAP 8: the time in which requests are answered]**

You can also complain to Brazil's data protection authority (ANPD, <https://www.gov.br/anpd>) or, in
Europe, to your local authority.

### Deleting your account and its data

- **Yourself, at any time**, at <https://connect.useagentbox.dev>: unlink computers, sign devices
  out and remove hubs. This deletes their records.
- **The account itself**: at <https://connect.useagentbox.dev/delete-account>, or with **Delete
  account** in the phone app or in the desktop app's Settings → Places. You sign in again and
  confirm, and it's deleted at once: your name, email address and picture, your GitHub or Google
  sign-in, the devices and computers signed in to it, their addresses, and the hubs on it. We keep
  no copy on purpose. What remains in our provider's database backups and request logs expires by
  itself, in the times given above. If you can't sign in any more, write to **leandro@linting.dev**
  from the account's email address.
- **On your phone**: sign out or unpair, then uninstall the app.
- **On your computer**: uninstalling AgentBox and deleting its data removes what it kept there.

## Children

AgentBox is a tool for software developers. It isn't directed to children, and we don't knowingly
collect their data. If you believe a child gave us data, write to us and we'll delete it.
**[GAP 10: confirm the minimum age, matching the age rating given to the stores]**

## International transfers

We are in Brazil, and the companies named above process data in the United States and other
countries, so your data may leave your own. **[GAP 11: the region of our databases, and the
safeguard relied on for transfers under LGPD art. 33 and GDPR chapter V, such as standard
contractual clauses]**

## Changes to this policy

When this policy changes, we update this page and its effective date; earlier versions stay in the
[page's history](https://github.com/leciric/agentbox/commits/main/docs/privacy-policy.md).
**[GAP 12: how people are told of an important change]**
