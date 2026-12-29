# Where agents run

[← back to the index](README.md)

A **place** is anywhere your projects' agents can run:

- **this computer**, `local`;
- **another of your computers**, on [AgentBox Connect](connect.md) or on a [hub](hub.md) account;
- **a hub's pool**, `pool:<name>`: machines from a Kubernetes cluster. The hub itself isn't a place:
  its pools are. You connect a pool with its token, or put your hub on your
  [AgentBox Connect account](connect.md#a-hub-on-your-account), which gives its pools to every computer
  on it.

An **account profile** says which places its projects' agents may use and which one new agents go to
by default, beside the AI accounts they use. Every project has a profile; new ones get the default
profile.

```bash
agentbox places                                        # every place: is it on, how busy, which profiles use it
agentbox profile list                                  # the profiles: projects, accounts, places
agentbox profile places Work                           # one profile's places
agentbox profile places Work --allow pool:eu           # let its projects use a pool
agentbox profile places Work --default pool:eu         # and send their new agents there
agentbox profile places Work --disallow Laptop         # not on that computer
agentbox profile places Client --disallow computers --allow local   # only this computer
```

Computers and pools are named by the id `agentbox places` shows, or by their names. `computers` stands
for every computer at once, those you add later included, which is what a new profile allows. The pools
of the hubs on your AgentBox Connect account go with them.

## What a profile allows

- **Any allowed place can take a single agent**: `agentbox create --placement pool:eu`, `agentbox create
  --machine Laptop`, or asking the project's chat for it. Leaving the place out uses the default one (below).
- **Naming anywhere else is refused**, saying which profile doesn't allow it, whoever asks: creating an
  agent, moving one, forking one, or running a task on several.
- **Agents already running stay** when you take their place out of the profile, on a pool that
  replaces a runner too. A stopped one isn't started again on a pool its project may no longer use.
- **A pool that came with a hub on your account** is allowed wherever every computer is, and by name
  elsewhere. To keep a profile's projects off it, choose its computers one by one:
  `agentbox profile places Client --disallow pool:team` does that, keeping the others.
- **A pool you connect with a token is in no profile** until you allow it. Disconnecting one takes it out of them
  all, and so does connecting another hub's pool under the same name.
- Another AgentBox you [share a project](connect.md) with isn't a place of yours: whether its computer
  runs the project's agents is set where you share the project.

## When no place is named

An agent goes to the project's default place when it can, and otherwise runs on this computer, if the
profile allows it. The answer and the job's log say where it went and why. It is refused only when
neither can take it, and never goes to a pool you didn't choose.

| What makes the agent | Goes to the default when that is |
| --- | --- |
| you, a project's chat or the Home chat | anywhere |
| an issue, a todo, a scheduled task, a group to compare | this computer or a pool |
| one that names a branch or an agent to start from, an account or a connector, which are this computer's | this computer or a pool |
| someone you share the project with, `--catch-up`, a project's base | always runs on this computer |

- A default can't take an agent when it is a computer that is off or doesn't have the project, a pool that
  isn't connected or needs its connect key, or a place the profile no longer allows. A pool also needs the project's origin to be on
  GitHub.
- Continuing a past agent goes back to where it ran, if that is still allowed, else to this computer.
  Restoring one always brings it back on this computer.
- A computer reached over AgentBox Connect needs the project already on it.

## A project of its own

A project follows its profile until it chooses for itself: which places are allowed, its default, or both.

```bash
agentbox project places web                            # where web's agents may run, and whose choice it is
agentbox project places web --default pool:eu          # its own default, among its profile's places
agentbox project places web --disallow pool:eu         # its own list of places
agentbox project places web --follow-profile           # its profile's again
```

When the profile stops allowing a project's own default, `agentbox project places` says so, and new
agents run on this computer until you choose another.

## The rest of a profile

```bash
agentbox profile create Client --from Work
agentbox profile accounts Client claude --only client --default client
agentbox profile move Client web api                   # projects that use it from now on
agentbox profile rename Client Acme
agentbox profile delete Acme                           # its projects go to the default profile
```

You can ask for all of this in a project's chat or the Home chat too. Letting a pool into a profile,
copying a profile that has one, and deleting a profile wait for your approval on a card in the chat;
the rest applies at once, and AgentBox's log says which chat did it. Chats see the names of accounts,
never a login, and signing in stays yours.
