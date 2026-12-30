// A standing preview of the app's narrow fixed-width columns — the sidebar,
// the right-hand panel — under the content that breaks them: long paths, URLs,
// branch names, stack traces, code blocks, unbroken error strings, compressed
// JSON. Not part of the app; nothing here ships (vite.config.mts's build
// only bundles index.html and web.html, so `npm run build` never touches
// this file). Run it with `npm run preview` from desktop/, or drive it
// headlessly with scripts/preview.mjs.
//
// State comes from the URL, not clicks, so a scenario is a link both a
// person and scripts/preview.mjs can go straight to:
//   ?theme=light            the light appearance (default: dark); dracula, Dracula;
//                           deep-ocean, Material Theme's Deep Ocean
//   ?palette=tokyo          a Tokyo Night host theme followed (default: AgentBox's own)
//   ?concept=timeline       a mock idea, on its own (dev/concepts): timeline is
//                           agents' work as a timeline over their recording
//   ?app=recap              Your week with AgentBox (components/RecapView), from
//                           dev/recap.ts; &recap=empty a week with nothing,
//                           &recap=estimated one whose cost is estimated
//   ?app=work               the Work page (components/WorkView), of every
//                           project, from dev/pastAgents.ts; any ?app= has the
//                           fixture timelines
//   ?dots=0.13.0            feature dots (lib/featureDots.ts) for someone who
//                           updated from 0.13.0 (default: none, a first run)
//   ?badge=offer            the one-time offer of "Built with AgentBox" on pull
//                           requests, shown over the page (dismissed it stays off)
//   ?lang=pt-BR             the app in another language (default: en-US), for
//                           strings longer than English's
//   ?chat=agent-12          agent-12's conversation in the middle, blocked on a
//                           credential request
//   ?pages=lead             the project's chat with Hatch connected: the stack
//                           of new pages at the composer's corner, the Pages
//                           tab and the agents' page icons (dev/pages.ts), and
//                           a "Publish a page" button to watch one arrive;
//                           ?pages=agent-12 that agent's chat, its own; with
//                           ?media=project|all|agent, that Media view's Pages tab
//   ?side=after             agent-99 mid-turn, asked "did the tests pass?" and
//                           answered by the side responder; =before the same
//                           question steered into the turn as an aside. Ask
//                           in its composer answers on the side after a moment
//   ?sessionStatus=live     the chat's sessions start quiet, then move through
//                           needing you, working, finishing and failing every
//                           few seconds, as the daemon's status events say
//                           (dev/fixtures.ts' liveSessionSteps); use ?app=project
//   ?busy=daemon            the top bar's busy mark: the daemon not answering
//   ?hold=host              an agent On hold while this computer is below its
//                           hard floor
//   ?homeAsk=1              the Home chat asked the project's lead something
//                           and got its answer: cards in both chats (with
//                           &home=1 for the Home chat's side)
//   ?pairedLeads=1          the project's lead and a lead on a paired AgentBox
//                           (Ana's web) talking; with &settings=share, Settings
//                           → Share with Alice's AgentBox, whose leads may
//                           message this project's
//   ?homeAsk=lead           the other way round: the lead asked the Home chat
//                           to run something on the user's computer
//   ?chat=lead              the project's chat, with the credential requests
//                           its agents are waiting on at its end
//   ?orgskills=1            Settings → Skills with the Claude organization's
//                           skills of the "work" account (orgSkillsFixture)
//   ?server=team            the app on an AgentBox server whose agents run on
//                           the pool "team" (dev/server.ts): Incus's features
//                           hidden, its refusals answered 501; &env=local starts
//                           on this machine instead, and Settings → General →
//                           Environment switches between the two
//   ?vm=create|lima|vz      a Mac's first screen in the middle: the VM to set up,
//                           or Lima to install first, or the experimental vz
//                           driver's VM, made and not finished (no Lima needed)
//   ?vm=krunkit|nokrunkit   the VM to set up on Apple Silicon, with krunkit
//                           installed (it gives memory back), or without it
//   ?vm=brew|brewdriver|nodriver
//                           without krunkit, which Homebrew installs, or without
//                           Lima's krunkit driver, which a newer Homebrew Lima
//                           has, or a Lima Homebrew can't upgrade
//   ?gpu=vz&mac=brew|driver|manual|nodriver|ready
//                           Settings' GPU for agents on a Mac whose VM was made
//                           with vz: remake it with krunkit, which Homebrew
//                           installs first (or a Lima with its driver), or by
//                           hand without Homebrew, or krunkit installed already
//   ?gpu=none               Settings' GPU for agents with no GPU in the VM; =host
//                           a Linux host's the VM gets at its next start,
//                           =hostrestart turned on and waiting, =nvidia one it
//                           can't have, =vm the no-GPU VM of before, =vz a
//                           Mac's VM made without krunkit
//   ?gpu=krunkit|running|restart|failed|updating|updatefailed
//                           a Mac's krunkit VM whose GPU turning it on readies,
//                           being readied, waiting for a restart, failed, or
//                           whose driver is updating or failed to update
//   ?vm=resize              Settings' panel for the VM's CPUs and memory, whose
//                           resize streams made-up output
//   ?composer=idle          the project's chat, agent-99's and the phone's with
//                           every setting on their composer and a microphone; or
//                           busy, plan and ask (the mode that asks, in place of the
//                           fixture's Bypass Permissions), as busy,plan; told, a
//                           message to an agent
//   ?chat=awaiting          agent-41's chat: its turn ended on a CI watch still
//                           running, so its header and its rail row say Awaiting
//                           (&tasks=many: fifteen of them, a row too long for a line;
//                           &tasks=one: a single short one)
//   ?chat=untracked         agent-97's (OpenCode) chat, whose header warns that
//                           background work isn't tracked there
//   ?chat=imagewait         agent-100 asked for while the first base image
//                           downloads: its rail row and its chat say it waits
//                           for the image, with the download's progress
//   ?chat=stopped|paused    a stopped (or paused) agent's stored conversation,
//                           readable, with Start (Resume) on the composer.
//                           Start, or sending a message, wakes it after 1.5s
//   ?chat=waits             an agent's chat whose last turn says what it waited
//                           for, and whose running one the model leaves without
//                           an answer
//   ?chat=limited           a running agent's chat stopped on its Claude Code
//                           account's usage limit, with another account that
//                           has room; "Continue on work" moves it there
//   ?app=agent-15&review=1&sleep=stopped  a finished agent awaiting review whose machine sleeps: one bar
//   ?chat=thinking          a Claude Code turn thinking: &phase=live the thought
//                           still arriving, =answer the reply after it, =done
//                           the turn settled
//   ?chat=richstream        a rich block still arriving (a card); &done=1 the stream ended
//                           unclosed (its code); &tall=1 a closed page taller than the frame
//   ?chat=rich              a project chat's answer with each kind of rich block
//                           (lib/rich.ts); &narrow=1 in a 340px column; &wide=1 in the
//                           chat's scroller (&files=1 beside a 340px panel)
//   ?chat=stream            a long reply streamed into a chat in the daemon's
//                           50ms batches (dev/stream.tsx), on "Stream a reply"
//   ?chat=audio             a message sent with audio files, played in place by a
//                           card (&wide=1 at 720px instead of a 340px panel)
//   ?app=project&replay=1   an agent's run played back over it (dev/replay.ts);
//                           &long=1 for one of 7,000 moments
//   ?chat=compaction        a project chat's timeline with compaction cards,
//                           done, failed and running with a held message
//   ?chat=continued         an agent's chat that sat idle past its prompt cache
//                           and was carried on from a summary: the marker
//                           between its turns, which opens on the transfer
//   ?wsl=create|unfinished|removed|manual|stuck|nowsl|features|restart|
//        firmware|nested|resume
//                           Windows' first screen before setup, stopped at
//                           each step: the distro to make, or half made, whose
//                           setup starts by itself (&machine=failed fails it,
//                           &reloaded=1 with the window reloaded since),
//                           removed while the app was open, put off
//                           (install.ps1 -NoSetup), or unknown, which don't
//                           start; WSL to install
//                           (Set up WSL fixes it; &restart=1: Windows has to
//                           restart to finish), the Virtual Machine Platform
//                           off, a restart pending, virtualization off in the
//                           BIOS/UEFI, a Hyper-V guest with no nested
//                           virtualization, and after the restart, carrying
//                           on by itself. The whole App, with no daemon to
//                           reach, as a first launch shows it
//   ?wsl=starting           Windows' first start after an update: the distro
//                           set up, its daemon being started, 1:35 in, its
//                           steps going by every few seconds (#433)
//   ?accounts=1             Settings' Claude Code accounts, with a rename the
//                           dev bridge answers (fixtures.ts)
//   ?avatars=working        every AI tool's avatar in one mood (working, asking,
//                           idle, sleeping, error), at the rail's 40px and
//                           blown up; ?avatars=all for every mood at once. The
//                           rail beside it has an agent in each mood too.
//   ?avatars=transition     the avatars walking working → asking → idle →
//                           sleeping → error, easing from one pose to the next;
//                           window.avatarMood('idle') stops the walk and sets one
//   ?defaults=1             Settings' Lead and Agents defaults, the model and
//                           the context window of each, which the dev bridge
//                           saves (fixtures.ts)
//   ?github=1               a project's GitHub account picker, on a project
//                           that limits its Claude Code accounts, beside
//                           Settings' GitHub accounts with a rename the dev
//                           bridge answers
//   ?repos=signed-out|expired|limited|reading|sso with ?addproject=clone or
//                           ?firstrun=project: no GitHub account to find a
//                           repository in, or what is wrong with the one there
//   ?firstrun=tool|image|login|github|project|check
//                           with ?app=home, a new installation's first run at
//                           that step, its daemon up (fixtures.ts seedFirstRun);
//                           =machine with ?linux=setup (or ?vm=create,
//                           ?wsl=create) the VM to make, before there is one
//   ?machine=running|failed with ?linux=setup or ?wsl=create: the machine
//                           being made in the background (lib/machineRun),
//                           started as the page loads, and printing as `vm
//                           init` does, or failing after it; with
//                           ?firstrun=login the first run waits for it, with
//                           ?firstrun=done the first run is over and the top
//                           bar's chip shows it
//   ?image=downloading|failed with ?app=home&firstrun=…: the first base image
//                           downloading, or its download failed, in the first
//                           run's rail
//   ?setup=updating         Settings while the daemon updates the base image's
//                           agent tools in place: the image check updating,
//                           with its job's log (fixtures.ts)
//   ?settings=models        the whole Settings page on a set-up machine, open
//                           at a section (general, models, agents, resources,
//                           accounts, machine) or at a project's settings
//                           (project:<name>), against fixtures the dev bridge
//                           saves (fixtures.ts)
//   ?enforce=1              with ?settings=project:<name>: "Enforce this model" on, so the
//                           project's model picker warns that Settings' model wins
//   ?hooks=editor           with ?settings=project:<name>: the hook editor's
//                           connectors (Linear, Slack, a signed-out GitHub) and
//                           tools; =empty with no hooks yet; &hookError=1
//                           refuses every save as the daemon would a bad
//                           placeholder (fixtures.ts's hooksRequest)
//   ?phones=long            with ?settings=computers: a paired phone last seen from a long IPv6 address
//   ?share=many             with ?settings=agentboxes: Other AgentBoxes with several paired
//                           AgentBoxes, thirty-odd projects and two sharing
//                           theirs (dev/share.ts); a pairing link is taken
//                           eight seconds after it is made; =none with nothing paired
//   ?tunnel=hub             with ?settings=computers: chatting from a phone on, reached
//                           from anywhere at the hub's stable address; the address
//                           choice switches, as the daemon would (?tunnel=nohub: no hub;
//                           ?tunnel=tailscale: a hub on Tailscale, the address in its tailnet)
//   ?lan=windows            with ?settings=computers: chatting from a phone on, on
//                           Windows, its port open with Windows Firewall's
//                           warning; =unreached as it was before the relay
//                           opened it (the daemon's error)
//   ?computers=long         like many, plus computers with a long name and host on Connect and the hub
//   ?computers=many         Settings → Places and the switcher with a hub, its computers and its server
//   ?mounted=1              another Connect computer's agents and lead sessions,
//                           mounted in the project: agent-07@k3d9x2m1pq (online),
//                           agent-08@h5c1v7l9ds (its computer off), and their sessions
//                           (&session=builds@h5c1v7l9ds opens the offline one's);
//                           with &connect=linked the computers show, else they're hidden
//   ?mounted=offline        an offline Connect computer's agents (agent-116…120@phxdcq3ufs
//                           and a failed create's title-named row) and lead session, as
//                           the daemon sends them, chats with null options; with &connect=linked
//   ?away=1                 agents on computers that are off: in no list, under Past agents
//                           (&app=work), each removed or, synced, continued here
//   ?connect=linked         with ?settings=computers: signed in to AgentBox Connect,
//                           a device waiting for approval and one approved
//                           (?connect=link: a sign-in waiting for its code;
//                           ?connect=offline: linked, with the computers as last
//                           read, the service out of reach)
//   ?topbar=detailed        the top bar's machine as the detailed strip
//                           (Settings' "Detailed top bar") rather than the bubble
//   ?conn=connecting|disconnected|slow|starting
//                           the connection to the daemon (default: connected);
//                           =slow a daemon that's there but slow to answer,
//                           =starting the app starting it (what a slow one
//                           was taken for before)
//   ?mem=tight              with ?power: the VM's memory, or the host's, past 85%
//   ?claude=near            with ?power: the Claude account's 5-hour window at 92%
//   ?accounts=1             Settings → AI accounts with every tool's accounts
//                           and each one's usage: two Claude accounts with
//                           readings and one with none yet, a Codex account
//                           with a reading and one with none yet, and OpenCode
//                           and Cursor, which report none (with &settings=accounts)
//   ?usage=1                the top bar's usage meter against two Claude
//                           accounts: on Home (the default account), on a
//                           project that uses the other one, on a Claude
//                           agent, and on a Codex agent (no meter)
//   ?home=1                 the Home chat, whose Memory tab lists AgentBox-wide
//                           memories (the filter box narrows them)
//   ?whatsnew=1             the What's new dialog, open on the newest release
//   &version=V&since=S      ... open on version V, after an update from S
//   ?pulls=1                a project's pull requests list, with a long
//                           GitHub login on one row
//   ?pulls=offline          the same, as last read, with GitHub out of reach
//   ?pulls=limited          the same, read before the account's GitHub rate
//                           limit ran out, under the sentence saying when
//                           AgentBox reads GitHub again
//   &mergeMs=1000           how long the fake daemon takes to merge (default
//                           5000), and &detailMs=420 to read a merged pull
//                           request's detail again: Merge timed against the
//                           daemon's answers (internal/daemon TestMergeTiming)
//   ?past=list              the Work page alone: live and past agents' work
//                           (dev/pastAgents.ts), which the filters and the
//                           search narrow; a click opens one's review
//   ?past=chat              agent-31, a past agent, read in its chat
//   ?tokens=1               a project's Settings → Tokens: headline (with average
//                           TPS), by agent and by model, and spend over time
//   ?tokens=1&account=work
//                           the same, its project and agents on the "work"
//                           Claude account: its limits card shows only that one
//   ?tokens=agent           agent-99's own "What it spent" card, on its
//                           Settings → AI tool
//   ?time=1|quiet|empty|pool|terminal  where the time went (dev/resourceTime.ts)
//   ?running=1              the Running view (components/RunningProcesses) open on
//                           the project: what three agents still have running, from
//                           dev/running.ts, agent-99 with a forgotten `nest start
//                           --watch`; =all on every project. Kill answers as the
//                           daemon would. With &app=agent-99&panel=resources:agent-99,
//                           (=agent) the agent's own list in its Resources panel;
//                           =agent with &app=project is the page with no dialog
//                           open, the sidebar's Running button showing its count
//   ?pod=1                  agent-99 as a pool agent (dev/pod.ts): its Resources
//                           panel, its Running entry and its Diagnostics row show
//                           its runner pod's figures against what the pod was given
//   ?meters=memory          the top bar's memory popover (click [data-meter=memory] with ?topbar=detailed), where its used memory goes
//   ?meters=cpu|disk|pool   the top bar's "Host CPU", or its disk meter in VM mode or host mode
//                           popover, against a CPU-capped agent, a paused
//                           one and a plain one —
//                           scenarios.json clicks the meter open before its
//                           shot, since state here comes from the URL alone
//   ?meters=disk-unmeasured the disk meter in VM mode before its images are
//                           measured: — / 120 GiB
//   ?meters=disklow         the "Disk low" pill, for the VM's agents' disk near
//                           its floor; click it for the popover and its advice
//   ?nightly=1              a nightly build, on the nightly channel with a newer
//                           nightly out: the sidebar's starry header and badge,
//                           and with ?settings=general the Update channel row
//                           and the About line (fixtures.ts)
//   ?olddaemon=1            the app updated while its daemon ran jobs: the
//                           banner saying the daemon is still the old version
//   ?restarthold=1          AgentBox stopped unexpectedly: two agents On hold and
//                           the project's chat wait for you, with Resume all
//                           over the page (use ?app=)
//   ?loading=hold           the first launch before the daemon has answered:
//                           the sidebar, Home and the rail with no lists yet.
//                           ?loading=3000 answers them from the fixtures after
//                           3 s; ?loading=refetch loads them, then holds every
//                           refetch, the way a busy daemon does
//   ?io=1|stalling          Home and the rail with disk IO next to CPU and
//                           memory: a quiet host, or one stalling on
//                           disk and memory the way the user's desktop froze
//                           (io full 35%, memory full 19%); ?io=agent is
//                           agent-12's Overview, its disk IO beside its CPU
//   ?overview=agent-96      that agent's Settings → Machine (OverviewTab) alone
//   ?media=project|agent|all  a project's Media, 360 items across fourteen agents; all, the all-projects view
//                           with long names and unbroken notes, or agent-99's
//                           own Media tab, at the width of a narrow window;
//                           &scale=10000 that many items, &files=<url> real files
//                           for them, &bench=1 behind an Open button that times
//                           the view's first paint (dev/mediaBench.tsx)
//   &review=media           with ?app=, agent-15 (first waiting for review) holding 6 recordings and 4 screenshots and long check titles;
//                           &review=lots, 36 pieces of media
//   &diff=big               with ?app=, agent-15's diff is 150 files, for the review's one-file-at-a-time diff
//   &review=pairs           with ?app=, agent-15 holding before/after pairs to compare
//   &claims=agent           with &review=pairs, agent-15 declared two claims itself, one with a --focus box
//   &review=big             with ?app=work, agent-41's pairs and screenshots at 1920×1080, 420×2000 and 3840×1080
//   &review=aspect          with ?app=work, agent-41's phone (1080×1920, 1170×2532), square, 4:3 and 5760×1080 shots, a 4:3/16:9 pair, one unsized, a rotated recording
//   &tabgroups=1            with ?app=project, the chat's tabs in groups: two
//                           pinned, three groups (Desktop UI holds the session
//                           shown), one loose; &tabgroups=flat, the same
//                           sessions in no group
//   ?concept=evidence       a mock: agents' recordings and screenshots first, in
//                           the lead chat's cards and the review modal
//                           (dev/concepts/evidence.tsx lists its own params)
//   ?notify=media|viewer|toast
//                           a mock of clickable notifications: the all-projects
//                           Media view, the viewer a notification opens and its
//                           in-app toast (notifications.tsx)
//   ?power=host|host-start  the top bar's resource controls in host mode:
//                           agents running (Free resources), or every one
//                           stopped by it, with Start to bring them back
//   ?power=running|paused|off|starting|stopping
//                           in VM mode, the VM's pill in that state beside
//                           them; scenarios.json clicks it open for its popover
//                           or clicks Free resources for its confirmation.
//                           Free resources runs start to finish against the
//                           dev bridge (fixtures.ts)
//   ?power=wsl-running|wsl-off
//                           the same on Windows, for AgentBox's WSL distro
//   ?people=here|typing     with ?app=project, Kelvin in the project's chat (and Ana on an agent):
//                           the presence line above the composer, with the "ready to
//                           review" banner docked to it; typing, Kelvin is typing too
//   &notices=cache-expired,tasks,…
//                           with ?app=project or an agent's: these notices above
//                           the composer together (dev/notices.ts lists them);
//                           &people=here|typing and &pages=lead add theirs
//   ?app=home|project|pulls|issues|agent-99|settings
//                           the whole App, sidebar, top bar, page and panel, as
//                           the window shows it, open on Home, the project's
//                           chat, agent-99 or Settings: for narrow and portrait
//                           windows, where the shell's columns turn into
//                           drawers. "Ready to review" has agents waiting
//                           (dev/review.tsx), for its modal and the PR's;
//                           leads with their last lines and agents folded
//                           under them, filters, and the review's Merge and
//                           Request changes, which the dev bridge answers, the
//                           agent coming back in 6s; the lead chat ends with
//                           agent-17's and agent-15's evidence cards,
//                           recordings in chapters
//   &pins=a,b               with ?app=, those projects pinned, in that order
//   &stale=1                with ?app= and &idle=1, idle-1 has unseen questions from destroyed agents
//   &hidden=a,b             with ?app=, those projects hidden from the sidebar
//   &draft=a,b              with ?app=, those projects' leads have an unsent draft
//   &sections=1             with ?app=, the user's sections: Work, Side
//                           projects and an empty Later, kept as the daemon would
//   &groupidle=1            with ?app=, "Group idle projects and sort by activity" on
//                           (lib/groupIdle.ts; off otherwise)
//   &idle=12                with ?app=, that many more projects with nothing going on, for Idle
//   &signedout=1            Claude Code with no login: the composer's banner, and Send's tooltip
//   &leadtool=gemini        the project's chat's leads on Gemini, its second session shown: with
//                           &signedout=1, no Claude Code login banner
//   &lan=server             with ?server= and ?settings=computers, phones on, reached at the hub's /phone/
//   &tabs=idle|busy         with ?app=, the panel's contextual views (lib/agentTabs.ts): idle,
//                           agents with no snapshots, pages, emulator, media or Hatch pages; busy,
//                           every agent with all four
//   &thread=rich            with ?app=project, the project's chat is ?chat=rich's
//   ?app=cockpit            cockpit mode (components/cockpit), on, over the
//                           Office's projects (dev/cockpit.tsx); &cockpit=off
//                           opens Home with it off, to turn on in Settings
//   ?app=office             the Office (components/office), with Storefront's and
//                           Quill's agents too (dev/office.ts); &office=1 with
//                           any ?app= puts it, and them, in the sidebar
//   &fleet=typical          with the Office, six of the fixture project's agents
//                           rather than all: a team of the usual size
//   &tour=welcome           with ?app=, that tour playing (lib/tours.ts: welcome,
//                           v2, review, panel, groups, cross-project, places; several
//                           comma-separated), from &step=n (default 0)
//   &panelwidth=340         with ?app=, the right-hand panel that wide
//   &android=1              the project is an Android one and its agents' emulators
//                           have booted: the v2 panel's Android view, with its dot
//   &stream=ws://localhost:5902
//                           streams (terminals, views) are WebSockets to that
//                           server, by path, and agents' desktops are up: with
//                           &android=1, the Android view plays a real emulator,
//                           from `agentbox android serve`
//   &ios=shutdown|booted|noxcode|nohelper
//                           the app on a Mac, and the project an iOS one, so its
//                           agents' v2 panels have iOS: the Mac's simulators shut
//                           down, one booted, Xcode not installed, or the
//                           simulator helper not running
//   &click=<selector>       with ?app=, that element clicked once it's on screen,
//                           and the next &click='s after it: ?app=agent-41
//                           &click=[data-review-open] is agent-41's review open,
//                           for tools that only load a URL
//   &pick=1                 with &pip=1&panel=desktop:agent-25, the element picker:
//                           Pick element, a click on agent-25's page, and the
//                           element in the lead's composer (dev/pick.tsx)
//   &panel=files            with ?app=, the right-hand panel open on a tab
//                           (files, desktop, terminal, browser, pages, media,
//                           pulls, settings), or on its launcher (launcher);
//                           several, comma-separated, each kind:whose
//                           (files:lead,desktop:agent-41,media:past:agent-80),
//                           the last shown (the first with &first=1); a tab
//                           with no whose asks for it (&whose= gives every tab
//                           one), &add=1 adds a new tab's launcher,
//                           &file=README.md opens a file in Files,
//                           &section=general Settings on that section;
//                           &destroy=4000 makes destroying an agent take 4s
//                           and succeed
//   ?move=1                 with ?pool=1, Continue on another machine, open on
//                           agent-99: this machine, the pools and the paired
//                           AgentBoxes it can move to
//   ?newagent=1             the New agent dialog, open on the project, for its
//                           Size picker and the rest of its form
//   ?pool=1                 three pools on two hubs connected (Settings →
//                           Places), each with its arch, Kata or
//                           runc, Spot, node size and load; the
//                           project's agents placed on one, and three agents
//                           on it: agent-110 in its queue, agent-111 waiting
//                           for a machine in the cluster, agent-112 running.
//                           With ?newagent=1, ?settings=agents or
//                           project:agentbox, or ?app=agent-110
//   &poolprojects=40        with ?pool=1, that many more projects on the pool
//                           team, the last few with access but placed on this
//                           machine, for its card's list of who uses it
//   &free=progress|done|partial|error
//                           Free resources' dialog part-way through stopping
//                           the agents, with what it freed, with one agent
//                           that wouldn't stop, or failed
//   ?linux=setup|nokvm|kvm-denied|kvm-module
//                           a Linux machine's first screen, before AgentBox's
//                           VM is made: the VM to set up, at the size picked,
//                           or what's missing without /dev/kvm: virtualization
//                           off, or the button that gives this user /dev/kvm
//                           (it works here: it prints what agentbox host kvm
//                           would, then the VM's form shows)
//   ?linux=move             a Linux machine set up to run agents itself before
//                           AgentBox ran in a VM on Linux: the prompt to move
//                           into the VM, whose button opens Settings' Setup at
//                           the move
//   ?chv=live|old|off       Settings' Resources on a Linux machine in VM mode:
//                           the Cloud Hypervisor VM's size, running with room
//                           to resize it live, started by an older AgentBox
//                           (a resize restarts it), or off
//   ?phone=list|chat|lead|pulls|usage|frame
//                           the phone's web app against chats in every live
//                           state, one running a turn over and over (dev/phone.tsx)
// See scenarios.json for the set scripts/preview.mjs captures.
import '@fontsource-variable/inter';
import '@fontsource-variable/jetbrains-mono';
import '../styles.css';
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { lazy, Suspense, useEffect, useState, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import type { ConnectionState, HostSetupStatus, WSLStatus } from '../../preload';
import type * as T from '../../shared/api';
import { Toasts } from '../components/Toasts';
import { SettledToasts } from '../components/chat/SettledToasts';
import type { View } from '../App';
import { HomeView } from '../components/HomeView';
import { DefaultContextWindow, DefaultModel } from '../components/NewAgentDefaults';
import { OverviewTab } from '../components/OverviewTab';
import { GitHubAccountPicker } from '../components/ProjectAccounts';
import { PullRequestsPanel } from '../components/PullRequestsPanel';
import { MediaView } from '../components/media/MediaView';
import { AgentTokensCard, TokensPanel } from '../components/TokensPanel';
import { ClaudeAccounts, GitHubAccounts, SettingsView } from '../components/SettingsView';
import { SettingsGroup } from '../components/ui/settings';
import { AgentAvatar, aiLabel } from '../components/state';
import type { Mood } from '../lib/agentStatus';
import { FreeResourcesDialog, type FreeRun } from '../components/ResourceControls';
import { NewAgentDialog } from '../components/NewAgentDialog';
import { WhatsNewDialog } from '../components/WhatsNewDialog';
import { TopBar } from '../components/TopBar';
import { SidebarV2 } from '../components/v2/SidebarV2';
import { HomeStatusV2 } from '../components/v2/PagesV2';
import { TooltipProvider } from '../components/ui/tooltip';
import { VMSetup } from '../components/VMSetup';
import { MovePrompt } from '../components/RunInVM';
import { laterKey } from '../lib/vmMove';
import { VMSize } from '../components/VMSize';
import { connectEvents, seedConnection } from '../lib/events';
import { applyLanguage, useLanguage } from '../lib/i18n';
import { t } from '../../shared/i18n/index.ts';
import { ChatMenu, ChatStatus, ChatTab } from '../components/chat/ChatTab';
import { Timeline } from '../components/chat/Timeline';
import { DashboardPanel } from '../components/dashboard/DashboardPanel';
import { HomeChatPanel } from '../components/HomeChatPanel';
import { leadAgentFrom } from '../components/ProjectChatPanel';
import { api } from '../lib/api';
import { seedHere } from '../lib/here';
import { Markdown } from '../components/chat/Markdown';
import { seedStreamChat, StreamPreview, streamRef } from './stream';
import { webStreams } from '../web/streams';
import { chooseSession } from '../lib/sessions';
import { MoveAgentDialog } from '../components/MoveAgentDialog';
import { AddProjectDialog } from '../components/AddProjectDialog';
import type { EncryptedPool } from '../components/PoolEncryption';
import { answerPlaces, seedPlaces } from './places';
import { shareFixture } from './share';
import { agent12Chat, composerChat, statusChat, seedSignedIn, asleepChat, waitsChat, buildFixtures, awayAgents, remoteAgents, syncedAgents, claudeLimits, dropDevAgent, compactionThread, continuedThread, thinkingThread, audioChat, richChat, richStreamText, freeRun, leadChat, leadOptions, homeAskChats, pairedLeadChats, pairedShareStatus, installDevBridge, PROJECT, pullRequests, devRequests, seedDefaults, setCockpitMode, seedAllMedia, seedMedia, seedImageUpdate, seedSettings, seedFirstRun, seedNoGitHub, seedSignedOut, seedNightly, seedCacheCard, settleDemo, seedStaleDaemon, seedRestartHold, seedMeterUsage, seedVMDisk, seedPower, seedQueryClient, seedAccountUsage, seedLinuxHost, seedLinuxVM, seedMacVZ, setNotifications } from './fixtures';
import { publishOne, seedPages } from './pages';
import { restoreMode } from '../lib/theme';
import { seedPastAgents } from './pastAgents';
import { resourceTimeRequest } from './resourceTime';
import { openPanelOn, panelDefault, pickTarget, setPanel, setPanelOpen, setView, type PanelView } from '../lib/rightPanel';
import type { ProjectSection } from '../lib/tabs';
import { openFile } from '../lib/files';
import { PastAgentView } from '../components/PastAgents';
import { WorkView } from '../components/WorkView';
import { PageArrivals } from '../components/pages/PageArrivals';
import { PagePreviewHost } from '../components/pages/PagePreview';
import { MediaBench } from './mediaBench';
import type { MediaScope } from '../lib/mediaPages';

// MaybeBench puts a ?media= view behind MediaBench's Open button with &bench=1.
function MaybeBench({ scope, children }: { scope: MediaScope; children: ReactNode }) {
  return params.get('bench') ? <MediaBench scope={scope}>{children}</MediaBench> : <>{children}</>;
}

import { mockMedia, NotificationsPreview, seedNotifications } from './notifications';
import { seedEvidence, seedLeadLines, seedReview, seedV2 } from './review';
import { seedNotices } from './notices';
import { PipFinish, seedPip } from './pip';
import { seedPick } from './pick';
import { seedReplay } from './replay';
import { seedTimelines } from './timeline';
import { seedIssues } from './issues';
import { setUiOffice } from '../lib/uiOffice';
import { openRunning } from '../lib/running';
import { runningRequest, seedRunning } from './running';
import { packageCacheRequest, podRequest } from './pod';
import { seedOffice, stubProjectChats } from './office';
import { seedCockpit } from './cockpit';
import { setGroupIdle } from '../lib/groupIdle';
import { setTourState, tours, welcomeTour } from '../lib/tours';
import { onDevSwitch } from './server';

installDevBridge();

const params = new URLSearchParams(location.search);
// Through lib/theme, as the app turns over, so what draws in JavaScript (a
// chat's diagrams and framed pages, the terminal) is light too, not only CSS.
localStorage.setItem('agentbox.appearance', ['light', 'dracula', 'deep-ocean'].includes(params.get('theme') ?? '') ? params.get('theme')! : 'dark');
restoreMode();
applyLanguage(params.get('lang'));
// ?firstrun=<step> is a new installation's first run at that step
// (seedFirstRun): with ?app= the daemon is up; with ?linux=setup, ?vm=create
// or ?wsl=create it isn't yet, and machine is the VM to make. Without it, the
// first run is behind this browser, as it is behind every installation set up
// before it, though those screens show it anyway: they are a new machine's.
const firstRunAt = params.get('firstrun');
if (firstRunAt === 'done') localStorage.setItem('agentbox.firstRun', 'done');
else localStorage.removeItem('agentbox.firstRun');
if (firstRunAt && firstRunAt !== 'tool') localStorage.setItem('agentbox.firstRun.tool', 'claude');
else localStorage.removeItem('agentbox.firstRun.tool');
if (params.get('dots')) localStorage.setItem('agentbox.featureDots.since', params.get('dots')!);
else localStorage.removeItem('agentbox.featureDots.since');
const vm = params.get('vm');
const wsl = params.get('wsl');
const machineRun = params.get('machine'); // 'running' | 'failed' | null
const imageRun = params.get('image'); // 'downloading' | 'failed' | null
const accounts = params.get('accounts') === '1';
const avatars = params.get('avatars');
const moods: Mood[] = ['working', 'asking', 'idle', 'sleeping', 'error'];
const moodState: Record<Mood, string> = { working: 'running', asking: 'running', idle: 'running', sleeping: 'stopped', error: 'incomplete' };
const defaults = params.get('defaults') === '1';
const github = params.get('github') === '1';
const usage = params.get('usage') === '1';
const topbar = params.get('topbar');
const pulls = params.get('pulls') === '1' || params.get('pulls') === 'limited' || params.get('pulls') === 'offline';
const home = params.get('home') === '1';
const review = params.get('review'); // "Ready to review" (dev/review.tsx)
const fileview = params.get('fileview'); // 'image' | 'large': the Files panel's viewer on a picture
const concept = params.get('concept'); // a mock concept (dev/concepts)
const notify = params.get('notify'); // 'media' | 'viewer' | 'toast' | null
const media = params.get('media'); // 'all' every project's Media, 'agent' agent-99's Media tab
const tokens = params.get('tokens'); // '1' the project's Tokens tab, 'agent' agent-99's own tokens card
const meters = params.get('meters'); // "cpu" | "disk" | "disk-unmeasured" | "pool" | null
const time = params.get('time'); // '1' | 'quiet' | 'empty' | 'pool' | 'terminal' | null (dev/resourceTime.ts)
const running = params.get('running'); // '1' | 'all' | 'agent' | null (dev/running.ts)
const podAgent = params.get('pod') === '1'; // agent-99 as a pool agent (dev/pod.ts)
const power = params.get('power');
const free = params.get('free');
const newAgent = params.get('newagent') === '1';
const whatsNew = params.get('whatsnew') === '1';
const moveAgent = params.get('move') === '1';
const addProject = params.get('addproject'); // 'existing' | 'new' | 'clone': the Add a project dialog on that tab
const pool = params.get('pool') === '1' || params.get('pool') === 'away'; // 'away': its hub can't be reached
const past = params.get('past'); // 'list' every project's past agents, 'chat' one read in its chat
const appView = params.get('app'); // 'home' | 'homeChat' | 'project' | 'settings' | an agent's name
const loading = params.get('loading'); // 'hold' | 'refetch' | milliseconds | null
const io = params.get('io'); // "1" | "stalling" | "agent" | null
const overview = params.get('overview'); // an agent's name: its Settings → Machine (OverviewTab) alone
const imageUpdate = params.get('setup') === 'updating';
const settingsPage = params.get('settings'); // a section of Settings, or a project's name
const linuxHost = params.get('linux'); // 'setup' | 'nokvm' | 'kvm-denied' | 'kvm-module' | 'move' | null
const chvSize = params.get('chv'); // 'live' | 'old' | 'off' | null
if (chvSize) localStorage.setItem('agentbox.settings.section', 'resources');
if (settingsPage) localStorage.setItem('agentbox.settings.section', settingsPage);
if (params.get('mac')) localStorage.setItem('agentbox.settings.section', 'agents');

const windowsBeforeSetup: HostSetupStatus = {
  pkexec: null,
  user: 'leandro',
  running: false,
  resizing: false,
  vm: null,
  wsl: windowsWSL(wsl),
  wslLaunch: { attempted: false, seen: wsl === 'removed' || wsl === 'starting', fixing: false },
};

// windowsWSL is `agentbox wsl status --json` for ?wsl=: each step the setup
// card can stop at (internal/hostwsl/diagnose.go).
function windowsWSL(which: string | null): WSLStatus {
  const notSetUp = { wsl: '2.4.13.0', name: 'AgentBox', user: '', exists: false, problem: "AgentBox's WSL distro isn't set up: run agentbox wsl init" };
  const pc = { build: 26100, wslFeature: 'enabled', vmpFeature: 'enabled', firmware: 'on', cpu: 'intel', firmwareSettings: true } as const;
  switch (which) {
    case 'nowsl':
      return { ...notSetUp, wsl: '', problem: "WSL isn't installed", setup: { ...pc, step: 'wsl-missing', fixable: true, wslFeature: 'disabled', vmpFeature: 'disabled' } };
    case 'features':
      return { ...notSetUp, problem: "Windows' Virtual Machine Platform is off", setup: { ...pc, step: 'features-off', fixable: true, vmpFeature: 'disabled' } };
    case 'restart':
      return { ...notSetUp, wsl: '', problem: 'Windows has to restart', setup: { ...pc, step: 'restart', restart: true, vmpFeature: 'pending' } };
    case 'firmware':
      return { ...notSetUp, problem: 'Virtualization is off', setup: { ...pc, step: 'firmware-off', firmware: 'off', cpu: 'amd' } };
    case 'nested':
      return { ...notSetUp, problem: 'No nested virtualization', setup: { ...pc, step: 'nested-off', firmware: undefined, vm: 'Hyper-V', firmwareSettings: false } };
    case 'resume':
      return { ...notSetUp, setup: { ...pc, step: '', distro: 'missing', resume: true } };
    case 'unfinished':
      return { ...notSetUp, user: 'leandro', exists: true, state: 'Stopped', version: 2, problem: "AgentBox's WSL distro is only half set up: run agentbox wsl init, which finishes it", setup: { ...pc, step: '', distro: 'unfinished' } };
    case 'manual':
      return { ...notSetUp, setup: { ...pc, step: '', distro: 'missing', manual: true } };
    case 'stuck':
      return { ...notSetUp, problem: "wsl.exe didn't answer `wsl --list --verbose` in 30s: WSL seems stuck. In PowerShell: wsl --shutdown, then start AgentBox again", setup: { ...pc, step: '' } };
    case 'starting':
      return { wsl: '2.4.13.0', name: 'AgentBox', user: 'leandro', exists: true, state: 'Running', version: 2 };
  }
  return { ...notSetUp, setup: { ...pc, step: '', distro: 'missing' } };
}

// windowsBeforeSetup makes the dev bridge a Windows machine on first launch:
// no distro, so no daemon, and every attempt at it failing the way the main
// process reports it. The whole App renders against it, not only the card, so
// the scenario shows the screen as it really is.
function windowsBeforeSetupBridge(): void {
  const bridge = (window as unknown as { agentbox: Record<string, unknown> }).agentbox;
  const error = "the AgentBox daemon isn't running";
  bridge.info = async () => ({ socket: '', version: 'preview', electron: '', packaged: false, platform: 'win32' });
  bridge.request = async () => {
    throw new Error(error);
  };
  // The steps `agentbox.exe daemon start` says it's at (internal/hostwsl).
  const steps = [
    "Starting AgentBox, AgentBox's WSL distro…",
    'Installed agentbox in AgentBox (41s)',
    'Starting the AgentBox daemon in AgentBox…',
    'Waiting for the AgentBox daemon: its first start after an update can take a few minutes…',
  ];
  const since = Date.now() - 95_000;
  const state = (): ConnectionState =>
    wsl === 'starting' ? { state: 'connecting', starting: { since, step: steps[Math.min(steps.length - 1, Math.floor((Date.now() - since - 95_000) / 4_000))] } } : { state: 'disconnected', error };
  bridge.connection = async () => state();
  bridge.onConnection = (fn: (state: ConnectionState) => void) => {
    const timer = setInterval(() => fn(state()), 1_000);
    return () => clearInterval(timer);
  };
  const windowsFailure = "Couldn't set up AgentBox's WSL distro: downloading https://cloud-images.ubuntu.com/wsl/releases/24.04/current/ubuntu-noble-wsl-amd64-wsl.rootfs.tar.gz: connection reset by peer";
  const run = machineRunBridge(windowsInit, windowsFailure);
  let auto: Promise<unknown> | undefined;
  // &reloaded=1: this window was reloaded while the setup it started failed.
  const reloaded = params.get('reloaded') === '1';
  if (reloaded) {
    windowsBeforeSetup.wslLaunch!.attempted = true;
    auto = Promise.reject(new Error(windowsFailure));
    auto.catch(() => {});
  }
  bridge.hostSetup = {
    // The main process's: once per launch, here per page load.
    startAuto: async () => {
      const launch = windowsBeforeSetup.wslLaunch!;
      if (launch.attempted) return false;
      launch.attempted = true;
      auto = run.run();
      auto.catch(() => {});
      return true;
    },
    lastRun: async () => (auto ? { state: reloaded ? 'failed' : 'running', since: Date.now(), output: reloaded ? windowsInit.join('') : '' } : null),
    followRun: async () => void (await auto),
    status: async () => windowsBeforeSetup,
    ...run,
    // What `agentbox wsl fix` says around Windows' administrator prompt.
    // With &restart=1 Windows has to restart to finish; without, WSL 2
    // works afterwards and the card goes on to the distro.
    fixWSL: async () => {
      run.say('> agentbox wsl fix\n');
      run.say('Setting up WSL: Windows asks for an administrator once, then shows the progress in a window of its own\n');
      windowsBeforeSetup.wslLaunch!.fixing = true;
      await new Promise((r) => setTimeout(r, 2_500));
      windowsBeforeSetup.wslLaunch!.fixing = false;
      if (params.get('restart')) {
        run.say('WSL is installed, and Windows has to restart to finish: restart it, then open AgentBox again, which carries on by itself\n');
        windowsBeforeSetup.wsl = windowsWSL('restart');
        return { restart: true, manual: false };
      }
      run.say('WSL is ready. Next: agentbox wsl init\n');
      windowsBeforeSetup.wsl = windowsWSL('create');
      return { restart: false, manual: false };
    },
    restartWindows: async () => {
      await new Promise((r) => setTimeout(r, 1_000));
    },
  };
}

// What `agentbox wsl init` and `agentbox vm init` print on their way, for
// ?machine= (main/hostsetup.ts streams it to the app as it is printed).
const windowsInit = [
  '> agentbox wsl init\n',
  '==> WSL 2.4.13.0\n',
  '==> Downloading https://cloud-images.ubuntu.com/wsl/releases/24.04/current/ubuntu-noble-wsl-amd64-wsl.rootfs.tar.gz\n',
  '==> Downloading the base image: 0% (0 of 1184 MB)\n',
  '==> Downloading Ubuntu and the base image: 0% (0 of 1524 MB)\n',
  '==> Downloading Ubuntu and the base image: 22% (342 of 1524 MB)\n',
  '==> Downloading Ubuntu and the base image: 41% (630 of 1524 MB)\n',
  '==> Making the AgentBox distro in C:\\Users\\ana\\AppData\\Local\\AgentBox\\wsl\n',
];
const linuxInit = [
  '> agentbox vm init --cpus 8 --memory-cap 24GiB\n',
  '==> Downloading Cloud Hypervisor v48.0 (4 MB)\n',
  '==> Downloading the Debian 13 cloud image (412 MB)\n',
  '  22% of 412 MB\r  47% of 412 MB\r  64% of 412 MB\r',
];

// machineRunBridge is hostSetup's run and onOutput for ?machine=: what the
// command prints, at once, then running on (never resolving) or failing.
function machineRunBridge(output: string[], failure = "agentbox vm init failed: downloading the Debian cloud image: read tcp 10.0.2.15:51022->151.101.2.132:443: connection reset by peer") {
  const listeners = new Set<(text: string) => void>();
  return {
    run: () =>
      new Promise<{ restarted: boolean }>((_, reject) => {
        setTimeout(() => output.forEach((text) => listeners.forEach((fn) => fn(text))), 50);
        if (machineRun === 'failed')
          setTimeout(() => reject(new Error(failure)), 150);
      }),
    onOutput: (fn: (text: string) => void) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    say: (text: string) => listeners.forEach((fn) => fn(text)),
  };
}

// linuxBeforeSetup makes the dev bridge a Linux machine on first launch, the
// way windowsBeforeSetupBridge makes it Windows: AgentBox's VM not made yet,
// so no daemon.
function linuxBeforeSetupBridge(kvmProblem: 'denied' | 'module' | 'novirt' | null): void {
  const bridge = (window as unknown as { agentbox: Record<string, unknown> }).agentbox;
  const error = "AgentBox's Linux VM isn't set up: run agentbox vm init";
  const status: HostSetupStatus = {
    pkexec: '/usr/bin/pkexec',
    user: 'leandro',
    running: false,
    resizing: false,
    vm: null,
    wsl: null,
    linux: { mode: 'vm', kvm: kvmProblem === null, ...(kvmProblem ? { kvmProblem } : {}), cores: 16, memory: 32 * 1024 ** 3, defaultCpus: 8, defaultMemoryCap: 24 * 1024 ** 3 },
    chv: { mode: 'vm', driver: 'cloud-hypervisor', name: 'agentbox', state: 'missing', since: '0001-01-01T00:00:00Z', problem: error } as T.VMStatus,
  };
  bridge.info = async () => ({ socket: '', version: 'preview', electron: '', packaged: false, platform: 'linux' });
  bridge.request = async () => {
    throw new Error(error);
  };
  bridge.connection = async () => ({ state: 'disconnected', error }) satisfies ConnectionState;
  bridge.onConnection = (fn: (state: ConnectionState) => void) => {
    const timer = setInterval(() => fn({ state: 'disconnected', error }), 1_000);
    return () => clearInterval(timer);
  };
  const listeners = new Set<(text: string) => void>();
  bridge.hostSetup = {
    status: async () => status,
    ...machineRunBridge(linuxInit),
    // What `pkexec agentbox host kvm` prints on Debian, after the password.
    grantKVM: async () => {
      const say = (text: string) => listeners.forEach((fn) => fn(text));
      say('$ pkexec /usr/bin/agentbox host kvm --user leandro\n');
      await new Promise((r) => setTimeout(r, 1_500));
      if (kvmProblem === 'module') say('==> Loading kvm_intel, now and at every boot (/etc/modules-load.d/agentbox-kvm.conf)\n');
      say('==> Giving leandro /dev/kvm now, with no new login (an ACL)\n==> Adding leandro to the kvm group, for later logins\nleandro can use /dev/kvm.\n');
      await new Promise((r) => setTimeout(r, 1_500));
      status.linux = { ...status.linux!, kvm: true, kvmProblem: undefined };
    },
  };
  const run = bridge.hostSetup as { onOutput: (fn: (text: string) => void) => () => void };
  const runOutput = run.onOutput;
  // KVM's grant and the run print to the same place, as in the main process.
  run.onOutput = (fn) => {
    listeners.add(fn);
    const stop = runOutput(fn);
    return () => {
      listeners.delete(fn);
      stop();
    };
  };
}

const chat = params.get('chat');
const asleepRef = `${PROJECT}/asleep`;
const fixtures = buildFixtures();
if (params.get('remote') === '1' || params.get('away') === '1') {
  if (params.get('remote') === '1') fixtures.fleet.remote = remoteAgents();
  if (params.get('away') === '1') fixtures.fleet.away = awayAgents();
  // Continue here: the copies of the user's other computers' agents.
  const bridge = (window as unknown as { agentbox: { request: (method: string, path: string, body?: unknown) => Promise<unknown> } }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) => {
    if (method === 'GET' && path === `/v1/projects/${PROJECT}/synced-agents`) return { status: 200, body: JSON.stringify(syncedAgents()), contentType: 'application/json' };
    // Removed from this computer: out of the fleet, as the daemon has it.
    const removed = method === 'DELETE' && new RegExp(`^/v1/projects/${PROJECT}/remote-agents/([^/]+)/([^/]+)$`).exec(path);
    if (removed) {
      const [machine, name] = removed.slice(1).map(decodeURIComponent);
      const kept = (list?: T.RemoteAgent[]) => list?.filter((a) => a.machineId !== machine || a.name !== name);
      fixtures.fleet.remote = kept(fixtures.fleet.remote);
      fixtures.fleet.away = kept(fixtures.fleet.away);
      queryClient.setQueryData<T.Fleet>(['fleet', PROJECT], { ...fixtures.fleet });
      return { status: 204, body: '', contentType: '' };
    }
    return inner(method, path, body);
  };
}
if (github) {
  // Two GitHub accounts, and a project that picked the second one while it
  // limits its Claude Code accounts to one called "work".
  const p = fixtures.projects.find((p) => p.name === PROJECT)!;
  p.claudeAccounts = ['work'];
  p.githubAccount = 'personal-account-with-a-long-name';
}
if (usage) {
  // Two accounts: the machine's default, and "work", which the project uses.
  fixtures.projects.find((p) => p.name === PROJECT)!.claudeAccount = 'work';
  fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!.claudeAccount = 'work';
}
// &ios=…: the app runs on a Mac, whose iOS Simulator its agents drive.
const iosScenario = params.get('ios');
const iosStatus = (): T.IOSStatus => {
  const devices: T.IOSDevice[] = [
    { udid: '6F3A2C1E-8B4D-4E2A-9C7F-1D2E3F4A5B6C', name: 'iPhone 17 Pro', runtime: 'iOS 26.0', state: iosScenario === 'booted' ? 'Booted' : 'Shutdown' },
    { udid: '0B9C8D7E-6F5A-4B3C-2D1E-0F9A8B7C6D5E', name: 'iPhone 17', runtime: 'iOS 26.0', state: 'Shutdown' },
    { udid: '1C2D3E4F-5A6B-4C7D-8E9F-0A1B2C3D4E5F', name: 'iPad Air 11-inch (M3)', runtime: 'iOS 26.0', state: 'Shutdown' },
    { udid: '2D3E4F5A-6B7C-4D8E-9F0A-1B2C3D4E5F6A', name: 'iPhone 16', runtime: 'iOS 18.6', state: 'Shutdown' },
  ];
  switch (iosScenario) {
    case 'noxcode':
      return { available: false, devices: [], problem: 'Xcode isn’t installed, or the Command Line Tools are selected instead: install Xcode from the App Store, open it once, then run sudo xcode-select -s /Applications/Xcode.app' };
    case 'nohelper':
      return { available: false, devices: [], problem: "AgentBox's simulator helper isn't running on your Mac. Run any agentbox command on the Mac (agentbox vm start) to start it." };
  }
  return { available: true, xcode: 'Xcode 26.1', devices, device: iosScenario === 'booted' ? devices[0].udid : undefined };
};
if (iosScenario) {
  // An iOS project, so its agents have iOS without Xcode too; before
  // seedQueryClient, which the bridge answers /v1/projects from.
  fixtures.projects.find((p) => p.name === PROJECT)!.ios = true;
  const bridge = (window as unknown as { agentbox: { info: () => Promise<Record<string, unknown>> } }).agentbox;
  const info = bridge.info;
  bridge.info = async () => ({ ...(await info()), platform: 'darwin' });
}

// &android=1: the project is an Android one, so its agents' panels have Android.
const androidProject = params.get('android') === '1';
const tabsScenario = params.get('tabs');
if (androidProject) fixtures.projects.find((p) => p.name === PROJECT)!.android = true;
// &stream=ws://…: the bridge's streams are the browser's own WebSockets
// there, and agents' desktops are up, so their views connect to it too.
const streamServer = params.get('stream');
if (streamServer) {
  type Bridge = { stream: unknown; request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  bridge.stream = webStreams((path) => streamServer + path).stream;
  const inner = bridge.request;
  const up: T.BrowserStatus = { display: true, running: false, pages: [] };
  bridge.request = async (method, path, body) =>
    method === 'GET' && /^\/v1\/agents\/[^/]+\/[^/]+\/browser$/.test(path) ? { status: 200, body: JSON.stringify(up), contentType: 'application/json' } : inner(method, path, body);
}
const chatAgent = chat ? fixtures.agents.find((a) => a.ref === `${PROJECT}/${chat}`) : undefined;

const queryClient = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false, refetchOnWindowFocus: false } } });
if (params.get('gpu')) {
  // Restarting the VM invalidates every query; the bridge has no answer for
  // most of them, so only Settings (which it does answer) is refetched.
  const invalidate = queryClient.invalidateQueries.bind(queryClient);
  // A remade VM (?mac=) changes the VM's status too.
  queryClient.invalidateQueries = ((filters?: Parameters<typeof invalidate>[0]) =>
    invalidate(filters ?? { predicate: (q) => q.queryKey[0] === 'settings' || q.queryKey[0] === 'host-setup' })) as typeof invalidate;
}
// An agent asked for while the first base image downloads (?chat=imagewait).
const imageWaitRef = `${PROJECT}/agent-100`;
const signedIn: T.ClaudeAccount = { name: 'default', default: true, savedAt: '2026-10-26T10:00:00Z', valid: 'valid' };
const imageDownloading: T.ImageStatus = {
  ready: false,
  snapshot: 'agentbox-base/ready',
  build: 'building',
  job: 'job-image-build',
  step: 'Downloading the published base image (2026.10.20.1, 3 parts)',
  progress: '40% of 1843 MB',
  waiting: 1,
};
if (chat === 'imagewait') {
  const like = fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!;
  fixtures.agents.unshift({ ...like, ref: imageWaitRef, name: 'agent-100', title: 'Add CSV export to the reports page', branch: 'agentbox/csv-export', state: 'initializing', waitingForImage: true, chat: undefined, outcome: undefined, ip: '', createdAt: new Date().toISOString() });
  api.image = async () => imageDownloading;
  // Signed in, as by the time Setup is behind you.
  const auth = api.auth;
  api.auth = async () => ({ ...(await auth()), claudeAccounts: [signedIn] });
}
// ?pool=1: two pools connected (Settings → Places), the project's
// agents placed on one of them, and three agents on it: agent-110 third in
// the pool's queue, agent-111 queued long enough that the pool waits for a
// machine in the cluster, agent-112 running in its pod. The other projects
// have no origin on GitHub, so their pools are greyed with the reason.
// Two hubs: hub.acme.dev serving two of its pools (its default, on Arm with
// runc, and Kata on x86 Spot nodes), and another hub's GPU pool.
// &encryption=1: each says a state of its encryption, as T.Pool.encryption.
const poolFixtures: EncryptedPool[] = [
  { name: 'team', hub: 'https://hub.acme.dev', hubPool: 'default', projects: fixtures.projects.map((p) => p.name), info: { name: 'default', arch: 'arm64', isolation: 'runc', spot: false, nodeSize: 'Standard_D16pds_v5', maxRunners: 12, running: 4, queued: 2 } },
  { name: 'aks-kata', hub: 'https://hub.acme.dev', hubPool: 'kata', projects: [], info: { name: 'kata', arch: 'amd64', isolation: 'kata', spot: true, nodeSize: 'Standard_D16ds_v5', maxRunners: 8, running: 1, queued: 0 } },
  { name: 'gpu-lab', hub: 'https://agents.k8s.example.com', projects: [], info: { name: 'gpu', arch: 'amd64', isolation: 'runc', spot: false, nodeSize: 'Standard_NC24ads_A100_v4', maxRunners: 2, running: 0, queued: 0 } },
];
if (params.get('encryption')) {
  const states = [
    { state: 'encrypted', fingerprint: 'c1f4-90ab-77de' },
    { state: 'needs-key', reason: 'Its machines take only encrypted connections, and it was connected with no key.' },
    { state: 'failing', reason: 'The machine agentbox-runner-7x2kq has another key than the one this pool was connected with.', fingerprint: '5b02-e1c9-440f' },
  ];
  poolFixtures.forEach((p, i) => (p.encryption = states[i % states.length]));
}
// What POST /v1/pools/discover answers for any hub: three pools, two of
// them connected above.
const hubPoolOffers: T.PoolInfo[] = [
  { name: 'default', description: 'General work', arch: 'arm64', isolation: 'runc', spot: false, nodeSize: 'Standard_D16pds_v5', maxRunners: 12, running: 4, queued: 2 },
  { name: 'kata', description: 'Untrusted code, each agent in its own VM', arch: 'amd64', isolation: 'kata', spot: true, nodeSize: 'Standard_D16ds_v5', maxRunners: 8, running: 1, queued: 0 },
  { name: 'x86-spot', description: 'x86 builds, cheap and interruptible', arch: 'amd64', isolation: 'runc', spot: true, nodeSize: 'Standard_D8ds_v5', running: 0, queued: 0 },
];
const movesDone = new Map<string, number>();
const movePeers: T.ShareStatus = {
  name: 'Leandro’s workstation',
  slots: 4,
  ready: true,
  peers: [],
  remotes: [
    { id: 'remote_ana', name: 'Ana’s MacBook', url: 'https://ana-macbook.tail1234.ts.net', paired: new Date().toISOString(), projects: 3, leadProjects: [], machine: false },
    { id: 'remote_eve', name: 'Eve’s studio', url: 'https://quiet-river-1234.trycloudflare.com', paired: new Date().toISOString(), projects: 1, error: 'connection refused', leadProjects: [], machine: false },
  ],
};
if (pool) {
  const like = fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!;
  const at = new Date().toISOString();
  const onTeam = { ...like, placement: 'pool:team', worktree: '/workspace', chat: undefined, outcome: undefined, ip: '', createdAt: at };
  fixtures.agents.unshift(
    { ...onTeam, ref: `${PROJECT}/agent-110`, name: 'agent-110', instance: 'ab-agentbox-agent-110', title: 'Retry webhooks with backoff', branch: 'agentbox/webhook-backoff', state: 'initializing', poolQueue: { position: 3 }, createJob: 'job-create-110' },
    { ...onTeam, ref: `${PROJECT}/agent-111`, name: 'agent-111', instance: 'ab-agentbox-agent-111', title: 'Index the audit log by tenant', branch: 'agentbox/audit-index', state: 'initializing', poolQueue: { position: 1, waiting: true }, createJob: 'job-create-111' },
    { ...onTeam, ref: `${PROJECT}/agent-112`, name: 'agent-112', instance: 'ab-agentbox-agent-112', title: 'Speed up the CSV export', branch: 'agentbox/csv-speed', state: 'running', chat: 'idle', ip: '10.244.3.17', poolRunner: { pod: 'agentbox-runner-7x2kq', node: 'aks-agents-38212945-vmss000004' } },
  );
  if (params.get('pool') === 'away') Object.assign(fixtures.agents.find((a) => a.name === 'agent-112')!, { chat: 'running', unreachable: true });
  for (const p of fixtures.projects) {
    if (p.name === PROJECT) Object.assign(p, { placement: 'pool:team', githubRepo: 'acme/agentbox', accountProfileName: 'Work', places: { allComputers: true, allowed: ['pool:team', 'pool:aks-kata'], default: 'pool:team', ownAllowed: false, ownDefault: false } });
  }
  const more = Number(params.get('poolprojects') ?? 0);
  const base = fixtures.projects.find((p) => p.name === PROJECT)!;
  const words = ['billing', 'checkout', 'search', 'auth', 'notifications', 'ledger', 'catalog', 'gateway', 'reports', 'inventory'];
  for (let i = 0; i < more; i++) {
    const name = `${words[i % words.length]}-${String(Math.floor(i / words.length) + 1).padStart(2, '0')}`;
    fixtures.projects.push({ ...base, name, displayName: name, root: `/home/user/src/${name}`, githubRepo: `acme/${name}`, placement: i >= more - 3 ? '' : 'pool:team' });
  }
  if (more > 0) poolFixtures[0].projects = fixtures.projects.map((p) => p.name);
  const bridge = (window as unknown as { agentbox: { request: (method: string, path: string, body?: unknown) => Promise<unknown> } }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) => {
    if (method === 'GET' && path === '/v1/pools') return { status: 200, body: JSON.stringify(poolFixtures), contentType: 'application/json' };
    if (method === 'POST' && path === '/v1/pools/discover') return { status: 200, body: JSON.stringify({ pools: hubPoolOffers } satisfies T.HubPools), contentType: 'application/json' };
    const connecting = method === 'PUT' && /^\/v1\/pools\/([^/]+)$/.exec(path);
    if (connecting) {
      const req = (typeof body === 'string' ? JSON.parse(body) : body) as T.PoolConnectRequest;
      const added: T.Pool = { name: decodeURIComponent(connecting[1]), hub: req.hub.replace(/\/+$/, ''), hubPool: req.hubPool, projects: [], info: hubPoolOffers.find((o) => o.name === (req.hubPool ?? 'default')) };
      const at = poolFixtures.findIndex((p) => p.name === added.name);
      if (at >= 0) poolFixtures[at] = added;
      else poolFixtures.push(added);
      return { status: 200, body: JSON.stringify(added), contentType: 'application/json' };
    }
    // A project's other machines (GET /v1/projects/{project}/machines), for
    // the "Runs on" picker: a Connect computer with the project, one without
    // it, and one that is off.
    if (method === 'GET' && /^\/v1\/projects\/[^/]+\/machines$/.test(path)) {
      const project = decodeURIComponent(path.split('/')[3]);
      const machines: T.Machine[] = [
        { id: 'connect:k3d9x2m1pq', name: 'Studio Mac', hostname: 'ab-k3d9x2m1pq.useagentbox.dev', online: true, hasProject: true, project, from: 'connect', state: `reachable, has this project as ${project}` },
        { id: 'connect:z8w4n6b2rt', name: 'Home desktop', hostname: 'ab-z8w4n6b2rt.useagentbox.dev', online: true, hasProject: false, from: 'connect', state: "reachable, doesn't have this project" },
        { id: 'connect:h5c1v7l9ds', name: 'build-box', hostname: 'ab-h5c1v7l9ds.useagentbox.dev', online: false, hasProject: false, from: 'connect', error: "off, or AgentBox isn't running there", state: "off, or AgentBox isn't running there" },
      ];
      return { status: 200, body: JSON.stringify(machines), contentType: 'application/json' };
    }
    // The account's other computers, for the "Runs on" picker: one online, one
    // waiting for approval, one long offline.
    if (method === 'GET' && path === '/v1/connect/machines') {
      const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();
      const machines: T.ConnectMachine[] = [
        { id: 'k3d9x2m1pq', name: 'Studio Mac', hostname: 'ab-k3d9x2m1pq.useagentbox.dev', url: '', lastSeen: ago(1), connected: true },
        { id: 'z8w4n6b2rt', name: 'Home desktop', hostname: 'ab-z8w4n6b2rt.useagentbox.dev', url: '', lastSeen: ago(90), connected: false, approvalCode: 'QX4-7KP' },
        { id: 'h5c1v7l9ds', name: 'build-box', hostname: 'ab-h5c1v7l9ds.useagentbox.dev', url: '', lastSeen: ago(60 * 26), connected: false },
      ];
      return { status: 200, body: JSON.stringify({ machines } satisfies T.ConnectMachines), contentType: 'application/json' };
    }
    // A paired AgentBox this one pasted the link of, which a move can go to,
    // and one that can't be reached now.
    if (method === 'GET' && path === '/v1/share') return { status: 200, body: JSON.stringify(movePeers), contentType: 'application/json' };
    // The projects as seeded above, the pool's project on GitHub: the
    // daemon's answer, which the move dialog reads afresh.
    if (method === 'GET' && path === '/v1/projects' && !settingsPage && !appView) return { status: 200, body: JSON.stringify(fixtures.projects), contentType: 'application/json' };
    // Continue on another machine: the move is a job that ends a few
    // seconds later, with the agent where it was asked to go.
    const move = /^\/v1\/agents\/([^/]+)\/([^/]+)\/move$/.exec(path);
    if (move && method === 'POST') {
      const ref = `${decodeURIComponent(move[1])}/${decodeURIComponent(move[2])}`;
      const to = (body as { to?: string } | undefined)?.to ?? 'local';
      const id = `job-move-${Date.now()}`;
      movesDone.set(id, Date.now() + 3_000);
      setTimeout(() => {
        const a = fixtures.agents.find((x) => x.ref === ref);
        if (a && to.startsWith('agentbox:')) fixtures.agents.splice(fixtures.agents.indexOf(a), 1);
        else if (a) Object.assign(a, to === 'local' ? { placement: '', worktree: `/home/user/.local/share/agentbox/worktrees/${ref}`, poolRunner: undefined } : { placement: to, worktree: '/workspace' });
      }, 3_000);
      return { status: 202, body: JSON.stringify({ id, kind: 'move', target: ref, status: 'running', startedAt: new Date().toISOString() }), contentType: 'application/json' };
    }
    const job = /^\/v1\/jobs\/(job-move-\d+)$/.exec(path);
    if (job && method === 'GET') {
      const done = Date.now() >= (movesDone.get(job[1]) ?? 0);
      return { status: 200, body: JSON.stringify({ id: job[1], kind: 'move', status: done ? 'succeeded' : 'running', startedAt: new Date().toISOString() }), contentType: 'application/json' };
    }
    // agentbox pool projects add|remove, which the app no longer sends.
    const served = /^\/v1\/pools\/([^/]+)\/projects\/([^/]+)$/.exec(path);
    const target = served && poolFixtures.find((p) => p.name === decodeURIComponent(served[1]));
    if (served && target && (method === 'PUT' || method === 'DELETE')) {
      const project = decodeURIComponent(served[2]);
      target.projects = method === 'PUT' ? [...new Set([...target.projects, project])].sort() : target.projects.filter((p) => p !== project);
      return { status: 200, body: JSON.stringify(target), contentType: 'application/json' };
    }
    return inner(method, path, body);
  };
}
seedQueryClient(queryClient, fixtures);
onDevSwitch(() => seedQueryClient(queryClient, fixtures));
// No pool: none connected, as a daemon answers.
if (!pool) {
  queryClient.setQueryData(['pools'], []);
  const bridge = (window as unknown as { agentbox: { request: (method: string, path: string, body?: unknown) => Promise<unknown> } }).agentbox;
  const inner = bridge.request;
  // Nor any other computer: an object here would break the "Runs on" list.
  bridge.request = async (method, path, body) =>
    method === 'GET' && (path === '/v1/pools' || /^\/v1\/projects\/[^/]+\/machines$/.test(path))
      ? { status: 200, body: '[]', contentType: 'application/json' }
      : inner(method, path, body);
}
if (pool) {
  queryClient.setQueryData(['pools'], poolFixtures);
  // The project on GitHub, as a pool needs, in whichever project list the
  // scenario seeded last.
  const onGitHub = () =>
    queryClient.setQueryData<T.Project[]>(['projects'], (ps) => ps?.map((p) => (p.name === PROJECT ? { ...p, placement: 'pool:team', githubRepo: p.githubRepo || 'acme/agentbox' } : p)));
  onGitHub();
  setTimeout(onGitHub, 1_500);
  // Signed in to the pool's hub, which serves the pool alone: the environment
  // switcher lists it as the pool's hub, not as an AgentBox to manage.
  queryClient.setQueryData(['hubs'], [{ url: 'https://hub.acme.dev', email: 'ada@acme.dev' }]);
  queryClient.setQueryData(['hub-environments', 'https://hub.acme.dev'], []);
}
if (imageRun === 'downloading' || imageRun === 'failed') {
  const status: T.ImageStatus =
    imageRun === 'failed'
      ? { ready: false, snapshot: '', build: 'failed', job: 'job-image-build', error: 'downloading part 2 of 3: unexpected EOF', waiting: 0 }
      : imageDownloading;
  api.image = async () => status;
  queryClient.setQueryData(['image'], status);
}
if (chat === 'imagewait') {
  queryClient.setQueryData(['image'], imageDownloading);
  queryClient.setQueryData<T.AuthStatus>(['auth'], (a) => a && { ...a, claudeAccounts: [signedIn] });
  queryClient.setQueryData<T.ChatThread>(['chat', imageWaitRef], { agent: imageWaitRef, seq: 1, session: { state: 'off', tool: 'claude', options: [], commands: [] }, items: [] });
}
// The project chat's runner answers with the account it spends, "work" here.
if (usage) {
  queryClient.setQueryData<T.LeadRunners>(['chatRunners', PROJECT], { tool: 'claude', account: 'work', runners: [{ tool: 'claude', name: 'Claude Code', ready: true, installed: true }] });
}
if (defaults) seedDefaults(queryClient);
if (params.get('accounts') === '1') seedAccountUsage(queryClient);
// The project's chat can switch tool and account from its composer: Claude Code
// on two accounts with their quota, Codex, and Cursor signed out.
if (chat === 'lead') {
  const [personal, work] = claudeLimits();
  queryClient.setQueryData<T.LeadRunners>(['chatRunners', PROJECT], {
    tool: 'claude',
    account: 'personal',
    runners: [
      { tool: 'claude', name: 'Claude Code', ready: true, installed: true, accounts: [{ name: 'personal', default: true, project: true, agents: 2, limit: personal }, { name: 'work', default: false, project: true, agents: 0, limit: work }] },
      { tool: 'codex', name: 'Codex', ready: true, installed: true },
      { tool: 'opencode', name: 'OpenCode', ready: true, installed: true },
      { tool: 'cursor', name: 'Cursor', ready: false, installed: false, reason: 'Not signed in' },
    ],
  });
}
// &switch=1 with ?app=agent-99: the agent's chat switches its AI tool from
// the composer's picker, as the daemon does it (internal/chat/agentswitch.go):
// Codex is in its machine and signed in, OpenCode isn't in its machine, and a
// switch ends with the notice that hands the conversation over.
if (params.get('switch') && appView?.startsWith('agent-')) switchAgentTool(`${PROJECT}/${appView}`);
// An agent stopped on its account's limit, with the composer's accounts.
const limitedRef = `${PROJECT}/limited`;
const waitsRef = `${PROJECT}/agent-99`;
if (chat === 'waits') {
  queryClient.setQueryData(['chat', waitsRef], waitsChat(waitsRef));
  seedSignedIn(queryClient);
  queryClient.setQueryDefaults(['orgSkills'], { queryFn: () => [] });
  queryClient.setQueryData(['orgSkills', 'account', fixtures.agents.find((a) => a.ref === waitsRef)?.claudeAccount], []);
}
if (chat === 'limited') {
  const [personal, work] = claudeLimits();
  const spent = { ...personal, status: 'rejected', windows: personal.windows.map((w) => (w.name === 'five_hour' ? { ...w, utilization: 1 } : w)) };
  queryClient.setQueryData<T.LeadRunners>(['agentRunners', limitedRef], {
    tool: 'claude',
    account: 'personal',
    runners: [{ tool: 'claude', name: 'Claude Code', ready: true, installed: true, accounts: [{ name: 'personal', default: true, project: true, agents: 3, limit: spent }, { name: 'work', default: false, project: false, agents: 0, limit: work }] }],
  });
  // Signed in, on both accounts, so the composer isn't the signed-out one.
  queryClient.setQueryData<T.AuthStatus>(['auth'], (auth) => ({
    ...(auth ?? { claude: true, codex: false, opencode: false, cursor: false, gemini: false, copilot: false, codexAccounts: [], openCodeAccounts: [], cursorAccounts: [], geminiAccounts: [], copilotAccounts: [], github: false, githubAccounts: [], gitlabHosts: [] }),
    claude: true,
    claudeAccounts: [{ name: 'personal', default: true, savedAt: personal.at }, { name: 'work', default: false, savedAt: work.at }],
  }));
  // The bridge has no chat or accounts to refetch after the switch: the
  // preview's own copies, which the switch updates, stay.
  const invalidate = queryClient.invalidateQueries.bind(queryClient);
  queryClient.invalidateQueries = ((filters?: Parameters<typeof invalidate>[0]) =>
    ['chat', 'agentRunners'].includes(String(filters?.queryKey?.[0])) ? Promise.resolve() : invalidate(filters)) as typeof invalidate;
  const resumeAt = new Date(Date.now() + 3 * 3600_000).toISOString();
  const thread = asleepChat(limitedRef);
  queryClient.setQueryData<T.ChatThread>(['chat', limitedRef], { ...thread, session: { ...thread.session, state: 'ready', limited: true, limitedUntil: resumeAt, resumeAt } });
}
// Before the first render, so the chat reads it rather than the dev bridge.
if (chat === 'stopped' || chat === 'paused') queryClient.setQueryData(['chat', asleepRef], asleepChat(asleepRef));
const side = params.get('side');
const sideRef = `${PROJECT}/agent-99`;
if (side) {
  queryClient.setQueryData(['chat', sideRef], statusChat(sideRef, side !== 'before'));
  // Signed in, so the composer sends.
  seedSignedIn(queryClient);
  // Ask answers on the side after a moment, the way the daemon does; anything
  // else joins the turn as an aside.
  api.sendChat = async (_ref, text, _images, _files, extra) => {
    const intent = extra?.intent;
    const now = new Date().toISOString();
    const status = intent === 'ask' || /^(status|how'?s it going|did .* pass)\??$/i.test(text.trim());
    const item: T.ChatItem = status
      ? { id: `s-${now}`, turn: 'u1', kind: 'status', text, status: { state: 'answering', asked: intent === 'ask', asOf: new Date(Date.now() - 2 * 60_000).toISOString() }, createdAt: now, updatedAt: now }
      : { id: `a-${now}`, turn: 'u1', kind: 'aside', text, delivery: 'sent', createdAt: now, updatedAt: now };
    queryClient.setQueryData<T.ChatThread>(['chat', sideRef], (thread) => thread && { ...thread, items: [...thread.items, item] });
    if (status)
      setTimeout(() => {
        const answered: T.ChatItem = { ...item, updatedAt: new Date().toISOString(), status: { ...item.status!, state: 'answered', model: 'haiku', answer: 'It is pushing the branch to open the pull request; the webhook tests passed 6 minutes ago (as of 2 minutes ago).' } };
        queryClient.setQueryData<T.ChatThread>(['chat', sideRef], (thread) => thread && { ...thread, items: thread.items.map((it) => (it.id === item.id ? answered : it)) });
      }, 1800);
    return item;
  };
  api.sendStatusToAgent = async (_ref, id) => {
    const now = new Date().toISOString();
    const thread = queryClient.getQueryData<T.ChatThread>(['chat', sideRef])!;
    const question = thread.items.find((it) => it.id === id)!;
    const aside: T.ChatItem = { id: `a-${now}`, turn: 'u1', kind: 'aside', text: question.text, delivery: 'sent', createdAt: now, updatedAt: now };
    queryClient.setQueryData<T.ChatThread>(['chat', sideRef], {
      ...thread,
      items: [...thread.items.map((it) => (it.id === id ? { ...it, status: { ...it.status!, sentItem: aside.id } } : it)), aside],
    });
    return aside;
  };
}
if (chat === 'stream') seedStreamChat(queryClient);
// &sleep=stopped|paused, with ?app=agent-15&review=1: that agent has
// finished awaiting review and its machine is asleep, so the review card and
// the wake button share one bar.
const sleep = params.get('sleep');
if (sleep && appView?.startsWith('agent-')) {
  const sleeper = fixtures.agents.find((a) => a.ref === `${PROJECT}/${appView}`);
  if (sleeper) Object.assign(sleeper, { state: sleep === 'paused' ? 'paused' : 'stopped', interface: 'chat' });
  queryClient.setQueryData(['agents'], fixtures.agents);
  queryClient.setQueryData(['chat', `${PROJECT}/${appView}`], asleepChat(`${PROJECT}/${appView}`));
}
const artifacts = params.get('pages');
if (artifacts) {
  seedPages(queryClient);
  if (artifacts !== 'lead') queryClient.setQueryData(['chat', `${PROJECT}/${artifacts}`], { ...agent12Chat(), agent: `${PROJECT}/${artifacts}` });
}
if (params.get('people')) {
  const since = new Date().toISOString();
  const typing = params.get('people') === 'typing';
  const here: T.ProjectHere[] = [{ project: PROJECT, people: [
    { id: 'u_kelvin', name: 'KelvinBox', project: PROJECT, session: 'main', typing, since },
    { id: 'u_ana', name: 'Ana', project: PROJECT, agent: 'agent-99', tab: 'chat', since },
  ] }];
  seedHere(here);
  // The app asks again as its event stream connects: answer the same.
  const bridge = (window as unknown as { agentbox: { request: (method: string, path: string, body?: unknown) => Promise<unknown> } }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) => (method === 'GET' && path === '/v1/here' ? { status: 200, body: JSON.stringify(here), contentType: 'application/json' } : inner(method, path, body));
}
if (pulls || appView === 'pulls') queryClient.setQueryData(['pulls', PROJECT], pullRequests());
if (past || appView === 'work') seedPastAgents(queryClient);
if (home) {
  const at = new Date().toISOString();
  // author is who wrote it (T.Memory.author): the user from the app, or a
  // project's chat, which the row says quietly under its text.
  const memory = (id: string, title: string, content: string, origin: string): T.Memory => ({ id, project: '', global: true, origin, author: origin ? 'lead' : 'user', kind: 'preference', title, content, importance: 4, createdAt: at, updatedAt: at });
  queryClient.setQueryData(['projectChat', '_home'], { project: '_home', ref: '_home/lead', started: true, chat: 'running' } satisfies T.ProjectChat);
  queryClient.setQueryData(['skills', ''], []);
  queryClient.setQueryData(['chat', '_home/lead'], { ...leadChat(), agent: '_home/lead' });
  queryClient.setQueryData(['globalMemories'], [
    memory('g1', 'One agent at a time', 'In all my projects, run only one agent at a time unless I say otherwise.', ''),
    memory('g2', 'Commit style', 'Use conventional commits, and write PR titles for someone reading the changelog.', PROJECT),
    memory('g3', 'Answer in Portuguese', 'Reply in Brazilian Portuguese when I write to you in it.', ''),
  ]);
}
// Settings → Instructions: the user's global instructions, a few lines long.
queryClient.setQueryData(['instructions'], {
  text: 'Write commit messages in English, in the imperative.\nAsk me before adding a dependency.\nNever push: I review and push from my computer.',
  updatedAt: new Date(Date.now() - 3 * 86_400_000).toISOString(),
  limit: 4000,
} satisfies T.Instructions);
if (params.get('pairedLeads') === '1') {
  for (const ref of [`${PROJECT}/lead`, `${PROJECT}/lead.prod-login-500s`]) {
    queryClient.setQueryData<T.ChatThread>(['chat', ref], (thread) => {
      const base = thread ?? { ...leadChat(), agent: ref, session: { ...leadChat().session, state: 'ready' } };
      return { ...base, items: [...base.items, ...pairedLeadChats()] };
    });
  }
  chooseSession(PROJECT, 'prod-login-500s');
  queryClient.setQueryData(['share'], pairedShareStatus());
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  let share = pairedShareStatus();
  bridge.request = async (method, path, body) => {
    if (method === 'GET' && path === '/v1/share') return { status: 200, body: JSON.stringify(share), contentType: 'application/json' };
    if (method === 'PATCH' && path.startsWith('/v1/share/remotes/')) {
      const req = (typeof body === 'string' ? JSON.parse(body) : body) as T.UpdateShareRemoteRequest;
      share = { ...share, remotes: share.remotes.map((r) => ({ ...r, leadProjects: req.leadProjects ?? r.leadProjects })) };
      return { status: 200, body: JSON.stringify(share.remotes[0]), contentType: 'application/json' };
    }
    return inner(method, path, body);
  };
}
if (params.get('homeAsk') === '1' || params.get('homeAsk') === 'lead') {
  const { lead, home: homeItems } = homeAskChats(params.get('homeAsk') === 'lead');
  // The lead's session most recently active is the one asked: either the
  // project opens on.
  for (const [ref, items] of [[`${PROJECT}/lead`, lead], [`${PROJECT}/lead.prod-login-500s`, lead], ['_home/lead', homeItems]] as const) {
    queryClient.setQueryData<T.ChatThread>(['chat', ref], (thread) => {
      const base = thread ?? { ...leadChat(), agent: ref, session: { ...leadChat().session, state: 'ready' } };
      return { ...base, items: [...base.items, ...items] };
    });
  }
  chooseSession(PROJECT, 'prod-login-500s');
}
if (media === 'all') seedAllMedia(Number(params.get('scale')) || undefined, params.get('files') ?? undefined);
else if (media) seedMedia(queryClient, Number(params.get('scale')) || undefined, params.get('files') ?? undefined);
if (notify) seedNotifications(queryClient, mockMedia());
if (review || appView) seedReview(queryClient);
// &tabs=idle: nothing published either, so the lead's Evidence has nothing in it.
if (tabsScenario === 'idle') queryClient.setQueryData(['pages', PROJECT], { connector: 'hatch', artifacts: [] } satisfies T.Artifacts);
// The fixture agents' timelines (dev/timeline.ts), for the right panel's
// Timeline tab, the review's and Today.
if (appView) seedTimelines();
// &replay=1: agent-12's run played back (dev/replay.ts); &long=1, a run of
// 7,000 moments.
if (params.get('replay')) seedReplay(params.get('long') === '1');
if (appView === 'issues') seedIssues(queryClient);
// &office=1: the Office in the sidebar (lib/uiOffice.ts); ?app=office opens it.
setUiOffice(params.get('office') === '1' || appView === 'office');
// No tour plays over a scenario unless &tour= asks for one.
{
  const tour = params.get('tour');
  const all = [welcomeTour.id, ...tours.map((t) => t.id)];
  setTourState({ seen: all, dismissed: [], playing: tour ? { tours: tour.split(','), step: Number(params.get('step') ?? 0) } : null });
}
if (appView) {
  seedLeadLines(queryClient);
  seedV2(queryClient, params.get('pins'));
  // ?app=office: more projects' agents, at their desks (dev/office.ts).
  if (appView === 'office' || appView === 'cockpit' || params.get('office') === '1') seedOffice(queryClient, { typical: params.get('fleet') === 'typical' });
  // ?app=cockpit: cockpit mode on, with drawn desktops and every lead talking
  // (dev/cockpit.tsx); &cockpit=1 turns it on anywhere, &cockpit=off leaves it off.
  if ((appView === 'cockpit' && params.get('cockpit') !== 'off') || params.get('cockpit') === '1') setCockpitMode(true);
  if (appView === 'cockpit') seedCockpit(queryClient);
  // ?app=office&walk=<ref>: once the Office is up, walk to that desk (or a
  // project's lead, project/lead), and with &then=room step back to its
  // room's view, or with &then=e open it: screenshots without clicking through.
  const walk = params.get('walk');
  if (walk)
    (window as unknown as { officeHook?: (s: { walkTo(ref: string): void; overview(): void }) => void }).officeHook = (office) => {
      setTimeout(() => office.walkTo(walk), 1500);
      if (params.get('then') === 'room') setTimeout(() => office.overview(), 7000);
      // &then=e: and open what you walked to, as E does.
      if (params.get('then') === 'e') setTimeout(() => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'e' })), 6500);
    };
  // The other projects' chats, empty rather than failing.
  stubProjectChats();
  // &ios=…, after seedV2's projects: the project is an iOS one.
  if (iosScenario) queryClient.setQueryData<T.Project[]>(['projects'], (ps) => ps?.map((p) => (p.name === PROJECT ? { ...p, ios: true } : p)));
  // and an agent asks to forward ports to the Mac (agentbox ios forward).
  if (iosScenario)
    queryClient.setQueryData<T.Question[]>(['questions', PROJECT], (qs) => [
      ...(qs ?? []),
      {
        id: 'q-ios',
        project: PROJECT,
        agent: 'agent-96',
        ref: `${PROJECT}/agent-96`,
        kind: 'ios_ports',
        ports: [8081, 5236],
        question: 'To reach its Metro or API from an app in the iOS Simulator, agent-96 wants to forward ports 8081 and 5236 to your Mac’s localhost.',
        status: 'escalated',
        createdAt: new Date().toISOString(),
      },
    ]);
  setGroupIdle(params.get('groupidle') === '1');
  seedEvidence(queryClient);
  // &stale=1: idle-1 has unseen questions from agents that no longer exist.
  if (params.get('stale') === '1') {
    setNotifications(['agent-28', 'agent-29'].map((a, i) => ({ id: `stale-${a}`, kind: 'question', project: 'idle-1', agent: a, ref: `idle-1/${a}`, at: new Date(Date.now() - (i + 1) * 3600_000).toISOString(), seen: false, question: `stale-${a}`, text: 'Which account should this push to?' })), []);
  }
  // The right-hand panel's Media tab has the ?media= gallery to show, and
  // its picker the past agents.
  if (!media) seedMedia(queryClient);
  if (!past) seedPastAgents(queryClient);
  // &pip=1: the lead's picture-in-picture desktops, with agents at work (dev/pip.tsx).
  if (params.get('pip') === '1') seedPip(queryClient);
  // &pick=1, with &pip=1: agent-25's desktop is a page to pick elements on (dev/pick.tsx).
  if (params.get('pick') === '1') seedPick(queryClient);
  // Each page starts with no panel open, whatever the last one left.
  setPanel({ chats: {}, views: {}, last: {}, listFolded: false, listWidth: undefined });
  // &panelwidth=340: the panel that wide beside a lead's chat and an agent's;
  // its default widths otherwise, whatever an earlier page left.
  const panelWidth = Number(params.get('panelwidth') ?? 0);
  setPanel(panelWidth > 0 ? { width: panelWidth, agentWidth: panelWidth } : { width: panelDefault, agentWidth: undefined });
  // &panel=<view>[:<whose>]: the panel open on a view (desktop, terminal,
  // files, evidence, browser, timeline, pulls, settings) of whose (lead,
  // agent-41, past:agent-31; &whose= for all), or just open (&panel=open),
  // where it shows what it would by itself; &focus= a media item in Evidence.
  const panel = params.get('panel');
  if (panel) {
    const chat = appView.startsWith('agent-') ? `${PROJECT}/${appView}` : `${PROJECT}/lead`;
    const refOf = (whose: string | undefined) => (whose === 'lead' ? `${PROJECT}/lead` : whose?.startsWith('past:') ? `past:${PROJECT}/${whose.slice(5)}` : whose ? `${PROJECT}/${whose}` : undefined);
    const section = params.get('section') as ProjectSection | null;
    if (section) setPanel({ section });
    const [view, whose] = (panel.includes(':') ? [panel.slice(0, panel.indexOf(':')), panel.slice(panel.indexOf(':') + 1)] : [panel]) as [PanelView | 'open', string | undefined];
    const ref = refOf(whose ?? params.get('whose') ?? undefined);
    if (view === 'open') {
      if (ref) pickTarget(chat, ref);
      setPanelOpen(chat, true);
    } else {
      openPanelOn(chat, view, ref);
      const focus = params.get('focus');
      if (focus && ref) setView(chat, ref, 'evidence', focus);
    }
    const file = params.get('file');
    if (file && ref) openFile(ref, file);
  }
}
// A refetch of a lead's chat or of the skills gets what was seeded, not the
// bridge's {} for what it doesn't know: the v2 sidebar refetches leads every
// minute, and a lead with no ref took the page down.
if (appView) {
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) => {
    const lead = method === 'GET' && /^\/v1\/projects\/([^/]+)\/lead$/.exec(path);
    const seeded = lead && queryClient.getQueryData(['projectChat', decodeURIComponent(lead[1])]);
    if (seeded) return { status: 200, body: JSON.stringify(seeded), contentType: 'application/json' };
    // With &android=1, every agent's emulator has booted: Android's green dot.
    if (androidProject && method === 'GET' && /^\/v1\/agents\/[^/]+\/[^/]+\/android$/.test(path)) {
      const booted: T.AndroidStatus = { available: true, images: ['android-35'], running: true, booted: true, image: 'android-35', device: 'emulator-5554', gpu: true };
      return { status: 200, body: JSON.stringify(booted), contentType: 'application/json' };
    }
    const contextual = tabsScenario && method === 'GET' && /^\/v1\/agents\/[^/]+\/[^/]+\/(snapshots|browser|android)$/.exec(path);
    if (contextual || (tabsScenario && method === 'GET' && path.startsWith('/v1/media/counts'))) {
      const busy = tabsScenario === 'busy';
      const answers: Record<string, unknown> = {
        snapshots: busy ? [{ name: 'before-migration', createdAt: new Date(Date.now() - 3_600_000).toISOString(), head: 'a13c0ba8' }] : [],
        browser: { display: true, running: true, pages: busy ? [{ id: '1', url: 'http://localhost:3000/checkout', title: 'Checkout' }] : [{ id: '1', url: 'about:blank', title: '' }] },
        android: { available: true, images: ['android-35'], running: busy, booted: busy, gpu: true },
      };
      const counts = { total: busy ? 12 : 0, bytes: 0, kinds: {}, favorites: 0, unseen: 0, agents: [], projects: [], matching: busy ? 12 : 0 };
      return { status: 200, body: JSON.stringify(contextual ? answers[contextual[1]] : counts), contentType: 'application/json' };
    }
    if (iosScenario && method === 'GET' && /^\/v1\/agents\/[^/]+\/[^/]+\/ios$/.test(path)) {
      return { status: 200, body: JSON.stringify(iosStatus()), contentType: 'application/json' };
    }
    const answer = (await inner(method, path, body)) as { status: number; body: string };
    // The skills, and the desktops in use (unless &pip=1 says who), are lists.
    if (method === 'GET' && /\/(skills|desktops|groups)(\?|$)/.test(path) && answer.body === '{}') return { ...answer, body: '[]' };
    return answer;
  };
}
// &destroy=4000: destroying an agent takes that long, then succeeds (the
// v2 sidebar's "removing…"), and its row goes from the fixtures.
const destroyMs = Number(params.get('destroy') ?? 0);
if (destroyMs > 0) {
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) => {
    const gone = method === 'DELETE' && /^\/v1\/agents\/[^/]+\/[^/?]+\?/.exec(path);
    if (!gone) return inner(method, path, body);
    await new Promise((resolve) => setTimeout(resolve, destroyMs));
    dropDevAgent(path.split('?')[0].split('/').slice(3).map(decodeURIComponent).join('/'));
    return { status: 204, body: '', contentType: 'application/json' };
  };
}
if (imageUpdate) seedImageUpdate(queryClient);
// The whole app can open Settings from its sidebar, which needs Setup's
// checks: the bare { ready: true } the lists answer with has none.
if (settingsPage || appView) seedSettings(queryClient);
if (pool) {
  seedPlaces(queryClient);
  answerPlaces(queryClient, poolFixtures, params.get('connect') === 'linked');
}
if (params.get('signedout') === '1') seedSignedOut(queryClient);
// &leadtool=gemini: the project's chat's leads on Gemini CLI, as the daemon
// has them once it is picked (T.ChatSession.tool), with its own models.
const leadTool = params.get('leadtool');
if (leadTool) {
  const options: T.ChatOption[] = [
    { id: 'model', name: 'Model', category: 'model', type: 'select', value: 'gemini-2.5-pro', choices: [{ value: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro' }, { value: 'gemini-2.5-flash', name: 'Gemini 2.5 Flash' }] },
    ...leadOptions().filter((o) => o.id === 'mode' || o.id === 'plan'),
  ];
  const onTool = (ref: string, thread?: T.ChatThread): T.ChatThread => {
    const base = thread ?? leadChat();
    return { ...base, agent: ref, session: { ...base.session, tool: leadTool, state: 'ready', options } };
  };
  const isLead = (ref: string) => /\/lead(\.|$)/.test(ref);
  const chatOf = api.chat;
  api.chat = async (ref, page) => (isLead(ref) ? onTool(ref, await chatOf(ref, page).catch(() => undefined)) : chatOf(ref, page));
  for (const ref of [`${PROJECT}/lead`, `${PROJECT}/lead.prod-login-500s`]) queryClient.setQueryData<T.ChatThread>(['chat', ref], (thread) => onTool(ref, thread));
  // A session other than the first, whose lead is lead.<session>.
  chooseSession(PROJECT, 'prod-login-500s');
  api.chatRunners = async () => ({
    tool: leadTool,
    runners: [
      { tool: 'claude', name: 'Claude Code', ready: false, installed: true, reason: 'Not signed in' },
      { tool: 'gemini', name: 'Gemini CLI', ready: true, installed: true },
    ],
  });
}
const composer = params.get('composer')?.split(',');
if (composer) {
  const chatOf = api.chat;
  api.chat = async (ref, page) => composerChat(await chatOf(ref, page), composer);
  for (const ref of [`${PROJECT}/lead`, `${PROJECT}/agent-99`]) queryClient.setQueryData<T.ChatThread>(['chat', ref], (thread) => thread && composerChat(thread, composer));
  api.speech = async () => ({ dictation: true }) as T.SpeechStatus;
  seedSignedIn(queryClient);
}
if (appView && firstRunAt) seedFirstRun(queryClient, firstRunAt);
// After the first run, which signs in to GitHub.
if (params.get('repos') === 'signed-out') seedNoGitHub(queryClient);
if (params.get('drag')) dragBridge(queryClient, params.get('drag') === 'slow' ? 1_500 : 300);
if (params.get('enforce') === '1') { seedDefaults(queryClient); queryClient.setQueryData<T.Settings>(['settings'], (s) => s && { ...s, enforceAgentDefaults: true }); }
if (params.get('nightly') === '1') seedNightly(queryClient);
if (params.get('cache') === 'due') {
  seedCacheCard(queryClient);
  chooseSession(PROJECT, 'prod-login-500s');
}
// &notices=a,b,… with ?app=project (the lead's chat) or an agent's: those
// notices above its composer together (dev/notices.ts).
const notices = params.get('notices')?.split(',');
if (notices && appView) {
  if (appView === 'project') chooseSession(PROJECT, 'prod-login-500s');
  seedNotices(queryClient, appView === 'project' ? `${PROJECT}/lead.prod-login-500s` : `${PROJECT}/${appView}`, notices, fixtures.agents);
}
if (params.get('tabgroups')) chooseSession(PROJECT, 'main');
// ?mounted=1&session=<id>: the chat opens on that session, such as
// builds@h5c1v7l9ds, the offline computer's.
if (params.get('mounted') === '1' && params.get('session')) chooseSession(PROJECT, params.get('session')!);
if (params.get('olddaemon') === '1') seedStaleDaemon();
if (params.get('restarthold') === '1') seedRestartHold(queryClient);
// ?settle=demo: the Onboarding copy session, its work all in, settles into
// History a few seconds in, with its Undo toast.
if (appView) settleDemo(queryClient);
// After the demo's own answers, which are the agents'.
if (params.get('agents') === 'fail') {
  failingAgentsBridge();
  queryClient.removeQueries({ queryKey: ['agents'] });
}
if (chvSize) seedLinuxVM(queryClient, chvSize);
const macVZ = params.get('mac'); // 'brew' | 'driver' | 'manual' | 'nodriver' | 'ready' | null
if (macVZ) seedMacVZ(queryClient, macVZ);
if (linuxHost === 'move') {
  seedLinuxHost(queryClient, true);
  localStorage.removeItem(laterKey);
}
// Always answered (empty unless seeded): the sidebar counts what is running.
devRequests.push(runningRequest);
if (podAgent) devRequests.push(podRequest);
devRequests.push(packageCacheRequest);
if (time) devRequests.push(resourceTimeRequest(time));
if (running || podAgent) seedRunning(podAgent);
if (running) {
  if (running !== 'agent') openRunning(running === 'all' ? undefined : PROJECT);
}
if (meters) {
  const GiB = 1024 ** 3;
  queryClient.setQueryData(['usage'], { host: { cpu: 62, cores: 8, memUsed: 16.8 * GiB, memTotal: 17.8 * GiB, poolUsed: 15.5 * GiB, poolTotal: 100 * GiB, diskRead: 0, diskWrite: 0 }, agents: [] });
  queryClient.setQueryData(['claudeLimits'], []);
  seedMeterUsage(queryClient);
  if (meters === 'disk' || meters === 'disk-unmeasured') seedVMDisk(queryClient, meters === 'disk-unmeasured');
  if (meters === 'disklow') {
    queryClient.setQueryData(['disk'], {
      level: 'low',
      paused: [],
      since: '',
      message: '',
      disks: [
        {
          label: "The agents' disk, the shared caches",
          free: 14.2 * GiB,
          total: 100 * GiB,
          floor: 10 * GiB,
          level: 'low',
          advice:
            "Make it bigger in Settings, AgentBox's Linux VM, VM size, or with `agentbox vm resize --disk <size>`. Destroy agents you're done with. `agentbox package-cache --clear` and `agentbox docker-cache --clear` empty the shared caches, which fill again as agents need them.",
        },
        { label: "The VM's system disk", path: '/home/lint.linux/.local/share/agentbox', free: 15.1 * GiB, total: 19.6 * GiB, floor: 1 * GiB, level: 'ok', advice: "It holds the VM's system and AgentBox's state, and can't be made bigger." },
        { label: 'Worktrees, media', path: '/home/lint/.local/share/agentbox/worktrees', free: 420 * GiB, total: 931 * GiB, floor: 10 * GiB, level: 'ok' },
      ],
    } satisfies T.DiskGuard);
  }
}

if (settingsPage || appView) settingsBridge();
if (power) seedPower(queryClient, power, { tight: params.get('mem') === 'tight', near: params.get('claude') === 'near' });
if (power) seedMeterUsage(queryClient);
// Settings → Storage and machine shows what AgentBox takes on disk.
if (params.get('settings') === 'resources' && !power && !meters) seedMeterUsage(queryClient);
// The top bar's inbox, empty: the ?notify= scenarios show it full.
if (power || meters) setNotifications([], []);
localStorage.setItem('agentbox.topbar.detailed', topbar === 'detailed' ? '1' : '0');
const conn = params.get('conn');
seedConnection(
  conn === 'disconnected'
    ? { state: 'disconnected', error: 'connect ECONNREFUSED /home/you/.local/share/agentbox/run/agentbox.sock' }
    : conn === 'connecting'
      ? { state: 'connecting' }
      : conn === 'slow'
        ? { state: 'connecting', slow: true, error: t('web.main.daemonSlow') }
        : conn === 'starting'
          ? { state: 'connecting', starting: { since: Date.now() - 12_000, step: '' } }
          : { state: 'connected' },
);
const seededRun = power && free ? freeRun(queryClient, free) : undefined;

if (io) {
  const GiB = 1024 ** 3;
  const MiB = 1024 ** 2;
  const stalling = io !== '1';
  // What each running agent is doing: agent-12 re-reading what it had to
  // drop, the rest reading and writing a little.
  const disk: Record<string, [number, number]> = {
    'agent-12': stalling ? [118 * MiB, 4.2 * MiB] : [1.2 * MiB, 0.4 * MiB],
    'agent-96': [0.6 * MiB, 3.1 * MiB],
    'agent-99': [0, 96 * 1024],
  };
  queryClient.setQueryData(['usage'], {
    host: {
      cpu: stalling ? 48 : 21,
      cores: 16,
      memUsed: stalling ? 29.4 * GiB : 14 * GiB,
      memTotal: 31 * GiB,
      poolUsed: 180 * GiB,
      poolTotal: 400 * GiB,
      diskRead: stalling ? 142 * MiB : 2.1 * MiB,
      diskWrite: stalling ? 38 * MiB : 0.8 * MiB,
      pressure: stalling
        ? { ioSome: 61.2, ioFull: 35.4, memorySome: 27.8, memoryFull: 19.1, stalling: true }
        : { ioSome: 1.4, ioFull: 0.3, memorySome: 0, memoryFull: 0, stalling: false },
    },
    agents: fixtures.agents
      .filter((a) => a.state === 'running')
      .map((a, i) => {
        const [diskRead, diskWrite] = disk[a.name] ?? [0, 0];
        return { ref: a.ref, state: 'running', cpu: [142, 38, 9, 71][i % 4], memory: [6.1, 2.4, 0.9, 3.3][i % 4] * GiB, processes: 40 + i, diskRead, diskWrite };
      }),
  } satisfies T.Usage);
  // Moving CPU for every running agent the sidebar lists, so its graphs have something to draw.
  setInterval(() => {
    const u = queryClient.getQueryData<T.Usage>(['usage']);
    const running = (queryClient.getQueryData<T.Agent[]>(['agents']) ?? []).filter((a) => a.state === 'running');
    if (!u) return;
    queryClient.setQueryData(['usage'], {
      ...u,
      agents: running.map((a, i) => ({ ref: a.ref, state: 'running', cpu: [142, 38, 9, 71][i % 4] * (0.6 + 0.8 * Math.abs(Math.sin(Date.now() / 3000 + i))), memory: [6.1, 2.4, 0.9, 3.3][i % 4] * GiB, processes: 40 + i, diskRead: 0.4 * MiB * (i % 3), diskWrite: 96 * 1024 })),
    });
  }, 1500);
  queryClient.setQueryData(['claudeLimits'], []);
  queryClient.setQueryData(['diff', `${PROJECT}/agent-12`], '');
  queryClient.setQueryData(['agentEvents', PROJECT], []);
}

// ?account=work puts the project, and its Claude Code agents, on that account,
// as creating them under a project with its own account does, with both
// accounts' readings below.
const account = params.get('account');
if (usage || account) {
  const at = new Date(Date.now() - 12 * 60_000).toISOString();
  const resets = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString();
  queryClient.setQueryData(['claudeLimits'], [
    { account: 'default', default: true, at, status: 'allowed', windows: [
      { name: 'five_hour', label: '5-hour', utilization: 0.23, resetsAt: resets(3) },
      { name: 'seven_day', label: 'Weekly', utilization: 0.41, resetsAt: resets(80) },
    ] },
    { account: 'work', default: false, at, status: 'allowed_warning', windows: [
      { name: 'five_hour', label: '5-hour', utilization: 0.88, resetsAt: resets(0.8) },
      { name: 'seven_day', label: 'Weekly', utilization: 0.52, resetsAt: resets(40) },
    ] },
  ] satisfies T.ClaudeLimit[]);
  // Codex: the default account (the pill says "Codex") and "atlan" (it says "atlan").
  queryClient.setQueryData(['codexLimits'], [
    { tool: 'codex', account: 'default', default: true, at, status: 'allowed', windows: [
      { name: 'five_hour', label: '5-hour', utilization: 0.31, resetsAt: resets(2) },
      { name: 'seven_day', label: 'Weekly', utilization: 0.18, resetsAt: resets(90) },
    ] },
    { tool: 'codex', account: 'atlan', default: false, at, status: 'allowed', windows: [
      { name: 'five_hour', label: '5-hour', utilization: 0.54, resetsAt: resets(1.5) },
      { name: 'seven_day', label: 'Weekly', utilization: 0.27, resetsAt: resets(60) },
    ] },
  ] satisfies T.ClaudeLimit[]);
  queryClient.setQueryData<T.Agent[]>(['agents'], (as) => as?.map((a) => (a.ref === `${PROJECT}/agent-98` ? { ...a, codexAccount: 'atlan' } : a)));
}

if (account) {
  queryClient.setQueryData<T.Project[]>(['projects'], (ps) => ps?.map((p) => (p.name === PROJECT ? { ...p, claudeAccount: account } : p)));
  queryClient.setQueryData<T.Agent[]>(['agents'], (as) => as?.map((a) => (a.project === PROJECT && a.ai === 'claude' ? { ...a, claudeAccount: account } : a)));
}

// UsagePreview stands the top bar up once per kind of view, so each one's
// meter can be compared, and hovered for its tooltip.
function UsagePreview() {
  const views: [string, View][] = [
    ['Home', { kind: 'home' }],
    [`Project ${PROJECT}, on "work"`, { kind: 'project', project: PROJECT }],
    ['Claude agent-99, on "work"', { kind: 'agent', ref: `${PROJECT}/agent-99` }],
    ['Codex agent-96: nothing known, no meter', { kind: 'agent', ref: `${PROJECT}/agent-96` }],
    ['Codex agent-98, on "atlan"', { kind: 'agent', ref: `${PROJECT}/agent-98` }],
    ['Codex agent-37, on the default account', { kind: 'agent', ref: `${PROJECT}/agent-37` }],
  ];
  return (
    <div style={{ minHeight: '100vh', background: 'var(--color-ink)', font: '13px var(--font-sans)' }}>
      {views.map(([label, v]) => (
        <section key={label} data-usage-view={v.kind === 'agent' ? v.ref.split('/')[1] : v.kind}>
          <h3 style={{ padding: '14px 20px 4px', color: 'var(--ab-subtle)', textTransform: 'uppercase', letterSpacing: '0.08em', fontSize: 11 }}>{label}</h3>
          <TopBar view={v} onSelect={() => {}} onOpenNav={() => {}} />
        </section>
      ))}
    </div>
  );
}

// SeededFreeRun is Free resources' dialog held in one phase (?free=), which
// the top bar only reaches by running one: its agents as the phase left them.
function SeededFreeRun({ run }: { run: FreeRun }) {
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  return <FreeResourcesDialog open onOpenChange={() => {}} run={run} agents={agents.data ?? []} onConfirm={() => {}} onStartAgain={() => {}} starting={false} />;
}

// AvatarRow is one mood's row of avatars: each AI tool at the rail's 40px
// and blown up.
function AvatarRow({ mood, big = true }: { mood: Mood; big?: boolean }) {
  return (
    <div style={{ display: 'flex', alignItems: 'end', gap: 28 }}>
      {['claude', 'codex', 'opencode', 'cursor', 'gemini', 'copilot', 'none'].map((ai) => (
        <figure key={ai} style={{ display: 'grid', justifyItems: 'center', gap: 10 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
            <AgentAvatar ai={ai} mood={mood} state={moodState[mood]} seed={`${ai}-${mood}`} />
            {big && <AgentAvatar ai={ai} mood={mood} state={moodState[mood]} seed={`${ai}-${mood}`} className="size-28 rounded-3xl" />}
          </div>
          <figcaption style={{ fontSize: 11.5 }}>{aiLabel(ai)}</figcaption>
        </figure>
      ))}
    </div>
  );
}

// AvatarTransition walks the moods on a timer, to watch the poses ease from
// one to the next. window.avatarMood(mood) takes over from the timer, so a
// script can set a mood and step the transition it starts.
function AvatarTransition() {
  const [mood, setMood] = useState<Mood>('working');
  const [walking, setWalking] = useState(true);
  useEffect(() => {
    (window as unknown as { avatarMood: (m: Mood) => void }).avatarMood = (m) => {
      setWalking(false);
      setMood(m);
    };
  }, []);
  useEffect(() => {
    if (!walking) return;
    const timer = setTimeout(() => setMood(moods[(moods.indexOf(mood) + 1) % moods.length]), 2500);
    return () => clearTimeout(timer);
  }, [mood, walking]);
  return (
    <section data-avatars="transition">
      <h3 style={{ marginBottom: 12, color: 'var(--ab-subtle)', textTransform: 'uppercase', letterSpacing: '0.08em', fontSize: 11 }}>{mood}</h3>
      <AvatarRow mood={mood} />
    </section>
  );
}

const Concepts = lazy(() => import('./concepts').then((m) => ({ default: m.Concepts })));

function Preview() {
  if (concept) return <Suspense fallback={null}><Concepts which={concept} /></Suspense>;
  if (github) return <GitHubPreview />;
  if (usage) return <UsagePreview />;
  if (notify) return <NotificationsPreview scenario={notify} />;
  if (whatsNew) return <WhatsNewDialog open onOpenChange={() => {}} version={params.get('version') ?? 'preview'} since={params.get('since') ?? undefined} />;
  if (newAgent) return <NewAgentDialog project={PROJECT} onClose={() => {}} onCreated={() => {}} />;
  if (addProject === 'existing' || addProject === 'new' || addProject === 'clone')
    return <AddProjectDialog open initialMode={addProject} onOpenChange={() => {}} onAdded={() => {}} onOpenSetup={() => {}} />;
  if (moveAgent) return <MoveAgentDialog agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!} open onOpenChange={() => {}} />;

  if (power) {
    return (
      <div style={{ minHeight: '100vh', background: 'var(--color-ink)', font: '13px var(--font-sans)' }} data-preview-power={power}>
        <TopBar view={{ kind: 'home' }} onSelect={() => {}} onOpenNav={() => {}} />
        {seededRun && <SeededFreeRun run={seededRun} />}
      </div>
    );
  }

  if (meters) {
    return (
      <div style={{ minHeight: '100vh', background: 'var(--color-ink)', font: '13px var(--font-sans)' }}>
        <TopBar view={{ kind: 'home' }} onSelect={() => {}} onOpenNav={() => {}} />
      </div>
    );
  }

  if (home) {
    return (
      <div style={{ height: '100vh', font: '13px var(--font-sans)' }}>
        <HomeChatPanel home={{ dashboard: <DashboardPanel onSelect={() => {}} overview={<HomeStatusV2 onSelect={() => {}} onAddProject={() => {}} onNewAgent={() => {}} />} />, onDashboard: false, onTab: () => {} }} />
      </div>
    );
  }

  if (past) return <PastAgentsPreview />;

  if (pulls) {
    return (
      <div style={{ maxWidth: 420, padding: 24, font: '13px var(--font-sans)' }}>
        <PullRequestsPanel project={PROJECT} onSelect={() => {}} onOpenAccount={() => {}} />
      </div>
    );
  }

  if (media === 'all') {
    return (
      <div style={{ height: '100vh', font: '13px var(--font-sans)' }}>
        <MaybeBench scope={{}}>
          <MediaView heading onSelect={() => {}} />
        </MaybeBench>
      </div>
    );
  }

  if (media === 'agent') {
    return (
      <div style={{ height: '100vh', font: '13px var(--font-sans)' }}>
        <MaybeBench scope={{ project: PROJECT, agent: 'agent-12' }}>
          <MediaView agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-12`)!} onAskLead={() => {}} />
        </MaybeBench>
      </div>
    );
  }

  if (tokens === '1') {
    return (
      <div style={{ maxWidth: 960, padding: 24, font: '13px var(--font-sans)' }}>
        <TokensPanel project={PROJECT} onOpenAgent={() => {}} />
      </div>
    );
  }

  if (tokens === 'agent') {
    return (
      <div style={{ maxWidth: 640, padding: 24, font: '13px var(--font-sans)' }}>
        <AgentTokensCard agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!} />
      </div>
    );
  }

  if (overview) {
    const agent = fixtures.agents.find((a) => a.ref === `${PROJECT}/${overview}`)!;
    return (
      <div style={{ height: '100vh', background: 'var(--color-ink)' }}>
        <OverviewTab agent={agent} />
      </div>
    );
  }

  if (io) {
    const agent = fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-12`)!;
    return (
      <div data-preview-io style={{ display: 'flex', flexDirection: 'column', height: '100vh', width: '100vw', background: 'var(--color-ink)' }}>
        <TopBar view={io === 'agent' ? { kind: 'agent', ref: agent.ref } : { kind: 'home' }} onSelect={() => {}} onOpenNav={() => {}} />
        <div style={{ display: 'flex', flex: 1, minHeight: 0 }}>
          <div style={{ flex: 1, minWidth: 0 }}>
            {io === 'agent' ? <OverviewTab agent={agent} /> : <HomeView onSelect={() => {}} onAddProject={() => {}} onNewAgent={() => {}} />}
          </div>
        </div>
      </div>
    );
  }

  if (linuxHost === 'move') return <LinuxHomePreview />;

  if (imageUpdate || settingsPage || chvSize) {
    return (
      <div style={{ height: '100vh' }}>
        <SettingsView />
      </div>
    );
  }

  if (defaults) {
    return (
      <div style={{ maxWidth: 720, padding: 24, font: '13px var(--font-sans)' }} className="grid gap-3">
        <SettingsGroup title="Lead">
          <DefaultModel role="lead" />
          <DefaultContextWindow role="lead" />
        </SettingsGroup>
        <SettingsGroup title="New agents">
          <DefaultModel role="agents" />
          <DefaultContextWindow role="agents" />
        </SettingsGroup>
      </div>
    );
  }

  if (accounts) {
    // Alone: a rename refetches projects and agents, which the dev bridge
    // answers with nothing, so the sidebar and rail would have none to show.
    return (
      <div style={{ maxWidth: 720, padding: 24, font: '13px var(--font-sans)' }}>
        <ClaudeAccounts
          accounts={[
            { name: 'default', default: true, savedAt: '2026-08-01T10:00:00Z', valid: 'valid' },
            { name: 'work', default: false, savedAt: '2026-09-12T10:00:00Z' },
          ]}
        />
      </div>
    );
  }

  return (
    <div style={{ display: 'flex', height: '100vh', width: '100vw' }}>
      <SidebarV2 view={{ kind: 'project', project: PROJECT }} onSelect={() => {}} onAddProject={() => {}} onNewAgent={() => {}} />
      <div style={{ flex: 1, minWidth: 0, background: 'var(--color-ink)', color: 'var(--color-zinc-600)', padding: 24, font: '13px var(--font-sans)' }}>
        {avatars === 'transition' ? (
          <AvatarTransition />
        ) : avatars ? (
          <div style={{ display: 'grid', gap: 28 }}>
            {moods
              .filter((m) => avatars === 'all' || avatars === m)
              .map((m) => (
                <section key={m} data-avatars={m}>
                  <h3 style={{ marginBottom: 12, color: 'var(--ab-subtle)', textTransform: 'uppercase', letterSpacing: '0.08em', fontSize: 11 }}>{m}</h3>
                  <AvatarRow mood={m} big={avatars !== 'all'} />
                </section>
              ))}
          </div>
        ) : chat === 'imagewait' ? (
          <div style={{ height: '100%', margin: -24 }} data-image-wait-preview>
            <ChatTab agent={fixtures.agents.find((a) => a.ref === imageWaitRef)!} starting={false} autoStart={false} onStart={() => {}} />
          </div>
        ) : chat === 'waits' ? (
          <div style={{ height: '100%', margin: -24 }}>
            <ChatTab agent={{ ...fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!, ref: waitsRef, state: 'running', ai: 'claude' }} starting={false} onStart={() => {}} autoStart={false} />
          </div>
        ) : chat === 'limited' ? (
          <div style={{ height: '100%', margin: -24 }}>
            <LimitedChatPreview agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!} />
          </div>
        ) : chat === 'stopped' || chat === 'paused' ? (
          <div style={{ height: '100%', margin: -24 }}>
            <AsleepChatPreview state={chat} agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/agent-99`)!} />
          </div>
        ) : chat === 'rich' && params.get('wide') ? (
          // The chat's own scroller and column, to see the blocks break out of the
          // text; &files=1 beside a 340px panel, as with the Files panel open.
          <div style={{ display: 'flex', height: '100%', margin: -24 }} data-rich-preview>
            <div className="chat-scroller" style={{ flex: 1, minWidth: 0, overflowY: 'auto' }}>
              <div className="mx-auto w-full max-w-4xl px-4 pt-6 md:px-6">
                <Timeline agent={{ ...fixtures.agents[0], ref: `${PROJECT}/lead`, name: 'lead' }} thread={richChat()} />
              </div>
            </div>
            {params.get('files') && <div style={{ width: 340, flexShrink: 0, borderLeft: '1px solid var(--ab-line)' }} />}
          </div>
        ) : chat === 'audio' ? (
          <div style={{ maxWidth: params.get('wide') ? 720 : 340 }} data-audio-preview>
            <Timeline agent={{ ...fixtures.agents[0], ref: `${PROJECT}/lead`, name: 'lead' }} thread={audioChat()} />
          </div>
        ) : chat === 'rich' ? (
          <div style={{ maxWidth: params.get('narrow') ? 340 : 720 }} data-rich-preview>
            <Timeline agent={{ ...fixtures.agents[0], ref: `${PROJECT}/lead`, name: 'lead' }} thread={richChat()} />
          </div>
        ) : chat === 'richstream' ? (
          <div style={{ maxWidth: 720 }} data-rich-preview>
            <Markdown rich streaming={params.get('done') ? false : true} text={richStreamText(params.get('tall') ? 'tall' : 'open')} />
          </div>
        ) : chat === 'stream' ? (
          <StreamPreview queryClient={queryClient} agent={fixtures.agents.find((a) => a.ref === streamRef)!} />
        ) : chat === 'thinking' ? (
          <div style={{ maxWidth: 720 }}>
            <Timeline agent={{ ...fixtures.agents[0], ref: `${PROJECT}/lead`, name: 'lead' }} thread={thinkingThread(params.get('phase') ?? 'live')} />
          </div>
        ) : chat === 'compaction' ? (
          <div style={{ maxWidth: 720 }}>
            <Timeline agent={{ ...fixtures.agents[0], ref: `${PROJECT}/lead`, name: 'lead' }} thread={compactionThread()} />
          </div>
        ) : chat === 'continued' ? (
          <div style={{ maxWidth: 720 }}>
            <Timeline agent={fixtures.agents[0]} thread={continuedThread()} />
          </div>
        ) : chat === 'awaiting' || chat === 'untracked' ? (
          <div style={{ height: '100%', margin: -24 }}>
            {/* The status AgentView puts in its tab bar, and its chat menu. */}
            <div className="flex h-11 items-center justify-end gap-3 border-b border-line px-4">
              <ChatStatus agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/${chat === 'awaiting' ? 'agent-41' : 'agent-97'}`)!} />
              <ChatMenu agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/${chat === 'awaiting' ? 'agent-41' : 'agent-97'}`)!} />
            </div>
            <ChatTab agent={fixtures.agents.find((a) => a.ref === `${PROJECT}/${chat === 'awaiting' ? 'agent-41' : 'agent-97'}`)!} starting={false} autoStart={false} onStart={() => {}} />
          </div>
        ) : artifacts ? (
          <div style={{ height: '100%', margin: -24 }}>
            <ChatTab
              agent={
                artifacts === 'lead'
                  ? leadAgentFrom(fixtures.projects.find((p) => p.name === PROJECT)!, { ref: `${PROJECT}/lead`, started: true } as T.ProjectChat)
                  : fixtures.agents.find((a) => a.ref === `${PROJECT}/${artifacts}`)!
              }
              starting={false}
              autoStart={false}
              onStart={() => {}}
            />
          </div>
        ) : side ? (
          <div style={{ height: '100%', margin: -24 }}>
            <ChatTab agent={fixtures.agents.find((a) => a.ref === sideRef)!} starting={false} autoStart={false} onStart={() => {}} />
          </div>
        ) : chat === 'lead' ? (
          <div style={{ height: '100%', margin: -24 }}>
            <ChatTab
              agent={leadAgentFrom(fixtures.projects.find((p) => p.name === PROJECT)!, { ref: `${PROJECT}/lead`, started: true } as T.ProjectChat)}
              starting={false}
              autoStart={false}
              onStart={() => {}}
            />
          </div>
        ) : chatAgent ? (
          <div className="mx-auto max-w-3xl px-2 pt-2">
            <Timeline agent={chatAgent} thread={agent12Chat()} />
          </div>
        ) : vm === 'resize' ? (
          <div style={{ maxWidth: 720 }}>
            <VMSize
              busy={false}
              vm={{
                lima: '/opt/homebrew/bin/limactl',
                name: 'agentbox',
                exists: true,
                status: 'Running',
                cpus: 4,
                memory: 8 * 1024 ** 3,
                disk: 100 * 1024 ** 3,
                limits: { minCpus: 2, maxCpus: 10, minMemory: 4 * 1024 ** 3, maxMemory: 14 * 1024 ** 3 },
              }}
            />
          </div>
        ) : vm ? (
          <VMSetup
            vm={
              vm === 'lima'
                ? { lima: '', name: 'agentbox', exists: false, problem: "AgentBox runs in a Linux VM made with Lima, which isn't on this Mac yet: agentbox vm init downloads it (Lima 2.2.1)" }
                : vm === 'vz'
                  ? { driver: 'vz', lima: '', name: 'agentbox', exists: true, status: 'Stopped', cpus: 4, memory: 8 * 1024 ** 3 }
                  : {
                      lima: '/opt/homebrew/bin/limactl',
                      name: 'agentbox',
                      exists: false,
                      problem: "AgentBox's Linux VM isn't set up: run agentbox vm init",
                      krunkit:
                        vm === 'krunkit'
                          ? { available: true }
                          : vm === 'nokrunkit'
                            ? { available: false, missing: 'krunkit' }
                            : vm === 'brew'
                              ? { available: false, missing: 'krunkit', brew: true }
                              : vm === 'brewdriver'
                                ? { available: false, missing: 'driver', brew: true }
                                : vm === 'nodriver'
                                  ? { available: false, missing: 'driver' }
                                  : undefined,
                    }
            }
          />
        ) : (
          'A standing preview of the sidebar beside wide content — see the comment at the top of preview.tsx for the URL params that drive it.'
        )}
      </div>
    </div>
  );
}

// LimitedChatPreview moves its agent to another account the way the daemon
// does: the limit clears and the turn carries on, saying so in a notice.
function LimitedChatPreview({ agent }: { agent: T.Agent }) {
  useEffect(() => {
    api.setAgentRunner = async (_ref, req) => {
      await new Promise((resolve) => setTimeout(resolve, 800));
      const now = new Date().toISOString();
      const notice: T.ChatItem = {
        id: `moved-${now}`,
        turn: 's3',
        kind: 'notice',
        text: `This chat moved to the Claude Code account "${req.account}": Claude Code restarts on it, resumes this conversation and carries on without waiting for the old account's limit.`,
        createdAt: now,
        updatedAt: now,
      };
      const before = queryClient.getQueryData<T.ChatThread>(['chat', limitedRef]);
      const session: T.ChatSession = before ? { ...before.session, limited: false, limitedUntil: undefined, resumeAt: undefined } : { state: 'ready', tool: 'claude', options: [], commands: [] };
      if (before) queryClient.setQueryData<T.ChatThread>(['chat', limitedRef], { ...before, session, items: [...before.items, notice] });
      queryClient.setQueryData<T.LeadRunners>(['agentRunners', limitedRef], (r) => r && { ...r, account: req.account });
      return session;
    };
  }, []);
  return <ChatTab agent={{ ...agent, ref: limitedRef, name: 'agent-97', title: 'Add a dark mode toggle', state: 'running', ai: 'claude', claudeAccount: 'personal' }} starting={false} onStart={() => {}} autoStart={false} />;
}

