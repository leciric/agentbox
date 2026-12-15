//! Drafts: what was typed in a chat and not sent, kept by the chat's ref
//! ("pawly/lead", "pawly/lead.<session>" or "pawly/<agent>", lib/drafts.ts)
//! in the prefs. Which of them are a project's lead's, and which belong to a
//! chat that is gone, so the sidebar's pencil doesn't outlive the draft.
use std::collections::HashMap;

use agentbox_api::{Agent, HOME_PROJECT, LEAD_NAME, LeadSession, Project};

use super::AppView;

/// is_lead_name is whether a ref's name is a project's lead's: "lead" or
/// "lead.<session>" (state.IsLeadName). Any other is an agent's.
fn is_lead_name(name: &str) -> bool {
    name.strip_prefix(LEAD_NAME)
        .is_some_and(|rest| rest.is_empty() || rest.starts_with('.'))
}

/// lead_project is the project whose lead a chat ref names, as lib/drafts.ts's
/// leadProject: none for an agent's, which isn't the lead's whatever the
/// agent is called or whether it still exists.
pub(super) fn lead_project(r: &str) -> Option<&str> {
    let (project, name) = r.split_once('/')?;
    is_lead_name(name).then_some(project)
}

/// Known is what the app has read of the chats that exist, to tell a draft
/// whose chat is gone from one that is only not read yet.
pub(super) struct Known<'a> {
    pub projects: &'a [Project],
    /// Every agent, none until GET /v1/agents has answered (a read that failed
    /// leaves it none too: an empty list that is really an error would call
    /// every agent's draft gone).
    pub agents: Option<&'a [Agent]>,
    /// Each project's open sessions (awake or snoozed), by project, as far as
    /// they have been read.
    pub sessions: &'a HashMap<String, Vec<LeadSession>>,
}

