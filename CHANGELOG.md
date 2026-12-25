# Changelog

All notable, user-facing changes to AgentBox are documented here, in the style of
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Nothing older than 0.3.0 is listed.

## [0.21.0](https://github.com/leciric/agentbox/compare/v0.20.0...v0.21.0) (2026-12-25)


### Added

* a .worktreeinclude file in a repository says which ignored files its new agents get ([#1206](https://github.com/leciric/agentbox/issues/1206)) ([52cd905](https://github.com/leciric/agentbox/commit/52cd905f09f5202fb8dbbd99d7bc8ec17bed5760))
* a hub can run its agents on its own machine without Kubernetes, with their files encrypted on disk ([#1194](https://github.com/leciric/agentbox/issues/1194)) ([6ab6e25](https://github.com/leciric/agentbox/commit/6ab6e25865ba5f0239958520dcc43c37b15d52e9))
* a schedule can stay quiet when a run has nothing to report: no trace in the project's chat, only in its history ([#1181](https://github.com/leciric/agentbox/issues/1181)) ([57951ea](https://github.com/leciric/agentbox/commit/57951ea080dabd16f19aff6714b077bba229a60e))
* a simpler message box in chats: attach, one control for the AI tool and its settings, and Send or Stop ([#1159](https://github.com/leciric/agentbox/issues/1159)) ([12ae6ab](https://github.com/leciric/agentbox/commit/12ae6ab993922d031d91a98d485d6194947754f7))
* AgentBox can answer Claude Code's own permission questions while a chat is on bypass permissions (experimental) ([#1173](https://github.com/leciric/agentbox/issues/1173)) ([ede720d](https://github.com/leciric/agentbox/commit/ede720d852a8e6f1d015e0196b048ca000d0a96d))
* AgentBox copies its database before an update that changes it, and Diagnostics shows slow database reads ([#1177](https://github.com/leciric/agentbox/issues/1177)) ([f58a734](https://github.com/leciric/agentbox/commit/f58a734de08fdac1016972f00638830a8bad7bc6))
* agents on a hub's pool are encrypted end to end, so the hub can't read what goes to them ([#1189](https://github.com/leciric/agentbox/issues/1189)) ([bbd21a1](https://github.com/leciric/agentbox/commit/bbd21a1fc846a74fc277e633c24c3bfddfd7ba04))
* an account profile chooses where its projects' agents run: your computers and hubs' pools, with a default place ([#1192](https://github.com/leciric/agentbox/issues/1192)) ([75b89ac](https://github.com/leciric/agentbox/commit/75b89ac334fce9db0e7a6ead7ff3bc286beb9a28))
* an agent for a pull request from a fork starts without your secrets, connectors and GitHub access, until you allow it ([#1199](https://github.com/leciric/agentbox/issues/1199)) ([00be75c](https://github.com/leciric/agentbox/commit/00be75ce6b4bd88cc59febbcfc29599021e5e283))
* back and forward between pages with the mouse side buttons, Alt+←/→, ⌘[ ⌘] and a trackpad swipe ([#1113](https://github.com/leciric/agentbox/issues/1113)) ([15ca360](https://github.com/leciric/agentbox/commit/15ca3609e226d7de1adf3d485065e3e67cf6349e))
* connectors can run a command on your computer, like Roblox Studio's MCP server ([#1136](https://github.com/leciric/agentbox/issues/1136)) ([317db59](https://github.com/leciric/agentbox/commit/317db591f073ddc2cb1c9ecfe9e3556cdb09b420))
* create agents, start todos and manage schedules from the phone app ([#1161](https://github.com/leciric/agentbox/issues/1161)) ([bc3fe77](https://github.com/leciric/agentbox/commit/bc3fe77a8b06b86d70c7c18132c244ab22901904))
* links in agents' terminals open with Ctrl+click: pull requests, files, previews and web addresses ([#1204](https://github.com/leciric/agentbox/issues/1204)) ([d9e83ab](https://github.com/leciric/agentbox/commit/d9e83abb55059676121f89a6b015f496fe23e917))
* new Claude models appear on their own within the hour, and Settings → Models lets you add or hide models ([#1127](https://github.com/leciric/agentbox/issues/1127)) ([82cd2b9](https://github.com/leciric/agentbox/commit/82cd2b9c9bcd3d4a8e3f8b64e1ebbdd312bd765e))
* past agents, pages, issues, search and Resume all on the paired phone, and declining an agent's work ([#1155](https://github.com/leciric/agentbox/issues/1155)) ([4d2d115](https://github.com/leciric/agentbox/commit/4d2d11593bbbff86598cfd9598c08fb99d983544))
* past agents' tool output is compressed, and Settings can reclaim the database's unused space ([#1179](https://github.com/leciric/agentbox/issues/1179)) ([b2309d8](https://github.com/leciric/agentbox/commit/b2309d85d0fa1bffc38da5342cfb5746a0c6a26e))
* people you list can steer an agent with a comment on its pull request ([#1182](https://github.com/leciric/agentbox/issues/1182)) ([af5fa76](https://github.com/leciric/agentbox/commit/af5fa76b48048298077bdafd65f185621c49f103))
* pick skills, edit or withdraw waiting messages, start queued agents and switch plan mode in the phone app ([#1162](https://github.com/leciric/agentbox/issues/1162)) ([bc2b346](https://github.com/leciric/agentbox/commit/bc2b346fd4a10dea04682307d803fde24ace5333))
* Places: computers and hubs in one list, and profiles that say where agents may run ([#1188](https://github.com/leciric/agentbox/issues/1188)) ([5629757](https://github.com/leciric/agentbox/commit/5629757dea47f40c89e20e10266e355a6b1ffdc4))
* progress questions in a project's chat are answered from how its agents stand ([#1174](https://github.com/leciric/agentbox/issues/1174)) ([337c3b4](https://github.com/leciric/agentbox/commit/337c3b4ef1bd3189981ebea4953d0e42591910db))
* quiet lead (experimental): a project's chat shows only what the lead writes to you, with the rest of each turn behind Show work ([#1176](https://github.com/leciric/agentbox/issues/1176)) ([b468670](https://github.com/leciric/agentbox/commit/b4686704790e43e6a20bfbfe3b4abb15be3002df))
* rename, pin, snooze, move, group, close and reopen a project chat's sessions from the paired phone ([#1150](https://github.com/leciric/agentbox/issues/1150)) ([54f3872](https://github.com/leciric/agentbox/commit/54f38720af6c0fb72bf9ead0bfd7c41f547646ed))
* rename, pin, snooze, move, group, close and reopen a project chat's sessions in the phone app ([#1160](https://github.com/leciric/agentbox/issues/1160)) ([7151cf9](https://github.com/leciric/agentbox/commit/7151cf93e03bdebbfb11bf4c034859847f4e6327))
* replay an agent's work: scrub through its run and see what it said, ran, changed and showed at each moment ([#1198](https://github.com/leciric/agentbox/issues/1198)) ([b069403](https://github.com/leciric/agentbox/commit/b0694036fd4ae31d999cae8fdd55f1e1763ea1df))
* set an icon on a sidebar folder: a symbol, an emoji or an uploaded image ([#1121](https://github.com/leciric/agentbox/issues/1121)) ([8259d28](https://github.com/leciric/agentbox/commit/8259d281e8663f49e5912fa12bebfeb5472d2f68))
* share a secret between projects, and let the lead change how secrets are delivered, once you approve it in the chat ([#1135](https://github.com/leciric/agentbox/issues/1135)) ([1e54b2f](https://github.com/leciric/agentbox/commit/1e54b2fc19e9e72b1a94d5e37a4e9bbf7c794a9f))
* start to-dos, create agents and manage schedules from the paired phone ([#1153](https://github.com/leciric/agentbox/issues/1153)) ([45f04d8](https://github.com/leciric/agentbox/commit/45f04d8e8f50bedad7004cf3595714c0aca42a17))
* the paired phone's page is organised like the desktop app, with tabs for projects and agents, and notifications ([#1145](https://github.com/leciric/agentbox/issues/1145)) ([1f72a9f](https://github.com/leciric/agentbox/commit/1f72a9fc8763c29e28584d2d6526dedd0ed09bfc))
* the phone app groups projects in your folders, shows a project's media from every agent, and the VM's memory and CPU ([#1163](https://github.com/leciric/agentbox/issues/1163)) ([07d3a1a](https://github.com/leciric/agentbox/commit/07d3a1a664709d1a3cd3846a5e670761837bf578))
* the phone app updates itself over the air, and can require an update ([#1131](https://github.com/leciric/agentbox/issues/1131)) ([9e45a56](https://github.com/leciric/agentbox/commit/9e45a56f085eb776b955d75026be31d68180a9b7))
* the project's chat sees how full each agent's context is, and agents stuck mid-rebase are marked ([#1205](https://github.com/leciric/agentbox/issues/1205)) ([36a1737](https://github.com/leciric/agentbox/commit/36a17378f03ab844ab8c3f61b3ff933a8b31825e))
* todos you mark can start by themselves when a Claude plan's week is about to reset with quota left ([#1196](https://github.com/leciric/agentbox/issues/1196)) ([1c7c7b2](https://github.com/leciric/agentbox/commit/1c7c7b21e1f768946b5261e11a4164ce3e289400))
* work ready for review comes riskiest first, and says why ([#1178](https://github.com/leciric/agentbox/issues/1178)) ([05496ec](https://github.com/leciric/agentbox/commit/05496ec1ea676ddee806795c180262d3045b276b))


### Fixed

* a change in one project no longer has the app read every project's reviews again ([#1148](https://github.com/leciric/agentbox/issues/1148)) ([64fc020](https://github.com/leciric/agentbox/commit/64fc0203a528ec7d52a557da0d744f011546d694))
* a chat on the paired phone catches up and keeps moving after it reconnects mid-answer ([#1190](https://github.com/leciric/agentbox/issues/1190)) ([e89fcdc](https://github.com/leciric/agentbox/commit/e89fcdc9e770ebc239f0dcab5b89ccba36f1fee2))
* a copied agent no longer uses the original's secrets, and agents without secrets use less memory ([#1151](https://github.com/leciric/agentbox/issues/1151)) ([eac2aa2](https://github.com/leciric/agentbox/commit/eac2aa2cda85223c2fd0e0b1efdaaffd971e9517))
* a lead's scheduled task runs in the chat session that created it, not whichever was last active ([#1123](https://github.com/leciric/agentbox/issues/1123)) ([e1339b3](https://github.com/leciric/agentbox/commit/e1339b3d3015ba50cb1d4734ed353cf89d9623fd))
* a new agent starts in seconds: only what its first turn needs is waited for ([#1200](https://github.com/leciric/agentbox/issues/1200)) ([a402b53](https://github.com/leciric/agentbox/commit/a402b5301506a210f47bf6e9f5bfebb5de2e193e))
* a paired phone or AgentBox can't change what a todo marked to run on spare quota starts ([#1201](https://github.com/leciric/agentbox/issues/1201)) ([347acfd](https://github.com/leciric/agentbox/commit/347acfd2573c85266672a9b4725dd672fca1d511))
* a project's chat can't change who may steer agents through a scheduled task's pre-check ([#1183](https://github.com/leciric/agentbox/issues/1183)) ([4fe4567](https://github.com/leciric/agentbox/commit/4fe4567057dff87313986612ff9193b6bcda4d83))
* a second daemon or a test run in the VM can no longer delete AgentBox's data or kill project chats ([#1157](https://github.com/leciric/agentbox/issues/1157)) ([8987acf](https://github.com/leciric/agentbox/commit/8987acff5e958aee859aa0265b09c60cbd05a8ed))
* agents on a computer that is off are hidden, also from the review list, and agents on other computers can be removed ([#1128](https://github.com/leciric/agentbox/issues/1128)) ([3b6f3c6](https://github.com/leciric/agentbox/commit/3b6f3c6cd9fc8ec80117c35cda604983bc617b77))
* agents on Linux no longer wait for a VM disk that AgentBox itself stopped twice a second, and report back again after the VM restarts ([#1146](https://github.com/leciric/agentbox/issues/1146)) ([a69c07a](https://github.com/leciric/agentbox/commit/a69c07ae9f6d1ffd011888c4a8aa9b5f342ff3aa))
* agents on Linux wait less for the VM's disk ([#1139](https://github.com/leciric/agentbox/issues/1139)) ([894cb88](https://github.com/leciric/agentbox/commit/894cb88af8313142616dfc58f5060113319575d0))
* agents' lost time has a name, and a turn whose model never answers is carried on ([#1202](https://github.com/leciric/agentbox/issues/1202)) ([bc47fd1](https://github.com/leciric/agentbox/commit/bc47fd17df7529beb5c237d33fd95063c5919db6))
* an agent whose folder lost its .git no longer runs git on every refresh ([#1154](https://github.com/leciric/agentbox/issues/1154)) ([43c52d3](https://github.com/leciric/agentbox/commit/43c52d32c5086f7ec7386fb3c97cce4a319b5691))
* chat messages that failed to save are stored once saving works again ([#1180](https://github.com/leciric/agentbox/issues/1180)) ([b3c683c](https://github.com/leciric/agentbox/commit/b3c683c72b6f617bd0ccbe8ff56d7df1d21320e7))
* chats from a computer that is off leave the tabs, and another computer's chat can be closed on this one ([#1134](https://github.com/leciric/agentbox/issues/1134)) ([f9ed19d](https://github.com/leciric/agentbox/commit/f9ed19d95e1de550724547bfc10c449efbe16cc5))
* chats run the Claude Code AgentBox installs, so new models like Opus 5.6 appear ([#1126](https://github.com/leciric/agentbox/issues/1126)) ([a081cb3](https://github.com/leciric/agentbox/commit/a081cb3f6cedca311a71eba026c0c6ecfacef097))
* Claude agents and project chats send about 8,000 fewer tokens with every request ([#1195](https://github.com/leciric/agentbox/issues/1195)) ([76b6c5e](https://github.com/leciric/agentbox/commit/76b6c5ecc962227f5c148f9ec12a800cf81c3bc3))
* deleted agents' files no longer stay on the VM's disk when a container wrote them ([#1147](https://github.com/leciric/agentbox/issues/1147)) ([ef1651c](https://github.com/leciric/agentbox/commit/ef1651cd66c65c561d2d4059130049ba1a001679))
* dismissing a new model's notice, or making it the default, no longer hangs while Claude Code is asked for its models ([#1129](https://github.com/leciric/agentbox/issues/1129)) ([a265a26](https://github.com/leciric/agentbox/commit/a265a260a62b9b1c5580e2db165c2fbdca179257))
* long chats load faster ([#1186](https://github.com/leciric/agentbox/issues/1186)) ([97f6919](https://github.com/leciric/agentbox/commit/97f6919bad861eb91b3fc254b3512a694a0e5878))
* no more repacks of your repository while agents build, and replies with a text id are no longer dropped ([#1203](https://github.com/leciric/agentbox/issues/1203)) ([8f37703](https://github.com/leciric/agentbox/commit/8f37703c82d782fae18a53e3a5cfcacee30ba5d2))
* notices above the composer stack evenly instead of overlapping, and a narrow chat no longer stops short of its end ([#1208](https://github.com/leciric/agentbox/issues/1208)) ([6dbf2b0](https://github.com/leciric/agentbox/commit/6dbf2b09c05e890f03dab730b1280e8286522e11))
* npm ci takes its share of the VM as builds do, and agents killed for memory get advice that uses less ([#1172](https://github.com/leciric/agentbox/issues/1172)) ([a6bdcc6](https://github.com/leciric/agentbox/commit/a6bdcc6e96cb5b6e828687f2652879de83dcefe4))
* one agent's memory or disk use can no longer freeze AgentBox for everyone ([#1197](https://github.com/leciric/agentbox/issues/1197)) ([56c7bfe](https://github.com/leciric/agentbox/commit/56c7bfe7e5d1299a11ec5bdf8e5c62c967e2b17c))
* project chats get new Claude Code and Codex releases too when Keep … up to date is on ([#1125](https://github.com/leciric/agentbox/issues/1125)) ([ef65b23](https://github.com/leciric/agentbox/commit/ef65b23775abb2e4020b37d7b898ddaa898637d4))
* project chats starting at the same time no longer install Claude Code over each other ([#1137](https://github.com/leciric/agentbox/issues/1137)) ([1d8cb92](https://github.com/leciric/agentbox/commit/1d8cb92981b5e8ce8de78c7f6e2576e9e3a51da9))
* resizing the Linux VM's memory can no longer freeze it, and a GPU device crash no longer stops it (Cloud Hypervisor 54.2) ([#1140](https://github.com/leciric/agentbox/issues/1140)) ([93406f8](https://github.com/leciric/agentbox/commit/93406f874da8ea446d79f1e6e3cc3a2f4dde21c5))
* Rust builds in agents keep to their share of cores and memory ([#1152](https://github.com/leciric/agentbox/issues/1152)) ([e5d3848](https://github.com/leciric/agentbox/commit/e5d3848943d334632f1388c3e3bbfc0e5ba10bf8))
* shared AgentBoxes, artifacts, the review list and searches load many times faster on large installs ([#1193](https://github.com/leciric/agentbox/issues/1193)) ([9ae2380](https://github.com/leciric/agentbox/commit/9ae2380b6da46f478facc2a2e5682d23f75bc3c9))
* showing reviews takes less of the VM's CPU ([#1158](https://github.com/leciric/agentbox/issues/1158)) ([a4e1688](https://github.com/leciric/agentbox/commit/a4e168805e94362f224a8e386261ec2fff381877))
* Sonnet 5.6 usage now counts toward the week's cost, and Sonnet 5.5 cached reads are no longer charged double ([#1132](https://github.com/leciric/agentbox/issues/1132)) ([dac0511](https://github.com/leciric/agentbox/commit/dac051170b7e84eb59ae8e3209924d201f35e88a))
* stopped agents no longer cost the machine CPU while the app is open ([#1168](https://github.com/leciric/agentbox/issues/1168)) ([075319d](https://github.com/leciric/agentbox/commit/075319d2cb3b4d8cebf2a48db63ad4bba6682828))
* the adversarial review no longer runs the code of a fork you haven't allowed ([#1209](https://github.com/leciric/agentbox/issues/1209)) ([65d81d9](https://github.com/leciric/agentbox/commit/65d81d9ad01992844d083651d96de4732ef5e6b9))
* the agents' list and reviews load faster in projects with many agents ([#1164](https://github.com/leciric/agentbox/issues/1164)) ([ee57e26](https://github.com/leciric/agentbox/commit/ee57e26dac37a437f487eea942f672b2001fcea0))
* the app rests when nothing moves on screen, instead of using a third of a core ([#1169](https://github.com/leciric/agentbox/issues/1169)) ([06d0c3c](https://github.com/leciric/agentbox/commit/06d0c3c121045edd5be6e5bf133d405313359a03))
* the app starts and reconnects faster with many projects, and its requests no longer fail when it sends many at once ([#1191](https://github.com/leciric/agentbox/issues/1191)) ([ae74fe3](https://github.com/leciric/agentbox/commit/ae74fe38704aca302e1a69bbce9726dcdd351c91))
* the app uses less CPU while an agent works ([#1166](https://github.com/leciric/agentbox/issues/1166)) ([958e90b](https://github.com/leciric/agentbox/commit/958e90bbf50c922dc33904f0cac937dc9b92fc49))
* the app uses much less CPU while agents work, with its endless animations at 20 frames a second ([#1171](https://github.com/leciric/agentbox/issues/1171)) ([822772b](https://github.com/leciric/agentbox/commit/822772bd1cac5115f100e326bc7d03ef16e66b39))
* the brief preview and a new agent's first brief list the ignored files it really gets ([#1210](https://github.com/leciric/agentbox/issues/1210)) ([ae07b38](https://github.com/leciric/agentbox/commit/ae07b381ebf9dc43265062972727c42351d3cdde))
* the count on the app's icon no longer slows the window down with many projects ([#1170](https://github.com/leciric/agentbox/issues/1170)) ([0b4f3f4](https://github.com/leciric/agentbox/commit/0b4f3f492044b8e59391be893d018d6175ad0cbe))
* the daemon spends less CPU on its database when many agents work ([#1149](https://github.com/leciric/agentbox/issues/1149)) ([909bb88](https://github.com/leciric/agentbox/commit/909bb88bb32223f3ff4d4ae20b386212f3a100a6))
* the desktop app keeps working when the computer goes offline ([#1184](https://github.com/leciric/agentbox/issues/1184)) ([43b307e](https://github.com/leciric/agentbox/commit/43b307efb867025b7f4737f15b7e17f0641ff891))
* the phone opens chats at once and keeps everything on screen when the connection drops ([#1130](https://github.com/leciric/agentbox/issues/1130)) ([d268e0f](https://github.com/leciric/agentbox/commit/d268e0ff2c93bc7f5430c0acaa51a92ee7b1d945))
* the phone's lead chat loads its whole history over a slow tunnel and no longer lags while a turn streams ([#1120](https://github.com/leciric/agentbox/issues/1120)) ([2badba1](https://github.com/leciric/agentbox/commit/2badba1da4ea0849ceae7fb12bd7ab9035751c54))
* the tray icon no longer keeps AgentBox busy while nothing happens ([#1165](https://github.com/leciric/agentbox/issues/1165)) ([d0c9276](https://github.com/leciric/agentbox/commit/d0c9276fe80fd818dfd128ff20272221c23c13c8))
* the VM on Linux no longer takes seconds of CPU every half minute to measure its disk cache ([#1167](https://github.com/leciric/agentbox/issues/1167)) ([6cc605b](https://github.com/leciric/agentbox/commit/6cc605b9520f4b75c2f9aae3cc438e07fcad6b5c))
* with no internet, projects and local agents stay listed, and a pool agent says it has no connection ([#1185](https://github.com/leciric/agentbox/issues/1185)) ([b870159](https://github.com/leciric/agentbox/commit/b870159dbd5d7ecaa8cc79bbf409040e2f24272b))

## [0.20.0](https://github.com/leciric/agentbox/compare/v0.19.0...v0.20.0) (2026-12-21)


### Added

* a first Windows install downloads the base image while it sets WSL up, so it's ready when the distro is ([#1009](https://github.com/leciric/agentbox/issues/1009)) ([a2cc6bf](https://github.com/leciric/agentbox/commit/a2cc6bf96866e18d7f92549f50fc378bdfe6db96))
* a fresh reviewer checks agents' finished work against REVIEW.md for up to N rounds, and posts its verdict on the pull request ([#1093](https://github.com/leciric/agentbox/issues/1093)) ([7d3ecef](https://github.com/leciric/agentbox/commit/7d3eceff33a2db6fc4aa84a408b706b0d54e3e9c))
* a new base image version downloads only what changed since the image already on the machine ([#1013](https://github.com/leciric/agentbox/issues/1013)) ([2f9a19a](https://github.com/leciric/agentbox/commit/2f9a19a4b682e403353ca37031ef502d4753e7c4))
* a project can require a check before its agents finish, scripts/check.sh by default ([#1092](https://github.com/leciric/agentbox/issues/1092)) ([ed2dfd4](https://github.com/leciric/agentbox/commit/ed2dfd4f925a71f06385dbc7c1024eb4bc9ebc44))
* a self-hosted hub is an AgentBox Connect service: the app, phone and computers sign in to it like Connect, with Microsoft or GitHub ([#1056](https://github.com/leciric/agentbox/issues/1056)) ([ac4f908](https://github.com/leciric/agentbox/commit/ac4f90864e72fca88d31f464464c01342f54f76f))
* account profiles: each project uses a named set of AI accounts, and ticks in Settings → AI accounts show at once ([#1074](https://github.com/leciric/agentbox/issues/1074)) ([f8f9271](https://github.com/leciric/agentbox/commit/f8f927168c4b48a7e74ebc2d6f54a3cffac7dcfe))
* add, edit, test and delete agent lifecycle hooks in project Settings ([#1016](https://github.com/leciric/agentbox/issues/1016)) ([1cb65fd](https://github.com/leciric/agentbox/commit/1cb65fd723dd2a5439c023f7d098c74f82a55dec))
* AgentBox Connect: sign in with GitHub or Google to reach your computers from your phone and other computers, with no hub ([#1024](https://github.com/leciric/agentbox/issues/1024)) ([b3e5123](https://github.com/leciric/agentbox/commit/b3e5123d54625bc6f9525dd42501ccdcc7b6ac33))
* AgentBox has a new logo in the app, its icons and the phone app ([#1020](https://github.com/leciric/agentbox/issues/1020)) ([a61bc1d](https://github.com/leciric/agentbox/commit/a61bc1da8b939a8b7e094bff8f6479fa1fa80bc3))
* agentbox media pr shows an agent's screenshots and recordings in its pull request's Artifacts tab ([#1062](https://github.com/leciric/agentbox/issues/1062)) ([3b4779a](https://github.com/leciric/agentbox/commit/3b4779a4974100f364b0fb309126cb6dd6baf7d0))
* agentbox media pr shows proof grouped by screen, with before/after pairs, captions and a summary ([#1078](https://github.com/leciric/agentbox/issues/1078)) ([1fff4c7](https://github.com/leciric/agentbox/commit/1fff4c7abba38ebece16b2b16a0af88c81d0825a))
* agentbox-hub --agentbox runs an AgentBox server, reachable from the app, the browser and the phone ([#1033](https://github.com/leciric/agentbox/issues/1033)) ([c98bd94](https://github.com/leciric/agentbox/commit/c98bd94cb84d4d49d6ebbd6fb12cf555111e343f))
* AgentBox's dark theme is near-black and neutral, with the light theme's contrast steps ([#1036](https://github.com/leciric/agentbox/issues/1036)) ([08bfb90](https://github.com/leciric/agentbox/commit/08bfb90013292de87b1b3a9e21f7780a6906b046))
* AgentBoxes are named ab-&lt;computer name&gt; by default, and a rename reaches paired AgentBoxes ([#1061](https://github.com/leciric/agentbox/issues/1061)) ([51ebc0e](https://github.com/leciric/agentbox/commit/51ebc0e213f71c54c386b2f5b16abd261859df04))
* agents and lead chats on your other Connect computers open in the app's own views ([#1075](https://github.com/leciric/agentbox/issues/1075)) ([71d767b](https://github.com/leciric/agentbox/commit/71d767b688b14b49d47228153155ca96196f8519))
* agents get each new Codex release without waiting for an AgentBox release, starting with Codex 0.177.4 and gpt-6.3-astra ([#1012](https://github.com/leciric/agentbox/issues/1012)) ([6132dac](https://github.com/leciric/agentbox/commit/6132dac4f4c5177cca33e5481ac60816f7ba4037))
* agents' API keys are added to their HTTPS requests from outside the machine instead of sitting in its environment ([#1091](https://github.com/leciric/agentbox/issues/1091)) ([05a26ac](https://github.com/leciric/agentbox/commit/05a26ac5c7b710bb1926942681bc0d06f02d8a63))
* an agent's screenshots and recordings on the phone, with recordings that play ([#993](https://github.com/leciric/agentbox/issues/993)) ([6767ad3](https://github.com/leciric/agentbox/commit/6767ad31ab7a239f30a940702c5014ff9e21024f))
* an opt-in limit on agents running at once per project, with a queue and file-overlap warnings ([#1094](https://github.com/leciric/agentbox/issues/1094)) ([f718f7d](https://github.com/leciric/agentbox/commit/f718f7d9bf3401f6383c135b3170ac6513d061fa))
* answer agents' questions and permission requests straight from the phone's notification ([#1085](https://github.com/leciric/agentbox/issues/1085)) ([6895e67](https://github.com/leciric/agentbox/commit/6895e676651f76573a627d407debf03f7a794d9f))
* before/after pairs carry a Comparison badge ([#974](https://github.com/leciric/agentbox/issues/974)) ([396f846](https://github.com/leciric/agentbox/commit/396f846ab19396427ebdbb3fd5affd7eff615003))
* Codex and its chat adapter are in every base image, the published one included, and AgentBox's WSL distro gets zstd to import it ([#1010](https://github.com/leciric/agentbox/issues/1010)) ([8e1eb8d](https://github.com/leciric/agentbox/commit/8e1eb8dca95f1c8b7b46ea7c7d87903e8e1e85c4))
* Codex signs in with the browser in AgentBox's VM, and agentbox auth codex --from imports a login from your computer ([#1028](https://github.com/leciric/agentbox/issues/1028)) ([06baff5](https://github.com/leciric/agentbox/commit/06baff5e452569243b7c6e012aaf6ab2cc4072c6))
* connect several of a hub's pools under names of your own, see each one's arch, isolation, Spot, size and load grouped by hub, and let the lead pick by what the work needs ([#1115](https://github.com/leciric/agentbox/issues/1115)) ([5c2f6cc](https://github.com/leciric/agentbox/commit/5c2f6cc5b367561b7133a23dd3185494b3a266cf))
* continue an agent from another of your computers here, even with that computer off ([#1059](https://github.com/leciric/agentbox/issues/1059)) ([061919c](https://github.com/leciric/agentbox/commit/061919c4ef6473ee2bb0a3833bd51239be17faa3))
* dictate messages by voice from the phone ([#977](https://github.com/leciric/agentbox/issues/977)) ([8c437e8](https://github.com/leciric/agentbox/commit/8c437e857d12361c65a2b76c65747daaf540c3c6))
* dictation and read aloud, run by the daemon with local models or your cloud key ([#1099](https://github.com/leciric/agentbox/issues/1099)) ([85c1ccd](https://github.com/leciric/agentbox/commit/85c1ccd05522e63fed3d3dad405acae6e46f0d48))
* edit or withdraw a chat message while it still waits for the AI tool ([#984](https://github.com/leciric/agentbox/issues/984)) ([4f9fb9c](https://github.com/leciric/agentbox/commit/4f9fb9c27432d7f61b6bd263bccb1d8f46a27a54))
* Free space in Settings → Storage, and AgentBox removes worktrees no agent has and old restore snapshots ([#1082](https://github.com/leciric/agentbox/issues/1082)) ([5c7ce39](https://github.com/leciric/agentbox/commit/5c7ce393dee55b28df67292a01eec116670e1d71))
* GitLab projects (behind an experimental switch) and agentbox pr for agents ([#1083](https://github.com/leciric/agentbox/issues/1083)) ([93e1c5a](https://github.com/leciric/agentbox/commit/93e1c5a3c81016e536a2820dbbb2390b93d80e87))
* give AgentBox Connect the landing page’s design and theme switcher ([#1040](https://github.com/leciric/agentbox/issues/1040)) ([ff99ed1](https://github.com/leciric/agentbox/commit/ff99ed1ca1167fd765550f22fbd0d1095e6c056f))
* give desktop light and dark themes the new AgentBox look ([#1021](https://github.com/leciric/agentbox/issues/1021)) ([09a8480](https://github.com/leciric/agentbox/commit/09a84806fc518492667c72f18b306d4131e5a1ff))
* hooks take per-agent hook_vars, run conditionally with when, and fall back with {{a | b}} ([#1003](https://github.com/leciric/agentbox/issues/1003)) ([6a8274a](https://github.com/leciric/agentbox/commit/6a8274ac656bde685d01b0168521e074208a43e4))
* hub image and Helm chart for running an AgentBox server ([#1030](https://github.com/leciric/agentbox/issues/1030)) ([3c40ff6](https://github.com/leciric/agentbox/commit/3c40ff698d76fb18fd4e265b4ea9ff290529b80b))
* install a missing Claude Code, Codex, OpenCode, Cursor, Gemini CLI or Copilot CLI from the app, then sign in ([#1007](https://github.com/leciric/agentbox/issues/1007)) ([ec56609](https://github.com/leciric/agentbox/commit/ec56609febccca530b74194b0c684d055c778278))
* manage agent lifecycle hooks from the CLI with agentbox hooks ([#1014](https://github.com/leciric/agentbox/issues/1014)) ([09928cd](https://github.com/leciric/agentbox/commit/09928cd490fbc93d7e7162c00e173f0c6ed6b92d))
* new projects with a GitHub remote have their agents open their own pull requests by default ([#1011](https://github.com/leciric/agentbox/issues/1011)) ([4f00c13](https://github.com/leciric/agentbox/commit/4f00c13eecb95d9fdcf755c6036e6c1fd9e51dc9))
* one hub serves several named pools ([#1114](https://github.com/leciric/agentbox/issues/1114)) ([5bb84e7](https://github.com/leciric/agentbox/commit/5bb84e7ba4955cd0d2ebfa99060d245db45f4ffb))
* one place for AI accounts: Settings → AI accounts sets which accounts each project may use and its default per tool ([#1067](https://github.com/leciric/agentbox/issues/1067)) ([e9e7172](https://github.com/leciric/agentbox/commit/e9e717211b302563b7f2dc0fba80ce9ddb834466))
* open several app windows, each on its own page and computer, reopened on the next launch ([#1065](https://github.com/leciric/agentbox/issues/1065)) ([c982d3b](https://github.com/leciric/agentbox/commit/c982d3b613b43ea58085902d5a0d83d1b5e1e5da))
* phone notifications say where their project stands, grouped by project, with a progress notification on Android ([#1086](https://github.com/leciric/agentbox/issues/1086)) ([4218e4b](https://github.com/leciric/agentbox/commit/4218e4b877f1924c62674d8234ddbc3c4187e5e7))
* pick the AI tool, model and effort, and attach pictures, from the phone's chat ([#987](https://github.com/leciric/agentbox/issues/987)) ([0f8e622](https://github.com/leciric/agentbox/commit/0f8e62290b19d7401569f2e1fc9535f04c1b969e))
* project Settings is regrouped into General, Agents, Pull requests, Lead chat, Sharing and Advanced ([#1068](https://github.com/leciric/agentbox/issues/1068)) ([c5a8d3d](https://github.com/leciric/agentbox/commit/c5a8d3d17add1b8096b4ff520864bef96bdd60a2))
* questions about an agent's progress sent mid-turn are answered by AgentBox without interrupting it ([#1089](https://github.com/leciric/agentbox/issues/1089)) ([ff0944f](https://github.com/leciric/agentbox/commit/ff0944f312f2baff5d3076cd44451f2070c55735))
* recordings are kept as recorded unless asked to edit, and one screenshot is the default proof ([#972](https://github.com/leciric/agentbox/issues/972)) ([52c06e6](https://github.com/leciric/agentbox/commit/52c06e65d847b0fe2b94d7de0b7a33671eca4fee))
* secrets given to agents are masked as ‹secret:NAME› in chats, events, exports and memory ([#1066](https://github.com/leciric/agentbox/issues/1066)) ([1559231](https://github.com/leciric/agentbox/commit/15592314cf82d69061303fdd5f845ed924e498a1))
* Settings → AI accounts shows every account's usage limits ([#1096](https://github.com/leciric/agentbox/issues/1096)) ([d836b87](https://github.com/leciric/agentbox/commit/d836b87b845b6062f9b690772e70c4406739b9ca))
* Settings → Computers lists every hub the daemon knows, token-only ones included, and Settings gets a People overview ([#1070](https://github.com/leciric/agentbox/issues/1070)) ([9169646](https://github.com/leciric/agentbox/commit/91696466c02dade0b4f2cd745919adee60f093c6))
* Settings → Other AgentBoxes shows what you share and what is shared with you, with one access select for both ([#1026](https://github.com/leciric/agentbox/issues/1026)) ([4fee47e](https://github.com/leciric/agentbox/commit/4fee47ee35aa7ea7a87b48b6b9f0d274e1d32370))
* share a project with people from its own Settings → Sharing ([#1042](https://github.com/leciric/agentbox/issues/1042)) ([f9d898d](https://github.com/leciric/agentbox/commit/f9d898de6ad339827dffd886b69302e8b32d6b62))
* sign in to your hub account on the phone and reach your machines through it ([#988](https://github.com/leciric/agentbox/issues/988)) ([18b6bfa](https://github.com/leciric/agentbox/commit/18b6bfae6c6677c6c4b162347f17f4565754ba79))
* switch a running agent's chat to another AI tool, carrying the conversation over ([#982](https://github.com/leciric/agentbox/issues/982)) ([e41f870](https://github.com/leciric/agentbox/commit/e41f8700eb926eb3e456d39fe60201108bcb795c))
* sync a project with your other computers over AgentBox Connect, peer to peer ([#1055](https://github.com/leciric/agentbox/issues/1055)) ([965110b](https://github.com/leciric/agentbox/commit/965110b457ef199b1f4c1015ea4be3a66f73c41f))
* the AgentBox daemon can run without Incus, placing every agent on a pool ([#1031](https://github.com/leciric/agentbox/issues/1031)) ([e922509](https://github.com/leciric/agentbox/commit/e922509d98efdd9097007e63b13979594e321917))
* the app adapts to an AgentBox server, hiding what needs Incus ([#1034](https://github.com/leciric/agentbox/issues/1034)) ([381bffa](https://github.com/leciric/agentbox/commit/381bffa685d9c2dd4a94e956171e1278425147d4))
* the desktop and phone apps reach each computer over the best route by themselves (LAN, tunnel, Connect, hub) ([#1057](https://github.com/leciric/agentbox/issues/1057)) ([a9d7b03](https://github.com/leciric/agentbox/commit/a9d7b033d4b1f0da3bdc50e46322c26b52c340f8))
* the lead and the New agent dialog run agents on your other AgentBox Connect computers ([#1047](https://github.com/leciric/agentbox/issues/1047)) ([0ff0d80](https://github.com/leciric/agentbox/commit/0ff0d80a1a7d3fdb6b046f24772b0f94ab60ec6d))
* the phone app keeps a project's todo list and shows its pull requests with checks, labels and merge when green ([#997](https://github.com/leciric/agentbox/issues/997)) ([1afb4de](https://github.com/leciric/agentbox/commit/1afb4decfc795e05c931ac9f6cc3bcc446175b8d))
* the phone app shows an agent's and a pull request's changed files and each file's diff ([#989](https://github.com/leciric/agentbox/issues/989)) ([c798150](https://github.com/leciric/agentbox/commit/c798150af9aa329b25e1043a62c2dee3d56604f1))
* the phone app shows usage and limits, a project's schedules and your notifications ([#991](https://github.com/leciric/agentbox/issues/991)) ([8472c00](https://github.com/leciric/agentbox/commit/8472c0042257014375b38096c6e0b7be8b046166))
* the phone app stops, pauses, retires an agent and sets its goal ([#986](https://github.com/leciric/agentbox/issues/986)) ([ea990b3](https://github.com/leciric/agentbox/commit/ea990b3c7b1fb62661942023a7cdcd5ebda63f3a))
* the pool's Helm chart runs several runner pools (runner.pools), each with its own nodes, RuntimeClass, resources and size, such as an amd64 Kata pool beside the arm64 one ([#1111](https://github.com/leciric/agentbox/issues/1111)) ([a83a9eb](https://github.com/leciric/agentbox/commit/a83a9eb48e5e888335f0be81369dd0fef0e85085))
* the review warns when a branch adds or changes files that make AI tools or CI run code ([#1063](https://github.com/leciric/agentbox/issues/1063)) ([02e4612](https://github.com/leciric/agentbox/commit/02e4612bc905dd1ef7d7c888a9a6237abdb10b49))
* To review drops claim and gap clutter, and work back from Request changes is marked Updated with what's new ([#975](https://github.com/leciric/agentbox/issues/975)) ([1d81676](https://github.com/leciric/agentbox/commit/1d81676c16f2466a8920c8350fa21d09bf0928fc))
* Windows setup diagnoses why WSL 2 can't start and fixes what it can behind one administrator prompt ([#1008](https://github.com/leciric/agentbox/issues/1008)) ([b759681](https://github.com/leciric/agentbox/commit/b7596817965a53aaa5c1fe741390276d6e5b0431))


### Fixed

* a chat continued from a summary no longer says it couldn't be resumed ([#998](https://github.com/leciric/agentbox/issues/998)) ([e759533](https://github.com/leciric/agentbox/commit/e759533aef9f7b3292fbd854b12664d045803d53))
* a chat switched to Codex or Cursor follows the project's account until one is picked ([#1029](https://github.com/leciric/agentbox/issues/1029)) ([d796a72](https://github.com/leciric/agentbox/commit/d796a72762f33f89b5565652b2f44d9bf5438a32))
* a Connect computer's row in the computer switcher no longer overflows, and its icon lines up with the others ([#1077](https://github.com/leciric/agentbox/issues/1077)) ([520e4d7](https://github.com/leciric/agentbox/commit/520e4d7a1fd51bbef28e66695d524760867f4f3a))
* a goal's pr_open sees the pull request an agent opened from its branch, and clearing a blocked goal stops it needing you ([#1000](https://github.com/leciric/agentbox/issues/1000)) ([0fb9496](https://github.com/leciric/agentbox/commit/0fb94961ca9069a3cfdb273e6f23750ecb332f27))
* a phone signed in to AgentBox Connect can open a computer on its own network again, and the computer logs why it refuses one ([#1073](https://github.com/leciric/agentbox/issues/1073)) ([f84a22b](https://github.com/leciric/agentbox/commit/f84a22b2dec07e608ce0139416feca86e00eb06a))
* a pool agent its pool lets go of no longer blanks the window with "e is not iterable" ([#976](https://github.com/leciric/agentbox/issues/976)) ([afddfda](https://github.com/leciric/agentbox/commit/afddfdad05d65bcca4a53c44f401881ea0a969a2))
* a pool agent's Claude Code session survives its runner pod being preempted or evicted ([#999](https://github.com/leciric/agentbox/issues/999)) ([e38d08e](https://github.com/leciric/agentbox/commit/e38d08e56853a6340826ab5e220194d6e8bc650b))
* a pool agent's pull request goal is met once its PR is open ([#996](https://github.com/leciric/agentbox/issues/996)) ([762e7e8](https://github.com/leciric/agentbox/commit/762e7e8b4a712e1e91fe339b85118424a13662f5))
* a project base no longer breaks every new agent once the agent it was saved from is destroyed ([#1095](https://github.com/leciric/agentbox/issues/1095)) ([443d3ca](https://github.com/leciric/agentbox/commit/443d3cac3aa0ffa82343b56af9e82dfc2e1aaa24))
* a review whose pull request was merged, closed or never opened can be marked reviewed, or reviewed and its agent retired ([#970](https://github.com/leciric/agentbox/issues/970)) ([22b9495](https://github.com/leciric/agentbox/commit/22b9495c5e7f334617317a88b1ef9b9b03e4f748))
* a stopped agent starts with its secrets and login in place ([#1039](https://github.com/leciric/agentbox/issues/1039)) ([6be7236](https://github.com/leciric/agentbox/commit/6be72368a533ab64d6774aaeadfcfd3acaf35c66))
* agent lifecycle hooks resume after a restart, run in parallel, fill in the default model and warn about disconnected connectors ([#1015](https://github.com/leciric/agentbox/issues/1015)) ([bf9f0c1](https://github.com/leciric/agentbox/commit/bf9f0c1190eeec67bdb73e1c46fe3b1df331a4b1))
* agentbox auth codex works in AgentBox's VM, and the app can log in to Codex ([#1017](https://github.com/leciric/agentbox/issues/1017)) ([f7dbe69](https://github.com/leciric/agentbox/commit/f7dbe69ef880168790c0b6425ec24cbe46815ca0))
* agents that finished on another Connect computer are in the Work page's review list ([#1079](https://github.com/leciric/agentbox/issues/1079)) ([9427648](https://github.com/leciric/agentbox/commit/9427648eb095d492ccac1d2d7bba76a304b0a59e))
* an agent destroyed on another computer is no longer listed here for ever ([#1087](https://github.com/leciric/agentbox/issues/1087)) ([9b7ba78](https://github.com/leciric/agentbox/commit/9b7ba78ca109c17165f93aa94c5cb56e43f9f6ef))
* an agent that opens its pull request or meets its goal after finishing with nothing to review now joins Ready to review ([#1001](https://github.com/leciric/agentbox/issues/1001)) ([ab554cd](https://github.com/leciric/agentbox/commit/ab554cd0ef83639aae780c3cd7325c90c07a0112))
* an AgentBox server's leads can't read the hub's secrets ([#1053](https://github.com/leciric/agentbox/issues/1053)) ([3246f5c](https://github.com/leciric/agentbox/commit/3246f5cb6dbcdc4f0a7f81a8ec800096aacfb88a))
* an AgentBox server's leads reach the daemon's own socket from their container ([#1064](https://github.com/leciric/agentbox/issues/1064)) ([b648e64](https://github.com/leciric/agentbox/commit/b648e642551a83caf34b86a4a09cf88533610ffe))
* an AgentBox server's leads, and Gemini leads, get AgentBox's tools and current connectors ([#1050](https://github.com/leciric/agentbox/issues/1050)) ([d36b7b7](https://github.com/leciric/agentbox/commit/d36b7b7ba59760ae99fb1c020a07ec14fa46fe87))
* an AI-tools install cut off by the VM stopping is found and installed again, and stopping the VM writes its disk first ([#1084](https://github.com/leciric/agentbox/issues/1084)) ([42373d0](https://github.com/leciric/agentbox/commit/42373d0344fb7778917bec84f9234d04cfed05d2))
* CodeRabbit's review of the AgentBox server fixes ([#1048](https://github.com/leciric/agentbox/issues/1048), [#1050](https://github.com/leciric/agentbox/issues/1050), [#1053](https://github.com/leciric/agentbox/issues/1053)) ([#1072](https://github.com/leciric/agentbox/issues/1072)) ([2c318ce](https://github.com/leciric/agentbox/commit/2c318cebf9a163d7a46e8192a24085295a561647))
* CodeRabbit's review of the hub's own AgentBox ([#1033](https://github.com/leciric/agentbox/issues/1033)) ([#1041](https://github.com/leciric/agentbox/issues/1041)) ([ff18a2e](https://github.com/leciric/agentbox/commit/ff18a2e06ba9bfb82860a0aaa8b7d9fcd0d20fbe))
* Codex agents finish and reach review when they leave a server running ([#1044](https://github.com/leciric/agentbox/issues/1044)) ([3c4934f](https://github.com/leciric/agentbox/commit/3c4934f3c97401ce0cb1aa8f93c9567f80eb3511))
* commits are by the GitHub account a project pushes with, and a project can set its own commit author ([#1088](https://github.com/leciric/agentbox/issues/1088)) ([08774dc](https://github.com/leciric/agentbox/commit/08774dc59067ebe5a83f1c4a5cc82a8d79a5f061))
* dictation keeps listening through pauses until you tap the mic, send, or leave ([#1037](https://github.com/leciric/agentbox/issues/1037)) ([2f3eecf](https://github.com/leciric/agentbox/commit/2f3eecfdce1d059f21612ba1236b3092bdf30514))
* Docker works in Kata runners (overlay on virtio-fs) ([#1116](https://github.com/leciric/agentbox/issues/1116)) ([ea345eb](https://github.com/leciric/agentbox/commit/ea345eb4adcb303e52c08383cf0315a0b1b89320))
* fewer false crash reports, and real daemon crashes report where they happened ([#995](https://github.com/leciric/agentbox/issues/995)) ([ffdabe8](https://github.com/leciric/agentbox/commit/ffdabe83dd3b9ed14a2338a6caa017bc39449488))
* goals no longer block on pull request and CI checks ([#1018](https://github.com/leciric/agentbox/issues/1018)) ([9c5819c](https://github.com/leciric/agentbox/commit/9c5819cfaf725a81642b06f393c861e785a20944))
* idle chats keep their history: compacted in place before the cache expires ([#990](https://github.com/leciric/agentbox/issues/990)) ([889084e](https://github.com/leciric/agentbox/commit/889084e8e38c748e805b39b9d3aabc149d1268d7))
* keyboard focus on inputs and the composer is quieter, a thin border instead of a ring ([#1023](https://github.com/leciric/agentbox/issues/1023)) ([2f7ba65](https://github.com/leciric/agentbox/commit/2f7ba6500bc5adeea535a14b356827dd855aecf3))
* linking a computer on AgentBox Connect no longer fails with a Cloudflare 1030 error ([#1069](https://github.com/leciric/agentbox/issues/1069)) ([64e7e6b](https://github.com/leciric/agentbox/commit/64e7e6b73a7b3d01efca474547288cb8a76178a4))
* merging a pull request moves on at once instead of waiting for GitHub ([#979](https://github.com/leciric/agentbox/issues/979)) ([7516e5c](https://github.com/leciric/agentbox/commit/7516e5c85b032deb8ec4bb51d7dfa018a67b6609))
* phone hints and docs point at Settings → Computers, and the phone's icons stop warning on web ([#1060](https://github.com/leciric/agentbox/issues/1060)) ([72173cb](https://github.com/leciric/agentbox/commit/72173cb25736abbc17b9963528e281040830ce4f))
* read aloud with the system voice works on Linux when speech-dispatcher is installed, and says what to do when it isn't ([#1112](https://github.com/leciric/agentbox/issues/1112)) ([cc7fc93](https://github.com/leciric/agentbox/commit/cc7fc93e84463ccf833a710aac980af9ae7f60ac))
* switching a project chat's Claude Code account takes effect even while it has background work running or is at the old account's usage limit ([#1104](https://github.com/leciric/agentbox/issues/1104)) ([c767a50](https://github.com/leciric/agentbox/commit/c767a50ae9b880afe50b3889ad6274d31b631115))
* the Add a project dialog is wider and keeps its tabs, Browse button, accounts and Add button inside the box ([#1002](https://github.com/leciric/agentbox/issues/1002)) ([60363d0](https://github.com/leciric/agentbox/commit/60363d0140f9e7829ee703a821d16042e161ed6f))
* the agent list no longer fails to load when another Connect computer is offline ([#1076](https://github.com/leciric/agentbox/issues/1076)) ([f57a635](https://github.com/leciric/agentbox/commit/f57a6358bbd0b55892ba03661ebc338a4e403797))
* the AgentBox server chart starts on a fresh volume and Postgres, and serves the app ([#1051](https://github.com/leciric/agentbox/issues/1051)) ([971d762](https://github.com/leciric/agentbox/commit/971d7627764f6db52e1dce52cd86e5d97d5f4a87))
* the AgentBox server's setup check, clones, pool agents' git identity and phone pairing limits ([#1052](https://github.com/leciric/agentbox/issues/1052)) ([66ae4f5](https://github.com/leciric/agentbox/commit/66ae4f554ef9c216d6fb93d905d8de62abaa3ba4))
* the app icon's cube fills more of its tile ([#1046](https://github.com/leciric/agentbox/issues/1046)) ([f6aa1e9](https://github.com/leciric/agentbox/commit/f6aa1e95fbbd790e3400385a2f7b1cc0484b60de))
* the app icon's cube no longer has cream slivers at its top corners ([#1054](https://github.com/leciric/agentbox/issues/1054)) ([29e1839](https://github.com/leciric/agentbox/commit/29e1839c311ae6a833edfa4cc89164c546fb5f41))
* the app on an AgentBox server: phones, the lead's tool check and wording ([#1049](https://github.com/leciric/agentbox/issues/1049)) ([cdecada](https://github.com/leciric/agentbox/commit/cdecada72fe10df894d2efb6df25c1ea68193eef))
* the base image repairs Incus' pool, bridge and default profile before it builds, and on mirrored WSL makes incusbr0 serve DHCP only with Windows' own DNS ([#1006](https://github.com/leciric/agentbox/issues/1006)) ([7fe08a1](https://github.com/leciric/agentbox/commit/7fe08a162077090a66d6092b0ff53d66f782249d))
* the downloads page lists the current releases again ([#1019](https://github.com/leciric/agentbox/issues/1019)) ([f18be12](https://github.com/leciric/agentbox/commit/f18be12b8f4c220fe4c8c2f0f8d6eb491b268e2f))
* the hub's own AgentBox serves only the API a remote environment does ([#1048](https://github.com/leciric/agentbox/issues/1048)) ([6adecaf](https://github.com/leciric/agentbox/commit/6adecaf4018720611aa017f5104664be8053d541))
* the lead can create Codex agents, and Codex agents run on the model and effort you choose ([#1080](https://github.com/leciric/agentbox/issues/1080)) ([83cc670](https://github.com/leciric/agentbox/commit/83cc670b49540701ed050575f522dafe924b90cf))
* the lead keeps an agent until you've reviewed its pull request ([#983](https://github.com/leciric/agentbox/issues/983)) ([d40e1aa](https://github.com/leciric/agentbox/commit/d40e1aa0ae694002de4c41d9d1ae4205df54fbbd))
* the model is told when its previous turn ended with an error, so it doesn't assume you stopped it ([#981](https://github.com/leciric/agentbox/issues/981)) ([b66faca](https://github.com/leciric/agentbox/commit/b66faca42f0518bb6ceccafd986853398bcc8a1e))
* the phone app connects on your home Wi-Fi again, and shows whether it reaches your computer over the local network or the internet ([#1103](https://github.com/leciric/agentbox/issues/1103)) ([0d4b669](https://github.com/leciric/agentbox/commit/0d4b669f5693edab892969c2a4c8d11a196a2236))
* the phone app is labelled for screen readers and keeps 44pt touch targets at large text sizes ([#994](https://github.com/leciric/agentbox/issues/994)) ([4642334](https://github.com/leciric/agentbox/commit/464233444371afd88f8bc3870b299229d69842eb))
* the phone opens a long chat at once instead of loading forever, reading only its newest items and each step's output when you tap it ([#1038](https://github.com/leciric/agentbox/issues/1038)) ([e44f757](https://github.com/leciric/agentbox/commit/e44f75775429c8a64ac4b80e50ff364285a6f66c))
* the presence line no longer breaks the review banner away from the chat's composer ([#1035](https://github.com/leciric/agentbox/issues/1035)) ([f91deb6](https://github.com/leciric/agentbox/commit/f91deb6026bd298bf0ce07b06fb08055cd9a0b2c))
* the warning about files that make tools run code no longer counts what main merged into the branch ([#1071](https://github.com/leciric/agentbox/issues/1071)) ([37ef02a](https://github.com/leciric/agentbox/commit/37ef02a78b426b31453784481603fca62b56b39e))
* updating the AppImage refreshes the launcher's icon and entry ([#1045](https://github.com/leciric/agentbox/issues/1045)) ([ecc983a](https://github.com/leciric/agentbox/commit/ecc983a7d4faf2cb729e4781376ba52c88d408c3))
* usage stats count GPT-6, Gemini 4 and other new models by name ([#1081](https://github.com/leciric/agentbox/issues/1081)) ([e7e78c8](https://github.com/leciric/agentbox/commit/e7e78c8c3564334ff90e5b2dbdfe6777ea3ed3b0))
* What's new shows each nightly's own changes, and its arrows go the right way ([#980](https://github.com/leciric/agentbox/issues/980)) ([8cb0c47](https://github.com/leciric/agentbox/commit/8cb0c47491ab591244c0768f2c0a87e4c33d76e9))


### Changed

* Jobs moves from the sidebar into Settings ([#978](https://github.com/leciric/agentbox/issues/978)) ([42bc72a](https://github.com/leciric/agentbox/commit/42bc72af3665d1a33eb1d6ee28943f310463fea1))

## [0.19.0](https://github.com/leciric/agentbox/compare/v0.18.0...v0.19.0) (2026-12-08)


### Added

* a cleaner, quieter look in both apps, after macOS: flat panels, hairlines, softer colour, one set of design tokens ([#756](https://github.com/leciric/agentbox/issues/756)) ([a49a181](https://github.com/leciric/agentbox/commit/a49a1816fadf9acfab292165438271a9704b35ef))
* a Deep Ocean look, after Material Theme's high-contrast Deep Ocean ([#893](https://github.com/leciric/agentbox/issues/893)) ([b688a84](https://github.com/leciric/agentbox/commit/b688a8481c58a18aadcc15b241ad514b5c28ecb0))
* a full-window review with the agent's task, report and every check beside the proof, and pairs that open on what changed ([#933](https://github.com/leciric/agentbox/issues/933)) ([7b4f0e7](https://github.com/leciric/agentbox/commit/7b4f0e74c5a1886fa33cceef3af982e8017ab930))
* a guest in a shared project can run its agents on their own PC ([#821](https://github.com/leciric/agentbox/issues/821)) ([9a00ab9](https://github.com/leciric/agentbox/commit/9a00ab9988bda119ae654ec85746c77ce65f17f2))
* a hub setting makes every signed-in user an admin with the owner's rights ([#960](https://github.com/leciric/agentbox/issues/960)) ([9edb510](https://github.com/leciric/agentbox/commit/9edb51027688cc32717e1fc2a09f8440ec3ad857))
* a memory that would drop paths, URLs or errors from the one it replaces no longer supersedes it ([#918](https://github.com/leciric/agentbox/issues/918)) ([fad356f](https://github.com/leciric/agentbox/commit/fad356f2a75b305c8e4bc3b6059201eafe69d3a8))
* a paired phone can switch a chat's AI tool and account among those signed in ([#930](https://github.com/leciric/agentbox/issues/930)) ([5191a11](https://github.com/leciric/agentbox/commit/5191a1133374787c83373d57c3fc1a39af7ddd14))
* a project gets a pool by choosing it in its own settings, with no separate list on the pool ([#897](https://github.com/leciric/agentbox/issues/897)) ([f96316c](https://github.com/leciric/agentbox/commit/f96316c6400a0eb5da3fa9f77e492bd0c2ca17f0))
* a project's lead can ask the Home chat to run something on your computer ([#849](https://github.com/leciric/agentbox/issues/849)) ([e23cad4](https://github.com/leciric/agentbox/commit/e23cad4ca007f128b4ec0c882cfe1ce6ca0befd3))
* a shared project takes your messages while its owner is offline and sends them when it's back ([#827](https://github.com/leciric/agentbox/issues/827)) ([05f92b3](https://github.com/leciric/agentbox/commit/05f92b35d953789c59f1c04c07b3fb7a57b1663b))
* add any folder as a project: AgentBox makes it a git repository, and agents' branches merge locally when there's no remote ([#762](https://github.com/leciric/agentbox/issues/762)) ([efa93f4](https://github.com/leciric/agentbox/commit/efa93f4126aaa8cad07fa24dc68448907a4d1478))
* agent lifecycle hooks: the project's chat can have a connector's tool called before each agent is created and after it is retired ([#958](https://github.com/leciric/agentbox/issues/958)) ([7426ddf](https://github.com/leciric/agentbox/commit/7426ddf66506dcdc29883d0ebc73242096481301))
* agentbox timing shows where agents' time goes: the model, tools and heavy commands ([#797](https://github.com/leciric/agentbox/issues/797)) ([3cc32c2](https://github.com/leciric/agentbox/commit/3cc32c2664ba27b49c4d67f6a8e081677b3cc65b))
* agents can run on a Kubernetes pool behind a hub ([#851](https://github.com/leciric/agentbox/issues/851)) ([24ecd2f](https://github.com/leciric/agentbox/commit/24ecd2fc4e59891a7647102a8e7ab10c88f43712))
* agents declare what their work does and point at the proof, and the review opens on their own claims ([#939](https://github.com/leciric/agentbox/issues/939)) ([9f499bd](https://github.com/leciric/agentbox/commit/9f499bd07ae81bc9987528df0c177e8d6a735a94))
* agents see and drive the iOS Simulator by its accessibility tree, with agentbox ios ui, tap, type --into, scroll-to and wait ([#746](https://github.com/leciric/agentbox/issues/746)) ([563c32c](https://github.com/leciric/agentbox/commit/563c32c785f3593bcab80305ccdce3bf9b384fdd))
* agents together and project chats each get a memory ceiling in the VM, and a chat killed for memory says so and starts again ([#755](https://github.com/leciric/agentbox/issues/755)) ([de9601d](https://github.com/leciric/agentbox/commit/de9601dbc5f1b3a734d9fd0cefb6a4a202f9c611))
* agents waiting on you sit at the top of the sidebar ([#904](https://github.com/leciric/agentbox/issues/904)) ([b684229](https://github.com/leciric/agentbox/commit/b6842298f1cd4a35f554770e4941ac3f18bb36a3))
* an agent's turn survives the pool's hub rolling: its streams to the runner resume through another replica where they stopped ([#945](https://github.com/leciric/agentbox/issues/945)) ([c6774d8](https://github.com/leciric/agentbox/commit/c6774d817f82e154c5d6e3da652925e0d8cf46bd))
* an agent's work is reviewed, screenshots included, before the lead says it's done ([#835](https://github.com/leciric/agentbox/issues/835)) ([1a66bb9](https://github.com/leciric/agentbox/commit/1a66bb9ef7def415746c50c739fa1b0e9f25b9ae))
* browse a project's memories in the native app, and share them with co-workers through the repository ([#772](https://github.com/leciric/agentbox/issues/772)) ([88ea6e7](https://github.com/leciric/agentbox/commit/88ea6e7890404952d3e3227df65156a77b06948e))
* browse and view a project's media from the phone ([#845](https://github.com/leciric/agentbox/issues/845)) ([d6ecc6b](https://github.com/leciric/agentbox/commit/d6ecc6b9ef910817fc58b6c36373ee60a18111a0))
* change how AgentBox looks and is laid out by asking in chat ([#836](https://github.com/leciric/agentbox/issues/836)) ([559e934](https://github.com/leciric/agentbox/commit/559e934366301951c244191ed6e00eb7a762bbc4))
* cockpit mode in the native app ([#775](https://github.com/leciric/agentbox/issues/775)) ([365f542](https://github.com/leciric/agentbox/commit/365f54211153a119929b453150287b34b08d590f))
* cockpit mode, an experimental view of every project's lead and agent at once for very wide screens ([#770](https://github.com/leciric/agentbox/issues/770)) ([c41105d](https://github.com/leciric/agentbox/commit/c41105d858ecbaf00eb2ff734ca320c648402928))
* connect pools in the apps, choose where a project's and a new agent's machines run, and follow a pool agent's place in the queue ([#855](https://github.com/leciric/agentbox/issues/855)) ([63d82c2](https://github.com/leciric/agentbox/commit/63d82c252a94d51db7f35a8ea8d26d784c1f72b0))
* continue an agent on another machine, moving it between this machine and a pool with its work and conversation ([#934](https://github.com/leciric/agentbox/issues/934)) ([705a881](https://github.com/leciric/agentbox/commit/705a88124d4961ecd9f71fdc1f6e9c1a021d74a1))
* decline an agent's work from the review, closing its pull request and stopping it ([#957](https://github.com/leciric/agentbox/issues/957)) ([3062c88](https://github.com/leciric/agentbox/commit/3062c880673dba18e0c425d6a61493ed1ab07420))
* diagrams, pictures and pages in the native app's chat open large, with zoom and pan ([#778](https://github.com/leciric/agentbox/issues/778)) ([db873f2](https://github.com/leciric/agentbox/commit/db873f2f2c69db8f5c97eeb1e52f1752b7b59669))
* drag the projects in no section into your own order in the sidebar ([#748](https://github.com/leciric/agentbox/issues/748)) ([294484f](https://github.com/leciric/agentbox/commit/294484ff17e7680c23fcfc09900c8060ce9acdb3))
* finished agents are cleaned up on their own after an idle wait, and past agents can be restored as they were ([#935](https://github.com/leciric/agentbox/issues/935)) ([55b64bd](https://github.com/leciric/agentbox/commit/55b64bd4c68fdd55748a3d3153ef86aa70f760e8))
* group the project chat's session tabs, each group one button with its sessions in a menu ([#765](https://github.com/leciric/agentbox/issues/765)) ([5257181](https://github.com/leciric/agentbox/commit/52571818819a77d3e382052ab6dc8f783e9e362f))
* hide navigation items you don't use, and bring them back from Settings ([#928](https://github.com/leciric/agentbox/issues/928)) ([74643f1](https://github.com/leciric/agentbox/commit/74643f1fbd178827f239f8166cb4680dbc776687))
* Home's Dashboard brings back the Overview, with recent work, and adds a graph of how projects and agents connect ([#908](https://github.com/leciric/agentbox/issues/908)) ([84f453b](https://github.com/leciric/agentbox/commit/84f453b08da2fdb29bdf762afe0e8eb90acb6afa))
* hub admin console with live and past agents and a secrets page ([#890](https://github.com/leciric/agentbox/issues/890)) ([016535a](https://github.com/leciric/agentbox/commit/016535a62fd2e95b949995444fa25225b956e321))
* idle chats are compacted when their cache expires, so the next message doesn't resend everything ([#906](https://github.com/leciric/agentbox/issues/906)) ([e74f9eb](https://github.com/leciric/agentbox/commit/e74f9eb75c4bf28d67329d303277f2ffc5e4705c))
* images in the Files panel zoom and show their dimensions and size ([#927](https://github.com/leciric/agentbox/issues/927)) ([a4e7daf](https://github.com/leciric/agentbox/commit/a4e7dafbc1d49492b1096ed6bb1992deaae7bb9f))
* install with one line on a Mac and on Windows, Setup installs WSL itself, and the native app gets a Windows installer and sets AgentBox up ([#759](https://github.com/leciric/agentbox/issues/759)) ([19b9fd3](https://github.com/leciric/agentbox/commit/19b9fd3010a647769a8e843dd9eb03a55dd53934))
* leads message projects on a paired AgentBox, both ways, with message_project ([#892](https://github.com/leciric/agentbox/issues/892)) ([a408053](https://github.com/leciric/agentbox/commit/a408053591109987712bbb6bc1c843fc834e6f2c))
* memories say who wrote them, and an agent or a distillation can't quietly replace yours or the chat's ([#919](https://github.com/leciric/agentbox/issues/919)) ([7997ece](https://github.com/leciric/agentbox/commit/7997eceb4101c49a8483cab87b51bcfe74cc2547))
* middle-click a chat tab to close it ([#920](https://github.com/leciric/agentbox/issues/920)) ([4a250d5](https://github.com/leciric/agentbox/commit/4a250d598450a41302d4ee0b2414a0ffc0133b63))
* move an agent to a paired AgentBox, with its work, conversation, records and pull request ([#938](https://github.com/leciric/agentbox/issues/938)) ([c8b33bb](https://github.com/leciric/agentbox/commit/c8b33bb7487d72b0861b9bca7b59693b048e330f))
* new project chats start on Bypass permissions, like new agents ([#760](https://github.com/leciric/agentbox/issues/760)) ([452fc31](https://github.com/leciric/agentbox/commit/452fc317f7bd4a5c2da4ed7213aeaa86f984aded))
* open an agent's worktree in your editor, inside its machine over SSH ([#800](https://github.com/leciric/agentbox/issues/800)) ([06a5f74](https://github.com/leciric/agentbox/commit/06a5f74d8ea26984f2d43f22b9a21eba92863393))
* other apps use AgentBox over MCP without a hub, on this computer or through a Cloudflare tunnel ([#815](https://github.com/leciric/agentbox/issues/815)) ([e8e290e](https://github.com/leciric/agentbox/commit/e8e290e4a63161931f8e1a0469bb00c38305f8b6))
* play audio files right in the chat ([#838](https://github.com/leciric/agentbox/issues/838)) ([ffd19d9](https://github.com/leciric/agentbox/commit/ffd19d9380756e7ac9506b7a6b109682fe8c4862))
* pool agents come back on a new runner by themselves when theirs is evicted, preempted or drained ([#886](https://github.com/leciric/agentbox/issues/886)) ([252b45b](https://github.com/leciric/agentbox/commit/252b45bff5d5d1277da8f93ef8a2918e18e54ee0))
* pool agents keep working while AgentBox is closed, and pick up again when it comes back ([#965](https://github.com/leciric/agentbox/issues/965)) ([a6b22cb](https://github.com/leciric/agentbox/commit/a6b22cbf13af4d39b7a624b39369de21839732a2))
* pool agents show their pool, runner pod, node and queue state, and lists mark local and pool agents ([#885](https://github.com/leciric/agentbox/issues/885)) ([7178c04](https://github.com/leciric/agentbox/commit/7178c041a7405fedc76261744fa8821f6f35aad1))
* pool agents show their runner pod's CPU, memory, disk and processes ([#873](https://github.com/leciric/agentbox/issues/873)) ([3fd628a](https://github.com/leciric/agentbox/commit/3fd628a80e9a158259144056fbe4fe8a474b4108))
* pool runner pods can run Docker, opt-in per chart with runner.docker.enabled ([#871](https://github.com/leciric/agentbox/issues/871)) ([4a57ff3](https://github.com/leciric/agentbox/commit/4a57ff30fd442f7545801b183aed66dd18102a07))
* project settings are grouped by what you look for, with plain-language labels and descriptions ([#894](https://github.com/leciric/agentbox/issues/894)) ([d66451f](https://github.com/leciric/agentbox/commit/d66451f61ec4d50dd80d3d9b6994953c3bdb5709))
* projects have a todo list you and the project's chat can keep, and a todo starts an agent in one click ([#763](https://github.com/leciric/agentbox/issues/763)) ([7044de9](https://github.com/leciric/agentbox/commit/7044de9a0611fc75bca144084238836f09d71b20))
* recordings in the review cut themselves into steps, skip where nothing moves, start at a claim's step, and pairs compare step by step ([#940](https://github.com/leciric/agentbox/issues/940)) ([cb2cbf1](https://github.com/leciric/agentbox/commit/cb2cbf1e0219f89306e1ddbdc018cbc1dcdb3063))
* run an agent pool on Kubernetes with a Helm chart, and publish its images ([#853](https://github.com/leciric/agentbox/issues/853)) ([91051f3](https://github.com/leciric/agentbox/commit/91051f3abb983557fcb6ea6270686078e7f71e3c))
* running the app, the desktop and recordings waits its turn for a run slot, and coding never waits ([#799](https://github.com/leciric/agentbox/issues/799)) ([7f6ebe6](https://github.com/leciric/agentbox/commit/7f6ebe68484ce3fab75a31b33015161e5621355d))
* saving a memory now says when similar ones already exist, so they can be superseded ([#917](https://github.com/leciric/agentbox/issues/917)) ([5a8162e](https://github.com/leciric/agentbox/commit/5a8162e4e85657d68a40cd1277bb0d441911a310))
* see a pull request's changes from the phone before merging it ([#846](https://github.com/leciric/agentbox/issues/846)) ([30fce04](https://github.com/leciric/agentbox/commit/30fce04ed0bd226796359d67b7d2592d068214bd))
* see what each agent still has running and kill it in one click ([#801](https://github.com/leciric/agentbox/issues/801)) ([388cc2b](https://github.com/leciric/agentbox/commit/388cc2ba28118c15d7f1d5dc254139377f99817e))
* see who wrote each message, where the other person is and what they did in a shared project ([#822](https://github.com/leciric/agentbox/issues/822)) ([7fe14b2](https://github.com/leciric/agentbox/commit/7fe14b20d5e8ec3f2c7d050fdff5f85796474a06))
* select and copy text across the native app's chat messages, with a copy icon on each message ([#783](https://github.com/leciric/agentbox/issues/783)) ([cd6f588](https://github.com/leciric/agentbox/commit/cd6f588eb5f94001fc224bb14e3766a4e1aba891))
* set secrets once for all projects ([#842](https://github.com/leciric/agentbox/issues/842)) ([28dc111](https://github.com/leciric/agentbox/commit/28dc111bf0b69e553c0e80d6c2ff4f59556894ee))
* Settings → Share is redesigned: one card per paired AgentBox with a searchable project picker ([#898](https://github.com/leciric/agentbox/issues/898)) ([0d8b15d](https://github.com/leciric/agentbox/commit/0d8b15dac8fca3a43994e5f15b23dc858cffb54d))
* share projects with another AgentBox ([#813](https://github.com/leciric/agentbox/issues/813)) ([57555b5](https://github.com/leciric/agentbox/commit/57555b5f47adff236741cdb515acc303ccd7c917))
* skills your Claude organization provides appear in the skill picker and reach agents on that account ([#936](https://github.com/leciric/agentbox/issues/936)) ([e0ecc3b](https://github.com/leciric/agentbox/commit/e0ecc3ba72e8c1a11c5092017764a425218e09e4))
* stop all of a project's agents from its menu ([#856](https://github.com/leciric/agentbox/issues/856)) ([c9b153d](https://github.com/leciric/agentbox/commit/c9b153d15776707bde676cf7998fcbcb13fbd631))
* stop, pause, retire an agent and set its goal from the phone ([#848](https://github.com/leciric/agentbox/issues/848)) ([e844851](https://github.com/leciric/agentbox/commit/e8448511035b96567e5abf3cc62919cf18e8ce80))
* sync projects, memories and chats with a paired AgentBox, choosing what to keep where they overlap ([#841](https://github.com/leciric/agentbox/issues/841)) ([f9c7e8b](https://github.com/leciric/agentbox/commit/f9c7e8baedf16bd46387be372565badb3eb99b8d))
* the Dashboard's Graph can hide the Home project ([#943](https://github.com/leciric/agentbox/issues/943)) ([8b4a099](https://github.com/leciric/agentbox/commit/8b4a099df22b473cb1c89b5e2711fac61f0b3969))
* the hub can sign in with Microsoft Entra ID, set up from the Helm chart ([#875](https://github.com/leciric/agentbox/issues/875)) ([99fc7e1](https://github.com/leciric/agentbox/commit/99fc7e1263dd08c901d6fb0b1683e13e75468c9f))
* the hub console has a Report tab with the pool's run analytics, keeps ended runs for ever by default, and can serve Prometheus metrics ([#929](https://github.com/leciric/agentbox/issues/929)) ([a024192](https://github.com/leciric/agentbox/commit/a0241922d9c6cd70776bd85b7e96b4dbf83361b4))
* the hub console's Pool panel shows the Kubernetes nodes in use, as the runners report them ([#916](https://github.com/leciric/agentbox/issues/916)) ([3a7d936](https://github.com/leciric/agentbox/commit/3a7d936aa1464c6fc543b2344fa19478c7272742))
* the hub runs a Kubernetes agent pool: pool tokens, a placement queue and runner claims ([#852](https://github.com/leciric/agentbox/issues/852)) ([a96fb50](https://github.com/leciric/agentbox/commit/a96fb504944a18c3326e66398c09689614f54931))
* the hub's console shows the pool's runners and its estimated cost ([#891](https://github.com/leciric/agentbox/issues/891)) ([8955190](https://github.com/leciric/agentbox/commit/89551906c169ce66fe7d0e581881b7efb0aafa5a))
* the hub's owner adds teammates by email, and they sign in with Microsoft ([#915](https://github.com/leciric/agentbox/issues/915)) ([708328c](https://github.com/leciric/agentbox/commit/708328c3a82213b9bb3ed438e2df60455287f739))
* the hub's owner sees the agent pool as a graph, people and their agents, at /hub/pool ([#874](https://github.com/leciric/agentbox/issues/874)) ([9c6d044](https://github.com/leciric/agentbox/commit/9c6d04483e73d337bdb0ce87e9467e5948a93122))
* the hub's pool report has date shortcuts, zoom by dragging, toggleable legends and each node's CPU and memory load ([#961](https://github.com/leciric/agentbox/issues/961)) ([ce48a57](https://github.com/leciric/agentbox/commit/ce48a57ea8db3442a76800b4456a688b98130e95))
* the lead can place agents on a pool when it creates them or fans a task out ([#860](https://github.com/leciric/agentbox/issues/860)) ([4661878](https://github.com/leciric/agentbox/commit/4661878acf0c4c20a9ea6c6c251eac1ea6fd9119))
* the native app shows shared projects, who is in them and Settings → Share ([#826](https://github.com/leciric/agentbox/issues/826)) ([8a0129f](https://github.com/leciric/agentbox/commit/8a0129fbad89578ea2d2c9f0867299fb6671dabf))
* the paired phone groups projects into the desktop's folders, and folds folders and projects ([#931](https://github.com/leciric/agentbox/issues/931)) ([7b8b4e1](https://github.com/leciric/agentbox/commit/7b8b4e1d9a4fae807544dcf5a4ee02b11fcab38c))
* the paired phone shows usage: tokens, the Claude account's limits and the VM's load ([#847](https://github.com/leciric/agentbox/issues/847)) ([6c882ac](https://github.com/leciric/agentbox/commit/6c882acc7b94d83c1d56d69b1d3e011bb2db5ebb))
* the phone app shows who wrote each message and who is in a shared project ([#823](https://github.com/leciric/agentbox/issues/823)) ([a92b889](https://github.com/leciric/agentbox/commit/a92b889eb6d48675bcc8e0a57287c61bae2a8859))
* the phone page installs as an app on the home screen, and pairs from inside it ([#758](https://github.com/leciric/agentbox/issues/758)) ([f7b3743](https://github.com/leciric/agentbox/commit/f7b3743869a048006e58000b8a9c519a282b16ef))
* the pool chart can expose the hub through a Gateway API HTTPRoute ([#864](https://github.com/leciric/agentbox/issues/864)) ([8d8c680](https://github.com/leciric/agentbox/commit/8d8c680f748516884572d327438236ef1ae71770))
* the project chat keeps your standing instructions in its brief, not just in searchable memory ([#912](https://github.com/leciric/agentbox/issues/912)) ([5a4879b](https://github.com/leciric/agentbox/commit/5a4879b092b82cfa85fe382cb95e7662fdd2e3e4))
* the review is a claim deck: one card at a time, the machines choosing the cards, and one closing card to merge or send back ([#946](https://github.com/leciric/agentbox/issues/946)) ([28dda33](https://github.com/leciric/agentbox/commit/28dda338956ff5dafe9c1ecdd1ef31c59f07c33a))
* the review is one page: what the agent did in a sentence, a tile for each piece of proof, and Merge or Ask for changes ([#953](https://github.com/leciric/agentbox/issues/953)) ([b9102c0](https://github.com/leciric/agentbox/commit/b9102c0d838a137f08e8f4b825950f08f2b2b82d))
* the review opens as a centred modal instead of taking the whole screen ([#955](https://github.com/leciric/agentbox/issues/955)) ([7f38be7](https://github.com/leciric/agentbox/commit/7f38be77839bf8424354611b8cb424cadc3353f1))
* the review opens on a short title and sentence made once for the work, which agents and the lead can replace ([#964](https://github.com/leciric/agentbox/issues/964)) ([d8e2b8b](https://github.com/leciric/agentbox/commit/d8e2b8b91f48a1111ce7b3a3187b093a6ca0a8a8))
* the review walks the agent's claims: Y/N marks, notes pinned on pictures, and To review sorted by what needs you ([#937](https://github.com/leciric/agentbox/issues/937)) ([b895f63](https://github.com/leciric/agentbox/commit/b895f639a3a86e8bd60df0a6f30eb8fe37085961))
* Try it opens the agent's own app on its desktop from a claim or a gap, and the phone and native app review the same claims ([#942](https://github.com/leciric/agentbox/issues/942)) ([4d75d25](https://github.com/leciric/agentbox/commit/4d75d254f957349118c53a8e70d27696cb0abc56))
* upgrading the pool's hub drops no connection: on Postgres it runs as replicas rolled one at a time ([#944](https://github.com/leciric/agentbox/issues/944)) ([e72c7a4](https://github.com/leciric/agentbox/commit/e72c7a4a8ac38fb3cbf7c41d997a13e5015308f2))
* What's new shows one version at a time and opens fast ([#947](https://github.com/leciric/agentbox/issues/947)) ([9492ea7](https://github.com/leciric/agentbox/commit/9492ea715d556a08d9957f61f28eec1c61d0e8ec))
* when an agent comes back from Send back, the review opens on what changed since your verdict ([#941](https://github.com/leciric/agentbox/issues/941)) ([611b537](https://github.com/leciric/agentbox/commit/611b537b206f28a2ad4a3422e5ea7886e8ba2dfa))
* write instructions once that every agent follows ([#843](https://github.com/leciric/agentbox/issues/843)) ([8f776de](https://github.com/leciric/agentbox/commit/8f776de6ff6aa98651c3262acc96b7b151079fdf))


### Fixed

* "needs you" clears once a request or question is settled elsewhere, and can be dismissed by hand ([#854](https://github.com/leciric/agentbox/issues/854)) ([95ca40f](https://github.com/leciric/agentbox/commit/95ca40f841e4666bcf74ff5a6a69036e94297ddf))
* a busy agent uses every free core instead of a fixed share ([#795](https://github.com/leciric/agentbox/issues/795)) ([d31e2ed](https://github.com/leciric/agentbox/commit/d31e2edc6679d33f6372233f33949d78856ed8a3))
* a crashed tool install can't break a pool agent's WIP pushes ([#910](https://github.com/leciric/agentbox/issues/910)) ([a1d81f9](https://github.com/leciric/agentbox/commit/a1d81f945f72b103a20eb6e2f1a6c17811102fcb))
* a finished pool agent is offered for review, with its diff, merge and Request changes, after its runner pod is gone ([#884](https://github.com/leciric/agentbox/issues/884)) ([4a27d6f](https://github.com/leciric/agentbox/commit/4a27d6ff4bb05e92a61f30226b19f4d1c16461ba))
* a lead's reply to another project returns to the chat session that asked ([#786](https://github.com/leciric/agentbox/issues/786)) ([9d1399e](https://github.com/leciric/agentbox/commit/9d1399e7c91a8fabe9b504bf1384f556bc46f373))
* a paired phone reads only what its app shows, and its page runs only AgentBox's own scripts ([#779](https://github.com/leciric/agentbox/issues/779)) ([7e3b0cc](https://github.com/leciric/agentbox/commit/7e3b0cc4bd6abb3b4b9a7f322629d09ea1bdc01d))
* a pool agent stopped normally is recorded as released, not vanished, when its runner exits before the hub hears the end ([#962](https://github.com/leciric/agentbox/issues/962)) ([5112eae](https://github.com/leciric/agentbox/commit/5112eae337b8e2841d665845c738ec2298eb0a48))
* a pool agent's start survives a hub restart while waiting for a runner ([#911](https://github.com/leciric/agentbox/issues/911)) ([63e2cf6](https://github.com/leciric/agentbox/commit/63e2cf6573daacae9e3c1058dfdc3c6325b14eff))
* a pool runner being shut down hands back the agent it just claimed, instead of holding it for 5 minutes ([#902](https://github.com/leciric/agentbox/issues/902)) ([d5248d0](https://github.com/leciric/agentbox/commit/d5248d0a5fa9489039351aa1656b493ffbff83ef))
* a pool starts one runner pod per queued agent, not one every KEDA poll ([#861](https://github.com/leciric/agentbox/issues/861)) ([bf68d60](https://github.com/leciric/agentbox/commit/bf68d6022ecaf9609a22f1604c31281fda9217d2))
* a project whose chat is working moves to the top of the native sidebar, even with no agents running ([#773](https://github.com/leciric/agentbox/issues/773)) ([23882bc](https://github.com/leciric/agentbox/commit/23882bca110dbc4f7fe27ed4c68f21f4f5dc5f2f))
* a shared project's chat streams to the other AgentBox as it is written, through a quick tunnel too ([#817](https://github.com/leciric/agentbox/issues/817)) ([739fc90](https://github.com/leciric/agentbox/commit/739fc9077a6c1987b6ecac2cf387e6acefb2078a))
* a slash command sent while the chat is working now waits for the turn to end and runs as a command ([#810](https://github.com/leciric/agentbox/issues/810)) ([482f943](https://github.com/leciric/agentbox/commit/482f943fd9cfad9c6709689d160a5cbd1331b8ba))
* a test no longer panics when a lead-projects goroutine reads a store its Server never had ([#967](https://github.com/leciric/agentbox/issues/967)) ([6c90a16](https://github.com/leciric/agentbox/commit/6c90a16ea621bb1c6872739d07acb26578d6dcef))
* AgentBox's daemon, chat adapters and idle agents' chats use less of the VM's memory ([#811](https://github.com/leciric/agentbox/issues/811)) ([3615646](https://github.com/leciric/agentbox/commit/36156462a2ecb5346736eac9a456d5a5ec6510cc))
* agents are never left frozen for memory: the experimental pause-whole-agents option is gone ([#819](https://github.com/leciric/agentbox/issues/819)) ([1867735](https://github.com/leciric/agentbox/commit/186773590a3e93fc37734656b2f2101b138eac4b))
* agents are no longer killed, frozen or stopped for memory they could give back, and the VM's size stops ping-ponging ([#859](https://github.com/leciric/agentbox/issues/859)) ([c9e90ae](https://github.com/leciric/agentbox/commit/c9e90aeac81f12561b6b10eb8bfc734b40875f89))
* agents fixing their pull request no longer drop commits someone else pushed to it ([#832](https://github.com/leciric/agentbox/issues/832)) ([ec11010](https://github.com/leciric/agentbox/commit/ec1101006b2a7fe4a5b21618fea4f72f7a8debee))
* agents may use the VM's memory up to its cap less 3 GiB, instead of being throttled at half of it ([#787](https://github.com/leciric/agentbox/issues/787)) ([0a1ceb9](https://github.com/leciric/agentbox/commit/0a1ceb9fa2d9a353748653f810ba91d5e41e7d58))
* agents on a guest's PC clone projects whose remote uses an SSH host alias, and say when the guest's GitHub can't see the repo ([#829](https://github.com/leciric/agentbox/issues/829)) ([75c5426](https://github.com/leciric/agentbox/commit/75c54261273fc93131ba0e9f18db037d6719474f))
* agents resume one at a time after a restart, and wait for you after AgentBox stops unexpectedly ([#782](https://github.com/leciric/agentbox/issues/782)) ([9dba2c2](https://github.com/leciric/agentbox/commit/9dba2c26778b07d1549ae2b69fc8e0510c462a8e))
* agents together are limited by the VM's memory now, not what it may grow to, leaving the rest 3 GiB ([#796](https://github.com/leciric/agentbox/issues/796)) ([55539bf](https://github.com/leciric/agentbox/commit/55539bfc77670821f06072c3ada5e43434b1fbf1))
* agents' brief is shorter, so every model call sends fewer tokens ([#868](https://github.com/leciric/agentbox/issues/868)) ([51e4950](https://github.com/leciric/agentbox/commit/51e4950153b94c52182aaea265aae32d543faf5f))
* agents' machines no longer count as installs in usage stats and update checks ([#785](https://github.com/leciric/agentbox/issues/785)) ([0c87dd1](https://github.com/leciric/agentbox/commit/0c87dd197f92a4cf778d778579ad90be1782e17c))
* an agent can no longer make AgentBox's own git run commands ([#926](https://github.com/leciric/agentbox/issues/926)) ([2f3e1b8](https://github.com/leciric/agentbox/commit/2f3e1b8a6502ac80c47c0acdf85e463509053dd3))
* an agent stops showing "Needs you" as soon as its request is answered ([#774](https://github.com/leciric/agentbox/issues/774)) ([d5106ee](https://github.com/leciric/agentbox/commit/d5106ee099d85aa527db029cd0beb53e49056376))
* an agent's goal counts its checks, and shows met or blocked, even when it leaves work running in the background ([#913](https://github.com/leciric/agentbox/issues/913)) ([6485227](https://github.com/leciric/agentbox/commit/64852279cc56b4dea7d464bcd85d4ab6afbadc87))
* an agent's task survives AgentBox stopping while the agent is being made ([#807](https://github.com/leciric/agentbox/issues/807)) ([5ee00c0](https://github.com/leciric/agentbox/commit/5ee00c083378f87377718d96d5aff9d2f7aa4041))
* classify pool-bench, media thumbs, paired leads and pool project routes for phones and peers ([#932](https://github.com/leciric/agentbox/issues/932)) ([5f32526](https://github.com/leciric/agentbox/commit/5f32526c7a1b03af0728bdacc77dbf7e91a3119c))
* fan-outs follow On my PC, and a failed agent on a guest's PC leaves no clone behind ([#828](https://github.com/leciric/agentbox/issues/828)) ([5479454](https://github.com/leciric/agentbox/commit/547945446e89a5e82dc180163042d9d0c6406abc))
* in a shared project, an agent's questions and notices reach the person who asked for it ([#824](https://github.com/leciric/agentbox/issues/824)) ([16eee67](https://github.com/leciric/agentbox/commit/16eee673154df31e8d5266eb3df4de4616d5489a))
* Link Microsoft account and the hub's other page forms no longer fail with "this request came from another site" ([#889](https://github.com/leciric/agentbox/issues/889)) ([25bd2a8](https://github.com/leciric/agentbox/commit/25bd2a89f7a9be7641fb519c7689fc77fd619c25))
* Merge shows the pull request merged about twice as fast ([#954](https://github.com/leciric/agentbox/issues/954)) ([89d6fc4](https://github.com/leciric/agentbox/commit/89d6fc410239eee6b3c43347d01ab17454835b9e))
* **native:** an agent's credential and connector requests show a card to answer, in its chat and the project's ([#767](https://github.com/leciric/agentbox/issues/767)) ([7647166](https://github.com/leciric/agentbox/commit/7647166bd1c3260ad90b0ddf210661b3c31fcbf3))
* new agents' worktrees are on the VM's own disk, so builds and installs don't go through the share ([#806](https://github.com/leciric/agentbox/issues/806)) ([8e9a5ae](https://github.com/leciric/agentbox/commit/8e9a5ae5a9f015ceac6dcd172265d79c4171bd00))
* no more "your computer is the limit" warning, and What's running has its own place in the sidebar ([#830](https://github.com/leciric/agentbox/issues/830)) ([d79df05](https://github.com/leciric/agentbox/commit/d79df05e57f7f86baebc549d230855d4c95a5fb4))
* nothing waits for memory any more: agents boot when asked, and their builds and tests start at once and are never paused ([#788](https://github.com/leciric/agentbox/issues/788)) ([76a9cc4](https://github.com/leciric/agentbox/commit/76a9cc4d04c5cd3add406a3b6fd631c711455226))
* on a pool, the node running out of memory kills the agent's build instead of its runner or AI tool, and the agent is told ([#899](https://github.com/leciric/agentbox/issues/899)) ([3bbd803](https://github.com/leciric/agentbox/commit/3bbd803629698129f1506e68596aa7317ba56ba4))
* pasting from Word, Excel or LibreOffice keeps the text instead of attaching a picture of it ([#809](https://github.com/leciric/agentbox/issues/809)) ([686d50b](https://github.com/leciric/agentbox/commit/686d50b0af85d153b90b9df8c66d6d9ad0da4ce2))
* pool agents answer in one round trip: one multiplexed connection to each runner, cached status, and agentbox pool bench ([#872](https://github.com/leciric/agentbox/issues/872)) ([16e83e3](https://github.com/leciric/agentbox/commit/16e83e37ec6613bd05ae611c04a587e832b7eaa1))
* pool agents get passwordless sudo, keep background processes, load previews faster and take a full first screenshot ([#867](https://github.com/leciric/agentbox/issues/867)) ([33d7fda](https://github.com/leciric/agentbox/commit/33d7fda595b9580fb426ce7df1bfe5a0de84f7d8))
* pool agents get turn checkpoints, rollback and fork ([#888](https://github.com/leciric/agentbox/issues/888)) ([9a79c42](https://github.com/leciric/agentbox/commit/9a79c42227dc069a634eae1f2bb194a02034905a))
* pool agents' heavy builds no longer wait on the VM's memory ([#887](https://github.com/leciric/agentbox/issues/887)) ([84ddac7](https://github.com/leciric/agentbox/commit/84ddac7ce802c55a61711d1de9c11fd53d3ebc13))
* pool runner pods declare their disk, so one node's disk pressure stops evicting other agents ([#878](https://github.com/leciric/agentbox/issues/878)) ([ca617c4](https://github.com/leciric/agentbox/commit/ca617c4deaa6bf97c48b3c0ba79ec90e1e7ce190))
* pool runner pods no longer pile up zombie processes ([#877](https://github.com/leciric/agentbox/issues/877)) ([81de8e2](https://github.com/leciric/agentbox/commit/81de8e2bf1e4235ec5574923cfe8ec347168129f))
* pool runners reserve 5Gi of disk and have no disk limit ([#883](https://github.com/leciric/agentbox/issues/883)) ([7c45e11](https://github.com/leciric/agentbox/commit/7c45e1170b9ebc97b3c77dfdbac6e8893063e639))
* recording tiles in the review show a still frame when the daemon has no thumbnail ([#956](https://github.com/leciric/agentbox/issues/956)) ([3d2fd97](https://github.com/leciric/agentbox/commit/3d2fd97f106d41b9314224f4d2682bf8c257bc75))
* run slots count the memory the VM can grow to, so a run no longer waits while the host has room to give it ([#812](https://github.com/leciric/agentbox/issues/812)) ([eed1d09](https://github.com/leciric/agentbox/commit/eed1d093dcfe391b943393050bb1ff3b9fa970c0))
* scrolling over the session's agent chips no longer slides them sideways ([#921](https://github.com/leciric/agentbox/issues/921)) ([0097b58](https://github.com/leciric/agentbox/commit/0097b58d00a5f0db1b0ec59fbc8f0d4b2d574cd5))
* shared projects keep working when the owner's address changes ([#825](https://github.com/leciric/agentbox/issues/825)) ([726e476](https://github.com/leciric/agentbox/commit/726e47648dd7c65c7b3ff9ef07e3f6aabc81071f))
* stopped agents' worktrees are measured once, not every few seconds ([#881](https://github.com/leciric/agentbox/issues/881)) ([7022e5f](https://github.com/leciric/agentbox/commit/7022e5f75511c1f129e76d619556fe3feecfe804))
* streaming chat messages appear smoothly instead of in jumps ([#950](https://github.com/leciric/agentbox/issues/950)) ([2690d01](https://github.com/leciric/agentbox/commit/2690d013d81218f5ff110ffa0ad760c6c5fda2ae))
* the agent's desktop in the native app fits whole when the window or panel is resized, stays sharp, and clicks land where you point ([#768](https://github.com/leciric/agentbox/issues/768)) ([b981d5c](https://github.com/leciric/agentbox/commit/b981d5ca78ce19f8b649c6329e44523b85083160))
* the agent's desktop in the native app is no longer cut off at the bottom when the panel or window is made wider ([#776](https://github.com/leciric/agentbox/issues/776)) ([ddb9db0](https://github.com/leciric/agentbox/commit/ddb9db0424c8fd21dceb01882bf6968108d59107))
* the app stays responsive when agents run the VM out of memory: no swap, and AgentBox's own services keep their memory ([#789](https://github.com/leciric/agentbox/issues/789)) ([1dfb4cf](https://github.com/leciric/agentbox/commit/1dfb4cf26163c1a087d2a1b3e69406519c8d338a))
* the AppImage update retries a download that fails part way and skips the differential download ([#952](https://github.com/leciric/agentbox/issues/952)) ([f335cd7](https://github.com/leciric/agentbox/commit/f335cd737636fdeec0d00e671daf318c791b02ff))
* the cluster autoscaler no longer removes nodes with pool agents working on them ([#882](https://github.com/leciric/agentbox/issues/882)) ([53318e1](https://github.com/leciric/agentbox/commit/53318e146668ee3137356a0114782cef8290d6a4))
* the daemon asks Incus for its machines once per second at most, instead of on every request ([#880](https://github.com/leciric/agentbox/issues/880)) ([dc81f2d](https://github.com/leciric/agentbox/commit/dc81f2d98a42708441308df778728ccf03e3863c))
* the desktop view no longer gets blacklisted by TigerVNC and stuck on "Too many security failures" ([#766](https://github.com/leciric/agentbox/issues/766)) ([7479013](https://github.com/leciric/agentbox/commit/7479013d1f3d308ae94da2f150670ba92e7c1420))
* the Home chat's adapter, node and npm no longer fail with "mise ERROR" when they are mise shims ([#814](https://github.com/leciric/agentbox/issues/814)) ([0fbf749](https://github.com/leciric/agentbox/commit/0fbf749c9ba6ec3745b870db8467cc43d50ffd14))
* the hub waits for Postgres at startup instead of crash-looping ([#903](https://github.com/leciric/agentbox/issues/903)) ([4ef3c0a](https://github.com/leciric/agentbox/commit/4ef3c0aa53d3f8b2bed19391107959e77bde1b0b))
* the lead's brief is about a third shorter, so every chat turn costs fewer tokens ([#869](https://github.com/leciric/agentbox/issues/869)) ([eeecc0c](https://github.com/leciric/agentbox/commit/eeecc0c06edfed843d9d949b1ef94f9ad638cf6e))
* the lead's brief no longer says tests and builds wait or pause for memory ([#863](https://github.com/leciric/agentbox/issues/863)) ([37a7f7c](https://github.com/leciric/agentbox/commit/37a7f7ce0cf55eb86b86c9ff70b1c8b95dd5f75a))
* the Linux VM's disk cache moves to the host's memory, and the VM stops holding its build cache ([#870](https://github.com/leciric/agentbox/issues/870)) ([67a6bad](https://github.com/leciric/agentbox/commit/67a6bad382d6a9091922717c0e390ab37b2f4212))
* the Media view reads its items in milliseconds at tens of thousands of items, and shows thumbnails ([#896](https://github.com/leciric/agentbox/issues/896)) ([55f689a](https://github.com/leciric/agentbox/commit/55f689acec5f19c2223b1b686058c5a5cb408a31))
* the native app holds less than half the memory it did, and its previews no longer leak WebKit processes ([#794](https://github.com/leciric/agentbox/issues/794)) ([f39d94b](https://github.com/leciric/agentbox/commit/f39d94b5c303002ed05056e18ee39e55c9ac8e86))
* the native app no longer blanks and reloads the agent list when you pick the open project, and switching projects shows each project's agents at once ([#777](https://github.com/leciric/agentbox/issues/777)) ([96a66ef](https://github.com/leciric/agentbox/commit/96a66efb5cb4e559aa56e21abf342e54664508ad))
* the native app says AgentBox is starting instead of a connection error while the daemon comes up ([#771](https://github.com/leciric/agentbox/issues/771)) ([89a3ae9](https://github.com/leciric/agentbox/commit/89a3ae9c578aeee4581d113d4c53adaf112c07d9))
* the native app shows a new release while it runs, nightlies included ([#761](https://github.com/leciric/agentbox/issues/761)) ([72030b0](https://github.com/leciric/agentbox/commit/72030b0d9616bc22e439d13d2d17557399ee37b2))
* the native app updates its daemon after updating itself, and ships the agentbox tool to do it ([#749](https://github.com/leciric/agentbox/issues/749)) ([07dfb79](https://github.com/leciric/agentbox/commit/07dfb79d7afaa482a084b8a7392303dca26ebbc8))
* the native app's html previews render once, show the whole page, and free their WebKit processes on Wayland ([#793](https://github.com/leciric/agentbox/issues/793)) ([de5e02e](https://github.com/leciric/agentbox/commit/de5e02e6d10cfd5bd122c3a3e8a737e2e96c281f))
* the native app's review shows every screenshot whole, and zooms and pans like the chat's large view ([#784](https://github.com/leciric/agentbox/issues/784)) ([dcabfaa](https://github.com/leciric/agentbox/commit/dcabfaa02cfac273a219023305f383df739e9fed))
* the paired phone can open the Home chat ([#818](https://github.com/leciric/agentbox/issues/818)) ([7563a9c](https://github.com/leciric/agentbox/commit/7563a9c711287d94c95d79862990be821f81d79d))
* the phone shows a finished agent's evidence and lets you review it ([#905](https://github.com/leciric/agentbox/issues/905)) ([49451d4](https://github.com/leciric/agentbox/commit/49451d4f47ea89fd0017d0c38fcda2926853f75e))
* the pool chart refuses to render runners without a runner secret instead of dropping them ([#901](https://github.com/leciric/agentbox/issues/901)) ([d515400](https://github.com/leciric/agentbox/commit/d5154008901bb0525f0fcbe18dc72e10ae726d7e))
* the pool hub no longer logs requests the client cancelled as errors ([#900](https://github.com/leciric/agentbox/issues/900)) ([a4a69ed](https://github.com/leciric/agentbox/commit/a4a69ed94fac30eceb00d25b1a1bb3b0ced23a5b))
* the PR watch no longer tells agents their checks failed when a newer run superseded a cancelled one, or a run awaits approval ([#808](https://github.com/leciric/agentbox/issues/808)) ([d7890f6](https://github.com/leciric/agentbox/commit/d7890f6039d9f75198cbb9188c9f2e7b378f01ec))
* the project chat's lead remembers what the project knows again, in every session ([#914](https://github.com/leciric/agentbox/issues/914)) ([415a11d](https://github.com/leciric/agentbox/commit/415a11dc9ce1b1e50e7b91b509f04063d15aac9e))
* the project list answers in under a second, without scanning each repository for .env files ([#876](https://github.com/leciric/agentbox/issues/876)) ([6c89ced](https://github.com/leciric/agentbox/commit/6c89ced09f4c179c8ed883b4b429b4d2d97d44ec))
* the review list and stopped machines answer in parallel across projects ([#879](https://github.com/leciric/agentbox/issues/879)) ([965eabc](https://github.com/leciric/agentbox/commit/965eabc1855ebd32c2d2c8d84dde74f8ddac3d85))
* the review's diff opens one file at a time, so big changes stay fast ([#963](https://github.com/leciric/agentbox/issues/963)) ([e52d918](https://github.com/leciric/agentbox/commit/e52d9187ceea6aae007570f2c169282e66d9fd3e))
* the review's media viewer fits the window and steps through recordings and screenshots with the arrow keys ([#959](https://github.com/leciric/agentbox/issues/959)) ([da2f4fe](https://github.com/leciric/agentbox/commit/da2f4fee95e680bbf066d80959fdb45c6c281c0e))
* the sidebar no longer shows a draft marker on projects with no draft ([#857](https://github.com/leciric/agentbox/issues/857)) ([45de096](https://github.com/leciric/agentbox/commit/45de09629b0eb7164cc020515e12186e15cfa1ac))
* the token ledger no longer books a resumed Claude session's earlier cost again after a chat wakes ([#865](https://github.com/leciric/agentbox/issues/865)) ([385f659](https://github.com/leciric/agentbox/commit/385f659adb43e2811e27d9993d57ce264b641057))
* the top bar no longer says AgentBox is starting while a slow daemon or VM is running ([#925](https://github.com/leciric/agentbox/issues/925)) ([4b20ccf](https://github.com/leciric/agentbox/commit/4b20ccfd60fba6ba00873309f93a05fa1865f516))
* the VM gives your computer back file cache it isn't using, not only when memory is short ([#831](https://github.com/leciric/agentbox/issues/831)) ([d013df3](https://github.com/leciric/agentbox/commit/d013df379192d2f3f3bdd254595b3eea5c4e2a19))
* the VM grows into what your computer can spare, and says when your computer is the limit ([#790](https://github.com/leciric/agentbox/issues/790)) ([3376266](https://github.com/leciric/agentbox/commit/3376266add4d761e83983d4936e7d2d42f67c6aa))
* the Work page opens within 100 ms, first time and every time after, with thousands of past agents ([#895](https://github.com/leciric/agentbox/issues/895)) ([27ee78c](https://github.com/leciric/agentbox/commit/27ee78c4959188b53506478f65aae29fe3eb6e8c))
* tool updates no longer grow the agents' base image by gigabytes ([#764](https://github.com/leciric/agentbox/issues/764)) ([dba6f92](https://github.com/leciric/agentbox/commit/dba6f9274dbaa303e23ac50115906352139e673a))
* when your computer holds agents' builds and boots back, AgentBox says it is your computer, not the VM's memory ([#780](https://github.com/leciric/agentbox/issues/780)) ([a0a0b49](https://github.com/leciric/agentbox/commit/a0a0b49e4aad3a4bc6fa386e74c10af9f5c1405b))


### Changed

* agents' machines go through one runtime interface, the groundwork for running agents without Incus ([#850](https://github.com/leciric/agentbox/issues/850)) ([a9396f8](https://github.com/leciric/agentbox/commit/a9396f8d60ca334ac748e2bfe3b777790c7fe2c5))

## [0.18.0](https://github.com/leciric/agentbox/compare/v0.17.0...v0.18.0) (2026-11-15)


### Added

* a mic button on the phone page types what you say, using the browser's own speech recognition ([#754](https://github.com/leciric/agentbox/issues/754)) ([06622b5](https://github.com/leciric/agentbox/commit/06622b57ffefb48a5c741880982f2b5b493dbde2))
* a native desktop app in Rust and GPUI, beside the Electron one ([#684](https://github.com/leciric/agentbox/issues/684)) ([e0d46c3](https://github.com/leciric/agentbox/commit/e0d46c321f74017cb58bb0b28e194a579c3cb527))
* agent goals are always on, and can be set, changed or cleared on a running agent from its page, the CLI and both chats ([#696](https://github.com/leciric/agentbox/issues/696)) ([5646727](https://github.com/leciric/agentbox/commit/5646727391e057ad351db3e32b926a7f36eaf8d3))
* agents can have goals — the AI tool's own /goal shown, or checks AgentBox runs until they pass (experimental) ([#659](https://github.com/leciric/agentbox/issues/659)) ([60465bc](https://github.com/leciric/agentbox/commit/60465bc87174ddfe036cf45bbc0bb053233b48ac))
* agents run your iOS app's dev build against their own Metro and API, with agentbox ios forward ([#743](https://github.com/leciric/agentbox/issues/743)) ([42d0b41](https://github.com/leciric/agentbox/commit/42d0b4167468249b965f1efc5031dcbaf63127e5))
* an agent's page shows its live CPU, memory and disk, and background polling backs off while nobody is looking ([#690](https://github.com/leciric/agentbox/issues/690)) ([3a176c9](https://github.com/leciric/agentbox/commit/3a176c9e6322727795e34c33f910afed3fd98d76))
* any session of a project's chat can message or retire any of its agents, without asking ([#657](https://github.com/leciric/agentbox/issues/657)) ([fc1df63](https://github.com/leciric/agentbox/commit/fc1df63a32bd97c30e865abcaeb107eca2d28828))
* chat sessions show their agents and PRs above the chat, settle into History once their work is in, and can be snoozed ([#661](https://github.com/leciric/agentbox/issues/661)) ([ef3e32f](https://github.com/leciric/agentbox/commit/ef3e32f0873316461f3f19ea183bacd6d665f2e2))
* each background command, monitor and subagent in a chat opens with its status and live output, in both desktop apps ([#739](https://github.com/leciric/agentbox/issues/739)) ([0690f3c](https://github.com/leciric/agentbox/commit/0690f3c71d29f3f90eefbb833c1860f28ca5b0b8))
* each chat session shows whether it's working, needs you or failed, with an unread mark shared across windows and the phone, and notifies you when it's off screen ([#662](https://github.com/leciric/agentbox/issues/662)) ([1237e01](https://github.com/leciric/agentbox/commit/1237e011855e3be7c356c5dcd3f996a27bae81fb))
* Fable 5.2 on the model menu, and Claude Code's adapter updated ([#730](https://github.com/leciric/agentbox/issues/730)) ([e9b9806](https://github.com/leciric/agentbox/commit/e9b9806e5f36558b259bc56d74083ed091dd3cd1))
* find any chat session with Ctrl+K, jump to tabs with Mod+1…9, and pin and drag session tabs ([#664](https://github.com/leciric/agentbox/issues/664)) ([6445634](https://github.com/leciric/agentbox/commit/6445634baf8ab4739a5b9167bc7f20a85819f49e))
* fork a chat session from any message, and Continue carries the conversation over ([#660](https://github.com/leciric/agentbox/issues/660)) ([f958528](https://github.com/leciric/agentbox/commit/f9585280e02269ed8b30fd5d39dfa2124dda80d7))
* GitHub Copilot CLI as a sixth AI tool for agents, the lead and the Home chat ([#681](https://github.com/leciric/agentbox/issues/681)) ([86eb379](https://github.com/leciric/agentbox/commit/86eb379f568b6f339e7a8509fb8ea3d5aab275fc))
* native app: agent cards' monitors, characters, dots, skeletons and spinners move as in Electron, at a third of the CPU ([#736](https://github.com/leciric/agentbox/issues/736)) ([9f3cb80](https://github.com/leciric/agentbox/commit/9f3cb800362b1506ddc9fd740d902ce09fb907a9))
* native app: animations throughout, and dozens of small fixes to menus, dialogs, panels and keyboard handling ([#734](https://github.com/leciric/agentbox/issues/734)) ([7d98498](https://github.com/leciric/agentbox/commit/7d9849876791e95a3e27c104a63cba676db63deb))
* phone recordings show a ripple where each tap lands, and stay unedited ([#658](https://github.com/leciric/agentbox/issues/658)) ([e68ce6c](https://github.com/leciric/agentbox/commit/e68ce6c042366a1bfb33f9103c167a28f37944fb))
* project folders in the sidebar get a colour and a description, and a project picks its folder in Settings ([#751](https://github.com/leciric/agentbox/issues/751)) ([960a9cf](https://github.com/leciric/agentbox/commit/960a9cf48452e0cbcbe25cc29ee636309722e973))
* projects with work in progress stand out and come first in the sidebar ([#649](https://github.com/leciric/agentbox/issues/649)) ([6993c14](https://github.com/leciric/agentbox/commit/6993c14cb122834ae5262719b277c53e3f9eb634))
* Resolved — merge when CI is green, in the review (off by default) ([#651](https://github.com/leciric/agentbox/issues/651)) ([23009fe](https://github.com/leciric/agentbox/commit/23009feb82f5a6de9614082f2e28322b26ba14d8))
* review media fills its space, and every piece zooms, before/after in sync ([#650](https://github.com/leciric/agentbox/issues/650)) ([7f41f7d](https://github.com/leciric/agentbox/commit/7f41f7d964e459e975fd6dd90555da82d26bde80))
* search the phone app's projects and sort them by recent activity ([#642](https://github.com/leciric/agentbox/issues/642)) ([fd345a5](https://github.com/leciric/agentbox/commit/fd345a56a48cb73e0148ebe5b8a74ef08d10541e))
* start any number of agents: they wait On hold for memory and start by themselves, builds wait their turn in every AI tool, and idle agents give their memory back ([#695](https://github.com/leciric/agentbox/issues/695)) ([a0c7f57](https://github.com/leciric/agentbox/commit/a0c7f5781a8a5492a06a7a4333fd4936a5766864))
* the Home chat hears back when it asks a project's lead something ([#678](https://github.com/leciric/agentbox/issues/678)) ([dad88e4](https://github.com/leciric/agentbox/commit/dad88e477e6df07b8050fe96725be4a9946b5a2c))
* the native app's composer groups its settings into a few pickers that read as a summary ([#722](https://github.com/leciric/agentbox/issues/722)) ([6cd0dbc](https://github.com/leciric/agentbox/commit/6cd0dbc0db5d6f9b814494f8f5d8e6e61a24dc35))
* the native Office has a room for every project, with its logo on a carpet ([#724](https://github.com/leciric/agentbox/issues/724)) ([22c1921](https://github.com/leciric/agentbox/commit/22c19213f1ab04540078b061efa9f6af06684e07))
* the native Office's player eases into walking, turns smoothly and runs with Shift ([#726](https://github.com/leciric/agentbox/issues/726)) ([600e4ec](https://github.com/leciric/agentbox/commit/600e4ec33840540f49e097fc1991c5406721df8f))
* the native sidebar's header wears the nightly sky and moon badge on nightly builds ([#727](https://github.com/leciric/agentbox/issues/727)) ([c157bf6](https://github.com/leciric/agentbox/commit/c157bf6b21280c73645be9bc6cae8d861733730f))
* the Office in the native app, drawn with wgpu ([#703](https://github.com/leciric/agentbox/issues/703)) ([07f7012](https://github.com/leciric/agentbox/commit/07f7012652b7d813f8176bb72767df7177207cf4))
* the Office, a full-screen 3D campus of your projects where you walk to your agents and talk to them at their desks ([#668](https://github.com/leciric/agentbox/issues/668)) ([0241ef7](https://github.com/leciric/agentbox/commit/0241ef7cfd672140aa33f10bb14aeec5c88ab384))
* use AgentBox from another app: Claude, ChatGPT, Poke and other remote-MCP clients can see your projects and talk to their leads, through your hub ([#737](https://github.com/leciric/agentbox/issues/737)) ([132bcb6](https://github.com/leciric/agentbox/commit/132bcb6e9b955ec307e1a697938d4a6ed82d4fcc))


### Fixed

* a chat session's colour is a thin border around its chat and its agents, in a calmer palette ([#646](https://github.com/leciric/agentbox/issues/646)) ([5fab3a2](https://github.com/leciric/agentbox/commit/5fab3a27da4c8272cd353e95435d01011b8dc10f))
* a chat session's colour no longer draws a border around its chat ([#656](https://github.com/leciric/agentbox/issues/656)) ([e3a76dc](https://github.com/leciric/agentbox/commit/e3a76dcc029770c5b329e861a81ffbd841ca4699))
* a paired phone's card stays inside Settings' column when its address is long ([#648](https://github.com/leciric/agentbox/issues/648)) ([6db788a](https://github.com/leciric/agentbox/commit/6db788a0073d962e2aa12341d6900dca48f2a48a))
* a project's chat keeps its AgentBox tools when the machine is busy, and its agentbox commands reach the daemon ([#652](https://github.com/leciric/agentbox/issues/652)) ([b4e57b9](https://github.com/leciric/agentbox/commit/b4e57b99ee224c3f1db6748a739839394b447cb7))
* a project's chat no longer shows as unavailable when you open it right after adding it ([#654](https://github.com/leciric/agentbox/issues/654)) ([35a8389](https://github.com/leciric/agentbox/commit/35a8389b4f67344c4ac160f06c7c10ea075e32da))
* a pull request that breaks while its agent is stopping still gets the agent told ([#671](https://github.com/leciric/agentbox/issues/671)) ([e5b1dbb](https://github.com/leciric/agentbox/commit/e5b1dbbc7890de36e889b65c93b0f27d6e98bbf5))
* a retired or stopped agent keeps its finish instead of showing it stopped on an error ([#666](https://github.com/leciric/agentbox/issues/666)) ([9217d51](https://github.com/leciric/agentbox/commit/9217d51e98e88da11c9fe61a717aeaff78d59ba8))
* agent tools update again after an interrupted update left the base image's copy behind ([#692](https://github.com/leciric/agentbox/issues/692)) ([b723221](https://github.com/leciric/agentbox/commit/b723221b6691116e8228567ab9358a023e5dec42))
* AgentBox gives your disk back the space its VM frees, keeps agents' Rust builds out of your home folder, and shows what it takes in Settings ([#694](https://github.com/leciric/agentbox/issues/694)) ([f6dddfb](https://github.com/leciric/agentbox/commit/f6dddfb119a9196f3ecd73c9724265ccd0d088a2))
* AgentBox no longer hangs listing, starting or waking agents while the machine is busy ([#712](https://github.com/leciric/agentbox/issues/712)) ([8c1dc49](https://github.com/leciric/agentbox/commit/8c1dc49b7d6167b6a35e5524d210709748ba9e6f))
* AgentBox's VM keeps the files its agents keep reading cached, and runs below your desktop ([#683](https://github.com/leciric/agentbox/issues/683)) ([350412a](https://github.com/leciric/agentbox/commit/350412ae59915edebf15a4c059a5cb0a33be770a))
* agents' AI tools no longer die when a loaded machine holds up Incus, and one that does is resumed and reported ([#653](https://github.com/leciric/agentbox/issues/653)) ([7ade851](https://github.com/leciric/agentbox/commit/7ade85112c1a181d787d736740479d19bd39677b))
* agents' chats no longer go silent after Claude Code compacts an idle session, and a turn stuck after compacting carries on by itself ([#700](https://github.com/leciric/agentbox/issues/700)) ([65a717b](https://github.com/leciric/agentbox/commit/65a717ba07707fa8d0c16e412baa7eeb5f188013))
* another project's lead always writes to the project's main chat session, not whichever one is selected ([#655](https://github.com/leciric/agentbox/issues/655)) ([5db6018](https://github.com/leciric/agentbox/commit/5db6018abc88a264eb80a7f1f1ecbb175e28a592))
* Home leads with New agent, shows each agent's whole status, and drops tiles it can't measure ([#674](https://github.com/leciric/agentbox/issues/674)) ([9859a25](https://github.com/leciric/agentbox/commit/9859a25b340295c881f1b998552fb6629b75ba31))
* Home's tabs sit beside its title instead of on a second row ([#643](https://github.com/leciric/agentbox/issues/643)) ([bb11c56](https://github.com/leciric/agentbox/commit/bb11c56fa507c613702ddca65ecf177f214cef57))
* inside an agent, host commands say they don't work there instead of starting an empty daemon ([#744](https://github.com/leciric/agentbox/issues/744)) ([3b81b18](https://github.com/leciric/agentbox/commit/3b81b187c79079adb1c8809c6852e9405a0c21f2))
* long dialogs keep their buttons in view, and a rendering error shows a way back instead of a black window ([#670](https://github.com/leciric/agentbox/issues/670)) ([b89a5b0](https://github.com/leciric/agentbox/commit/b89a5b06cb25fd830dc7679cf98b981a2ac6df78))
* Merge and Hand to an agent look like buttons, and Settings says why Export waits and where to sign in ([#677](https://github.com/leciric/agentbox/issues/677)) ([19f7809](https://github.com/leciric/agentbox/commit/19f7809e31d3ad78046ec9fe54635121ecd046ba))
* merge when CI is green keeps trying through red checks, conflicts and new commits until it merges ([#667](https://github.com/leciric/agentbox/issues/667)) ([53a440a](https://github.com/leciric/agentbox/commit/53a440af98c3ed226833aabe23d5914257ade8d6))
* native app: the pull request list scrolls, the PR modal blocks clicks under it, and Media's pickers have a search box ([#731](https://github.com/leciric/agentbox/issues/731)) ([e18630e](https://github.com/leciric/agentbox/commit/e18630ebac97c78d3d034a7dc49020f7546de190))
* native Office's Open chat button opens the chat, working agents type at their desks, and spinners spin ([#732](https://github.com/leciric/agentbox/issues/732)) ([b30e91a](https://github.com/leciric/agentbox/commit/b30e91aead2163fe084e129269864e9ccfe1d9e1))
* native: a review opened from a chat's evidence card works once the agent is a past agent ([#721](https://github.com/leciric/agentbox/issues/721)) ([23b418a](https://github.com/leciric/agentbox/commit/23b418a19fb195c0ad317ee12ebbc0ab81872ccf))
* native: Ctrl+T shows the new session with its message box focused, and a session list refresh can't undo it ([#729](https://github.com/leciric/agentbox/issues/729)) ([405a8e8](https://github.com/leciric/agentbox/commit/405a8e8d3d76577777a6966385bf7dcc5d95b03c))
* one agent can no longer take the whole VM: it gets half by default, its disk use yields to AgentBox, and the VM leaves your computer a quarter of its memory ([#689](https://github.com/leciric/agentbox/issues/689)) ([da49233](https://github.com/leciric/agentbox/commit/da49233682c2ff57f3121a113f5395a314a74306))
* pushing idle agents' memory out no longer leaves runaway reclaim writers, and stopped agents' worktrees aren't rescanned every few minutes ([#709](https://github.com/leciric/agentbox/issues/709)) ([847d5b0](https://github.com/leciric/agentbox/commit/847d5b0a93790cdf44b302b14bbe2de7c156a6f2))
* Rust builds in agents wait for memory and run fewer jobs when it's short ([#685](https://github.com/leciric/agentbox/issues/685)) ([2124629](https://github.com/leciric/agentbox/commit/212462940a838d13eaf650306b634e07a212b5df))
* Setup says what skipping a step costs, keeps every step readable, and moves the focus with it ([#675](https://github.com/leciric/agentbox/issues/675)) ([4a81963](https://github.com/leciric/agentbox/commit/4a819635a2d4df0b708c1a5698b1482cd10bfadd))
* stopped agents no longer hold a copy of their node_modules on the VM's disk ([#669](https://github.com/leciric/agentbox/issues/669)) ([84faf29](https://github.com/leciric/agentbox/commit/84faf29d7f283e52ee98c458433846bed607d245))
* the chat's composer, pages stack and session tabs fit narrow windows and work from the keyboard ([#673](https://github.com/leciric/agentbox/issues/673)) ([9857bf4](https://github.com/leciric/agentbox/commit/9857bf4d3816d608b5b629c2d515aa6d5c661ee7))
* the daemon gives memory back, and uses less CPU while the app is open ([#688](https://github.com/leciric/agentbox/issues/688)) ([3489ae5](https://github.com/leciric/agentbox/commit/3489ae536d036757231295b48ec9d0cacb7f30c4))
* the daemon no longer loses conversation, name and event writes with "database is locked" when several agents are busy ([#698](https://github.com/leciric/agentbox/issues/698)) ([014cc90](https://github.com/leciric/agentbox/commit/014cc90b98ef0c51647b7890b45397d3d5799844))
* the daemon no longer runs git over every stopped agent's worktree on each fleet poll ([#663](https://github.com/leciric/agentbox/issues/663)) ([8d50735](https://github.com/leciric/agentbox/commit/8d50735328ee796764ed1779d0b016abe0433911))
* the Home chat starts on machines where Node comes from a mise shim ([#665](https://github.com/leciric/agentbox/issues/665)) ([2067011](https://github.com/leciric/agentbox/commit/2067011ec6d05d5dc67fb6283a0108e40af27b10))
* the native app can always be closed: keep running in the tray applies only where its icon shows, and Quit is in the help menu ([#738](https://github.com/leciric/agentbox/issues/738)) ([95e4886](https://github.com/leciric/agentbox/commit/95e4886e7b72cd016f6b057584211cb490b2e5d2))
* the native app finds its updates, and the nightly ships an AppImage and .pacman that start without the distribution's FFmpeg ([#704](https://github.com/leciric/agentbox/issues/704)) ([7697f87](https://github.com/leciric/agentbox/commit/7697f87868d81d7375dbf0c2ba28244d4a1bd64b))
* the native app no longer fails to open lead sessions when the daemon's socket refuses a connection, and shows logs, files, picture files and HTML reports in Media ([#713](https://github.com/leciric/agentbox/issues/713)) ([e708918](https://github.com/leciric/agentbox/commit/e7089183e2a69a0552ddc039245baacb07a33438))
* the native app quits from its close button, Ctrl+Q and the tray, and an update's restart no longer offers the same update again ([#735](https://github.com/leciric/agentbox/issues/735)) ([d2cd0fb](https://github.com/leciric/agentbox/commit/d2cd0fb656e1e9798d0ea5ef426392331df3ff63))
* the native app shows agents' desktops, reconnecting by itself and saying why when it can't ([#710](https://github.com/leciric/agentbox/issues/710)) ([88e3afb](https://github.com/leciric/agentbox/commit/88e3afb505c534ba62bca31e47eddfc889fd0f2a))
* the native app shows the lead working as soon as a message is sent, and Ctrl+D opens the panel on the agents' list ([#733](https://github.com/leciric/agentbox/issues/733)) ([d5286df](https://github.com/leciric/agentbox/commit/d5286dfcc4738320b52c685de8fe5c3977f7af10))
* the native app starts or resumes AgentBox's VM when it opens and finds it off ([#728](https://github.com/leciric/agentbox/issues/728)) ([4970060](https://github.com/leciric/agentbox/commit/4970060e67345d25816da1a8a6868aee3581a8f9))
* the native app starts the daemon when opened from Finder, and Mac notifications no longer ask where to find an app ([#720](https://github.com/leciric/agentbox/issues/720)) ([c045c05](https://github.com/leciric/agentbox/commit/c045c058b552b805d353e792c0405d6e594b940a))
* the native app's screens match the Electron app's, checked pixel by pixel against it ([#711](https://github.com/leciric/agentbox/issues/711)) ([19bdf45](https://github.com/leciric/agentbox/commit/19bdf45ebf2acb38c157c272432af27e13ba8f07))
* the native app's update button offers only the app's own update, and says how to update a daemon that is behind ([#719](https://github.com/leciric/agentbox/issues/719)) ([e21669d](https://github.com/leciric/agentbox/commit/e21669d7c9984e04bba09e4a53fe05da48f294da))
* the Office moves smoothly and its floors no longer flicker ([#723](https://github.com/leciric/agentbox/issues/723)) ([a9fbe1d](https://github.com/leciric/agentbox/commit/a9fbe1dc65691ad143c4d09306fcf74b9bc15156))
* the out-of-memory notice names a nested cgroup's limit instead of blaming the VM ([#741](https://github.com/leciric/agentbox/issues/741)) ([4ac930d](https://github.com/leciric/agentbox/commit/4ac930d8266a62726a2c37fc49e285844a2cbc37))
* the phone app reconnects by itself after the phone is unlocked or its network comes back ([#644](https://github.com/leciric/agentbox/issues/644)) ([82d8349](https://github.com/leciric/agentbox/commit/82d8349014ced6d81dff8844ba9ec49c2cc074a0))
* the phone's tunnel link shows only while it works, and a dead tunnel starts again ([#691](https://github.com/leciric/agentbox/issues/691)) ([87b2ca9](https://github.com/leciric/agentbox/commit/87b2ca92b33fe85514d2fdbfea80bab0a3bf2d89))
* the project's chat no longer stalls waiting on a hidden approval for its own agent tools ([#680](https://github.com/leciric/agentbox/issues/680)) ([0b7ebd8](https://github.com/leciric/agentbox/commit/0b7ebd8ade867b01034cae947c17ed219ec0dd05))
* the project's settings button in the sidebar closes Settings when they are already open ([#647](https://github.com/leciric/agentbox/issues/647)) ([35ad628](https://github.com/leciric/agentbox/commit/35ad628cbac89dbb6d01c134a5ebba69a4e4d3a7))
* the review shows phone, square and ultra-wide media at their own shape, without bars or stretching ([#682](https://github.com/leciric/agentbox/issues/682)) ([60af053](https://github.com/leciric/agentbox/commit/60af053aa14b91f925de46c5cc8050d8ca7b64fc))
* the Work page opens fast with months of agents: 50 rows at a time from an index, and only the rows in view are drawn ([#750](https://github.com/leciric/agentbox/issues/750)) ([9753792](https://github.com/leciric/agentbox/commit/97537920cdbff5562a7f22a5ca7ed4233b211f30))
* Work, Recap and the agent list read correctly with a keyboard or screen reader, and Work rows say their status once ([#676](https://github.com/leciric/agentbox/issues/676)) ([c49fb1b](https://github.com/leciric/agentbox/commit/c49fb1b8a1a93f08033c32c6deb7fd3ab61d266f))
* your computer comes first: agents' builds wait while it is busy, and the app never waits on the daemon ([#693](https://github.com/leciric/agentbox/issues/693)) ([cfdd436](https://github.com/leciric/agentbox/commit/cfdd43649a17e4b889f47fe483a5dba4d6e3810f))


### Changed

* the Ask, Watch and Review prototype screens are gone from the navigation ([#672](https://github.com/leciric/agentbox/issues/672)) ([37e02b9](https://github.com/leciric/agentbox/commit/37e02b9c192f501c9a2ced1323095cd8fba941f1))

## [0.17.0](https://github.com/leciric/agentbox/compare/v0.16.0...v0.17.0) (2026-11-01)


### Added

* a clearer review of finished agents ([#635](https://github.com/leciric/agentbox/issues/635)) ([0076f54](https://github.com/leciric/agentbox/commit/0076f549ee19d0baeb192489a824fc6e93e29112))
* a Dracula appearance, beside following the desktop, light and dark ([#563](https://github.com/leciric/agentbox/issues/563)) ([0458d1d](https://github.com/leciric/agentbox/commit/0458d1dd92142ab5e951eb74f36a596b2eba3054))
* a new installation opens on one guided first-run screen, from the AI tool to a first project ([#613](https://github.com/leciric/agentbox/issues/613)) ([0cfa317](https://github.com/leciric/agentbox/commit/0cfa3179b00b9d3a89cd12bf9603244e3b751b4a))
* a project can choose the AI tool, model, effort and permission mode its agents start on ([#579](https://github.com/leciric/agentbox/issues/579)) ([59fcf19](https://github.com/leciric/agentbox/commit/59fcf196d1efb2412d442a299472dde750b94118))
* a project can turn its Pull requests tab off, and with it the GitHub polling behind its counts ([#572](https://github.com/leciric/agentbox/issues/572)) ([50cbca2](https://github.com/leciric/agentbox/commit/50cbca2e132997c7c3bfbdaaa7b89d9d237aaecf))
* a project's chat has sessions, each its own lead conversation that hears only its own agents ([#580](https://github.com/leciric/agentbox/issues/580)) ([ad62414](https://github.com/leciric/agentbox/commit/ad62414868dbc299745c36171c44b54102814292))
* a project's lead creates and directs agents on your other machines connected to the same hub ([#560](https://github.com/leciric/agentbox/issues/560)) ([75ee04d](https://github.com/leciric/agentbox/commit/75ee04dd0362f6da188521a0a23d4a13e4bc9b16))
* add a project by cloning it from a link, private GitHub repositories included ([#575](https://github.com/leciric/agentbox/issues/575)) ([fd6a2ce](https://github.com/leciric/agentbox/commit/fd6a2ce5ccfe0780dc2784c65ca260abf9dc93e7))
* agentbox doctor checks the setup, fixes what it can, and hands the rest to the Home chat ([#612](https://github.com/leciric/agentbox/issues/612)) ([54b4cd1](https://github.com/leciric/agentbox/commit/54b4cd19b984b470e4b213194f1fe13ec9b0eebf))
* agentbox vm init boots a ready-made VM disk, so its first boot no longer installs Incus ([#539](https://github.com/leciric/agentbox/issues/539)) ([81ce8d4](https://github.com/leciric/agentbox/commit/81ce8d4c1a65bbe11e4d169acca36e7289d21894))
* agents a project's chat creates run the chat's own AI tool and account, falling back to Claude Code when agents can't run it ([#533](https://github.com/leciric/agentbox/issues/533)) ([2d5bcce](https://github.com/leciric/agentbox/commit/2d5bcce139cba84b3b6e3d62caec2df886ba71b5))
* agents paused for memory wait in line instead of being thawed and refrozen every minute ([#627](https://github.com/leciric/agentbox/issues/627)) ([b41c66f](https://github.com/leciric/agentbox/commit/b41c66f1cb02f9a15f9fbca07372c9e88b7d7f39))
* agents use the iOS Simulator on a Mac: an iOS view in their panel and agentbox ios ([#557](https://github.com/leciric/agentbox/issues/557)) ([90eb668](https://github.com/leciric/agentbox/commit/90eb668bf7f53575a47d8b8eb17a93bcf503ab30))
* an agent's and a project's views show only once there's something in them ([#621](https://github.com/leciric/agentbox/issues/621)) ([58703fb](https://github.com/leciric/agentbox/commit/58703fbaa18b7e3a47cff14ac9fbcce91516ab35))
* an agent's finished card leaves the lead chat once its pull request is merged ([#595](https://github.com/leciric/agentbox/issues/595)) ([8fdb088](https://github.com/leciric/agentbox/commit/8fdb08816d5f9087a70a9953e81849415b401283))
* an agent's panel in UI v2 has one switch of all its views, like the lead's, with Android for Android projects ([#541](https://github.com/leciric/agentbox/issues/541)) ([0dc116d](https://github.com/leciric/agentbox/commit/0dc116d1e1cce3bb65d97f19c24e64c72df2f669))
* an agent's panel opens on its timeline when it isn't using its desktop ([#594](https://github.com/leciric/agentbox/issues/594)) ([9cc3fd2](https://github.com/leciric/agentbox/commit/9cc3fd22a1b9451d592145573dcccacf5573c20d))
* Android emulators render on the agent's GPU when it has one, falling back to SwiftShader ([#550](https://github.com/leciric/agentbox/issues/550)) ([6cc9299](https://github.com/leciric/agentbox/commit/6cc9299eb1a95e4f020a3fc5409993dbef0fcc96))
* Android emulators run in agents on Windows when WSL has /dev/kvm ([#561](https://github.com/leciric/agentbox/issues/561)) ([b6fa319](https://github.com/leciric/agentbox/commit/b6fa31905ccd7c73db160590acd46a98ddfb0f38))
* anonymous usage stats say which first-run Setup steps a new installation reaches, how long each took and why one failed ([#535](https://github.com/leciric/agentbox/issues/535)) ([413d838](https://github.com/leciric/agentbox/commit/413d83820f90000dde047e72064617191f6f9723))
* ask the project chat whether AgentBox can do something, and it answers from a catalogue of every feature and where it is ([#624](https://github.com/leciric/agentbox/issues/624)) ([fcd8a96](https://github.com/leciric/agentbox/commit/fcd8a96301073a74bbd82291fa3680a5696762da))
* chat pages take the app's theme live, open their links, say what failed, and open beside the chat with zoom ([#544](https://github.com/leciric/agentbox/issues/544)) ([4968fb4](https://github.com/leciric/agentbox/commit/4968fb47ab905eda0af62c773ef6c97bd941224b))
* choose between OpenCode 1 and OpenCode 2 ([#559](https://github.com/leciric/agentbox/issues/559)) ([6cfdb46](https://github.com/leciric/agentbox/commit/6cfdb460f5015899530b3e69dab59736170bba97))
* closing a chat session keeps it in a History you can read, reopen or continue from, and a new session always starts empty ([#605](https://github.com/leciric/agentbox/issues/605)) ([da89295](https://github.com/leciric/agentbox/commit/da89295277d205bcf3d8cdca5bba619d2888ec68))
* connect to a hub without a password, and run one with npx agentbox-hub ([#545](https://github.com/leciric/agentbox/issues/545)) ([b5fd01a](https://github.com/leciric/agentbox/commit/b5fd01a673ebb95598be4996bcecd5e95932d0d0))
* credential requests in the lead chat are one line each, grouped when agents ask for the same thing, and pull request rows keep their titles ([#582](https://github.com/leciric/agentbox/issues/582)) ([d3e774f](https://github.com/leciric/agentbox/commit/d3e774f6a80dc50fc3260a785209dd8bd33e7cc7))
* Ctrl+K runs actions and finds every setting ([#623](https://github.com/leciric/agentbox/issues/623)) ([85817a4](https://github.com/leciric/agentbox/commit/85817a4974e5eebbe11cd3b8f83aa26e40e4b926))
* each agent card shows a tiny monitor that acts out what the agent is doing ([#598](https://github.com/leciric/agentbox/issues/598)) ([b5a9e46](https://github.com/leciric/agentbox/commit/b5a9e463cf56d3f588a81df2c3d7983b8fcdd240))
* each chat session has its own colour, on its tab and on the agents it made ([#608](https://github.com/leciric/agentbox/issues/608)) ([444500d](https://github.com/leciric/agentbox/commit/444500d7c6136cf2787ac87af94a7f9675ea09a8))
* export and import an AgentBox's projects, memory, chats and settings through one encrypted file ([#604](https://github.com/leciric/agentbox/issues/604)) ([2b21980](https://github.com/leciric/agentbox/commit/2b2198009bf78959ba19de8bb98a2d0e8c14130e))
* Gemini CLI as a fifth AI tool for agents, the lead and the Home chat ([#616](https://github.com/leciric/agentbox/issues/616)) ([4907738](https://github.com/leciric/agentbox/commit/49077380cf0f9440cf3923e388cc2978397b2b49))
* idle agents close their browser and stop Docker, and builds run fewer jobs when memory is short ([#630](https://github.com/leciric/agentbox/issues/630)) ([1e38a09](https://github.com/leciric/agentbox/commit/1e38a09e79bf37ccd7671f97014a83c201728550))
* new features are marked with a dot where they live, until you first use them ([#628](https://github.com/leciric/agentbox/issues/628)) ([68a0fe4](https://github.com/leciric/agentbox/commit/68a0fe4625a47dcb6c5e94c591665e8924d4bed5))
* one type scale, readable text in both themes, flat buttons, and a seven-step welcome tour ([#586](https://github.com/leciric/agentbox/issues/586)) ([6486795](https://github.com/leciric/agentbox/commit/648679545655d17b330269917faf8c53235d9b16))
* pair a phone with AgentBox on Windows and Mac ([#640](https://github.com/leciric/agentbox/issues/640)) ([ba495f7](https://github.com/leciric/agentbox/commit/ba495f78ef6098c24522f0f9111c44c8b72f1352))
* recordings zoom in on the clicks and caption each chapter, keeping the original beside them ([#556](https://github.com/leciric/agentbox/issues/556)) ([4f1c8de](https://github.com/leciric/agentbox/commit/4f1c8de79d16e583a8ba23b3b194396e3de6c8fc))
* Settings → Models sets the lead's effort and permission mode ([#620](https://github.com/leciric/agentbox/issues/620)) ([71ce969](https://github.com/leciric/agentbox/commit/71ce9690533eaf01a43e08ab9b3f66b3384f71d7))
* Settings opens on Essentials, with everything else under Advanced and a filter that reads descriptions ([#629](https://github.com/leciric/agentbox/issues/629)) ([67bd1c8](https://github.com/leciric/agentbox/commit/67bd1c8af69b3c4f1b6e5bc2676f38fe68ea190c))
* Setup downloads the base image in the background, and agents created meanwhile wait for it and start by themselves ([#536](https://github.com/leciric/agentbox/issues/536)) ([7b2fe2c](https://github.com/leciric/agentbox/commit/7b2fe2cf1758e9d275260a25d8eea86a85a7464c))
* Setup gives your user /dev/kvm with one password prompt, a Mac no longer needs Homebrew's Lima, and an install script checks Linux first ([#538](https://github.com/leciric/agentbox/issues/538)) ([3018545](https://github.com/leciric/agentbox/commit/301854571773c3e3ead279ac3279b3984e24a5ee))
* Setup moves on while the VM and base image get ready in the background ([#641](https://github.com/leciric/agentbox/issues/641)) ([c5c8d15](https://github.com/leciric/agentbox/commit/c5c8d1554c9f0ca64cbdc814dd5df706475a3cf5))
* sign in to GitHub from the app or the CLI with a code, no gh or pasted token needed ([#611](https://github.com/leciric/agentbox/issues/611)) ([d767135](https://github.com/leciric/agentbox/commit/d767135d6fa4e80303512896760feb5a9af50723))
* Sign in with GitHub uses gh's login code, with no app to set up ([#639](https://github.com/leciric/agentbox/issues/639)) ([464c55e](https://github.com/leciric/agentbox/commit/464c55ea9524fa0ff01e4f5a10fc99154ab8a521))
* the Android tab plays the emulator as low-latency video, with taps, typing and device buttons ([#554](https://github.com/leciric/agentbox/issues/554)) ([4340228](https://github.com/leciric/agentbox/commit/434022875f9b5d4ab0f86582883632540143b8af))
* the file viewer previews PDFs, CSV and TSV files as tables, and SQLite databases ([#548](https://github.com/leciric/agentbox/issues/548)) ([d42dabe](https://github.com/leciric/agentbox/commit/d42dabe6a5cbc3abe1c52a3cb00b885a5beba92a))
* the Home chat has sessions, with tabs, shortcuts and naming like a project's chat ([#599](https://github.com/leciric/agentbox/issues/599)) ([593582e](https://github.com/leciric/agentbox/commit/593582ed06572e8ffa3d1fe7e54fbb5269f966d8))
* the Home chat runs its AI tool on your computer, with your programs, files and login ([#600](https://github.com/leciric/agentbox/issues/600)) ([6d2bd29](https://github.com/leciric/agentbox/commit/6d2bd29a20fd8d1f4f0501dc11997b5a6f1af9d1))
* the hub ships from this repository (npx agentbox-hub, MIT), and a hub on Tailscale puts your machines in your tailnet ([#547](https://github.com/leciric/agentbox/issues/547)) ([2785feb](https://github.com/leciric/agentbox/commit/2785feb8aa8c3ffa71f01d8d0381b7dee930e3ce))
* the Linux VM always leaves memory free for your desktop ([#626](https://github.com/leciric/agentbox/issues/626)) ([2c112c1](https://github.com/leciric/agentbox/commit/2c112c1c1a1bf856b1292c356c931eda8f0edb28))
* the phone app shows the desktop's icons and AgentBox's launcher icon, and keeps the keyboard off its message boxes ([#573](https://github.com/leciric/agentbox/issues/573)) ([83dfe83](https://github.com/leciric/agentbox/commit/83dfe8338212838f2e6c649e1abcad79e05e501f))
* the project chat keeps its prompt cache warm while its agents work, instead of re-sending its whole context cold ([#555](https://github.com/leciric/agentbox/issues/555)) ([a002d98](https://github.com/leciric/agentbox/commit/a002d9831a7e085e5e19c3bb23d057ee870c1332))
* the project chat's composer can send a message to any of the project's agents, without starting a lead turn ([#584](https://github.com/leciric/agentbox/issues/584)) ([c7f34c6](https://github.com/leciric/agentbox/commit/c7f34c61aa0c9868fa1958b4147c422e1d1eec38))
* the project chat's tools cost half the tokens: 52 tools become 21, with every capability kept ([#549](https://github.com/leciric/agentbox/issues/549)) ([9fdfb1a](https://github.com/leciric/agentbox/commit/9fdfb1a9bcbf29c4e1e7a2502738214a72f21e15))
* the review shows before/after pairs together and compares them side by side, with a slider or by flipping ([#585](https://github.com/leciric/agentbox/issues/585)) ([1bac3ac](https://github.com/leciric/agentbox/commit/1bac3acd552388683c3612f00216d7beb89d5398))
* the sidebar marks a project with an unsent draft and keeps it out of Idle ([#610](https://github.com/leciric/agentbox/issues/610)) ([443f9c9](https://github.com/leciric/agentbox/commit/443f9c929f72ca3bce8e2c4ff1baafb6c5534723))
* the sidebar shows which projects need you or have agents finished, and lists them first ([#609](https://github.com/leciric/agentbox/issues/609)) ([41e6c6f](https://github.com/leciric/agentbox/commit/41e6c6fc0746104ba8138b72cafb303f1db26235))
* the Week page shows what the week cost at API prices, estimated from list prices for Codex and Cursor ([#542](https://github.com/leciric/agentbox/issues/542)) ([32b68ca](https://github.com/leciric/agentbox/commit/32b68caf383c67fbbad7f528f7b619e79c0634c4))
* try a navigation built on Ask, Watch and Review (prototype, off by default) ([#633](https://github.com/leciric/agentbox/issues/633)) ([7f71a0d](https://github.com/leciric/agentbox/commit/7f71a0d06656e9e289bf817c8790f82b62bcfd7f))
* Watch, Review and New task sit in the sidebar under Home ([#634](https://github.com/leciric/agentbox/issues/634)) ([3841c8d](https://github.com/leciric/agentbox/commit/3841c8d255fa3ebb06f6c565338c508b78985ea9))


### Fixed

* a new chat session opens at once, and what you send while its AI tool starts waits for it ([#597](https://github.com/leciric/agentbox/issues/597)) ([94e8044](https://github.com/leciric/agentbox/commit/94e80441dca8e02706f4d22ad0b2da9c23078d94))
* a new chat session opens without asking for a title, names itself after its first turn, and keeps the mode and effort you chose; Ctrl+W deletes one ([#592](https://github.com/leciric/agentbox/issues/592)) ([ad97804](https://github.com/leciric/agentbox/commit/ad97804beb8dee28626612c3305cc4e58c9a4b85))
* a new chat session's first message no longer ends up below its answer when the session reuses a deleted one's name ([#603](https://github.com/leciric/agentbox/issues/603)) ([da99d6e](https://github.com/leciric/agentbox/commit/da99d6ecf2bbc5114d3b307321bc6e109684b105))
* after an update, the app restarts its old daemon once its jobs finish and says so meanwhile, and a nightly is no longer offered an older stable it didn't ask for ([#568](https://github.com/leciric/agentbox/issues/568)) ([259454a](https://github.com/leciric/agentbox/commit/259454a0353d5293b574bc7652fb52ebc2d57bf0))
* AgentBox stays well within GitHub's rate limit ([#587](https://github.com/leciric/agentbox/issues/587)) ([7d6e7ef](https://github.com/leciric/agentbox/commit/7d6e7ef5afbd5205c9a98f6d5021e3ea25eec77a))
* agents can be given any context window up to their model's, so 200k no longer fails ([#567](https://github.com/leciric/agentbox/issues/567)) ([0413216](https://github.com/leciric/agentbox/commit/04132160985faa6ade2f254f53f6c254ecbd6d9d))
* agents pause and new ones wait once the VM pages to its disk swap ([#625](https://github.com/leciric/agentbox/issues/625)) ([06bc410](https://github.com/leciric/agentbox/commit/06bc4108d67ed837a6af443715a05156d17da25b))
* an agent whose AI tool fails to start on a passing Incus error retries, and keeps the task it was given ([#565](https://github.com/leciric/agentbox/issues/565)) ([a7e0de8](https://github.com/leciric/agentbox/commit/a7e0de830eb868da2b7dcc7ddf1bad2564352a25))
* an expired Claude Code login now asks you to log in again instead of showing a raw error ([#606](https://github.com/leciric/agentbox/issues/606)) ([08326cf](https://github.com/leciric/agentbox/commit/08326cf470d8b44cc3836e157ca624edbf66d2af))
* average tokens per second counts only the time a model spent generating, not its tools, permissions or subagents ([#615](https://github.com/leciric/agentbox/issues/615)) ([c61cf7f](https://github.com/leciric/agentbox/commit/c61cf7f414dcd347650fcc7379ccd103c8626795))
* blocking full test suites no longer refuses --version, --help and test listing ([#622](https://github.com/leciric/agentbox/issues/622)) ([5db2aa6](https://github.com/leciric/agentbox/commit/5db2aa6f6b9e7e830ecc3890fe6f638428d2d170))
* change counts in the agents list, review header and finish notices match the pull request on GitHub ([#588](https://github.com/leciric/agentbox/issues/588)) ([5ba6f17](https://github.com/leciric/agentbox/commit/5ba6f1713704673b30d34bf2cc4c235367b5d819))
* Claude chats bill the 5-hour window like the VS Code extension ([#551](https://github.com/leciric/agentbox/issues/551)) ([828c333](https://github.com/leciric/agentbox/commit/828c333caf6edd5a3b7edb2ca9637b2a5b0326a9))
* Claude chats bill the 5-hour window under AgentBox's own label ([#552](https://github.com/leciric/agentbox/issues/552)) ([8d8d491](https://github.com/leciric/agentbox/commit/8d8d4913ef5b7d0b2173366eb8526c6eb36278f7))
* clicking an agent opens its desktop only when it is using one ([#577](https://github.com/leciric/agentbox/issues/577)) ([f341110](https://github.com/leciric/agentbox/commit/f341110004c732d223707951b12257680eacb5df))
* destroying an agent no longer waits for its worktree to be deleted, and stopped agents whose work is all pushed are removed ([#601](https://github.com/leciric/agentbox/issues/601)) ([7a05204](https://github.com/leciric/agentbox/commit/7a05204e697b6ddfc1e5ccdbd177ba46290f4111))
* every agent count agrees, the agent panel lists agents in two-line rows grouped by state, and the agent screen names its agent once ([#583](https://github.com/leciric/agentbox/issues/583)) ([9d3b1d9](https://github.com/leciric/agentbox/commit/9d3b1d913306f6e82b6eb372bad0b5af52a0e8a0))
* Home's Status tab uses the full width, shows an unknown memory total as an empty bar, and keeps its status chips to one neutral row ([#581](https://github.com/leciric/agentbox/issues/581)) ([128148e](https://github.com/leciric/agentbox/commit/128148e2d89a2a63b90e7918d83ce4e83323ab19))
* import cookies from Chrome, Edge and Brave on Windows ([#566](https://github.com/leciric/agentbox/issues/566)) ([3b731f6](https://github.com/leciric/agentbox/commit/3b731f69540fac49b8ceef98ec93737f25234603))
* importing Chrome, Brave, Edge and Arc cookies works on a Mac ([#564](https://github.com/leciric/agentbox/issues/564)) ([a8d5b90](https://github.com/leciric/agentbox/commit/a8d5b90424d1b2ce1cf370f92ef3d8dad094b0ec))
* importing cookies on Windows finds Firefox and explains how to import Chrome and Edge from an export file ([#537](https://github.com/leciric/agentbox/issues/537)) ([700607e](https://github.com/leciric/agentbox/commit/700607e2c9a9be22b7448dd987db13a2de2136e5))
* installs on the nightly channel stay on it after updating to a stable release ([#546](https://github.com/leciric/agentbox/issues/546)) ([8f1c3d6](https://github.com/leciric/agentbox/commit/8f1c3d6dc408d2446eae97d2c36f817e2f667c4b))
* lead sessions are listed only above the chat, not in the sidebar ([#590](https://github.com/leciric/agentbox/issues/590)) ([d95af55](https://github.com/leciric/agentbox/commit/d95af55d29b1c147360e040880553f5b0ad1b103))
* leads can message other projects' leads without an hourly limit ([#562](https://github.com/leciric/agentbox/issues/562)) ([bc43781](https://github.com/leciric/agentbox/commit/bc437818c24f94c460fe24abe6c4c7c6119a94f2))
* pausing whole agents for memory keeps its list of frozen agents when the database is busy ([#632](https://github.com/leciric/agentbox/issues/632)) ([5cf5623](https://github.com/leciric/agentbox/commit/5cf5623157778b8cd3888700ef47da3ea0846612))
* pictures sent in a lead chat show again, and a draft keeps its attachments when you switch sessions or projects ([#602](https://github.com/leciric/agentbox/issues/602)) ([3e0df49](https://github.com/leciric/agentbox/commit/3e0df4923c464d8fd7009076a36b17ed64333dba))
* project icons switch instantly, and a project without one uses the best icon in its repository ([#578](https://github.com/leciric/agentbox/issues/578)) ([01b106a](https://github.com/leciric/agentbox/commit/01b106aea762c11add78633da33ddc1db0fd78e6))
* recordings pause between steps so reviewers can follow them ([#553](https://github.com/leciric/agentbox/issues/553)) ([7941818](https://github.com/leciric/agentbox/commit/7941818bac17af80565a15140bab855723a8de56))
* review opens on Details when an agent has no media ([#571](https://github.com/leciric/agentbox/issues/571)) ([e0b7497](https://github.com/leciric/agentbox/commit/e0b7497c2791df20c652d1391e4f7d04fc9dd95d))
* sent chat messages show at once, and no longer wait behind database writes ([#569](https://github.com/leciric/agentbox/issues/569)) ([9df1477](https://github.com/leciric/agentbox/commit/9df1477e9a537c96f5881d827e720df4b3108aaa))
* Setup no longer reports Claude Code as an error before its first chat installs it ([#637](https://github.com/leciric/agentbox/issues/637)) ([c36c66a](https://github.com/leciric/agentbox/commit/c36c66a87115381449f51ca13ea7494655c2ce03))
* the agent panel's rows show each agent's number, its live desktop and a readable terminal again ([#591](https://github.com/leciric/agentbox/issues/591)) ([a2d2259](https://github.com/leciric/agentbox/commit/a2d2259a8862226b27fa2aae74ff71aaa9f6a3e9))
* the agents' base image downloads 60% smaller, several parts at once, resumable, from the CDN first ([#543](https://github.com/leciric/agentbox/issues/543)) ([090b599](https://github.com/leciric/agentbox/commit/090b5997390c5d2b58c59417f96183085de9b4f6))
* the chat's composer takes the focus on a new or switched session, and a project opens on the session its agents' questions wait in ([#593](https://github.com/leciric/agentbox/issues/593)) ([76ce774](https://github.com/leciric/agentbox/commit/76ce774e518be38b6389700f9c5f6a19f32deddc))
* the lead chat no longer shows "read ECONNRESET" in place of its messages ([#607](https://github.com/leciric/agentbox/issues/607)) ([0990c7e](https://github.com/leciric/agentbox/commit/0990c7e113f2ace6549f9a9bb6f3ca17b2432f77))
* the lead chat no longer shows a card for each of its agents ([#589](https://github.com/leciric/agentbox/issues/589)) ([c0c5116](https://github.com/leciric/agentbox/commit/c0c511629c08e784093e7c238eefd42a6e79b8db))
* the lead discusses a question instead of starting work on it ([#576](https://github.com/leciric/agentbox/issues/576)) ([a5227f6](https://github.com/leciric/agentbox/commit/a5227f6a8a566d57dcf2b8d63f5792a9e3a5e811))
* the review plays a before/after pair of recordings as two ordinary players, and Q cycles compare modes away from Request changes ([#596](https://github.com/leciric/agentbox/issues/596)) ([29c5a7f](https://github.com/leciric/agentbox/commit/29c5a7fd329acb273d3f6cfeaa68a8e8a7f9b411))
* the VM popover on Windows no longer shows a WSL timeout error while AgentBox is busy ([#532](https://github.com/leciric/agentbox/issues/532)) ([4ea526b](https://github.com/leciric/agentbox/commit/4ea526b2e264fc7914273701817e71910cff89c3))
* Windows cookie import asks you to fully quit the browser instead of importing none ([#570](https://github.com/leciric/agentbox/issues/570)) ([abb40ed](https://github.com/leciric/agentbox/commit/abb40ed0c72f78e4890462ec86944cb60a61981a))


### Changed

* one Media view for an agent's, a project's and every project's screenshots, recordings and pages ([#631](https://github.com/leciric/agentbox/issues/631)) ([7a9f29b](https://github.com/leciric/agentbox/commit/7a9f29ba8f950d7bc315bfdc2cc9c6bc9f16390b))
* the classic layout is gone; every install uses the new layout ([#636](https://github.com/leciric/agentbox/issues/636)) ([2c14257](https://github.com/leciric/agentbox/commit/2c14257bbdcb7c5b47a4541ece57ceacffb2a707))

## [0.16.0](https://github.com/leciric/agentbox/compare/v0.15.0...v0.16.0) (2026-10-26)


### Added

* a tray icon (the menu bar on a Mac) counts the agents working and what waits for you, with a menu to open each and quick actions ([#523](https://github.com/leciric/agentbox/issues/523)) ([c7a06fa](https://github.com/leciric/agentbox/commit/c7a06faeefc9cb312dfc2b59845a21dcc08c21d9))
* a Work page lists everything agents did, live and past, in place of Today and Past agents ([#505](https://github.com/leciric/agentbox/issues/505)) ([bfbee2c](https://github.com/leciric/agentbox/commit/bfbee2c2135a3f1209b8590d99e3e24f3af8286b))
* agents can stack work on another agent's unmerged branch, and AgentBox retargets and rebases it when the parent merges ([#516](https://github.com/leciric/agentbox/issues/516)) ([89450fb](https://github.com/leciric/agentbox/commit/89450fb2d7587ee0a90cbdbbec476a3c0392ea81))
* agents whose machine or processes are frozen show a Frozen label with why, and the VM memory tip shows where used memory goes ([#494](https://github.com/leciric/agentbox/issues/494)) ([f12f0df](https://github.com/leciric/agentbox/commit/f12f0df373aeb3e7956ef4c2df9d9c0708cd2a94))
* an agent's browser on a Mac renders WebGL on the Mac's GPU ([#464](https://github.com/leciric/agentbox/issues/464)) ([c3d8b55](https://github.com/leciric/agentbox/commit/c3d8b55326f7b29dbb359b61547a9803a515f744))
* anonymous error events say why they failed, and usage events carry the UTC offset ([#486](https://github.com/leciric/agentbox/issues/486)) ([ee37f2e](https://github.com/leciric/agentbox/commit/ee37f2ec9d19b8d2568e49bf23492b7569d192f9))
* anonymous usage stats include a daily health event for AgentBox's VM: memory, swap, pressure episodes, freezes and daemon error classes ([#501](https://github.com/leciric/agentbox/issues/501)) ([5d5fb12](https://github.com/leciric/agentbox/commit/5d5fb129c4aec8bf6f3757f178f09b97fcb59df4))
* Claude Code chats show Claude's thinking, live while it thinks and folded after ([#467](https://github.com/leciric/agentbox/issues/467)) ([066cc7c](https://github.com/leciric/agentbox/commit/066cc7c772bf2c1826e767bc240f564f4eb287d2))
* Claude Code is kept up to date by default ([#506](https://github.com/leciric/agentbox/issues/506)) ([9f068a9](https://github.com/leciric/agentbox/commit/9f068a9e60b4f31c5c65fedaa84c2fb441b05bae))
* event triggers for schedules: start an agent or wake the chat when CI goes red, a review is requested, an issue is labelled, or an outside PR opens ([#524](https://github.com/leciric/agentbox/issues/524)) ([7bfb316](https://github.com/leciric/agentbox/commit/7bfb3163d3eeac519c10c158eeb4814b69e9e8df))
* hand a GitHub project's issues to agents, from its Issues view, the lead, or by the agentbox label ([#520](https://github.com/leciric/agentbox/issues/520)) ([c5b89cc](https://github.com/leciric/agentbox/commit/c5b89ccd5b89acf548704ce9b7f4b35d2c542c6a))
* idle agents can give their memory back: frozen and swapped out while idle, stopped once finished (experimental, off by default) ([#481](https://github.com/leciric/agentbox/issues/481)) ([d4ce7ce](https://github.com/leciric/agentbox/commit/d4ce7ceebf8d80d1997875984b9eb92a20b7e8aa))
* move a running agent to another account of its AI tool without losing its conversation ([#491](https://github.com/leciric/agentbox/issues/491)) ([da47004](https://github.com/leciric/agentbox/commit/da4700467e946b071921aa0527cfaa6010d2d6d7))
* on a Mac, Setup installs krunkit with Homebrew for a VM with a GPU, and Settings can remake a vz VM with it ([#457](https://github.com/leciric/agentbox/issues/457)) ([b487da4](https://github.com/leciric/agentbox/commit/b487da423884bd78fb05f34e5ffa3fcbeaa62cef))
* opt-in "Built with AgentBox" footer on agents' pull requests, offered once after the first merge ([#514](https://github.com/leciric/agentbox/issues/514)) ([a85407f](https://github.com/leciric/agentbox/commit/a85407f66a7dacd1d6ecb737c48f2c2b077d7b43))
* optionally stop agents from running the whole test suite, and tell them which tests to run instead ([#479](https://github.com/leciric/agentbox/issues/479)) ([06e4ffa](https://github.com/leciric/agentbox/commit/06e4ffa5439f33af7b44e82a94ddb77b35c2806e))
* pause whole agents when memory runs short, and start new ones on real free memory (experimental) ([#482](https://github.com/leciric/agentbox/issues/482)) ([a03f493](https://github.com/leciric/agentbox/commit/a03f49322c4407ae764bb897a015046387d09632))
* Plan is a toggle beside the permission mode, so you can plan on bypass permissions and the approved plan runs on it ([#478](https://github.com/leciric/agentbox/issues/478)) ([34e4a21](https://github.com/leciric/agentbox/commit/34e4a217d5edd1fdaddaffde918ea90b6f84073f))
* push notifications on the paired phone, with the kinds and quiet hours it chooses ([#525](https://github.com/leciric/agentbox/issues/525)) ([19c750a](https://github.com/leciric/agentbox/commit/19c750a44286cefd31c48c085511fb0e1e160eac))
* report window, GPU and daemon crashes, and keep error reports made while the daemon is away ([#488](https://github.com/leciric/agentbox/issues/488)) ([9ce8027](https://github.com/leciric/agentbox/commit/9ce80278cfdc431051f041d223487d139f66716d))
* share what an agent did as one HTML page anyone can open ([#521](https://github.com/leciric/agentbox/issues/521)) ([5bb70dc](https://github.com/leciric/agentbox/commit/5bb70dc25bcda4e24ae27182ae0127a3ca66312b))
* stopped agents' machines can be removed after N days when nothing would be lost, and stopped agents show with their disk size ([#484](https://github.com/leciric/agentbox/issues/484)) ([1e94e06](https://github.com/leciric/agentbox/commit/1e94e068546816c6ffe026da6fd54c6ecb6446be))
* switch chats from any screen on the phone, with taps and layout that fit a phone ([#469](https://github.com/leciric/agentbox/issues/469)) ([2ece0b4](https://github.com/leciric/agentbox/commit/2ece0b400eb39afeecaefea2986c99704442b18c))
* the lead can fulfil agents' requests for secrets you mark as managed by it ([#507](https://github.com/leciric/agentbox/issues/507)) ([6a03391](https://github.com/leciric/agentbox/commit/6a0339127f673ce5a33ad71acb85e45ba535503f))
* the lead's panel has Agents, Files, Evidence and Schedules, with Today and Settings in its header ([#487](https://github.com/leciric/agentbox/issues/487)) ([52e0c10](https://github.com/leciric/agentbox/commit/52e0c1015396bf7e7a0b475b81de2e5bdb85169b))
* the Mac stays awake while agents are working ([#468](https://github.com/leciric/agentbox/issues/468)) ([f78a10e](https://github.com/leciric/agentbox/commit/f78a10ea0af3ccc42eb20d3be43d22fa4ac00067))
* the right panel's agent list shows each agent's number ([#497](https://github.com/leciric/agentbox/issues/497)) ([f89360e](https://github.com/leciric/agentbox/commit/f89360ec0c6464182dae605b4e2f442906fc4aa5))
* the shared package caches default to 10 GiB, wait while agents build, drop replaced browsers, and show their size in Diagnostics ([#483](https://github.com/leciric/agentbox/issues/483)) ([3292b2a](https://github.com/leciric/agentbox/commit/3292b2a7a6da30dfa0ae228fde68d8a6b60fc996))
* Your week with AgentBox, a weekly recap with share cards to post ([#517](https://github.com/leciric/agentbox/issues/517)) ([ed7f6d4](https://github.com/leciric/agentbox/commit/ed7f6d454b57c6826f5b4ce4e856acf4b0430ce5))


### Fixed

* a machine out of file descriptors no longer brings back reviewed agents or gets agents with work auto-removed ([#463](https://github.com/leciric/agentbox/issues/463)) ([72349d1](https://github.com/leciric/agentbox/commit/72349d15aca6aa389355ae9a1d60cebf81b7bc58))
* a Playwright call that never returns fails back to the agent instead of hanging its turn ([#509](https://github.com/leciric/agentbox/issues/509)) ([1f442ef](https://github.com/leciric/agentbox/commit/1f442ef6386fd4dd9d0e5239da9dc104ea0191e8))
* a project with no icon of its own shows its first letter, not its GitHub owner's avatar ([#513](https://github.com/leciric/agentbox/issues/513)) ([86fc093](https://github.com/leciric/agentbox/commit/86fc093070bed1e43732ea62834f15857490c2e0))
* agentbox wsl init no longer fails on newer WSL that rejects the empty probe archive ([#496](https://github.com/leciric/agentbox/issues/496)) ([38ae407](https://github.com/leciric/agentbox/commit/38ae407a1a7f72de824cd359c77014531e23c198))
* AgentBox's VM no longer holds memory on your computer for agents that are idle, or page cache it doesn't need ([#508](https://github.com/leciric/agentbox/issues/508)) ([0512162](https://github.com/leciric/agentbox/commit/05121622abba80014a2ab955ca50d79c0694ab27))
* AgentBox's VM no longer keeps its disks cached twice in your computer's memory, gives back cold cache while agents work, and shows what it really holds ([#495](https://github.com/leciric/agentbox/issues/495)) ([49e7423](https://github.com/leciric/agentbox/commit/49e742303797ec0bfb0de38d1be1e6a8bc95b2d5))
* agents no longer hit "Too many open files in system" in the Linux VM's shared home ([#462](https://github.com/leciric/agentbox/issues/462)) ([2965cf4](https://github.com/leciric/agentbox/commit/2965cf484b5791363f85158e984b65d68c78af51))
* agents no longer wait on AgentBox re-reading their whole worktree, and the app stops redrawing out of focus ([#480](https://github.com/leciric/agentbox/issues/480)) ([29bde9e](https://github.com/leciric/agentbox/commit/29bde9ebfc4a67ea1567c7fc45b2facd6b7f4284))
* an agent's change counts and pull request no longer include what it took in from main ([#503](https://github.com/leciric/agentbox/issues/503)) ([233a8af](https://github.com/leciric/agentbox/commit/233a8af5681d9d68df44191a8f5b2a0a4e20df7e))
* build with Go 1.27.3, fixing a crypto/x509 vulnerability ([#465](https://github.com/leciric/agentbox/issues/465)) ([16aa1e2](https://github.com/leciric/agentbox/commit/16aa1e29c7c168eecb118279ac2855622549ba42))
* destroying an agent stops what it runs at once and deletes its worktree in one pass ([#466](https://github.com/leciric/agentbox/issues/466)) ([bad85b7](https://github.com/leciric/agentbox/commit/bad85b7be6bb2340d2dc185b5a2fbec777624cc0))
* idle project chats stop their Claude Code after 15 minutes and resume the same conversation on the next message ([#502](https://github.com/leciric/agentbox/issues/502)) ([48b702c](https://github.com/leciric/agentbox/commit/48b702ccc296ac4a112c447683ed17ca59be975e))
* new agents install npm and pnpm packages several times faster, and start already installed when the lockfile is unchanged ([#470](https://github.com/leciric/agentbox/issues/470)) ([26bb4d4](https://github.com/leciric/agentbox/commit/26bb4d48db16456dc1a927d934f64fd131997a8c))
* older Claude models no longer fail with adaptive thinking, and node_modules snapshots keep only untouched installs ([#472](https://github.com/leciric/agentbox/issues/472)) ([1269bd3](https://github.com/leciric/agentbox/commit/1269bd3e19caf3d44e3b2adaf4f3f9a1b7f71eec))
* on a Mac without krunkit, Settings and VM setup say agents get no GPU and how to get one ([#455](https://github.com/leciric/agentbox/issues/455)) ([0d54d83](https://github.com/leciric/agentbox/commit/0d54d83877e1d56ddbe8e7fb7a82f4664ca35ccc))
* on a Mac, agents' GPU driver updates again, and Settings says when updating it fails ([#490](https://github.com/leciric/agentbox/issues/490)) ([bc37382](https://github.com/leciric/agentbox/commit/bc37382f858bc72dd7692777a7db228dff2375f7))
* on a Mac, any Chromium an agent starts renders WebGL on the GPU, and WebGL timer queries no longer crash it ([#477](https://github.com/leciric/agentbox/issues/477)) ([4b0b9e0](https://github.com/leciric/agentbox/commit/4b0b9e0d255b0956637484cf5adda5214b1c1b76))
* on Windows, agents' desktops and browsers no longer reset the GPU driver ([#456](https://github.com/leciric/agentbox/issues/456)) ([09c0a69](https://github.com/leciric/agentbox/commit/09c0a695e345c0509cf03237d2613fc20d5bf83d))
* opening a pull request in the app is faster, and merging one no longer waits for its agent to be freed ([#504](https://github.com/leciric/agentbox/issues/504)) ([8d6d35d](https://github.com/leciric/agentbox/commit/8d6d35dcd789ddd0ea1f6ed359f7db1b3597c0b5))
* pausing whole agents freezes one machine at a time, the one eating memory first, and says when swap is full ([#493](https://github.com/leciric/agentbox/issues/493)) ([d278741](https://github.com/leciric/agentbox/commit/d2787412339bcb24f1d4e3b28d6bc0e1e8a2b1ba))
* private projects' main stays up to date in the VM ([#499](https://github.com/leciric/agentbox/issues/499)) ([e067d85](https://github.com/leciric/agentbox/commit/e067d858621be9934506f6dbe928ea6049950ecb))
* pull requests from forks are no longer shown as the parent of stacks ([#529](https://github.com/leciric/agentbox/issues/529)) ([f42beae](https://github.com/leciric/agentbox/commit/f42beae3e4e8d992a988f08bc5ddfc4a96c39722))
* the agents panel stays beside the chat in windows down to 900px wide ([#459](https://github.com/leciric/agentbox/issues/459)) ([75f4083](https://github.com/leciric/agentbox/commit/75f4083a0ba0168c2969fd97fdf3de760f675dda))
* the chat fills its column, with the scrollbar at its edge ([#460](https://github.com/leciric/agentbox/issues/460)) ([e2263f3](https://github.com/leciric/agentbox/commit/e2263f34d9f28d82e10131cab375f17d6f400f8f))
* the daemon frees idle chats and finished jobs' logs, caps its heap at 256 MiB, and can be profiled ([#500](https://github.com/leciric/agentbox/issues/500)) ([248f081](https://github.com/leciric/agentbox/commit/248f081e5f0d2e98928a060362d74c38be0c16eb))
* the first message to a new project's chat no longer fails with "lead: already exists" ([#527](https://github.com/leciric/agentbox/issues/527)) ([a85bfd1](https://github.com/leciric/agentbox/commit/a85bfd18fc140036599b534d607a2ca412ae802b))
* the lead panel's agent list no longer widens the window at 1440px ([#498](https://github.com/leciric/agentbox/issues/498)) ([9f09421](https://github.com/leciric/agentbox/commit/9f09421a93c86a8f9c8fa94759c6f909612aeebd))
* the Media tab no longer crashes on partial data, and mailto: links open ([#485](https://github.com/leciric/agentbox/issues/485)) ([ad41d52](https://github.com/leciric/agentbox/commit/ad41d52df9be34d57a0198e4c24bb105cae804ae))
* the phone page no longer opens blank after AgentBox updates while installing it ([#492](https://github.com/leciric/agentbox/issues/492)) ([5c8c0d6](https://github.com/leciric/agentbox/commit/5c8c0d69d8ea77241801e4601e48d376ac15b993))
* the right panel's tabs name only the open one ([#474](https://github.com/leciric/agentbox/issues/474)) ([84c5e13](https://github.com/leciric/agentbox/commit/84c5e1347a1789e123a8dc9723522ab9836d4437))
* the share card preview in Your week no longer shows as a broken image ([#528](https://github.com/leciric/agentbox/issues/528)) ([a49f86d](https://github.com/leciric/agentbox/commit/a49f86dbd1b79ad47f102b3e11a85a4a54bdddb0))
* the Week page opens faster, and draws its share card only when it's scrolled into view ([#531](https://github.com/leciric/agentbox/issues/531)) ([51d93c1](https://github.com/leciric/agentbox/commit/51d93c10139a661e0f951c9d1490ad829499caa4))
* the Work page opens and scrolls quickly with a long history of past agents ([#530](https://github.com/leciric/agentbox/issues/530)) ([d10e2a1](https://github.com/leciric/agentbox/commit/d10e2a174a8511e2bd92c33dfb87fa4ad8fa4874))
* turning on GPU for agents on a Mac no longer leaves AgentBox's VM broken ([#476](https://github.com/leciric/agentbox/issues/476)) ([d1cfd80](https://github.com/leciric/agentbox/commit/d1cfd80e02028e4d981b6cf18f7d8e5abd261fce))
* vite and node build scripts run without npm now wait or pause when the VM's memory is short ([#471](https://github.com/leciric/agentbox/issues/471)) ([c248f9b](https://github.com/leciric/agentbox/commit/c248f9bb289c4e4dea4e8ec036efb496770a0e47))
* WebGL and other GPU programs on an agent's desktop draw at 60 fps with nobody watching, not 1 ([#475](https://github.com/leciric/agentbox/issues/475)) ([811ec8d](https://github.com/leciric/agentbox/commit/811ec8dc29eef51116576f26485dad8726630aa0))

## [0.15.0](https://github.com/leciric/agentbox/compare/v0.14.0...v0.15.0) (2026-10-21)


### Added

* a krunkit VM on a Mac readies a GPU for agents (Vulkan on Metal, OpenGL through Zink), and agentbox vm gpu says which renderer they get ([#426](https://github.com/leciric/agentbox/issues/426)) ([872d273](https://github.com/leciric/agentbox/commit/872d27360f1b2212b7f0fb7b3dcccd6873def257))
* a pull request chip in the agent lists, and search finds agents by PR number ([#406](https://github.com/leciric/agentbox/issues/406)) ([c80302e](https://github.com/leciric/agentbox/commit/c80302e3affcf42199e5ef76d25746578ca9f990))
* a simpler review that leads with the proof and the verdicts, fully usable from the keyboard ([#408](https://github.com/leciric/agentbox/issues/408)) ([9914552](https://github.com/leciric/agentbox/commit/991455237d8bb6ca6f962a4d78d39f0714ce2573))
* agent rows show a live terminal in a fixed-size thumbnail, previewed large on hover, with CPU/RAM beside it ([#420](https://github.com/leciric/agentbox/issues/420)) ([7dd833f](https://github.com/leciric/agentbox/commit/7dd833f92e3ae275482d59e71d6899ab1b0859bc))
* agents clear their outdated screenshots and recordings after a rework ([#411](https://github.com/leciric/agentbox/issues/411)) ([b041f68](https://github.com/leciric/agentbox/commit/b041f6824f49c5011d530d27dafce7c6e84ed6f4))
* agents record a before and an after for every visible change ([#390](https://github.com/leciric/agentbox/issues/390)) ([ef617b6](https://github.com/leciric/agentbox/commit/ef617b682ca6596852404365266156c3edb74447))
* agents record a walkthrough by rehearsing it once, then replaying it with no model running ([#424](https://github.com/leciric/agentbox/issues/424)) ([4af9e33](https://github.com/leciric/agentbox/commit/4af9e33db17bfbd960e7f942300a624cdee5f377))
* agents' commits and pull requests no longer credit the AI tool unless turned on in Settings ([#422](https://github.com/leciric/agentbox/issues/422)) ([3688713](https://github.com/leciric/agentbox/commit/36887133d5543c90afa72b51d5ebb3798c086f3c))
* drag the live desktops lane wider to see bigger desktops ([#388](https://github.com/leciric/agentbox/issues/388)) ([a902399](https://github.com/leciric/agentbox/commit/a902399a65b513f49c0f5a7e6057a8f2a451a7c1))
* each agent's own computer on its row, hover card and page, and a right panel that shows one agent in four views ([#384](https://github.com/leciric/agentbox/issues/384)) ([aa321fb](https://github.com/leciric/agentbox/commit/aa321fbd4c0aa0af28ee4a3dbc1dbeb0a48a22b3))
* GPU for agents on Linux: AgentBox's VM gets your GPU (OpenGL and Vulkan), from one patched Cloud Hypervisor ([#429](https://github.com/leciric/agentbox/issues/429)) ([b765b02](https://github.com/leciric/agentbox/commit/b765b025928c7e731b06415e757e62994bfdd803))
* GPU for agents on Windows: agents get WSL's GPU, and their desktop renders OpenGL on it ([#425](https://github.com/leciric/agentbox/issues/425)) ([796bbc5](https://github.com/leciric/agentbox/commit/796bbc5b5e654fdffb44b47a471f98b0f87af930))
* keep Claude Code up to date without waiting for an AgentBox release ([#386](https://github.com/leciric/agentbox/issues/386)) ([9678048](https://github.com/leciric/agentbox/commit/96780484466e3678501f2724e70ee9b5bd445f9a))
* leave notes on diff lines in the review and send them all with Request changes ([#393](https://github.com/leciric/agentbox/issues/393)) ([c834cb4](https://github.com/leciric/agentbox/commit/c834cb450c8219ada76a145f1e5c48a51fbca5a3))
* list every project in a stable order; grouping idle projects and sorting by activity is now a setting ([#413](https://github.com/leciric/agentbox/issues/413)) ([e9edba5](https://github.com/leciric/agentbox/commit/e9edba5d446d8f8d6a2f63afe85a0167d5f87f8a))
* pick an element on an agent's page and send it to the chat ([#394](https://github.com/leciric/agentbox/issues/394)) ([da56204](https://github.com/leciric/agentbox/commit/da56204ca3456ccb6b94b45a341e9ba956ec0779))
* pull requests open as a tab of the right panel ([#453](https://github.com/leciric/agentbox/issues/453)) ([55f477c](https://github.com/leciric/agentbox/commit/55f477cb5bdd8af28ac28749e179ba22a88a7065))
* recordings of the display show the browser's page, and media save takes an id or a name ([#436](https://github.com/leciric/agentbox/issues/436)) ([2c31514](https://github.com/leciric/agentbox/commit/2c3151408a55729114a553e50419c0d24e06bebd))
* recordings skip the time the screen stands still, so they show only the action ([#423](https://github.com/leciric/agentbox/issues/423)) ([afdd191](https://github.com/leciric/agentbox/commit/afdd19114162855b3fd3fa0e3b1c20d932867a17))
* run one task on several agents and keep the best (Compare view) ([#395](https://github.com/leciric/agentbox/issues/395)) ([277a22e](https://github.com/leciric/agentbox/commit/277a22e15edca32887b8e58129ae8b15617820be))
* schedule tasks for a project's lead, once or on a cron, in your timezone ([#392](https://github.com/leciric/agentbox/issues/392)) ([f0de6f1](https://github.com/leciric/agentbox/commit/f0de6f1fd6fbcfa6ad8a9cea3c3de6fb6998ba98))
* see the desktops your agents are using in a lane beside the lead chat ([#379](https://github.com/leciric/agentbox/issues/379)) ([836e0d4](https://github.com/leciric/agentbox/commit/836e0d40b73f46ca241f83102dd89d2eae11312e))
* see what each agent did as a timeline over its recordings, and a project's day as a Today reel ([#380](https://github.com/leciric/agentbox/issues/380)) ([8ef058e](https://github.com/leciric/agentbox/commit/8ef058ec80c26645647cf316f6f421b288322d55))
* Settings → Diagnostics and agentbox trace summary show slow operations, stalls and resource history, kept on your machine ([#397](https://github.com/leciric/agentbox/issues/397)) ([53bbd00](https://github.com/leciric/agentbox/commit/53bbd0000e6fe84bb18e9645af22ce351e758bf5))
* the agent list is wider, its live desktops bigger, and rows animate between tool icon and desktop ([#407](https://github.com/leciric/agentbox/issues/407)) ([a3f4f80](https://github.com/leciric/agentbox/commit/a3f4f8064220094e406270fcce994de06ee8557e))
* the lead's panel switches between Agents and Files, and an agent's chat has a way back to the lead ([#412](https://github.com/leciric/agentbox/issues/412)) ([eb20fd3](https://github.com/leciric/agentbox/commit/eb20fd37dc89f2abe15246f5ed7842551e7e6764))
* the review opens on the agent's proof, and the lead chat shows what each agent finished with ([#377](https://github.com/leciric/agentbox/issues/377)) ([35f351c](https://github.com/leciric/agentbox/commit/35f351ca369383e087f2a3ab9e61afe293a9e372))
* the usage pill shows the account's name when it isn't the default ([#452](https://github.com/leciric/agentbox/issues/452)) ([a72e993](https://github.com/leciric/agentbox/commit/a72e993fed14d2e51ad31e577deb673b6e3b402b))
* turning on Codex or OpenCode no longer rebuilds the base image; Setup downloads it and adds them ([#439](https://github.com/leciric/agentbox/issues/439)) ([a8aa096](https://github.com/leciric/agentbox/commit/a8aa0963f89812d64353bf606ab73fdbeb9c46ef))
* UI v2 shows a project's agents beside its lead chat, with Pull requests and Settings one click away ([#401](https://github.com/leciric/agentbox/issues/401)) ([ce39b05](https://github.com/leciric/agentbox/commit/ce39b0534b3fd065a6169bd17925e9369eaf866f))
* UI v2's sidebar shows your project sections, to make, rename, fold and drag projects into ([#450](https://github.com/leciric/agentbox/issues/450)) ([6ed91d0](https://github.com/leciric/agentbox/commit/6ed91d0116b52da297a04242a248f5865af7612f))


### Fixed

* a finished, sleeping agent shows one bar over the chat composer instead of two stacked ([#441](https://github.com/leciric/agentbox/issues/441)) ([2d56454](https://github.com/leciric/agentbox/commit/2d564548f5f14bb084051381962b818c70e2436e))
* a lead's chat shows an agent's evidence card once, however often it finishes ([#414](https://github.com/leciric/agentbox/issues/414)) ([2a4dfbd](https://github.com/leciric/agentbox/commit/2a4dfbd1791bedefe5575dc09da20514c0785d0e))
* a Mac's VM changes its kernel and builds the GPU driver only when GPU for agents is turned on, and falls back to its old kernel if the new one doesn't boot ([#428](https://github.com/leciric/agentbox/issues/428)) ([2675285](https://github.com/leciric/agentbox/commit/26752850b8154e29f247f50c00bfceadb138caef))
* agents can delete their own media again, and a recording that fails to finish keeps what was captured ([#438](https://github.com/leciric/agentbox/issues/438)) ([fb7231e](https://github.com/leciric/agentbox/commit/fb7231eee7f663415653695df0ec1f810d9e2275))
* agents get DNS and full downloads on Windows with WSL's mirrored networking ([#417](https://github.com/leciric/agentbox/issues/417)) ([a644270](https://github.com/leciric/agentbox/commit/a644270b6d708dd6824d156c7540bf1f134c1576))
* agents whose pull requests were merged long ago no longer reappear in Ready to review ([#447](https://github.com/leciric/agentbox/issues/447)) ([c82ccb4](https://github.com/leciric/agentbox/commit/c82ccb4ce01e2a6930a2fe32ac949861a017d4dd))
* an agent row without a live desktop shows its tool's icon at full size ([#405](https://github.com/leciric/agentbox/issues/405)) ([0502513](https://github.com/leciric/agentbox/commit/0502513c2898da86a7c2e7c3736eb86b7a497cbc))
* an agent with a follow-up pull request stays in review until its last pull request ends ([#409](https://github.com/leciric/agentbox/issues/409)) ([eaa3795](https://github.com/leciric/agentbox/commit/eaa3795d413f55e91c9bfa57346cd1136be0cc56))
* chat previews and diagrams are as wide as the message text ([#440](https://github.com/leciric/agentbox/issues/440)) ([0574d4a](https://github.com/leciric/agentbox/commit/0574d4a845073a529dd522f6fa30e00e1497bec9))
* GPU draws in agents' machines no longer hang, and Vulkan offers only the chosen GPU ([#443](https://github.com/leciric/agentbox/issues/443)) ([d7f850f](https://github.com/leciric/agentbox/commit/d7f850f52373324aa246ae73e804c166b3021c3e))
* GPU for agents can be turned on in a VM an older AgentBox started, and Settings offers Restart now where the VM must restart ([#434](https://github.com/leciric/agentbox/issues/434)) ([6293764](https://github.com/leciric/agentbox/commit/6293764ff220adab7780c8106f50f8e511aed948))
* idle projects no longer listed as active for questions nobody can answer ([#391](https://github.com/leciric/agentbox/issues/391)) ([a6495b0](https://github.com/leciric/agentbox/commit/a6495b007cf85568387b8533c12d038653d8f0bf))
* new agents start again when the AI tool isn't credited in commits ([#433](https://github.com/leciric/agentbox/issues/433)) ([da76056](https://github.com/leciric/agentbox/commit/da7605665cf0006b2f9a4ed9f013b788d73e0518))
* no more card under lead messages that mention a working agent ([#389](https://github.com/leciric/agentbox/issues/389)) ([8396589](https://github.com/leciric/agentbox/commit/8396589657d5ab74848ae847797213cadbd26dce))
* on Windows, opening Settings no longer launches a second AgentBox over and over ([#410](https://github.com/leciric/agentbox/issues/410)) ([6bcff5a](https://github.com/leciric/agentbox/commit/6bcff5a350dde8835da83690ffe2d405a2663d56))
* starting an agent no longer fails when another change to its machine's settings lands at the same moment ([#437](https://github.com/leciric/agentbox/issues/437)) ([27488fa](https://github.com/leciric/agentbox/commit/27488fa0e0b141d75226b3d3823883b6e1699631))
* the app no longer crashes on start when its daemon is older than it ([#381](https://github.com/leciric/agentbox/issues/381)) ([752d95b](https://github.com/leciric/agentbox/commit/752d95bd2ca81a7bdca72244102ae04845bdd33e))
* the image build stops with the failing network hop instead of hanging without a connection ([#416](https://github.com/leciric/agentbox/issues/416)) ([d8e8985](https://github.com/leciric/agentbox/commit/d8e89852b912487bf531a097c3979a241b20cc03))
* the phone app no longer crashes on every start once a project has agents ([#442](https://github.com/leciric/agentbox/issues/442)) ([2a06098](https://github.com/leciric/agentbox/commit/2a0609827df046287e3824eb0585c5012a34a4be))
* the PR number on the review card opens the pull request on GitHub ([#402](https://github.com/leciric/agentbox/issues/402)) ([c0c354f](https://github.com/leciric/agentbox/commit/c0c354f6dcf4e0ab13410ff73343a08fe7edddb3))
* the review modal never scrolls sideways with many media ([#421](https://github.com/leciric/agentbox/issues/421)) ([259af71](https://github.com/leciric/agentbox/commit/259af71a2be3e285ae988a5e34b2677c69f2c4fc))
* the review modal's media strip scrolls on its own and the checks column stays inside it ([#418](https://github.com/leciric/agentbox/issues/418)) ([501b1b8](https://github.com/leciric/agentbox/commit/501b1b86d81116cfc148d18d80f938e6aebef296))
* the shut-down button in the top bar is just its icon ([#451](https://github.com/leciric/agentbox/issues/451)) ([0b5dec7](https://github.com/leciric/agentbox/commit/0b5dec7df083781b7e050695a4a5e374d41117f7))
* the sidebar header shows icons instead of labels ([#449](https://github.com/leciric/agentbox/issues/449)) ([e426da2](https://github.com/leciric/agentbox/commit/e426da2f6dbe15aeb78805013201a3494483784f))
* the sidebar no longer shows an "unread" count on project rows ([#419](https://github.com/leciric/agentbox/issues/419)) ([3a8db0f](https://github.com/leciric/agentbox/commit/3a8db0f983c4de14bad9bf5d4182133b8bfdb97f))
* the Today page scrolls when its chapters are taller than the window ([#387](https://github.com/leciric/agentbox/issues/387)) ([6642b52](https://github.com/leciric/agentbox/commit/6642b52954eebb5188608805806b5267355a64f5))
* Windows setup explains a missing Virtual Machine Platform before downloading Ubuntu ([#415](https://github.com/leciric/agentbox/issues/415)) ([1202ff5](https://github.com/leciric/agentbox/commit/1202ff57e03f57879c84ac5bcb38ad5b6febebce))

## [0.14.0](https://github.com/leciric/agentbox/compare/v0.13.0...v0.14.0) (2026-10-16)


### Added

* Media and Jobs as icons at the sidebar's foot in UI v2, and Overview becomes Home's Status tab ([#363](https://github.com/leciric/agentbox/issues/363)) ([2085b7a](https://github.com/leciric/agentbox/commit/2085b7a0f521946fc073bb0ba6419146525b0edd))
* Open desktop from an agent's right-click menu ([#357](https://github.com/leciric/agentbox/issues/357)) ([732fa52](https://github.com/leciric/agentbox/commit/732fa52e96352102e3ef2fb1ac9b82c110031954))


### Fixed

* adding a connector says why Add is greyed out, and a token connector names its secret itself ([#358](https://github.com/leciric/agentbox/issues/358)) ([6a3345c](https://github.com/leciric/agentbox/commit/6a3345c3608df4247e0ce5eb1f6de331d93d2db1))
* eight bugs from an end-to-end pass: Talk to another project, the tour, first-message notices, the model menu and the review ([#353](https://github.com/leciric/agentbox/issues/353)) ([c5871c2](https://github.com/leciric/agentbox/commit/c5871c23663eb905af67cebe8f57826bef2f2d4c))
* hovering an agent no longer crashes the app without usage data, and Hide on a pinned project moves it to Hidden ([#355](https://github.com/leciric/agentbox/issues/355)) ([920482b](https://github.com/leciric/agentbox/commit/920482bc0937778901421c227c9e92cbf640a4dc))
* merged or closed PRs no longer show as ready to review, and freed agents go straight to Past agents instead of "missing" ([#367](https://github.com/leciric/agentbox/issues/367)) ([2f8d745](https://github.com/leciric/agentbox/commit/2f8d7455f6cbc2a5775a2a1ceee877b412b54c16))
* on Windows, a slow first start after an update shows its progress instead of "Command failed" ([#366](https://github.com/leciric/agentbox/issues/366)) ([09e159d](https://github.com/leciric/agentbox/commit/09e159d29b79e5ff958d043a2ee82d8f2111aac5))
* Send says why when Claude Code isn't signed in, and the chat options ⋯ sits on the header row ([#359](https://github.com/leciric/agentbox/issues/359)) ([a723785](https://github.com/leciric/agentbox/commit/a72378572ff280f5bfb72c7e46ecbcacbb227ecf))
* tables and markdown read as plain text in Ctrl+K and the sidebar, and a streaming table waits for its separator row ([#356](https://github.com/leciric/agentbox/issues/356)) ([34a6dcd](https://github.com/leciric/agentbox/commit/34a6dcd1f23309921c3a3e6ba887b9aec43d8570))
* the review stays open after Merge, Reviewed and Request changes, and goes on to the next agent ([#362](https://github.com/leciric/agentbox/issues/362)) ([6429b6e](https://github.com/leciric/agentbox/commit/6429b6e5589c9bd355311c49761624a496c0960c))
* the right panel's tabs show their names, + follows the last tab, and closing a tab shows its neighbour ([#361](https://github.com/leciric/agentbox/issues/361)) ([3a2c71e](https://github.com/leciric/agentbox/commit/3a2c71e17989e579669c98175d76842d642289d9))
* UI v2 sidebar rows are two lines again, and Idle sits at the bottom above the foot ([#365](https://github.com/leciric/agentbox/issues/365)) ([c0314f2](https://github.com/leciric/agentbox/commit/c0314f2969b1ddf319ed93fc04052108047af2ae))
* UI v2's review card docks on the composer, and the sidebar, Settings and the panel no longer overflow ([#364](https://github.com/leciric/agentbox/issues/364)) ([7b8ebb3](https://github.com/leciric/agentbox/commit/7b8ebb35ba3be8e23f078fb7fc140eb7b1a01aa4))
* v2 polish from the UX test: wording, Y/N on agent permissions, Settings back button, review keys in the shortcuts sheet and more ([#360](https://github.com/leciric/agentbox/issues/360)) ([30b9b1a](https://github.com/leciric/agentbox/commit/30b9b1a40e800dda9689961de76bdf43d9a03845))

## [0.13.0](https://github.com/leciric/agentbox/compare/v0.12.1...v0.13.0) (2026-10-16)


### Added

* a calmer chat header, agent view and top bar, with one inbox for what needs you ([#311](https://github.com/leciric/agentbox/issues/311)) ([51d0365](https://github.com/leciric/agentbox/commit/51d0365a24aeb81b6cb688afb091049f87d11792))
* a chime and a "new" mark when an agent is ready to review ([#299](https://github.com/leciric/agentbox/issues/299)) ([0fc4134](https://github.com/leciric/agentbox/commit/0fc4134b44b22029ef1bf772a31ac112af0d4387))
* a file tree and file viewer beside every chat, live as agents edit ([#306](https://github.com/leciric/agentbox/issues/306)) ([27a2682](https://github.com/leciric/agentbox/commit/27a2682848b9b57032c0a19723d288b82698508f))
* a native phone app (Expo / React Native) that pairs with AgentBox, follows projects, leads and agents live, and answers and merges from the phone ([#332](https://github.com/leciric/agentbox/issues/332)) ([7f87789](https://github.com/leciric/agentbox/commit/7f87789309c6a69327eab5077e23278f6b5490b5))
* agentbox memory tidy removes secrets from what project memory stored before ([#259](https://github.com/leciric/agentbox/issues/259)) ([8a2829e](https://github.com/leciric/agentbox/commit/8a2829e0fbf22e72e3b4214272a05da5429d8818))
* AgentBox-wide connectors, signed in once in Settings, with a per-project off / inherit / on ([#236](https://github.com/leciric/agentbox/issues/236)) ([192457e](https://github.com/leciric/agentbox/commit/192457ef6d88b832c109de2a1ca688c3fb3ff3ea))
* agents and the lead can mark a memory wrong, stale or helpful, and memories written down again rank higher ([#255](https://github.com/leciric/agentbox/issues/255)) ([0fbde64](https://github.com/leciric/agentbox/commit/0fbde642a78ea87f1c18cbe1bed033362b0a84b3))
* agents start at once, and tests wait or pause while the VM's memory is short ([#252](https://github.com/leciric/agentbox/issues/252)) ([ad25737](https://github.com/leciric/agentbox/commit/ad25737ed7873102dcd7784e2c87f068906cf371))
* answer an agent's permission requests from the project's chat, where the lead knows about them ([#323](https://github.com/leciric/agentbox/issues/323)) ([d4d8ead](https://github.com/leciric/agentbox/commit/d4d8ead8584a1d5abd6a42ae654da7ff002320fb))
* attach any file in the chat (PDFs, CSVs, zips…), not only images ([#309](https://github.com/leciric/agentbox/issues/309)) ([d94ca24](https://github.com/leciric/agentbox/commit/d94ca240f1eb9073a5622fa019827bb298bb7129))
* chats draw diagrams, charts, pictures and HTML pages inline, and publish them to Hatch ([#293](https://github.com/leciric/agentbox/issues/293)) ([697e627](https://github.com/leciric/agentbox/commit/697e627f5c4ab3d8f459bb83122185ce5bb13d5f))
* choose when the pages stack shows by the composer: always, only for new pages, or never ([#268](https://github.com/leciric/agentbox/issues/268)) ([bb8988e](https://github.com/leciric/agentbox/commit/bb8988e5fe62101381344c4e3f21fb76a8fb6289))
* clicking a pull request opens it in the app, with its description, pictures, checks and diffs ([#263](https://github.com/leciric/agentbox/issues/263)) ([4ee8a6e](https://github.com/leciric/agentbox/commit/4ee8a6e44f32e29a31c27632c8cc59c0f287d62c))
* Codex, OpenCode and Cursor accounts, picked per project like Claude Code's ([#305](https://github.com/leciric/agentbox/issues/305)) ([d52ef35](https://github.com/leciric/agentbox/commit/d52ef355b5abb8ed12d7df07f0def80aa66d2388))
* Cursor as a fourth AI tool, driven through Cursor's TypeScript SDK ([#226](https://github.com/leciric/agentbox/issues/226)) ([e2c6749](https://github.com/leciric/agentbox/commit/e2c67499427d6d1b29b77ec41d44254179321335))
* destroyed agents are kept as past agents, with their chat, until you delete them ([#296](https://github.com/leciric/agentbox/issues/296)) ([85deaaa](https://github.com/leciric/agentbox/commit/85deaaaf5edba39ae95cae21678ad590cdeec55c))
* each agent gets a share of the VM's cores, so test runners and builds start fewer workers and use less memory ([#249](https://github.com/leciric/agentbox/issues/249)) ([e127933](https://github.com/leciric/agentbox/commit/e1279333cd39b278e6f8fd585900f0abbdc64a22))
* error reports are on by default, with a one-time notice instead of a question ([#272](https://github.com/leciric/agentbox/issues/272)) ([77bae22](https://github.com/leciric/agentbox/commit/77bae222be09411ad3295df59595e8a056b7225b))
* find in a chat with a list of every match and a From filter, and search everything from a modal with filters and a preview ([#270](https://github.com/leciric/agentbox/issues/270)) ([e3b75dd](https://github.com/leciric/agentbox/commit/e3b75dd736ed885d117b63f75d5a0a542de29917))
* find in a chat with Ctrl+F, including messages not loaded yet ([#241](https://github.com/leciric/agentbox/issues/241)) ([2d06581](https://github.com/leciric/agentbox/commit/2d06581ad3be798bd0de8e28980f7cb9766087ef))
* global Media's Pages tab filters by project, and its search finds a project's name ([#261](https://github.com/leciric/agentbox/issues/261)) ([b168eb6](https://github.com/leciric/agentbox/commit/b168eb6095ee9e056798fd48dd975449e9f2681a))
* Hatch is a built-in connector, and the connector grid fits six tiles ([#243](https://github.com/leciric/agentbox/issues/243)) ([2bb5a63](https://github.com/leciric/agentbox/commit/2bb5a6343610d72f7e6f9d12e256b39cc7288afd))
* hide projects from v2's sidebar, with Idle always last and a Review all button ([#343](https://github.com/leciric/agentbox/issues/343)) ([45f0da6](https://github.com/leciric/agentbox/commit/45f0da60a66e36d6805aea8326b7509024bd5e17))
* import the MCP servers your AI tools already have as connectors ([#277](https://github.com/leciric/agentbox/issues/277)) ([74a3588](https://github.com/leciric/agentbox/commit/74a3588a64f4b07910580af488508f843dc873dc))
* Media views load a page at a time as you scroll, opening instantly on thousands of items ([#269](https://github.com/leciric/agentbox/issues/269)) ([1e05c3b](https://github.com/leciric/agentbox/commit/1e05c3b3f7f7f13c87f1d86e3423170c8d4cf558))
* memory for every project, kept by any chat and listed in Settings → Memory ([#258](https://github.com/leciric/agentbox/issues/258)) ([a1f1bb7](https://github.com/leciric/agentbox/commit/a1f1bb7590e3ec92abd6281ec1e43b56832ac6dd))
* mention another project with @ in the chat, and let the lead copy its files into an agent ([#291](https://github.com/leciric/agentbox/issues/291)) ([ec1fbc2](https://github.com/leciric/agentbox/commit/ec1fbc2ce04bd4465bdbfd02e9bae28f6dcd90a7))
* new installs start on Opus with medium effort and a 1M context ([#339](https://github.com/leciric/agentbox/issues/339)) ([9b359c3](https://github.com/leciric/agentbox/commit/9b359c3b87b3de7ff558053378cb707ed44a3e39))
* nightly builds show the starry header and Nightly badge in UI v2 too ([#349](https://github.com/leciric/agentbox/issues/349)) ([dc10651](https://github.com/leciric/agentbox/commit/dc10651de0859c009f5ed48af1cc9ab98ea35655))
* paired phones get their own permissions, and the app shows what each phone did ([#294](https://github.com/leciric/agentbox/issues/294)) ([8bc8d0e](https://github.com/leciric/agentbox/commit/8bc8d0ef6be9fc7262867b68bffd37daf2a5b788))
* phones get a stable address from the hub, so a paired phone keeps working after a restart ([#334](https://github.com/leciric/agentbox/issues/334)) ([d52bd41](https://github.com/leciric/agentbox/commit/d52bd4117f7265d15df5991b18140cecd89a20ac))
* project memory removes secrets before storing anything, and briefs fence recalled memory as data ([#253](https://github.com/leciric/agentbox/issues/253)) ([aa80768](https://github.com/leciric/agentbox/commit/aa80768eda990ea4bb85399a085b880048ed5f5e))
* projects' leads can message each other and align on shared changes ([#310](https://github.com/leciric/agentbox/issues/310)) ([264bd33](https://github.com/leciric/agentbox/commit/264bd33bd9e2b2c96a6d393f22d736bc29dd0c68))
* pull request label chips have an X that removes the label ([#266](https://github.com/leciric/agentbox/issues/266)) ([fb7740a](https://github.com/leciric/agentbox/commit/fb7740af2015c09a83dbaa636101f9e3b2ed4564))
* pull requests show and edit their labels, filter to your own, and stay current ([#264](https://github.com/leciric/agentbox/issues/264)) ([d449ac0](https://github.com/leciric/agentbox/commit/d449ac0e3829b6f7fde525e3ded353cfe0c79c28))
* Ready to review: see each finished agent's screenshots, recordings, pages and PR in one carousel ([#295](https://github.com/leciric/agentbox/issues/295)) ([d6ba5b8](https://github.com/leciric/agentbox/commit/d6ba5b817af1c3d0bc5a945c21b2d063b945d466))
* reload a chat's tools after a connector change without losing the conversation ([#235](https://github.com/leciric/agentbox/issues/235)) ([4676e4a](https://github.com/leciric/agentbox/commit/4676e4a78a9f4e4294c31b73c272df4e66d980c0))
* review all finished agents in one walk: merge from the review, next agent, keys, and a Reviewed section ([#301](https://github.com/leciric/agentbox/issues/301)) ([1dfc623](https://github.com/leciric/agentbox/commit/1dfc62326154fb8190827b7853753fcd76adb4d2))
* reviewing an agent, or merging its pull request, gives its machine back unless it holds unpushed work ([#316](https://github.com/leciric/agentbox/issues/316)) ([eac8a6a](https://github.com/leciric/agentbox/commit/eac8a6ab674e9adce10d0240bb7711900051d088))
* rich renders use the chat's full width ([#307](https://github.com/leciric/agentbox/issues/307)) ([7de0dc6](https://github.com/leciric/agentbox/commit/7de0dc65ce9a28f86a4ccb87830a34694eb17781))
* search everything in AgentBox from one palette (Ctrl/Cmd+K) ([#242](https://github.com/leciric/agentbox/issues/242)) ([81acf45](https://github.com/leciric/agentbox/commit/81acf45e18c21f08bc0eb33a701e1943a8e7c1f8))
* see the pages your agents publish on Hatch: a stack by the message box, a Pages tab, and in Media ([#248](https://github.com/leciric/agentbox/issues/248)) ([4a1dc83](https://github.com/leciric/agentbox/commit/4a1dc836853d5e451bccec444f64723d9aec739a))
* Settings regrouped into plain pages with Notifications on its own, and v2's sidebar foot trimmed to Settings and Past agents ([#342](https://github.com/leciric/agentbox/issues/342)) ([8f90ad6](https://github.com/leciric/agentbox/commit/8f90ad668ee305ecc31442d0062bf1b12b50e897))
* Setup downloads a prebuilt agent base image instead of building it from Debian ([#275](https://github.com/leciric/agentbox/issues/275)) ([0969090](https://github.com/leciric/agentbox/commit/0969090d6d60a451083c6dfe3f34addadd713be4))
* Setup downloads the prebuilt base image from GitHub releases instead of R2 ([#278](https://github.com/leciric/agentbox/issues/278)) ([ccc9da7](https://github.com/leciric/agentbox/commit/ccc9da754ad68e1fbc41e2b8174d14135d84b395))
* silence notifications, with per-kind switches and Do not disturb ([#302](https://github.com/leciric/agentbox/issues/302)) ([9ff65c2](https://github.com/leciric/agentbox/commit/9ff65c2fbdae55a75933434bcb95b589839a176f))
* skills for every agent and chat, AgentBox-wide or per project, imported from your AI tools, a folder or git ([#230](https://github.com/leciric/agentbox/issues/230)) ([ee35be9](https://github.com/leciric/agentbox/commit/ee35be9453f19755c73fb4c831057edb0a2c8131))
* star media to keep it: favorites are never removed automatically, and the Media view filters to them ([#229](https://github.com/leciric/agentbox/issues/229)) ([5e78f75](https://github.com/leciric/agentbox/commit/5e78f7563da382bbd84857ff4fb36fcc79989c11))
* switch the lead's AI tool, account and model from the chat's composer ([#297](https://github.com/leciric/agentbox/issues/297)) ([b54a83a](https://github.com/leciric/agentbox/commit/b54a83abb989ca6fcef97549c3f080d422e247c2))
* the base image builds in the background, and new agents wait for it instead of failing ([#290](https://github.com/leciric/agentbox/issues/290)) ([9e5a00b](https://github.com/leciric/agentbox/commit/9e5a00bacc862e008cf0b6f0226ca2c2bfe169f0))
* the chat composer shows only the AI tool's icon, with quota shown in the picker's menu ([#318](https://github.com/leciric/agentbox/issues/318)) ([2196aae](https://github.com/leciric/agentbox/commit/2196aae9564f9ae011cc64c13c14b893144a2fd2))
* the Home chat has a Memory tab listing what is remembered for every project ([#267](https://github.com/leciric/agentbox/issues/267)) ([2025a55](https://github.com/leciric/agentbox/commit/2025a5578856a00ca3ea92242a0cbbe3eef21b8d))
* the inbox keeps only what needs you, opening an agent in review marks it reviewed, and lists load on scroll ([#313](https://github.com/leciric/agentbox/issues/313)) ([986c661](https://github.com/leciric/agentbox/commit/986c661030bb68fa3d06eb25d60f383f2b70bc20))
* the lead is offered memories its agents keep being handed as project notes, to accept or dismiss ([#257](https://github.com/leciric/agentbox/issues/257)) ([5d13a87](https://github.com/leciric/agentbox/commit/5d13a874ab29717fdec6484e4c17b2efef490285))
* the new layout (v2) is the default, with a first-run tour and replayable What's new tours ([#347](https://github.com/leciric/agentbox/issues/347)) ([659e34a](https://github.com/leciric/agentbox/commit/659e34a9df9ad45f67c85832ba26bd7530e3651d))
* the phone shows what each chat is doing live, and reconnects cleanly after sleep or a dropped tunnel ([#303](https://github.com/leciric/agentbox/issues/303)) ([caf83f3](https://github.com/leciric/agentbox/commit/caf83f370fbacaf26cdd8ac58dc2858041951c05))
* the usage meter shows Codex's 5-hour and weekly limits, and says so for tools that report none ([#336](https://github.com/leciric/agentbox/issues/336)) ([16c215a](https://github.com/leciric/agentbox/commit/16c215a513c530038f855cc3e64135472f89cb2b))
* try a new lead-first layout (UI v2) from Settings → Experimental, with Request changes in the review ([#315](https://github.com/leciric/agentbox/issues/315)) ([a7be077](https://github.com/leciric/agentbox/commit/a7be077070fba38c90f796281c48b56509c02477))
* UI v2 drops the inbox, puts ⋯ (with New chat) and an icon-only Panel at the top bar's right, fixes Talk to another project, and adds a Reviewed tab to review ([#344](https://github.com/leciric/agentbox/issues/344)) ([d506dad](https://github.com/leciric/agentbox/commit/d506dad6d140331d3c896abd29a99093132468ef))
* UI v2's New task (Ctrl+N) picks a project from the keyboard and opens its chat ready to write in ([#319](https://github.com/leciric/agentbox/issues/319)) ([c8d8c60](https://github.com/leciric/agentbox/commit/c8d8c60602e4818fec69ecacb4dd8abe43f02809))
* Update available installs the new version in place and restarts ([#240](https://github.com/leciric/agentbox/issues/240)) ([0736975](https://github.com/leciric/agentbox/commit/0736975ed3da27aa3824f4bb3ef046d4087289fe))
* v2 sidebar agent rows show the agent number and are roomier ([#348](https://github.com/leciric/agentbox/issues/348)) ([f7efbee](https://github.com/leciric/agentbox/commit/f7efbeef06cd21d488bdadbff35b5af6c818dd52))
* v2's project header is one breadcrumb with a ⋯ menu ([#331](https://github.com/leciric/agentbox/issues/331)) ([46ccb4a](https://github.com/leciric/agentbox/commit/46ccb4a7f47cdb3252c5d812a6a9b97b3c3db85e))
* v2's right-hand panel works like T3Code's: tabs per chat, a launcher of cards, and one width ([#326](https://github.com/leciric/agentbox/issues/326)) ([61b03f1](https://github.com/leciric/agentbox/commit/61b03f1781aa82efd73c222492af1058412c5c99))
* v2's right-hand panel: files, desktop, terminal, browser, pages, media, pull requests and settings beside the chat, for any agent ([#324](https://github.com/leciric/agentbox/issues/324)) ([f86068e](https://github.com/leciric/agentbox/commit/f86068ecc4952135515dec7caa597c628d508826))
* v2's sidebar pins projects, sorts them, shelves settled ones and shows project icons, with one review walk per project ([#321](https://github.com/leciric/agentbox/issues/321)) ([42fcdf0](https://github.com/leciric/agentbox/commit/42fcdf0f888aac6e70d1c7a095eefbd003e7b6bb))
* v2's sidebar shows only projects with something live by default, and Show all lists every project ([#325](https://github.com/leciric/agentbox/issues/325)) ([e5d2c54](https://github.com/leciric/agentbox/commit/e5d2c5421f133ec3d1c227e03543267ff6b88e2d))


### Fixed

* a chat moved to another Claude Code account restarts on it instead of staying on the old token ([#285](https://github.com/leciric/agentbox/issues/285)) ([596f8b2](https://github.com/leciric/agentbox/commit/596f8b2c0b99e0a48b8afaedf401a6622a571a41))
* a new agent no longer flashes "Needs attention" while it is created ([#328](https://github.com/leciric/agentbox/issues/328)) ([30926a0](https://github.com/leciric/agentbox/commit/30926a0836c4b469305e0150d7356b3589a17ba1))
* a new agent shows as starting while it is made, with no error, attention or notification ([#317](https://github.com/leciric/agentbox/issues/317)) ([188f176](https://github.com/leciric/agentbox/commit/188f176c2229b5d21218dbf9907e7c786cb89c78))
* a page published on Hatch always shows as new, not only when the daemon stored it in time ([#260](https://github.com/leciric/agentbox/issues/260)) ([d33437b](https://github.com/leciric/agentbox/commit/d33437b0deb0622c054c210309324903558e247a))
* a search result opens a long chat around it instead of loading everything since ([#247](https://github.com/leciric/agentbox/issues/247)) ([55810a1](https://github.com/leciric/agentbox/commit/55810a13db40d91c88d6e66a257944c0d7034707))
* a secret like ANTHROPIC_API_KEY no longer replaces the AI tool's account ([#284](https://github.com/leciric/agentbox/issues/284)) ([238b494](https://github.com/leciric/agentbox/commit/238b4942731c8737de3d2e31667b98dd240680ff))
* a stop-retired agent stays stopped when an answer or a memory notice reaches it ([#308](https://github.com/leciric/agentbox/issues/308)) ([80d2d27](https://github.com/leciric/agentbox/commit/80d2d27b03c51f2cd54a0746099979de8c173035))
* AgentBox stops reporting Incus as not answering once it answers again, and no longer restarts a healthy incus.service ([#271](https://github.com/leciric/agentbox/issues/271)) ([7bbb481](https://github.com/leciric/agentbox/commit/7bbb481564640a22dbf9ea42f4c8152f413b79c6))
* AgentBox's VM on the vz driver no longer spikes the CPU, and its memory panel counts what it really uses ([#300](https://github.com/leciric/agentbox/issues/300)) ([79415ec](https://github.com/leciric/agentbox/commit/79415ec172f0b83716ed2206830425d361887e0f))
* agents cap how many monorepo packages a task runner runs at once ([#282](https://github.com/leciric/agentbox/issues/282)) ([518a3ad](https://github.com/leciric/agentbox/commit/518a3ad4ba8cbae6f59b8952b19c383cef0dcace))
* agents that stop on a question, a promise or an error no longer look finished ([#292](https://github.com/leciric/agentbox/issues/292)) ([8c750e3](https://github.com/leciric/agentbox/commit/8c750e3a54918c4c5d13a7346c6e372aeae6dae8))
* an agent that hits its usage limit is paused and resumes itself when the limit resets, instead of showing as finished ([#320](https://github.com/leciric/agentbox/issues/320)) ([ed987d0](https://github.com/leciric/agentbox/commit/ed987d074a09d9431cadfee12250eba42870f364))
* an empty job log no longer crashes the app with "reading 'replace'" ([#238](https://github.com/leciric/agentbox/issues/238)) ([e1624d7](https://github.com/leciric/agentbox/commit/e1624d7da136c2672d855cab42cfcfb7b9c78670))
* build with Go 1.27.2 and golang.org/x/net v0.60.0, fixing net/http vulnerabilities ([#254](https://github.com/leciric/agentbox/issues/254)) ([868ba9f](https://github.com/leciric/agentbox/commit/868ba9fda2e3dbe1f3e2865a0c5339121d4988de))
* chats no longer restart their AI tool when nothing they use changed ([#265](https://github.com/leciric/agentbox/issues/265)) ([50e101a](https://github.com/leciric/agentbox/commit/50e101a0973e7c206a34ee71e0d020d42c6e3212))
* check OpenCode's help on stderr so the image verify passes ([#287](https://github.com/leciric/agentbox/issues/287)) ([421594c](https://github.com/leciric/agentbox/commit/421594ca9933170c3c387787ec6348bff6f5ebe0))
* Claude Code chats get Haiku 5.5, with the Claude ACP adapter 0.88.0 ([#232](https://github.com/leciric/agentbox/issues/232)) ([86b5de5](https://github.com/leciric/agentbox/commit/86b5de527a3a520dfa9b29b6fde48a64bdaff3f0))
* Docker's firewall no longer blocks agents' network in WSL or with a remote dockerd ([#280](https://github.com/leciric/agentbox/issues/280)) ([8627b5b](https://github.com/leciric/agentbox/commit/8627b5b998a87e5fb970069112e09ef0c9c12cda))
* dragging projects and sections in the sidebar lands where they're dropped and stays there ([#228](https://github.com/leciric/agentbox/issues/228)) ([8176fd5](https://github.com/leciric/agentbox/commit/8176fd558118a36f7eb6dd86840feb91f90c948a))
* first run says how to log in, Setup is one checklist with a next step, and Add project, Phone and the v2 switch are clearer ([#340](https://github.com/leciric/agentbox/issues/340)) ([d5accbf](https://github.com/leciric/agentbox/commit/d5accbf69e4a8a94283c92861fd48a86f40a86e8))
* heavy commands pause when the VM is about to run out of memory, before it stalls ([#273](https://github.com/leciric/agentbox/issues/273)) ([57e25e1](https://github.com/leciric/agentbox/commit/57e25e1b1cadb22a50fbf319e56339b3fa200e26))
* install OpenCode from mise's native backend so image builds work ([#286](https://github.com/leciric/agentbox/issues/286)) ([9c6411b](https://github.com/leciric/agentbox/commit/9c6411b9676e8a7c4e6f31345877c9ceb3232683))
* memory distillation skips repeats, empty chat turns and status lines, sending the cheap model about half the input ([#256](https://github.com/leciric/agentbox/issues/256)) ([c5ff596](https://github.com/leciric/agentbox/commit/c5ff5966f9452cdddd199727834f23645c5efaec))
* merging from review no longer errors on a freed agent, and the error reports notice shows once per install ([#327](https://github.com/leciric/agentbox/issues/327)) ([7c7bb5c](https://github.com/leciric/agentbox/commit/7c7bb5c5f9b804708704288fe933ed5c28c12dbd))
* on Windows, importing skills finds the ones your Windows AI tools have and takes Windows paths ([#237](https://github.com/leciric/agentbox/issues/237)) ([279eb97](https://github.com/leciric/agentbox/commit/279eb978f305b15b797656852cdd6868dfeabcdd))
* phones can chat with AgentBox on a Mac running its VM on the vz driver ([#312](https://github.com/leciric/agentbox/issues/312)) ([b9af888](https://github.com/leciric/agentbox/commit/b9af88858d420808c18d8f342597178cd56fa0bd))
* removing a project that ever had an agent no longer fails with a foreign key error ([#262](https://github.com/leciric/agentbox/issues/262)) ([fe65d6e](https://github.com/leciric/agentbox/commit/fe65d6e4ad047050daf219d8af92611ade2c1738))
* rich renders show a generating card while they stream, and tall previews fit the chat ([#330](https://github.com/leciric/agentbox/issues/330)) ([d016a19](https://github.com/leciric/agentbox/commit/d016a1968c9da2d23ea19fd20f36a8d02ba9bd70))
* rich renders sit in the chat's text column as cards instead of breaking out to full width ([#337](https://github.com/leciric/agentbox/issues/337)) ([2b6dff8](https://github.com/leciric/agentbox/commit/2b6dff8a439e1378d9210ae6129c19f429dfa3af))
* screenshots of an app on the display no longer come out blank ([#227](https://github.com/leciric/agentbox/issues/227)) ([d16c25a](https://github.com/leciric/agentbox/commit/d16c25ae0343b048fd9c315f57775a6b1ff8b49f))
* signing in to OpenCode works in the VM, which has no OpenCode of its own ([#289](https://github.com/leciric/agentbox/issues/289)) ([ea3a514](https://github.com/leciric/agentbox/commit/ea3a5143fd48de4e9651c24e4f8f6007fb3b4398))
* skills installed as symlinks (like npx skills add) can be imported ([#234](https://github.com/leciric/agentbox/issues/234)) ([996d3a8](https://github.com/leciric/agentbox/commit/996d3a8c7884eeb10a09eb3db463365d42716205))
* stale issues in project memory close themselves, age out of the lead's recap, and can be tidied ([#251](https://github.com/leciric/agentbox/issues/251)) ([e0e6c63](https://github.com/leciric/agentbox/commit/e0e6c63ffd9192fd7066a92c9392259b6d5c255a))
* tests no longer pause or wait for memory while the VM has gigabytes free ([#283](https://github.com/leciric/agentbox/issues/283)) ([936e9dd](https://github.com/leciric/agentbox/commit/936e9dd3e597a569c1a0d53218c340eeb8191813))
* the agent's desktop view keeps its aspect ratio and scales to fit instead of stretching ([#346](https://github.com/leciric/agentbox/issues/346)) ([c3e65e8](https://github.com/leciric/agentbox/commit/c3e65e8743f356a6d1ca7c43841cae3d4d50dce4))
* the error reports notice is one short line ([#274](https://github.com/leciric/agentbox/issues/274)) ([459b259](https://github.com/leciric/agentbox/commit/459b2599e8f78e3f634151337600b8c58c97d96d))
* the phone settings point iPhones that only open HTTPS to Reach from anywhere, and the phone page stops saying plain HTTP over https ([#314](https://github.com/leciric/agentbox/issues/314)) ([5861fe1](https://github.com/leciric/agentbox/commit/5861fe122f059b00929de133dad35a988ee023ed))
* the PRs tab lists every open pull request, not just the 30 most recently updated ([#276](https://github.com/leciric/agentbox/issues/276)) ([5db09dd](https://github.com/leciric/agentbox/commit/5db09ddd99b18959d3396732c4d5d8e09706e816))
* the Published image workflow reads the renamed files and publishes only when every build succeeded ([#279](https://github.com/leciric/agentbox/issues/279)) ([cff34a0](https://github.com/leciric/agentbox/commit/cff34a06a9ac080994831470bf7753eae38b46a5))
* the review footer keeps Merge and Request changes in fixed slots, the inbox opens the waiting card, and Approve is the primary permission button ([#338](https://github.com/leciric/agentbox/issues/338)) ([b05ef5e](https://github.com/leciric/agentbox/commit/b05ef5e2faf710f8994476f678e8c8d3043f714f))
* the review modal has one set of actions: Done reviewing (asks about merging), Request changes to the chat, and Back ([#322](https://github.com/leciric/agentbox/issues/322)) ([f20d8a6](https://github.com/leciric/agentbox/commit/f20d8a6b20f7ddd0b5f35bd65fd318cbc586a8f2))
* the review's Merge is one split button that remembers your method, and the end of a walk offers what's still waiting ([#329](https://github.com/leciric/agentbox/issues/329)) ([89b4e28](https://github.com/leciric/agentbox/commit/89b4e281315a98b534124569aeb508873dada4f3))
* the review's PR title and status sit at the top with the agent's, and Request changes opens its chat again ([#352](https://github.com/leciric/agentbox/issues/352)) ([97d3c2d](https://github.com/leciric/agentbox/commit/97d3c2d0a581f5f4d217a5f4ef8db5e9325451d6))
* the window fits portrait, small and changing monitors, and the app stays usable down to 480px wide ([#304](https://github.com/leciric/agentbox/issues/304)) ([680c4c1](https://github.com/leciric/agentbox/commit/680c4c18704e37ad00ff2ad79854cb1a730eb679))
* UI v2's agent page drops the top tabs; Desktop, Terminal, Media and Files open in the right panel ([#350](https://github.com/leciric/agentbox/issues/350)) ([5d812a9](https://github.com/leciric/agentbox/commit/5d812a9d896af68b4d4b8e1e0a97bd03819c6702))
* updating the app on Windows no longer crashes when the updates folder is locked ([#288](https://github.com/leciric/agentbox/issues/288)) ([31cb94d](https://github.com/leciric/agentbox/commit/31cb94dd6f68b4898b7c1333fa7bd74978fc03f8))
* v2 tour's review step, release notes wait for the tour, and the grouped-rows switch is gone ([#351](https://github.com/leciric/agentbox/issues/351)) ([e2d0230](https://github.com/leciric/agentbox/commit/e2d02303ceffa4de86da38b6e55766a4f114f3d5))
* v2's sidebar folds idle projects into an Idle list, stops working projects flickering, and puts project options on right-click ([#335](https://github.com/leciric/agentbox/issues/335)) ([c6464f3](https://github.com/leciric/agentbox/commit/c6464f385b18c5d45080c8ff45611761b7c238bb))
* v2's sidebar keeps your project, panel tabs stay readable, menus are shorter, and the keyboard reaches everything ([#341](https://github.com/leciric/agentbox/issues/341)) ([130c956](https://github.com/leciric/agentbox/commit/130c956b975db7b8fe89c707d1ce3b5595151aa6))


### Changed

* remove reading aloud and voice dictation ([#298](https://github.com/leciric/agentbox/issues/298)) ([b0ff724](https://github.com/leciric/agentbox/commit/b0ff724babf8db8fa298fae5f3932e35082f59f9))
* remove the Tasks tab and the user's task list ([#250](https://github.com/leciric/agentbox/issues/250)) ([07916f3](https://github.com/leciric/agentbox/commit/07916f3f6cacdb0ea0bc35faa4ad990ba3069096))

## [0.12.1](https://github.com/leciric/agentbox/compare/v0.12.0...v0.12.1) (2026-10-07)


### Fixed

* the top bar's memory shows what the VM uses of what it's been granted ([#223](https://github.com/leciric/agentbox/issues/223)) ([44a9648](https://github.com/leciric/agentbox/commit/44a9648fdccfa46e8116df79ee850d3b9ef27cee))
* updates are looked for hourly and usage stats are sent soon after they are due ([#224](https://github.com/leciric/agentbox/issues/224)) ([56d2192](https://github.com/leciric/agentbox/commit/56d219239132f8bc5caa472dee072a15af741d16))

## [0.12.0](https://github.com/leciric/agentbox/compare/v0.11.0...v0.12.0) (2026-10-07)


### Added

* a clearer top bar: Claude's 5-hour and weekly limits, and one status bubble for the VM ([#214](https://github.com/leciric/agentbox/issues/214)) ([ca3181b](https://github.com/leciric/agentbox/commit/ca3181bdd700602da596a8997baf3e35e8182cc1))
* a project's model picker warns when Settings enforces a model ([#202](https://github.com/leciric/agentbox/issues/202)) ([8a302db](https://github.com/leciric/agentbox/commit/8a302dbb965d8c0f1f242a6eb0bfad024b9cfe60))
* a speaker under the agent's replies reads one aloud again ([#189](https://github.com/leciric/agentbox/issues/189)) ([b72399b](https://github.com/leciric/agentbox/commit/b72399ba0706758e488eee8197f4a1ac21d6750d))
* a stopped or paused agent's chat stays readable, with Start on the composer ([#216](https://github.com/leciric/agentbox/issues/216)) ([8127022](https://github.com/leciric/agentbox/commit/8127022b063d9b573a0d52ad7bea128bfe337754))
* agentbox machines mcp gives Claude Code and Codex on your computer a desktop machine to test in ([#181](https://github.com/leciric/agentbox/issues/181)) ([4f2d2d0](https://github.com/leciric/agentbox/commit/4f2d2d0ed5b3a582e29f96b849fbdc66f8321d87))
* agentbox machines serve opens a local web page to browse every screenshot and recording ([#180](https://github.com/leciric/agentbox/issues/180)) ([a70d9d3](https://github.com/leciric/agentbox/commit/a70d9d34109f142f8970695bd4f626b8d826c32d))
* agentbox machines serve shows each machine's desktop live, with start, stop and take control ([#182](https://github.com/leciric/agentbox/issues/182)) ([501027b](https://github.com/leciric/agentbox/commit/501027b157d3fc8c730a631b7f23e31bab3b4b24))
* agents and chats carry on with a turn that an AgentBox restart cut short ([#198](https://github.com/leciric/agentbox/issues/198)) ([a6a3647](https://github.com/leciric/agentbox/commit/a6a36472bcb226a808e278d6344bac0ef8f0998d))
* agents checkpoint every turn, and can be rolled back or forked from any of them ([#185](https://github.com/leciric/agentbox/issues/185)) ([3a52003](https://github.com/leciric/agentbox/commit/3a52003135a2155a92fe9b35c121c16865bd279b))
* agents from every project share the VM's memory: a create that doesn't fit waits, and tests and builds take a share of it when they run ([#171](https://github.com/leciric/agentbox/issues/171)) ([f5290c6](https://github.com/leciric/agentbox/commit/f5290c63768967600e90d78dfe08763ed9a4345a))
* agents share one package cache, so dependencies and browsers are downloaded once ([#169](https://github.com/leciric/agentbox/issues/169)) ([d6b8821](https://github.com/leciric/agentbox/commit/d6b8821702db7f577f7a1f789bab18493f0ea0a3))
* desktop machines operate the app with a real pointer and keyboard, with the dock back on their desktop ([#183](https://github.com/leciric/agentbox/issues/183)) ([33a0750](https://github.com/leciric/agentbox/commit/33a0750ec3486d7473e9893619260171b939482d))
* downloads and updates come from downloads.agentbox.linting.dev, since GitHub's releases are private ([#206](https://github.com/leciric/agentbox/issues/206)) ([4a5a89a](https://github.com/leciric/agentbox/commit/4a5a89aca6215b6de15342abdccdc9c008d2f5f0))
* import a project's browser cookies straight from an installed browser ([#201](https://github.com/leciric/agentbox/issues/201)) ([1570e14](https://github.com/leciric/agentbox/commit/1570e1436a3f42e93748dc98f910227a1d6a7ea8))
* Media's project and agent filters are selects, so many agents no longer fill the view with chips ([#200](https://github.com/leciric/agentbox/issues/200)) ([39c3770](https://github.com/leciric/agentbox/commit/39c37707d6f5cc3d6d65e8b89f115fa17a2260d7))
* notifications open their agent and media, with a history bell and an all-projects Media view ([#195](https://github.com/leciric/agentbox/issues/195)) ([8ce0349](https://github.com/leciric/agentbox/commit/8ce0349efca35ba85c518324dc5ebf6b64325c30))
* on Windows, the top bar shows AgentBox's WSL distro and its memory, with Free resources ([#213](https://github.com/leciric/agentbox/issues/213)) ([baf3f1f](https://github.com/leciric/agentbox/commit/baf3f1fae4148fd9bdbb72a0f417d5a16fb4ad8d))
* projects can be named anything, with spaces, capitals or any character ([#172](https://github.com/leciric/agentbox/issues/172)) ([81d2611](https://github.com/leciric/agentbox/commit/81d2611479072b0255dd1914aacc65489ad2dead))
* SnapShots send a window to a chat as a bug report, and projects import browser cookies from an export ([#186](https://github.com/leciric/agentbox/issues/186)) ([cb34d13](https://github.com/leciric/agentbox/commit/cb34d1309f8a6d40333a81de2e4f76d568707f56))
* the app can be used in English or Brazilian Portuguese, chosen in Settings ([#197](https://github.com/leciric/agentbox/issues/197)) ([9d725be](https://github.com/leciric/agentbox/commit/9d725be409fccce68a4d009981435c8eb1c2b2b7))
* the AppImage downloads and installs updates itself, then restarts into them ([#199](https://github.com/leciric/agentbox/issues/199)) ([077aff4](https://github.com/leciric/agentbox/commit/077aff48f78b4b4d8e813b50adda926457ef256a))
* the top bar's Claude chip shows the time left in the 5-hour window ([#219](https://github.com/leciric/agentbox/issues/219)) ([359d991](https://github.com/leciric/agentbox/commit/359d99110ec7907ab559a3c84c7a08c4bd2cae8b))
* usage stats learn the models, effort and context windows in use, with anonymous turn, heartbeat, agent, error and setup events ([#220](https://github.com/leciric/agentbox/issues/220)) ([e985880](https://github.com/leciric/agentbox/commit/e985880719b731e57f4cd5426b3bb1beac1c4374))
* zoom and pan images in the Media viewer ([#208](https://github.com/leciric/agentbox/issues/208)) ([a1353f7](https://github.com/leciric/agentbox/commit/a1353f77d31d4ac0767c76314ef49644b53f3153))


### Fixed

* a fixed number of agents at once really caps them ([#207](https://github.com/leciric/agentbox/issues/207)) ([cb0aea2](https://github.com/leciric/agentbox/commit/cb0aea266f28648aa8185943e8b4ae12010383db))
* a VM made again, or a new WSL distro, stays the same install in the update check ([#218](https://github.com/leciric/agentbox/issues/218)) ([df8eca0](https://github.com/leciric/agentbox/commit/df8eca0e9f69cb8d92ad6217ae3fc59529ce2d4d))
* agent recordings are made in one pass and saved the moment they stop ([#188](https://github.com/leciric/agentbox/issues/188)) ([11d899c](https://github.com/leciric/agentbox/commit/11d899c3204ece30ec7f779ba148f7c9b1cc4296))
* AgentBox's caches and tools move to the VM's agents' disk, and caches are sized to fit it ([#196](https://github.com/leciric/agentbox/issues/196)) ([c6542a6](https://github.com/leciric/agentbox/commit/c6542a628da5639c29c96f7b40c2e36033dff5c5))
* agents and the project's chat follow up when the background work they watch ends ([#215](https://github.com/leciric/agentbox/issues/215)) ([6f58183](https://github.com/leciric/agentbox/commit/6f581838160a5b1dfe58dc3c1d2a5aee4bfdf8b6))
* agents no longer wait for memory the VM has free, and a queued agent can be started now ([#175](https://github.com/leciric/agentbox/issues/175)) ([82fdad2](https://github.com/leciric/agentbox/commit/82fdad20e9d8483eb744092e24ef835f4218b8dc))
* agents' turns end when you message them while their background subagents run ([#176](https://github.com/leciric/agentbox/issues/176)) ([06875d0](https://github.com/leciric/agentbox/commit/06875d007e426d276534c00d39165829a0908979))
* an agent's /t holds at most 2 GB, so temporary files can't fill the VM's memory ([#221](https://github.com/leciric/agentbox/issues/221)) ([eff0867](https://github.com/leciric/agentbox/commit/eff086766bbaf94ea02817daa32b7e9d3c9cc412))
* build the Arch package faster, with zstd ([#211](https://github.com/leciric/agentbox/issues/211)) ([64010c8](https://github.com/leciric/agentbox/commit/64010c8a6a824189dc036bc0246dc614496d63b8))
* Chromium no longer asks to restore pages after a machine stops ([#184](https://github.com/leciric/agentbox/issues/184)) ([dcb9d89](https://github.com/leciric/agentbox/commit/dcb9d897f2b90b6a92174a2d5b92008d36c4b805))
* media save says a screenshot must be in Media first ([#203](https://github.com/leciric/agentbox/issues/203)) ([922aadd](https://github.com/leciric/agentbox/commit/922aaddfa6a49e618fcb6c132017a0c8c18bc27b))
* new autonomous agents start in Bypass permissions again ([#191](https://github.com/leciric/agentbox/issues/191)) ([84e82b0](https://github.com/leciric/agentbox/commit/84e82b0b30fb4f76ebf0a611608eb38788899367))
* package-cache tests no longer leak the agent's environment ([#187](https://github.com/leciric/agentbox/issues/187)) ([3c90763](https://github.com/leciric/agentbox/commit/3c90763c20ba544a54160ab3cbf998f54cb53fad))
* queued agents start on the model chosen for them ([#193](https://github.com/leciric/agentbox/issues/193)) ([4ea1ae3](https://github.com/leciric/agentbox/commit/4ea1ae3162f9885ed2a7ca11f3f60a78250f83f4))
* recordings in Media play again when there are many of them ([#210](https://github.com/leciric/agentbox/issues/210)) ([9b664f5](https://github.com/leciric/agentbox/commit/9b664f56cd573238aab7dd446c13df6406d2db6b))
* Settings explain each option in plain words, and match what it does ([#209](https://github.com/leciric/agentbox/issues/209)) ([325e05c](https://github.com/leciric/agentbox/commit/325e05c82019ee0d05e11bbf3f292ce5bdcf2ba4))
* telling a stopped or paused agent starts its machine first, and waits for memory when the VM has none ([#173](https://github.com/leciric/agentbox/issues/173)) ([02ddf90](https://github.com/leciric/agentbox/commit/02ddf90653a82e759b5fd674b88e5d56dd89b8bb))
* the project chat has AgentBox's tools in a Mac VM made before 0.10 ([#192](https://github.com/leciric/agentbox/issues/192)) ([bfa1de4](https://github.com/leciric/agentbox/commit/bfa1de4fd2228bba593907ad7b31b8c1233cccd4))
* the project chat recovers when its repository was cloned again ([#190](https://github.com/leciric/agentbox/issues/190)) ([5565caa](https://github.com/leciric/agentbox/commit/5565caa51c849220c4cc11bc3b41d5cd47c34bb0))
* the WSL storage pool is sized from free disk and grows on re-run ([#194](https://github.com/leciric/agentbox/issues/194)) ([28abf18](https://github.com/leciric/agentbox/commit/28abf18d8748fac9d076207998592eb566589550))

## [0.11.0](https://github.com/leciric/agentbox/compare/v0.10.0...v0.11.0) (2026-10-02)


### Added

* a Main chat across every project, above the projects in the sidebar ([#153](https://github.com/leciric/agentbox/issues/153)) ([abd0759](https://github.com/leciric/agentbox/commit/abd07597488e3a3b1e00fda3895f780a768f4a3b))
* a task in the Tasks tab can go to the project's lead, which can split it across several agents ([#156](https://github.com/leciric/agentbox/issues/156)) ([3a4afcc](https://github.com/leciric/agentbox/commit/3a4afcc537462c14cb4e843bb9f4c8c243504212))
* AgentBox always runs in its VM on Linux, and installations from before are prompted to move ([#146](https://github.com/leciric/agentbox/issues/146)) ([370c47d](https://github.com/leciric/agentbox/commit/370c47d987ad592b91d2dde0affc58070be61587))
* AgentBox never fills your disk: it keeps a floor of free space, refuses new agents and pauses the busiest writers at it ([#148](https://github.com/leciric/agentbox/issues/148)) ([41865b4](https://github.com/leciric/agentbox/commit/41865b424b2abddc42cf14b4c495e3140f1ed2f2))
* agents share one Docker image cache, so a Docker Hub image is downloaded once ([#166](https://github.com/leciric/agentbox/issues/166)) ([7a88106](https://github.com/leciric/agentbox/commit/7a88106508a0a7bf538dca1a83e5b79efd754339))
* an agent queue with a running limit per project, and a lead that rechecks its agents ([#138](https://github.com/leciric/agentbox/issues/138)) ([fee4611](https://github.com/leciric/agentbox/commit/fee4611485d7149a6c95550cdcec69f1f2a60218))
* chat from your phone from anywhere, through a Cloudflare Tunnel ([#137](https://github.com/leciric/agentbox/issues/137)) ([3e8d8ab](https://github.com/leciric/agentbox/commit/3e8d8abb534b417a53090713cc694de8bd76c95c))
* connectors give agents remote MCP servers like Notion, signed in once on the host ([#133](https://github.com/leciric/agentbox/issues/133)) ([519584b](https://github.com/leciric/agentbox/commit/519584b92ea47e0e435cac5f7e767ca9b805cec3))
* make AgentBox's VM disk bigger from Settings or agentbox vm resize --disk, without a restart on Linux ([#161](https://github.com/leciric/agentbox/issues/161)) ([b58db1e](https://github.com/leciric/agentbox/commit/b58db1e4fafed88add9a34f718c5daa1f50a9788))
* nightly builds, and a Stable/Nightly update channel in Settings ([#136](https://github.com/leciric/agentbox/issues/136)) ([23a6c50](https://github.com/leciric/agentbox/commit/23a6c50a90306ff2577ac40320bbfac96e8a5458))
* report a problem from the app or agentbox report, and opt-in error reports ([#149](https://github.com/leciric/agentbox/issues/149)) ([c0465df](https://github.com/leciric/agentbox/commit/c0465df510dbab04d0c1915d60e1c21a052171a5))
* stopping an agent first frees its Docker space, its build cache and the images no container uses ([#165](https://github.com/leciric/agentbox/issues/165)) ([7a25c6c](https://github.com/leciric/agentbox/commit/7a25c6c8bd11cf92c5007bce5599da3316a40d68))
* swap for AgentBox's VM, a swapfile on its disk you turn on in Settings or with agentbox vm swap ([#162](https://github.com/leciric/agentbox/issues/162)) ([edcf220](https://github.com/leciric/agentbox/commit/edcf220b479459ae37d7a26059308d8ad0531606))
* Tasks tab splits into Open and Done lists, and a task is marked done when its agent's pull request merges ([#155](https://github.com/leciric/agentbox/issues/155)) ([96d80c8](https://github.com/leciric/agentbox/commit/96d80c815f7a4083ae7d764f0f5017431b9e007c))
* the top bar shows what AgentBox's VM really takes of your disk, of the most it can hold, with a breakdown ([#160](https://github.com/leciric/agentbox/issues/160)) ([3e3a1bf](https://github.com/leciric/agentbox/commit/3e3a1bf37b31d693bdc1e9f31775a0570732eadc))


### Fixed

* "Open with your default app" and "Show in folder" work on media again now that AgentBox runs in a VM ([#158](https://github.com/leciric/agentbox/issues/158)) ([a835726](https://github.com/leciric/agentbox/commit/a8357262b5bd7d9c1dc82232db95aa784f9dbd3d))
* a project's Tokens tab shows the limits of the Claude account the project uses, not the default account's ([#159](https://github.com/leciric/agentbox/issues/159)) ([27e1264](https://github.com/leciric/agentbox/commit/27e1264da145f3260f739b3d3404b16c6824cc69))
* AgentBox no longer hangs when Incus dies as the Linux VM starts ([#139](https://github.com/leciric/agentbox/issues/139)) ([e062346](https://github.com/leciric/agentbox/commit/e06234699a9c3dc4470e6aeebe1884eaf289b635))
* agents test and record with the real mouse instead of Playwright, and carry a third less instructions on every step ([#157](https://github.com/leciric/agentbox/issues/157)) ([aeaffaf](https://github.com/leciric/agentbox/commit/aeaffafa131a69f7368582d8e94f912dff223fb5))
* an agent started from stopped keeps its in-agent API socket ([#167](https://github.com/leciric/agentbox/issues/167)) ([1c36c28](https://github.com/leciric/agentbox/commit/1c36c28f8620848f2af466642dd9d36c107ebe75))
* logging in to Claude Code works when AgentBox runs in its Linux VM, and a pasted code is submitted ([#142](https://github.com/leciric/agentbox/issues/142)) ([a50d027](https://github.com/leciric/agentbox/commit/a50d02722c8aeb72bcf7e097ca4d4497a70a3db4))
* messages in a chat no longer disappear when a turn ends or the chat is read again ([#144](https://github.com/leciric/agentbox/issues/144)) ([7034fa1](https://github.com/leciric/agentbox/commit/7034fa1f43f90ef9afe362037b72939076b6559d))
* recordings in Media play again on Linux, with GPU voice transcription (Vulkan) now an opt-in setting ([#150](https://github.com/leciric/agentbox/issues/150)) ([d42a8e2](https://github.com/leciric/agentbox/commit/d42a8e278d8a9353eec090205f780b258402a2bf))
* recordings, and other large media, are no longer saved corrupted and play as black ([#134](https://github.com/leciric/agentbox/issues/134)) ([53c6ddd](https://github.com/leciric/agentbox/commit/53c6ddd6e5a5ed6c53c8195acdc181331baa8cec))
* restarting AgentBox no longer leaves several daemons running and the app without its socket ([#141](https://github.com/leciric/agentbox/issues/141)) ([b73f49a](https://github.com/leciric/agentbox/commit/b73f49aa4674b059baca33dbaf9120f9538ee07f))
* Settings shows the VM's disk size field again after an upgrade ([#168](https://github.com/leciric/agentbox/issues/168)) ([7512544](https://github.com/leciric/agentbox/commit/7512544457a50762d248937f5f9fd7b2a19064a2))
* the desktop app no longer shows "write EPIPE" error dialogs when the VM stops or starts ([#132](https://github.com/leciric/agentbox/issues/132)) ([0b5aee8](https://github.com/leciric/agentbox/commit/0b5aee805fd3047b680f45b06a2c2089f7499f32))
* the Tasks tab is a list only you manage, with a Backlog and a Queue ([#145](https://github.com/leciric/agentbox/issues/145)) ([b8080a2](https://github.com/leciric/agentbox/commit/b8080a2b79d9e90f059aa334b20a5a3047b53fd3))
* the top bar's disk meter shows what AgentBox's VM takes again after an upgrade, and reads like the CPU meter ([#163](https://github.com/leciric/agentbox/issues/163)) ([d9aba1d](https://github.com/leciric/agentbox/commit/d9aba1d137d9c3c2fe37dc97a041d27603c5ba54))
* the top bar's resource controls show only the VM's memory ([#147](https://github.com/leciric/agentbox/issues/147)) ([ac2e2a2](https://github.com/leciric/agentbox/commit/ac2e2a2963b68c98532207447858cabef5d012ff))


### Changed

* a project's page has five tabs, with Memory, Tokens, Secrets and Connectors in its Settings ([#164](https://github.com/leciric/agentbox/issues/164)) ([636c5de](https://github.com/leciric/agentbox/commit/636c5deab74cdd0a0e21e230345c4a8720e7a8cc))
* remove per-agent resource limits, the shared agent budget, "Never freeze my CPU" and "GPU for agents", now that agents always run in AgentBox's VM ([#154](https://github.com/leciric/agentbox/issues/154)) ([8778ad3](https://github.com/leciric/agentbox/commit/8778ad3f5614c1a2eec0c1e9d93a151efc462679))

## [0.10.0](https://github.com/leciric/agentbox/compare/v0.9.1...v0.10.0) (2026-09-29)


### Added

* an experimental Mac VM that runs without Lima ([#126](https://github.com/leciric/agentbox/issues/126)) ([8bd7800](https://github.com/leciric/agentbox/commit/8bd7800fb479e217015fa09553624ee7bc2f9e7e))
* chat from your phone's browser on your local network, paired with a QR code ([#130](https://github.com/leciric/agentbox/issues/130)) ([46690b4](https://github.com/leciric/agentbox/commit/46690b4217c0d86945351b3b6d99c52038237551))
* the Mac VM gives memory back when krunkit is installed ([#125](https://github.com/leciric/agentbox/issues/125)) ([bce201a](https://github.com/leciric/agentbox/commit/bce201a1abf1ad22a932aac8df285a650bdba155))


### Fixed

* agents given a 1M context window really get it ([#128](https://github.com/leciric/agentbox/issues/128)) ([d4fc514](https://github.com/leciric/agentbox/commit/d4fc5147f8b9539403c5cc07cc285640eb0987bf))
* agents start reliably in the Linux VM, git over ssh works there, and the VM can't be broken from inside itself ([#129](https://github.com/leciric/agentbox/issues/129)) ([aa21ef1](https://github.com/leciric/agentbox/commit/aa21ef1bc7f063f9429ea3058f5bb715fb13b18d))
* merging a pull request no longer empties the list ([#127](https://github.com/leciric/agentbox/issues/127)) ([8d7eabd](https://github.com/leciric/agentbox/commit/8d7eabdc7d60dd8bf6c24fc29443fc1734546634))

## [0.9.1](https://github.com/leciric/agentbox/compare/v0.9.0...v0.9.1) (2026-09-29)


### Fixed

* the project chat can reach GitHub when AgentBox runs in a VM ([#122](https://github.com/leciric/agentbox/issues/122)) ([39c88d6](https://github.com/leciric/agentbox/commit/39c88d6b651fe5d9e2f3f7d83c18accecbdd7fde))
* the project chat has the GitHub CLI ([#124](https://github.com/leciric/agentbox/issues/124)) ([25dc944](https://github.com/leciric/agentbox/commit/25dc944343d1b5b9b6d7475a02f3ea4948b31622))

## [0.9.0](https://github.com/leciric/agentbox/compare/v0.8.0...v0.9.0) (2026-09-29)


### Added

* have the chat read the agents' replies aloud, with a local voice in English or Brazilian Portuguese ([#116](https://github.com/leciric/agentbox/issues/116)) ([8936a9e](https://github.com/leciric/agentbox/commit/8936a9e92981239736ed300437c492e55cd8d4fc))
* push-to-talk in every chat, transcribed on your own GPU by Whisper ([#118](https://github.com/leciric/agentbox/issues/118)) ([28e72c5](https://github.com/leciric/agentbox/commit/28e72c55fbc100276fac1f80bdaaa39e954cff98))
* run AgentBox on Linux inside one lightweight VM, with no host setup and no sudo ([#119](https://github.com/leciric/agentbox/issues/119)) ([b7664aa](https://github.com/leciric/agentbox/commit/b7664aa89a221943115fea9e623d4de285336d00))


### Fixed

* agents attach PR screenshots with gh instead of pushing them to a media branch ([#114](https://github.com/leciric/agentbox/issues/114)) ([3a1d5c5](https://github.com/leciric/agentbox/commit/3a1d5c57571cc785a4ab78e96b13d3fa72fb3a94))
* agents no longer show a card offering to raise their memory ([#113](https://github.com/leciric/agentbox/issues/113)) ([1b1204d](https://github.com/leciric/agentbox/commit/1b1204d95add9c549572527952e1b553d50bff7f))
* the agents' rail no longer warns that they're short of memory at the shared budget ([#115](https://github.com/leciric/agentbox/issues/115)) ([f774873](https://github.com/leciric/agentbox/commit/f774873a96d44c83f1d0a25c171f553b7041ca71))
* the app shows loading placeholders instead of empty lists while it loads ([#117](https://github.com/leciric/agentbox/issues/117)) ([9b61bde](https://github.com/leciric/agentbox/commit/9b61bded28e6da771688f604bf8f5fce54a62975))
* the shared agent budget protects your apps' memory instead of fencing agents in, no longer throttles the disk, and is off unless you turn it on ([#110](https://github.com/leciric/agentbox/issues/110)) ([f3a35ff](https://github.com/leciric/agentbox/commit/f3a35ffd9995444a1e963fbecc3c5e1b2f3dd66d))

## [0.8.0](https://github.com/leciric/agentbox/compare/v0.7.0...v0.8.0) (2026-09-28)


### Added

* a project base shows when the base image has moved on, and Refresh catches it up ([#104](https://github.com/leciric/agentbox/issues/104)) ([4b0737e](https://github.com/leciric/agentbox/commit/4b0737ec1d5319f17ac03a51de075fa39cc64662))
* a reorganised Settings page, with sections, search and plain explanations ([#102](https://github.com/leciric/agentbox/issues/102)) ([71bb7ee](https://github.com/leciric/agentbox/commit/71bb7ee2308c991926b1aa4660e9470ca0d25cbe))
* disk IO and a stall warning next to CPU and memory, on Home, the top bar and every agent ([#107](https://github.com/leciric/agentbox/issues/107)) ([cf143b1](https://github.com/leciric/agentbox/commit/cf143b14c11f5cad59845ffbb58abe9c78163ce4))
* the shared agent budget is on by default, so agents can't freeze your computer ([#109](https://github.com/leciric/agentbox/issues/109)) ([946d4ae](https://github.com/leciric/agentbox/commit/946d4ae647f3552d976f92dbc73fd707ce11865d))
* warn when an agent is short of memory and slowing the computer down, with a one-click raise ([#105](https://github.com/leciric/agentbox/issues/105)) ([730159a](https://github.com/leciric/agentbox/commit/730159a32e6f9970cae4b6cdbd653df2cba57e8f))


### Fixed

* agents in the shared budget give way to your apps on the disk, and you're warned when they run short of memory together ([#108](https://github.com/leciric/agentbox/issues/108)) ([b3ef825](https://github.com/leciric/agentbox/commit/b3ef8258f64225d0bc92fbb56518e17324b81e1f))
* creating an agent no longer fails on Incus's "Failed to retrieve PID" hiccup ([#103](https://github.com/leciric/agentbox/issues/103)) ([6d452e1](https://github.com/leciric/agentbox/commit/6d452e138e3a3601ade473c24f4bc0fbf95193e4))
* new agents start from the latest main, and the project's main stays up to date ([#100](https://github.com/leciric/agentbox/issues/100)) ([f2ab6ad](https://github.com/leciric/agentbox/commit/f2ab6adca0177cd552dec75b818122c78011aa9d))
* turning on GPU for agents no longer fails on the project's lead ([#98](https://github.com/leciric/agentbox/issues/98)) ([1b80f1a](https://github.com/leciric/agentbox/commit/1b80f1abe2766b83d8f55c0887414211f36f0cd3))
* windows in an agent's desktop fit the screen after it's resized ([#101](https://github.com/leciric/agentbox/issues/101)) ([cce99aa](https://github.com/leciric/agentbox/commit/cce99aa139d83c5d233f5d2f9961f9cde44608c2))

## [0.7.0](https://github.com/leciric/agentbox/compare/v0.6.0...v0.7.0) (2026-09-27)


### Added

* agents record every visible change to Media by default ([#91](https://github.com/leciric/agentbox/issues/91)) ([e3b3e25](https://github.com/leciric/agentbox/commit/e3b3e25464aa84a7fb49671683e4b5901cf39d03))
* create a new repository right from Add project ([#90](https://github.com/leciric/agentbox/issues/90)) ([c7057ba](https://github.com/leciric/agentbox/commit/c7057baab39f2a27cb035e63624c4fdfa8f0f997))
* GPU for agents, an installation setting that passes the host's GPU into every agent ([#66](https://github.com/leciric/agentbox/issues/66)) ([cf5d80d](https://github.com/leciric/agentbox/commit/cf5d80d530911c3213c892a079d2b59ce0fb4142))
* let a project's agents push and open their own pull requests, with their media in the PR ([#94](https://github.com/leciric/agentbox/issues/94)) ([f082cb3](https://github.com/leciric/agentbox/commit/f082cb3942889853a6503cd213a165c35a2d6e98))
* search the Media tab by name, type and a note's words ([#92](https://github.com/leciric/agentbox/issues/92)) ([88e165f](https://github.com/leciric/agentbox/commit/88e165f3ea8d4422db232882b344a0c406da0faf))
* show each agent's name in the agents list, and its disk usage in its info card ([#93](https://github.com/leciric/agentbox/issues/93)) ([bf587d5](https://github.com/leciric/agentbox/commit/bf587d5c168e3982101a180a081ac2f7d407f519))
* watch agents' pull requests and tell the agent when one conflicts, fails CI or gets changes requested ([#97](https://github.com/leciric/agentbox/issues/97)) ([f67c18c](https://github.com/leciric/agentbox/commit/f67c18c386c0695fabae31d9d88b9110e8097e6c))


### Fixed

* chats open on their latest messages and load older ones as you scroll up ([#95](https://github.com/leciric/agentbox/issues/95)) ([d188b8c](https://github.com/leciric/agentbox/commit/d188b8c9eb0ae58e4c8c364e5ce7c2dfeb9ff030))
* new agents and the lead run at the model and context window chosen in Settings ([#96](https://github.com/leciric/agentbox/issues/96)) ([7298e60](https://github.com/leciric/agentbox/commit/7298e606720ede42225b8115dfc1e64ec681cdab))
* release-please releases build and publish their files ([#87](https://github.com/leciric/agentbox/issues/87)) ([2db44a9](https://github.com/leciric/agentbox/commit/2db44a9573063c5e1e103aaeaf9cc5ddb67acad4))
* the project chat starts one agent per task instead of stopping at three ([#89](https://github.com/leciric/agentbox/issues/89)) ([af255d1](https://github.com/leciric/agentbox/commit/af255d144811d0667b3a1bc3e91c311b61bb415a))

## [0.6.0](https://github.com/leciric/agentbox/compare/v0.5.0...v0.6.0) (2026-09-26)


### Added

* a shared agent budget, one memory, swap and CPU pool for every agent ([#73](https://github.com/leciric/agentbox/issues/73)) ([8720f39](https://github.com/leciric/agentbox/commit/8720f390d8c634f8ecb3726a5447ad03f0cbbabe))
* count down the five-hour window in the top bar's Claude meter ([#74](https://github.com/leciric/agentbox/issues/74)) ([44a6243](https://github.com/leciric/agentbox/commit/44a62430f494ba7fd44fad33a6e0fe26ccd37a77))
* nesting, a real Incus daemon inside an agent ([#71](https://github.com/leciric/agentbox/issues/71)) ([6d02b15](https://github.com/leciric/agentbox/commit/6d02b15286365688d4514b0a484f097c28371f20))
* warn in Setup when agent storage isn't btrfs or zfs ([#75](https://github.com/leciric/agentbox/issues/75)) ([71bdee0](https://github.com/leciric/agentbox/commit/71bdee09e291a4639b10d993c9cddf37dcf7e8ce))

### Fixed

* lock agent worktrees against prune ([#78](https://github.com/leciric/agentbox/issues/78)) ([ba37362](https://github.com/leciric/agentbox/commit/ba37362cd9013ebbd723146df68a2633b36d798c))
* long agent names no longer overflow the info card and media cards ([#82](https://github.com/leciric/agentbox/issues/82)) ([11c3ebb](https://github.com/leciric/agentbox/commit/11c3ebb43660b6caa2bba23b2940a4ba2b46446a))
* make git use the agent's GitHub account over HTTPS ([#77](https://github.com/leciric/agentbox/issues/77)) ([ec09c95](https://github.com/leciric/agentbox/commit/ec09c95206eca780f7db9ec660bb905d2c349b87))
* never reuse an agent's name, and close what reuse broke ([#84](https://github.com/leciric/agentbox/issues/84)) ([397f336](https://github.com/leciric/agentbox/commit/397f336246929757ebd51a22d68e7fcc2f19d024))
* release-please's changelog-path can't traverse out of its package ([#81](https://github.com/leciric/agentbox/issues/81)) ([c2fa683](https://github.com/leciric/agentbox/commit/c2fa683560e5588cc80209190fbf5e46deaa049b))
* talk to Incus through its API instead of starting the incus command for every step ([#83](https://github.com/leciric/agentbox/issues/83)) ([92d49fd](https://github.com/leciric/agentbox/commit/92d49fd9e264f3f536887b6a0a22dfbfdf82e882))
* track every chat goroutine a turn spawns, not only the adapter's ([#80](https://github.com/leciric/agentbox/issues/80)) ([9c91ed1](https://github.com/leciric/agentbox/commit/9c91ed19d45822a4706a98a9137ed41a9cad2b06))

## 0.5.0

### Added

- **Memory and CPU breakdowns.** The top bar's Host memory and Host CPU meters open a popover
  listing every agent, largest first, with a link and a Stop button. Memory shows each agent's RAM,
  swap and limit, says when a paused agent still holds its memory, and what zram swap really costs
  in RAM; CPU shows each agent's use and its configured and effective cores. (#70)
- **Auto-stop idle agents**, an optional switch in Settings → Every agent, off by default: stops a
  running or paused agent after an idle time (2h by default) with no chat turn, job, waiting
  question or credential request, terminal input or recording. The worktree and branch are kept,
  and the agent's Overview says "Stopped after 2h idle". (#68)
- **Agent info.** Hovering an agent row, or its context menu's new Info item, shows its model,
  effort, context window, average tokens per second, accounts, AI tool, branch, state, uptime,
  limits, tokens and cost, and pull request. (#69)
- **Tokens per second** in the Tokens tab: in the headline, per agent, per model and per turn.
  Turns from before this version have no duration and are left out. (#69)
- Changing a project's Claude Code or GitHub account asks whether to move its agents still on the
  old one too, in the app and with `--move-agents` on the CLI. Settings says which projects don't
  follow the default account. (#65)
- **What's new**: this changelog, in Settings → This app, and shown once after an update. (#64)

### Changed

- A stopped or paused agent's Claude Code or GitHub account can be changed; it takes effect when
  the agent next starts. (#65)

### Fixed

- An agent that asked for the same credential again right after asking could be left waiting on
  the first request. (#67)
- The daemon could go on checking Claude accounts in the background after it had stopped. (#67)

## 0.4.0

### Added

- **Never freeze my CPU**: a switch in Settings → Every agent that keeps a chosen number of cores
  (1 by default) free for the desktop, recomputing every running agent's CPU limit as agents are
  made, started, stopped or destroyed. ([#62](https://github.com/leciric/agentbox/pull/62))
- New agents get a memory limit — 8 GiB, or half the host's memory if that's less — and an agent
  with a limit can no longer push its pages into the host's swap.
  ([#55](https://github.com/leciric/agentbox/pull/55))
- **Initializing**: a new agent shows a distinct "Initializing" state while it's being made,
  instead of "Needs attention", which is now left for a create that failed or was interrupted.
  ([#60](https://github.com/leciric/agentbox/pull/60))

### Fixed

- Opus and Sonnet offer the 1M context window again, instead of being stuck at 200k after a
  session compacted with no compact window set.
  ([#61](https://github.com/leciric/agentbox/pull/61))
- The `.pacman` package installs on current Arch again: it no longer depends on `http-parser`,
  which Arch dropped. ([#59](https://github.com/leciric/agentbox/pull/59))

## 0.3.0

### Added

- Agent tools (Claude Code, Codex, OpenCode, the GitHub CLI, the ACP adapters and the rest) update
  in place in the existing base image instead of requiring a rebuild.
  ([#44](https://github.com/leciric/agentbox/pull/44))
- A right-click context menu on agent rows: open its chat or terminal, start, stop, pause, resume,
  retire, copy its branch name, open its pull request, or destroy it.
  ([#35](https://github.com/leciric/agentbox/pull/35))
- Clicking **Storage pool** in the top bar shows a breakdown of what AgentBox uses on disk.
  ([#36](https://github.com/leciric/agentbox/pull/36))
- Anonymous feature-usage stats, sent once a day with the update check; off wherever the update
  check is off. ([#51](https://github.com/leciric/agentbox/pull/51))
- A project's pull requests list shows who opened each one.
  ([#45](https://github.com/leciric/agentbox/pull/45))
- A [SECURITY.md](https://github.com/leciric/agentbox/blob/main/SECURITY.md) for reporting
  vulnerabilities privately. ([#28](https://github.com/leciric/agentbox/pull/28))
- New agents default to 2 CPU cores instead of every core but two.
  ([#41](https://github.com/leciric/agentbox/pull/41))

### Changed

- The top bar's usage meter follows the Claude account of the page you're on.
  ([#42](https://github.com/leciric/agentbox/pull/42))
- Settings and a project's Overview share one layout, with Settings' tabs grouped as Lead, New
  agents, Every agent and This app. ([#52](https://github.com/leciric/agentbox/pull/52))
- The right rail no longer shows agent messages or unread counts; a waiting agent shows "Asks you
  something". ([#43](https://github.com/leciric/agentbox/pull/43))
- The agents' desktop has a modern dock, and recordings made with `agentbox media record start
  --input desktop` show click ripples and key captions.
  ([#47](https://github.com/leciric/agentbox/pull/47))
- The release workflow builds Linux, Windows and Mac in parallel.
  ([#40](https://github.com/leciric/agentbox/pull/40))

### Fixed

- A new project's chat can have its model, effort, context window and mode chosen before its
  first message. ([#49](https://github.com/leciric/agentbox/pull/49))
- Opus offers a 1M context window again, instead of being stuck at 200k after a chat compacted
  once. ([#39](https://github.com/leciric/agentbox/pull/39))
- The desktop app builds on a Mac-hosted agent's worktree.
  ([#27](https://github.com/leciric/agentbox/pull/27))