// AsleepChatPreview wakes its agent the way the daemon does: Start, or a
// message sent, runs it after a moment, and the message joins the chat.
function AsleepChatPreview({ state: initial, agent }: { state: 'stopped' | 'paused'; agent: T.Agent }) {
  const [state, setState] = useState<string>(initial);
  const [starting, setStarting] = useState(false);
  useEffect(() => {
    api.sendChat = async (_ref, text) => {
      await new Promise((resolve) => setTimeout(resolve, 1500));
      setState('running');
      const now = new Date().toISOString();
      const item: T.ChatItem = { id: `sent-${now}`, turn: `sent-${now}`, kind: 'user', text, createdAt: now, updatedAt: now };
      queryClient.setQueryData<T.ChatThread>(['chat', asleepRef], (thread) => thread && { ...thread, items: [...thread.items, item] });
      return item;
    };
  }, []);
  const onStart = () => {
    setStarting(true);
    setTimeout(() => {
      setStarting(false);
      setState('running');
    }, 1500);
  };
  return <ChatTab agent={{ ...agent, ref: asleepRef, name: 'agent-97', title: 'Add a dark mode toggle', state }} starting={starting} autoStart={false} onStart={onStart} />;
}

// GitHubPreview reads the project and the accounts through their queries, so
// a pick or a rename shows what the dev bridge answered once they refetch.
function GitHubPreview() {
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const auth = useQuery({ queryKey: ['auth'], queryFn: api.auth });
  const project = projects.data?.find((p) => p.name === PROJECT);
  return (
    <div style={{ maxWidth: 720, padding: 24, font: '13px var(--font-sans)', display: 'grid', gap: 24 }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
        <span className="text-ui text-muted">GitHub account</span>
        {project && <GitHubAccountPicker project={project} />}
      </div>
      <GitHubAccounts accounts={auth.data?.githubAccounts ?? []} />
    </div>
  );
}

// orgSkillsFixture is what ?orgskills=1 has the Claude organization of the
// "work" account provision (GET /v1/org-skills).
function orgSkillsFixture(): T.OrgSkill[] {
  const at = new Date(Date.now() - 3 * 86400_000).toISOString();
  const skill = (name: string, description: string, body: string, userInvocable = true): T.OrgSkill => ({
    name,
    description,
    accounts: ['work'],
    userInvocable,
    fileCount: 2,
    size: 2400 + body.length,
    updatedAt: at,
    content: `---\nname: ${name}\ndescription: ${description}\n---\n\n${body}\n`,
  });
  return [
    skill('brand-voice', 'Write in the company’s voice: product names, tone and the words we never use. Use for any customer-facing text.', '# Brand voice\n\nCheck every sentence against `glossary.md` before you hand text back.'),
    skill('incident-report', 'Turn an incident’s timeline into the post-mortem template the on-call team files in Confluence.', '# Incident report\n\n1. Collect the timeline.\n2. Fill in `template.md`.'),
    skill('security-checklist', 'The organization’s security review checklist, for any change touching auth, secrets or user data.', '# Security checklist\n\nGo through each item in order.', false),
  ];
}

// settingsBridge answers what Settings polls and the dev bridge would answer
// with a bare {}: the phone's LAN status, off and unpaired, and the lists of
// skills, connectors and memories, empty.
function settingsBridge(): void {
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  const answer = (value: unknown) => ({ status: 200, body: JSON.stringify(value), contentType: 'application/json' });
  let lan: T.LANStatus = { enabled: false, port: 7780, listening: false, urls: [], tunnel: { enabled: false, mode: 'quick', named: false, state: 'off', origin: 'http://localhost:7781' }, phones: [] };
  const phone = params.get('tunnel');
  const hub = phone === 'hub' || phone === 'tailscale' ? 'https://hub.agentbox.dev' : undefined;
  // What the tunnel runs on in each mode, once it's up.
  const tunnelURL: Record<string, string> = {
    hub: phone === 'tailscale' ? 'https://agentbox-vps-3fa9c0.tail1234.ts.net/' : 'https://3fa9c0e1d2b4a5968778695a.agentbox.dev/',
    quick: 'https://quiet-river-1234.trycloudflare.com/',
    named: 'https://chat.example.com/',
  };
  const withMode = (mode: string): T.LANStatus => ({
    ...lan,
    urls: [tunnelURL[mode], 'http://192.168.1.20:7780/'],
    tunnel: {
      ...lan.tunnel,
      mode,
      named: mode === 'named',
      hostname: mode === 'quick' ? undefined : phone === 'tailscale' && mode === 'hub' ? 'agentbox-vps-3fa9c0' : new URL(tunnelURL[mode]).hostname,
      url: tunnelURL[mode],
      ...(phone === 'tailscale' && mode === 'hub' ? { transport: 'tailscale', tailnet: 'example.com' } : { transport: undefined, tailnet: undefined }),
    },
  });
  if (params.get('phones') === 'long') {
    // A phone seen from a full-length IPv6 address, which has no spaces to wrap at.
    lan = { ...lan, enabled: true, listening: true, urls: ['http://192.168.1.20:7780/'], phones: [{ id: 'p1', name: 'Pixel 9 Pro', paired: '2026-10-20T12:00:00Z', lastSeen: '2026-11-01T18:30:00Z', lastAddr: '2804:14d:5c81:4a2f:9d3e:b7ff:fe21:6c4a%wlp3s0', scopes: ['read', 'chat', 'answer', 'merge'] }] };
  }
  if (phone) {
    lan = { ...lan, enabled: true, listening: true, tunnel: { ...lan.tunnel, enabled: true, state: 'running', hub, namedHostname: 'chat.example.com' } };
    lan = withMode(hub ? 'hub' : 'quick');
  }
  const exe = 'C:\\Users\\ana\\AppData\\Local\\Programs\\AgentBox\\resources\\bin\\agentbox.exe';
  if (params.get('lan') === 'windows') {
    lan = {
      ...lan,
      enabled: true,
      listening: true,
      urls: ['http://192.168.1.20:7780/'],
      warning: `Windows Firewall may turn phones away on this private network: allow agentbox.exe when Windows asks, or in Windows Security → Firewall & network protection → Allow an app through firewall, or run in a terminal as administrator: netsh advfirewall firewall add rule name="AgentBox phones" dir=in action=allow protocol=TCP localport=7780 program="${exe}"`,
      webVersion: '0.17.0',
    };
  } else if (params.get('lan') === 'server') {
    // An AgentBox server's phones come through its hub (internal/daemon/lan.go's PhoneURL).
    lan = { ...lan, enabled: true, listening: true, urls: ['https://agentbox.example.com/phone/'], webVersion: '0.17.0' };
  } else if (params.get('lan') === 'unreached') {
    lan = { ...lan, enabled: true, error: "phones can't reach AgentBox's VM on Windows yet: this works on Linux for now", webVersion: '0.17.0' };
  }
  // Settings → Other apps: through a hub by default; `apps=nohub` with none,
  // an app paired on this computer and one through a quick tunnel.
  const mcpTunnelOn: T.MCPTunnel = { enabled: true, mode: 'quick', state: 'running', url: 'https://quiet-river-1234.trycloudflare.com/mcp' };
  let mcpApps: T.MCPPairings =
    params.get('apps') === 'nohub'
      ? {
          available: false,
          reason: 'no-hub',
          local: { port: 7782, url: 'http://127.0.0.1:7782/mcp', listening: true },
          tunnel: mcpTunnelOn,
          pairings: [
            { id: 'm1', label: 'Claude Code', client: 'claude-code', access: 'full', projects: [], createdAt: '2026-11-21T10:00:00Z', lastUsedAt: '2026-11-23T09:12:00Z', route: 'local' },
            { id: 'm2', label: 'Cursor on my laptop', client: 'cursor', access: 'read', projects: ['agentbox'], createdAt: '2026-11-22T15:00:00Z', route: 'tunnel' },
          ],
        }
      : {
          available: true,
          hub: 'hub.example.com',
          url: 'https://hub.example.com/mcp/abc',
          local: { port: 7782, url: 'http://127.0.0.1:7782/mcp', listening: false },
          tunnel: { enabled: false, mode: 'quick', state: 'off' },
          pairings: [
            { id: 'm1', label: 'Claude', client: 'claude', access: 'chat', projects: [], createdAt: '2026-11-01T10:00:00Z', lastUsedAt: '2026-11-09T18:30:00Z', apps: ['Claude'], route: 'hub' },
            { id: 'm2', label: 'Poke on my phone', client: 'poke', access: 'read', projects: ['agentbox'], createdAt: '2026-11-05T10:00:00Z', route: 'hub' },
          ],
        };
  const connectOffline = params.get('connect') === 'offline';
  const connectMode = connectOffline ? 'linked' : params.get('connect');
  const soon = new Date(Date.now() + 9 * 60_000).toISOString();
  const connectStatus: T.ConnectStatus = {
    linked: connectMode === 'linked',
    service: 'https://connect.useagentbox.dev',
    services: ['https://connect.useagentbox.dev', 'https://hub.example.com/connect'],
    tunnel: connectMode === 'linked' ? 'running' : 'off',
    requireApproval: connectMode === 'linked',
    pending: connectMode === 'linked' ? [{ code: 'K7M-3QX', name: 'Pixel 9', key: 'p9', expires: soon }] : [],
    approved: connectMode === 'linked' ? [{ key: 'mb', name: 'MacBook Air', approved: '2026-12-10T12:00:00Z' }] : [],
    ...(connectMode === 'linked'
      ? {
          account: { id: 'acct_1', email: 'ana@example.com', name: 'Ana Souza' },
          machineId: 'k3x9w2m7qa',
          hostname: 'ab-k3x9w2m7qa.useagentbox.dev',
          url: 'https://ab-k3x9w2m7qa.useagentbox.dev',
        }
      : {}),
    ...(connectMode === 'link'
      ? { link: { userCode: 'BCDF-GHJK', verificationUri: 'https://connect.useagentbox.dev/link?code=BCDF-GHJK', expires: soon } }
      : {}),
  };
  // The lists Skills, Connectors, Memory and a project's accounts and
  // credentials read, empty.
  const lists = /^\/v1\/(skills|connectors|global\/memory\/memories|limits)(\?|$)|^\/v1\/projects\/[^/]+\/(skills|connectors|credentials)(\?|$)/;
  const share = params.get('share') === 'many' || params.get('share') === 'none' ? shareFixture(inner, queryClient, params.get('share') === 'none') : null;
  bridge.request = async (method, path, body) => {
    if (method === 'GET' && /^\/v1\/org-skills(\?|$)/.test(path)) return answer(params.get('orgskills') ? orgSkillsFixture() : []);
    const shared = share && (await share(method, path, body));
    if (shared) return shared;
    if (method === 'GET' && /^\/v1\/usage(\?|$)/.test(path) && queryClient.getQueryData(['usage'])) return answer(queryClient.getQueryData(['usage']));
    if (method === 'GET' && path === '/v1/lan') return answer(lan);
    if (method === 'GET' && /^\/v1\/projects\/[^/]+\/pr-steering$/.test(path)) return answer({ on: false, prefix: '@agentbox', watching: false, users: [], own: [] } satisfies T.PRSteering);
    if (method === 'GET' && path === '/v1/connect') return answer(connectStatus);
    if (method === 'GET' && path === '/v1/connect/deletion') return answer({ url: 'https://connect.useagentbox.dev/delete-account?account=acct_1' } satisfies T.ConnectDeletion);
    // A project's other machines (GET /v1/projects/{project}/machines), for
    // the "Runs on" picker: a Connect computer with the project, one without
    // it, and one that is off.
    if (method === 'GET' && /^\/v1\/projects\/[^/]+\/machines$/.test(path)) {
      const project = decodeURIComponent(path.split('/')[3]);
      const machines: T.Machine[] = [
        { id: 'connect:k3d9x2m1pq', name: 'Studio Mac', hostname: 'ab-k3d9x2m1pq.useagentbox.dev', online: true, hasProject: true, project, from: 'connect', state: `reachable, has this project as ${project}` },
        { id: 'connect:z8w4n6b2rt', name: 'Home desktop', hostname: 'ab-z8w4n6b2rt.useagentbox.dev', online: true, hasProject: false, from: 'connect', state: "reachable, doesn't have this project" },
        { id: 'connect:h5c1v7l9ds', name: 'build-box', hostname: 'ab-h5c1v7l9ds.useagentbox.dev', online: false, hasProject: false, from: 'connect', error: "off, or AgentBox isn't running there", state: "off, or AgentBox isn't running there" },
      ];
      return answer(connectStatus.linked ? machines : []);
    }
    if (method === 'GET' && path === '/v1/connect/machines') {
      const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();
      const machines: T.ConnectMachine[] = connectStatus.linked
        ? [
            { id: 'k3d9x2m1pq', name: 'Studio Mac', hostname: 'ab-k3d9x2m1pq.useagentbox.dev', url: 'https://ab-k3d9x2m1pq.useagentbox.dev', lastSeen: ago(2), connected: true },
            { id: 'z8w4n6b2rt', name: 'Home desktop', hostname: 'ab-z8w4n6b2rt.useagentbox.dev', url: 'https://ab-z8w4n6b2rt.useagentbox.dev', lastSeen: ago(90), connected: false, approvalCode: 'QX4-7KP' },
            { id: 'h5c1v7l9ds', name: 'build-box', hostname: 'ab-h5c1v7l9ds.useagentbox.dev', url: 'https://ab-h5c1v7l9ds.useagentbox.dev', lastSeen: ago(60 * 26), connected: false },
            ...(params.get('computers') === 'long'
              ? [
                  { id: 'phxdcq3ufs', name: 'ab-desktop-3lkg3ki-with-a-very-long-name', hostname: 'ab-phxdcq3ufs.useagentbox.dev', url: 'https://ab-phxdcq3ufs-with-a-very-long-address.useagentbox.dev', lastSeen: ago(1), connected: true },
                  { id: 'q7r2t5v8wx', name: 'ab-laptop-9zz81q-with-a-very-long-name', hostname: 'ab-q7r2t5v8wx.useagentbox.dev', url: 'https://ab-q7r2t5v8wx-with-a-very-long-address.useagentbox.dev', lastSeen: ago(60 * 5), connected: false },
                ]
              : []),
          ]
        : [];
      return answer({ machines, ...(connectOffline && { fetchedAt: ago(60 * 14), stale: true }) } satisfies T.ConnectMachines);
    }
    if (method === 'GET' && path === '/v1/connect/hubs') return answer({ hubs: [] } satisfies T.ConnectHubs);
    if (method === 'GET' && path === '/v1/remote/mcp') return answer(mcpApps);
    if (method === 'PATCH' && path === '/v1/remote/mcp') {
      const req = (typeof body === 'string' ? JSON.parse(body) : body) as T.UpdateMCPRequest;
      if (req.tunnel !== undefined) mcpApps = { ...mcpApps, tunnel: req.tunnel ? mcpTunnelOn : { enabled: false, mode: 'quick', state: 'off' } };
      return answer(mcpApps);
    }
    if (method === 'POST' && path === '/v1/remote/mcp/pairings') {
      const req = (typeof body === 'string' ? JSON.parse(body) : body) as T.MCPPairRequest;
      const route = req.route || (mcpApps.available ? 'hub' : 'local');
      const pairing: T.MCPPairing = { id: `m${Date.now()}`, label: req.label || 'Claude Code', client: req.client || 'other', access: req.access, projects: req.projects ?? [], createdAt: new Date().toISOString(), route };
      mcpApps = { ...mcpApps, pairings: [...mcpApps.pairings, pairing], local: route === 'local' ? { ...mcpApps.local!, listening: true } : mcpApps.local };
      const url = route === 'hub' ? mcpApps.url! : route === 'tunnel' ? mcpApps.tunnel!.url! : mcpApps.local!.url;
      return answer({ pairing, url, ...(route === 'hub' ? { code: 'K7Q-2MX', expires: new Date(Date.now() + 10 * 60_000).toISOString() } : { token: 'abx_m_preview0123456789abcdef' }) } as T.MCPPairingSecret);
    }
    // ?hooks= (editor or empty): the hook editor's scenarios, whose project
    // has connectors to pick from (dev/fixtures.ts's hooksRequest).
    const hookConnectors = params.get('hooks') && /^\/v1\/projects\/[^/]+\/connectors$/.test(path);
    if (method === 'GET' && lists.test(path) && !hookConnectors) return answer([]);
    const serverLan = params.get('lan') === 'server';
    if ((phone || serverLan) && method === 'PATCH' && path === '/v1/lan') {
      const req = (typeof body === 'string' ? JSON.parse(body) : body) as T.UpdateLANRequest;
      if (req.tunnelMode) lan = withMode(req.tunnelMode);
      return answer(lan);
    }
    if ((phone || serverLan) && method === 'POST' && path === '/v1/lan/pairings') {
      // A code-shaped pattern, not a scannable one.
      const qr = Array.from({ length: 25 }, (_, y) => Array.from({ length: 25 }, (_, x) => ((x * 7 + y * 13 + x * y) % 3 === 0 ? '1' : '0')).join(''));
      const pairing: T.LANPairing = { urls: lan.urls.map((u) => `${u}#pair=preview`), qr, expires: new Date(Date.now() + 5 * 60_000).toISOString() };
      return answer(pairing);
    }
    return inner(method, path, body);
  };
}

// switchAgentTool answers an agent's tool picker and its switch from fixtures.
function switchAgentTool(ref: string): void {
  let tool = 'claude';
  const names: Record<string, string> = { claude: 'Claude Code', codex: 'Codex', opencode: 'OpenCode', cursor: 'Cursor' };
  api.agentRunners = async () => ({
    tool,
    account: 'personal',
    toolAccounts: { codex: 'work' },
    runners: [
      { tool: 'claude', name: 'Claude Code', ready: true, installed: true },
      { tool: 'codex', name: 'Codex', ready: true, installed: true },
      { tool: 'opencode', name: 'OpenCode', ready: false, installed: false, missing: true, reason: `${ref}'s machine has no OpenCode` },
      { tool: 'cursor', name: 'Cursor', ready: false, installed: true, reason: 'Not signed in' },
    ],
  });
  api.setAgentRunner = async (_ref, req) => {
    await new Promise((resolve) => setTimeout(resolve, 700));
    const from = names[tool];
    tool = req.tool;
    const now = new Date().toISOString();
    let session: T.ChatSession | undefined;
    queryClient.setQueryData<T.ChatThread>(['chat', ref], (thread) => {
      if (!thread) return thread;
      const last = [...thread.items].reverse().find((it) => it.kind === 'user');
      const notice: T.ChatItem = {
        id: `switch-${now}`,
        turn: last?.id ?? '',
        kind: 'notice',
        text: `Switched from ${from} to ${names[tool]}: a new session, which is told the conversation above.`,
        handoff: 'The user switched this conversation…',
        createdAt: now,
        updatedAt: now,
      };
      session = { ...thread.session, tool, state: 'off', options: [] };
      return { ...thread, session, items: [...thread.items, notice] };
    });
    queryClient.setQueryData<T.Agent[]>(['agents'], (agents) => agents?.map((a) => (a.ref === ref ? { ...a, ai: tool } : a)));
    return session!;
  };
  // The switch's refetches get what it left, not the dev bridge's {}.
  const invalidate = queryClient.invalidateQueries.bind(queryClient);
  queryClient.invalidateQueries = ((filters?: Parameters<typeof invalidate>[0]) => {
    const key = filters && 'queryKey' in filters ? filters.queryKey : undefined;
    if (key && (key[0] === 'chat' || key[0] === 'agents')) return Promise.resolve();
    return invalidate(filters);
  }) as typeof invalidate;
}

// failingAgentsBridge is a daemon that can't list the agents (?agents=fail):
// the projects are there, and what they are up to isn't known.
function failingAgentsBridge(): void {
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  bridge.request = async (method, path, body) =>
    method === 'GET' && (path === '/v1/agents' || path.endsWith('/fleet')) ? { status: 400, body: JSON.stringify({ error: 'the agents can’t be listed' }), contentType: 'application/json' } : inner(method, path, body);
}

// slowListsBridge answers the lists the sidebar and Home read from
// the fixtures, but only once `hold` has passed: never, for null. With
// `refetches`, the first answer is at once and it's every later one that
// waits, the way a daemon busy destroying an agent answers.
function slowListsBridge(hold: number | null, refetches = false): void {
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  const lists: Record<string, unknown> = {
    '/v1/agents': fixtures.agents,
    '/v1/projects': fixtures.projects,
    '/v1/sections': fixtures.sections,
    '/v1/jobs': [],
    '/v1/setup': { ready: true },
    '/v1/update': {},
    '/v1/usage?interval=500ms': { host: { cpu: 12, cores: 16, memUsed: 9 * 1024 ** 3, memTotal: 31 * 1024 ** 3, poolUsed: 0, poolTotal: 0, diskRead: 0, diskWrite: 0 }, agents: [] },
    [`/v1/projects/${PROJECT}/fleet`]: fixtures.fleet,
    [`/v1/projects/${PROJECT}/agent-events`]: fixtures.events,
    [`/v1/projects/${PROJECT}/questions?all=1`]: fixtures.questions,
    [`/v1/projects/${PROJECT}/lead`]: { project: PROJECT, ref: `${PROJECT}/lead`, started: true, chat: 'idle' },
  };
  const answered = new Set<string>();
  bridge.request = async (method, path, body) => {
    if (method !== 'GET' || !(path in lists)) return inner(method, path, body);
    if (!refetches || answered.has(path)) await new Promise((resolve) => hold !== null && setTimeout(resolve, hold));
    answered.add(path);
    return { status: 200, body: JSON.stringify(lists[path]), contentType: 'application/json' };
  };
  // What the app does when an agent is removed, as the daemon announces it.
  if (refetches) (window as unknown as { refetchLists: () => void }).refetchLists = () => void loadingClient.invalidateQueries();
}

// dragBridge is a sidebar to rearrange (?drag=1): two sections and projects
// in none, saved the way the daemon saves them, late and followed by the
// event that makes the app refetch both lists, while the projects' agents
// keep changing status, which re-renders every row mid-drag. ?drag=slow
// takes 1.5s to save, long enough to drag again before the first one lands.
function dragBridge(queryClient: QueryClient, delay: number): void {
  type Bridge = { request: (method: string, path: string, body?: unknown) => Promise<unknown> };
  const bridge = (window as unknown as { agentbox: Bridge }).agentbox;
  const inner = bridge.request;
  const createdAt = new Date().toISOString();
  let sections: T.Section[] = [
    { id: 'work', name: 'Work', position: 1, collapsed: false, color: 'sky', description: 'Paid work', createdAt },
    { id: 'side', name: 'Side projects', position: 2, collapsed: false, color: '', description: '', createdAt },
  ];
  const images = new Map<string, string>();
  const groups: [string, string[]][] = [
    ['work', [PROJECT, 'agentbox-landing', 'agentbox-hub']],
    ['side', ['blog', 'dotfiles']],
    ['', ['docs', 'mobile-app', 'infra', 'scratch']],
  ];
  const base = fixtures.projects.find((p) => p.name === PROJECT)!;
  let projects: T.Project[] = groups.flatMap(([section, names]) => names.map((name, i) => ({ ...base, name, displayName: '', section, position: i + 1 })));
  const chats = ['running', 'waiting', 'ready'] as const;
  let tick = 0;
  const agents = () => projects.slice(0, 6).map((p, i) => ({ ...fixtures.agents[i], project: p.name, ref: `${p.name}/agent-${i + 1}`, chat: chats[(i + tick) % 3] }));
  const answer = (v: unknown) => ({ status: 200, body: JSON.stringify(v), contentType: 'application/json' });
  bridge.request = async (method, path, body) => {
    if (method === 'GET' && path === '/v1/projects') return answer(projects);
    if (method === 'GET' && path === '/v1/sections') return answer(sections);
    if (method === 'PUT' && path === '/v1/projects/layout') {
      const layout = body as T.ProjectLayout;
      await new Promise((resolve) => setTimeout(resolve, delay));
      const named = new Map(projects.map((p) => [p.name, p]));
      const lists: [string, string[]][] = [...layout.sections.map((s): [string, string[]] => [s.id, s.projects]), ['', layout.loose]];
      projects = lists.flatMap(([section, names]) => names.map((name, i) => ({ ...named.get(name)!, section, position: i + 1 })));
      sections = layout.sections.map((s, i) => ({ ...sections.find((x) => x.id === s.id)!, position: i + 1 }));
      // EventProject, as the daemon sends it after a reorder.
      setTimeout(() => {
        void queryClient.invalidateQueries({ queryKey: ['projects'] });
        void queryClient.invalidateQueries({ queryKey: ['sections'] });
      }, 20);
      return answer(projects);
    }
    // A folder's icon, kept as the daemon keeps it (sectionicons.go).
    const iconOf = /^\/v1\/sections\/([^/]+)\/icon$/.exec(path);
    if (iconOf) {
      const id = decodeURIComponent(iconOf[1]!);
      if (method === 'GET') return answer({ kind: sections.find((s) => s.id === id)?.iconKind ?? '', image: images.get(id) } satisfies T.SectionIcon);
      const req = (body ?? {}) as T.SetSectionIconRequest;
      const iconKind = method === 'DELETE' ? undefined : req.emoji ? 'emoji' : req.symbol ? 'symbol' : 'image';
      if (req.image) images.set(id, req.image);
      sections = sections.map((s) => (s.id === id ? { ...s, iconKind, icon: req.emoji || req.symbol || undefined, iconVersion: iconKind ? Date.now() : undefined } : s));
      return answer(sections.find((s) => s.id === id));
    }
    if (method === 'PATCH' && path.startsWith('/v1/sections/')) {
      const id = decodeURIComponent(path.slice('/v1/sections/'.length));
      sections = sections.map((s) => (s.id === id ? { ...s, ...(body as T.UpdateSectionRequest) } : s));
      return answer(sections.find((s) => s.id === id));
    }
    return inner(method, path, body);
  };
  queryClient.setQueryData(['projects'], projects);
  queryClient.setQueryData(['sections'], sections);
  queryClient.setQueryData(['agents'], agents());
  setInterval(() => {
    tick++;
    queryClient.setQueryData(['agents'], agents());
  }, 700);
}

// Home on a Linux machine that runs agents itself, and the Settings its
// suggestion opens.
function LinuxHomePreview() {
  const [view, setView] = useState<View>({ kind: 'home' });
  return (
    <div style={{ display: 'flex', height: '100vh', width: '100vw', background: 'var(--color-ink)' }} data-preview-linux={view.kind}>
      <SidebarV2 view={view} onSelect={setView} onAddProject={() => {}} onNewAgent={() => {}} />
      <div className="min-w-0 flex-1">
        {view.kind === 'settings' ? <SettingsView /> : <HomeView onSelect={setView} onAddProject={() => {}} onNewAgent={() => {}} />}
      </div>
      <MovePrompt version="preview" onOpen={() => setView({ kind: 'settings' })} />
    </div>
  );
}

// The sidebar and Home side by side, against a client nothing is
// seeded into, so each reads what it shows through its own query.
const loadingClient = new QueryClient({ defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false } } });
function LoadingPreview() {
  return (
    <div style={{ display: 'flex', height: '100vh', width: '100vw' }}>
      <SidebarV2 view={{ kind: 'home' }} onSelect={() => {}} onAddProject={() => {}} onNewAgent={() => {}} />
      <div className="min-w-0 flex-1 overflow-y-auto">
        <HomeView onSelect={() => {}} onAddProject={() => {}} onNewAgent={() => {}} />
      </div>
    </div>
  );
}