impl Known<'_> {
    /// is_gone is whether a ref names an agent that was retired or deleted, or
    /// a lead session that was closed or deleted. Whatever isn't known to be
    /// gone isn't: a project this AgentBox shares with another (its agents
    /// come and go with the connection), one not listed, a list not read
    /// yet. The project's own lead chat ("pawly/lead") is always there.
    pub fn is_gone(&self, r: &str) -> bool {
        let Some((project, name)) = r.split_once('/') else {
            return false;
        };
        let ours = project == HOME_PROJECT
            || self
                .projects
                .iter()
                .any(|p| p.name == project && p.remote.is_none());
        if !ours || name == LEAD_NAME {
            return false;
        }
        if is_lead_name(name) {
            return self
                .sessions
                .get(project)
                .is_some_and(|open| !open.iter().any(|s| s.r#ref == r));
        }
        self.agents
            .is_some_and(|agents| !agents.iter().any(|a| a.r#ref == r))
    }
}

/// Scope is which drafts a read lets go of: what an answer settles is only
/// the chats it lists.
#[derive(Clone, Copy)]
pub(super) enum Scope<'a> {
    /// An agent's, after the agents were read.
    Agents,
    /// A project's lead sessions', after its sessions were read.
    Sessions(&'a str),
}

impl Scope<'_> {
    fn covers(self, r: &str) -> bool {
        match self {
            Scope::Agents => lead_project(r).is_none(),
            Scope::Sessions(project) => lead_project(r) == Some(project),
        }
    }
}

/// prune lets go of the drafts in scope whose chat is gone, and says whether
/// there were any.
pub(super) fn prune(drafts: &mut HashMap<String, String>, known: &Known, scope: Scope) -> bool {
    let before = drafts.len();
    drafts.retain(|r, _| !(scope.covers(r) && known.is_gone(r)));
    drafts.len() != before
}

/// remember keeps what was typed in a chat, or lets go of its draft when
/// there is none or its chat is a session that was closed or deleted, and says
/// whether the drafts changed. An agent's is kept whatever the agents read say:
/// one just made isn't in them yet, so only prune, on a read of the agents,
/// lets go of an agent's draft.
pub(super) fn remember(
    drafts: &mut HashMap<String, String>,
    known: &Known,
    r: &str,
    text: String,
) -> bool {
    let known = Known {
        agents: None,
        ..*known
    };
    if text.trim().is_empty() || known.is_gone(r) {
        drafts.remove(r).is_some()
    } else {
        drafts.insert(r.to_string(), text.clone()) != Some(text)
    }
}

impl AppView {
    fn known_chats(&self) -> Known<'_> {
        Known {
            projects: &self.projects,
            agents: self.side.agents_read.then_some(self.side.agents.as_slice()),
            sessions: &self.sessions.lists,
        }
    }

    /// has_lead_draft is whether a project's lead has an unsent message kept:
    /// one of its chats' (the lead's or a session's) that is still there.
    pub(super) fn has_lead_draft(&self, project: &str) -> bool {
        let known = self.known_chats();
        self.side.drafts.iter().any(|(r, text)| {
            lead_project(r) == Some(project) && !text.trim().is_empty() && !known.is_gone(r)
        })
    }

    /// remember_draft keeps what a chat's composer holds, as it goes.
    pub(super) fn remember_draft(&mut self, r: &str, text: String) {
        let mut drafts = std::mem::take(&mut self.side.drafts);
        let changed = remember(&mut drafts, &self.known_chats(), r, text);
        self.side.drafts = drafts;
        if changed {
            self.save_drafts();
        }
    }

    /// prune_drafts lets go of the drafts of chats that a read of the agents
    /// or of a project's sessions shows are gone.
    pub(super) fn prune_drafts(&mut self, scope: Scope) {
        let mut drafts = std::mem::take(&mut self.side.drafts);
        let changed = prune(&mut drafts, &self.known_chats(), scope);
        self.side.drafts = drafts;
        if changed {
            self.save_drafts();
        }
    }

    fn save_drafts(&self) {
        crate::prefs::set(
            super::sidebar::DRAFTS,
            serde_json::to_value(&self.side.drafts).unwrap_or_default(),
        );
    }
}

#[cfg(test)]
mod tests {
    use agentbox_api::ProjectRemote;

    use super::*;

    fn project(name: &str, remote: bool) -> Project {
        Project {
            name: name.into(),
            remote: remote.then(ProjectRemote::default),
            ..Default::default()
        }
    }

    fn agent(project: &str, name: &str) -> Agent {
        Agent {
            r#ref: format!("{project}/{name}"),
            project: project.into(),
            name: name.into(),
            ..Default::default()
        }
    }

    fn session(project: &str, id: &str) -> LeadSession {
        LeadSession {
            project: project.into(),
            id: id.into(),
            r#ref: format!("{project}/lead.{id}"),
            ..Default::default()
        }
    }

    fn drafts(refs: &[&str]) -> HashMap<String, String> {
        refs.iter()
            .map(|r| (r.to_string(), "unsent".to_string()))
            .collect()
    }

    fn kept(d: &HashMap<String, String>) -> Vec<&str> {
        let mut refs: Vec<&str> = d.keys().map(String::as_str).collect();
        refs.sort();
        refs
    }

    #[test]
    fn only_the_leads_and_its_sessions_are_the_leads() {
        assert_eq!(lead_project("pawly/lead"), Some("pawly"));
        assert_eq!(lead_project("pawly/lead.second"), Some("pawly"));
        // An agent's, retired or not, never is.
        assert_eq!(lead_project("pawly/agent-01"), None);
        assert_eq!(lead_project("pawly/leader"), None);
        assert_eq!(lead_project("pawly/leadership.2"), None);
        assert_eq!(lead_project("pawly"), None);
    }

    #[test]
    fn a_draft_to_a_retired_agent_is_gone_once_the_agents_are_read() {
        let projects = [project("pawly", false)];
        let sessions = HashMap::new();
        let agents = [agent("pawly", "agent-01")];
        let known = Known {
            projects: &projects,
            agents: Some(&agents),
            sessions: &sessions,
        };
        assert!(!known.is_gone("pawly/agent-01"));
        assert!(known.is_gone("pawly/agent-02"));
        // A project that isn't listed isn't ours to judge.
        assert!(!known.is_gone("other/agent-01"));
        // The lead's chat is always there.
        assert!(!known.is_gone("pawly/lead"));

        let unread = Known {
            agents: None,
            ..known
        };
        assert!(!unread.is_gone("pawly/agent-02"));
    }

    #[test]
    fn a_draft_in_a_closed_session_is_gone_once_its_project_sessions_are_read() {
        let projects = [project("pawly", false), project("quill", false)];
        let sessions = HashMap::from([("pawly".to_string(), vec![session("pawly", "s2")])]);
        let known = Known {
            projects: &projects,
            agents: None,
            sessions: &sessions,
        };
        assert!(!known.is_gone("pawly/lead.s2"));
        assert!(known.is_gone("pawly/lead.s1"));
        // quill's sessions haven't been read: its drafts stay.
        assert!(!known.is_gone("quill/lead.s1"));
    }

    #[test]
    fn what_is_not_ours_to_judge_stays() {
        let projects = [project("shared", true)];
        let sessions = HashMap::from([("shared".to_string(), Vec::new())]);
        let agents = [];
        let known = Known {
            projects: &projects,
            agents: Some(&agents),
            sessions: &sessions,
        };
        // A shared project's agents and sessions come and go with its connection.
        assert!(!known.is_gone("shared/agent-01"));
        assert!(!known.is_gone("shared/lead.s1"));
        // Not listed (yet), and not a ref.
        assert!(!known.is_gone("unlisted/agent-01"));
        assert!(!known.is_gone("pawly"));
        // Home has a lead with sessions, and no agents of its own.
        let home = Known {
            projects: &[],
            agents: Some(&agents),
            sessions: &HashMap::from([(HOME_PROJECT.to_string(), Vec::new())]),
        };
        assert!(home.is_gone(&format!("{HOME_PROJECT}/lead.s1")));
        assert!(!home.is_gone(&format!("{HOME_PROJECT}/lead")));
    }

    #[test]
    fn reading_the_agents_lets_go_of_their_drafts_only() {
        let projects = [project("pawly", false)];
        let sessions = HashMap::from([("pawly".to_string(), vec![session("pawly", "s2")])]);
        let agents = [agent("pawly", "agent-01")];
        let known = Known {
            projects: &projects,
            agents: Some(&agents),
            sessions: &sessions,
        };
        let mut d = drafts(&[
            "pawly/agent-01",
            "pawly/agent-02",
            "pawly/lead",
            "pawly/lead.s1",
            "pawly/lead.s2",
        ]);
        assert!(prune(&mut d, &known, Scope::Agents));
        assert_eq!(
            kept(&d),
            [
                "pawly/agent-01",
                "pawly/lead",
                "pawly/lead.s1",
                "pawly/lead.s2"
            ]
        );
        // Nothing more to let go of.
        assert!(!prune(&mut d, &known, Scope::Agents));
    }

    #[test]
    fn reading_a_projects_sessions_lets_go_of_its_sessions_drafts_only() {
        let projects = [project("pawly", false), project("quill", false)];
        let sessions = HashMap::from([
            ("pawly".to_string(), vec![session("pawly", "s2")]),
            ("quill".to_string(), Vec::new()),
        ]);
        let agents = [agent("pawly", "agent-01")];
        let known = Known {
            projects: &projects,
            agents: Some(&agents),
            sessions: &sessions,
        };
        let mut d = drafts(&[
            "pawly/agent-02",
            "pawly/lead",
            "pawly/lead.s1",
            "pawly/lead.s2",
            "quill/lead.s1",
        ]);
        assert!(prune(&mut d, &known, Scope::Sessions("pawly")));
        // quill's wait for its own read, and the agent's for the agents'.
        assert_eq!(
            kept(&d),
            [
                "pawly/agent-02",
                "pawly/lead",
                "pawly/lead.s2",
                "quill/lead.s1"
            ]
        );
    }

    #[test]
    fn a_failed_read_of_the_agents_lets_go_of_nothing() {
        let projects = [project("pawly", false)];
        let sessions = HashMap::new();
        let known = Known {
            projects: &projects,
            agents: None,
            sessions: &sessions,
        };
        let mut d = drafts(&["pawly/agent-01", "pawly/agent-02"]);
        assert!(!prune(&mut d, &known, Scope::Agents));
        assert_eq!(kept(&d), ["pawly/agent-01", "pawly/agent-02"]);
    }

    #[test]
    fn remembering_a_draft_keeps_it_unless_empty_or_gone() {
        let projects = [project("pawly", false)];
        let sessions = HashMap::from([("pawly".to_string(), vec![session("pawly", "s2")])]);
        let agents = [agent("pawly", "agent-01")];
        let known = Known {
            projects: &projects,
            agents: Some(&agents),
            sessions: &sessions,
        };
        let mut d = HashMap::new();
        assert!(remember(&mut d, &known, "pawly/agent-01", "hi".into()));
        // The same again is no change.
        assert!(!remember(&mut d, &known, "pawly/agent-01", "hi".into()));
        assert!(remember(&mut d, &known, "pawly/lead.s2", "yo".into()));
        // The chat of a session closed keeps nothing.
        assert!(!remember(&mut d, &known, "pawly/lead.s1", "late".into()));
        // An agent not in the list may be one just made, whose chat is open
        // before the agents are read again: its draft is kept, and a read
        // that doesn't list it is what lets it go.
        assert!(remember(&mut d, &known, "pawly/agent-new", "hi".into()));
        assert_eq!(
            kept(&d),
            ["pawly/agent-01", "pawly/agent-new", "pawly/lead.s2"]
        );
        assert!(prune(&mut d, &known, Scope::Agents));
        assert_eq!(kept(&d), ["pawly/agent-01", "pawly/lead.s2"]);
        // Emptied, it goes; and a draft of a chat that just went goes with it.
        assert!(remember(&mut d, &known, "pawly/agent-01", "  \n".into()));
        d.insert("pawly/lead.s1".into(), "old".into());
        assert!(remember(&mut d, &known, "pawly/lead.s1", "old".into()));
        assert_eq!(kept(&d), ["pawly/lead.s2"]);
    }
}