// Languaged draws the preview again when Settings changes the language, as the
// app's Root does.
function Languaged() {
  useLanguage();
  const language = useQuery({ queryKey: ['settings'], queryFn: api.settings }).data?.language;
  useEffect(() => {
    if (language) applyLanguage(language);
  }, [language]);
  return <Preview />;
}

const phoneMode = params.get('phone');
if (phoneMode === 'frame') {
  const { startPhoneFrame } = await import('./phone');
  startPhoneFrame(params);
} else if (phoneMode) {
  const { startPhonePreview } = await import('./phone');
  startPhonePreview(phoneMode, params);
} else if (loading) {
  slowListsBridge(loading === 'hold' ? null : loading === 'refetch' ? null : Number(loading), loading === 'refetch');
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={loadingClient}>
      <TooltipProvider delayDuration={250}>
        <LoadingPreview />
      </TooltipProvider>
    </QueryClientProvider>,
  );
} else if (wsl || linuxHost === 'setup' || linuxHost === 'nokvm' || linuxHost === 'kvm-denied' || linuxHost === 'kvm-module') {
  if (wsl) windowsBeforeSetupBridge();
  else linuxBeforeSetupBridge(({ setup: null, nokvm: 'novirt', 'kvm-denied': 'denied', 'kvm-module': 'module' } as const)[linuxHost as 'setup' | 'nokvm' | 'kvm-denied' | 'kvm-module']);
  // After the bridge: some of what App imports reaches for it as it loads.
  const { App } = await import('../App');
  // Windows' starts by itself.
  if (machineRun && !wsl) {
    const { startMachine } = await import('../lib/machineRun');
    void startMachine({ vm: true, cpus: 8, memoryCap: '24GiB' });
  }
  const appClient = new QueryClient({ defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false, staleTime: 5_000 } } });
  connectEvents(appClient);
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={appClient}>
      <TooltipProvider delayDuration={250}>
        <App />
        {params.has('click') && <ClickOnLoad selectors={params.getAll('click')} />}
      </TooltipProvider>
    </QueryClientProvider>,
  );
} else if (fileview) {
  const { FileViewer } = await import('../components/files/FileViewer');
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="800"><defs><linearGradient id="g"><stop offset="0" stop-color="#6366f1"/><stop offset="1" stop-color="#22d3ee"/></linearGradient></defs><rect width="1200" height="800" fill="url(#g)"/><circle cx="600" cy="400" r="260" fill="#fff" fill-opacity=".35"/></svg>`;
  api.readFile = async (_ref, path) =>
    fileview === 'large'
      ? { path, size: 24 << 20, image: 'image/png', tooLarge: true }
      : { path, size: svg.length, image: 'image/svg+xml', data: btoa(svg) };
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={queryClient}>
      <TooltipProvider delayDuration={250}>
        <div style={{ width: 420, height: 560, margin: 16, border: '1px solid var(--border)' }}>
          <FileViewer chatRef={`${PROJECT}/agent-12`} root="/work" path="docs/hero.svg" nonce={0} onClose={() => {}} onReveal={() => {}} />
        </div>
      </TooltipProvider>
    </QueryClientProvider>,
  );
} else if (appView) {
  const { App } = await import('../App');
  // Last, over the chat any scenario above seeded.
  if (params.get('thread') === 'rich') queryClient.setQueryData(['chat', `${PROJECT}/lead`], richChat());
  // ?sessionStatus=live: the dev bridge's status events reach the app.
  if (params.get('sessionStatus') === 'live') connectEvents(queryClient);
  const initial: View =
    appView === 'home' ? { kind: 'home' }
    : appView === 'work' ? { kind: 'work' }
    : appView === 'recap' ? { kind: 'recap' }
    : appView === 'settings' ? { kind: 'settings' }
    : appView === 'homeChat' ? { kind: 'homeChat' }
    : appView === 'office' ? { kind: 'office' }
    : appView === 'cockpit' ? (params.get('cockpit') === 'off' ? { kind: 'home' } : { kind: 'cockpit' })
    : appView === 'project' || appView === 'pulls' || appView === 'issues' ? { kind: 'project', project: PROJECT, tab: appView === 'pulls' || appView === 'issues' ? appView : 'chat' }
    : { kind: 'agent', ref: `${PROJECT}/${appView}` };
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={queryClient}>
      <TooltipProvider delayDuration={250}>
        <App initial={initial} />
        <Toasts />
        <SettledToasts />
        {params.get('pip') === '1' && <PipFinish />}
        {params.has('click') && <ClickOnLoad selectors={params.getAll('click')} />}
      </TooltipProvider>
    </QueryClientProvider>,
  );
} else createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={queryClient}>
    <TooltipProvider delayDuration={250}>
      <Languaged />
      <Toasts />
      {artifacts && (
        <>
          <PagePreviewHost onSelect={() => {}} />
          <PageArrivals onNotified={() => {}} />
          <button
            onClick={() => publishOne(queryClient)}
            data-dev-publish
            style={{ position: 'fixed', left: 12, bottom: 12, zIndex: 60 }}
            className="rounded-lg border border-line-strong bg-overlay px-3 py-1.5 text-caption text-secondary shadow-pop hover:text-title"
          >
            Publish a page
          </button>
        </>
      )}
    </TooltipProvider>
  </QueryClientProvider>,
);

// ClickOnLoad clicks each of selectors in turn, once it's on screen (&click=,
// with ?app=, repeated for more), so a state clicks open, such as a review on
// its details, is a URL tools that only load pages can photograph.
function ClickOnLoad({ selectors }: { selectors: string[] }) {
  useEffect(() => {
    let next = 0;
    const id = setInterval(() => {
      const el = document.querySelector<HTMLElement>(selectors[next]);
      if (!el) return;
      el.click();
      if (++next === selectors.length) clearInterval(id);
    }, 150);
    const stop = setTimeout(() => clearInterval(id), 15_000);
    return () => {
      clearInterval(id);
      clearTimeout(stop);
    };
    // The selectors' text, not the array, which is new each render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectors.join('\n')]);
  return null;
}

// PastAgentsPreview is the Work page of every project, or one past agent
// read in its chat (?past=chat), at the height the app gives it.
function PastAgentsPreview() {
  return (
    <div style={{ height: '100vh', font: '13px var(--font-sans)' }}>
      {past === 'chat' ? <PastAgentView agentRef={`${PROJECT}/agent-31`} onBack={() => {}} onSelect={() => {}} /> : <WorkView onSelect={() => {}} />}
    </div>
  );
}
