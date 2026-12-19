//! FAKE_POOLS=1: pools (#851), the Kubernetes clusters behind a hub that
//! agents can run on. Two are connected (GET, PUT and DELETE /v1/pools), the
//! project's agents are placed on one of them (its placement saved by PATCH
//! /v1/projects/<p>), and the first three of its agents are on it: agent-01
//! third in the pool's queue, agent-02 queued long enough that the pool waits
//! for a machine in the cluster, agent-03 running in its pod (its runner pod
//! and node named). Cancelling a
//! queued agent's create job (POST /v1/jobs/<id>/cancel) removes it, as the
//! daemon's rollback does. The other projects have no origin on GitHub.
//! team serves the project and gpu-lab none yet; PUT and DELETE
//! /v1/pools/<pool>/projects/<project> choose which a pool serves.
use std::sync::Mutex;

use agentbox_api::*;
use bytes::Bytes;
use http_body_util::{BodyExt, Full};
use hyper::body::Incoming;
use hyper::{Method, Request, Response, StatusCode};

use crate::{Body, Fake, json, not_found};

pub fn on() -> bool {
    std::env::var("FAKE_POOLS").is_ok_and(|v| v == "1")
}

struct State {
    pools: Vec<Pool>,
    placement: String,
    seeded: bool,
}

static STATE: Mutex<Option<State>> = Mutex::new(None);

fn with<T>(f: impl FnOnce(&mut State) -> T) -> T {
    let mut kept = STATE.lock().unwrap();
    let st = kept.get_or_insert_with(|| State {
        pools: vec![
            Pool {
                name: "team".into(),
                hub: "https://hub.acme.dev".into(),
                projects: vec![],
            },
            Pool {
                name: "gpu-lab".into(),
                hub: "https://agents.k8s.example.com".into(),
                projects: vec![],
            },
        ],
        placement: "pool:team".into(),
        seeded: false,
    });
    f(st)
}

/// seed has team serve the fake's project, once.
fn seed(fake: &Fake) {
    with(|st| {
        if !st.seeded {
            st.seeded = true;
            if let Some(team) = st.pools.iter_mut().find(|p| p.name == "team") {
                team.projects = vec![fake.opts.project.clone()];
            }
        }
    })
}

/// dress puts the project's first three agents on the pool, as its fleet is made.
pub fn dress(a: &mut FleetAgent, i: usize) {
    if !on() || i > 2 {
        return;
    }
    a.placement = "pool:team".into();
    a.worktree = "/workspace".into();
    match i {
        0 | 1 => {
            a.state = "initializing".into();
            a.chat = String::new();
            a.outcome = String::new();
            a.busy = false;
            a.create_job = format!("job-create-{}", a.name);
            a.pool_queue = Some(PoolQueue {
                position: if i == 0 { 3 } else { 1 },
                waiting: i == 1,
            });
        }
        _ => {
            a.state = "running".into();
            a.pool_runner = Some(PoolRunner {
                pod: "agentbox-runner-7x2kq".into(),
                node: "aks-agents-38212945-vmss000004".into(),
            });
        }
    }
}

/// set_placement is a project's placement as PATCH /v1/projects/<p> sets
/// it (profiles.rs answers that PATCH when there's no upstream).
pub fn set_placement(placement: String) {
    if !on() {
        return;
    }
    with(|st| {
        st.placement = if placement == "local" {
            String::new()
        } else {
            placement
        }
    });
}

/// project puts a project's agents on the pool, and its origin on GitHub;
/// neighbours have none.
pub fn project(p: &mut Project, fake: &Fake) {
    if !on() {
        return;
    }
    if p.name == fake.opts.project {
        p.placement = with(|st| st.placement.clone());
        p.github_repo = format!("acme/{}", p.name);
    }
}

pub async fn route(
    fake: &Fake,
    req: Request<Incoming>,
) -> Result<Response<Body>, Box<Request<Incoming>>> {
    if !on() {
        return Err(Box::new(req));
    }
    let path = req.uri().path().to_string();
    let parts: Vec<&str> = path.trim_matches('/').split('/').collect();
    let method = req.method().clone();
    let ours = matches!(parts.as_slice(), ["v1", "pools", ..])
        || (method == Method::PATCH
            && matches!(parts.as_slice(), ["v1", "projects", p] if *p == fake.opts.project))
        || (method == Method::POST
            && matches!(parts.as_slice(), ["v1", "jobs", id, "cancel"] if id.starts_with("job-create-")));
    if !ours {
        return Err(Box::new(req));
    }
    let body: Bytes = req
        .into_body()
        .collect()
        .await
        .map(|b| b.to_bytes())
        .unwrap_or_default();
    Ok(match (method, parts.as_slice()) {
        (Method::GET, ["v1", "pools"]) => {
            seed(fake);
            json(StatusCode::OK, &with(|st| st.pools.clone()))
        }
        (m @ (Method::PUT | Method::DELETE), ["v1", "pools", name, "projects", project]) => {
            seed(fake);
            let allow = m == Method::PUT;
            let got = with(|st| {
                let pool = st.pools.iter_mut().find(|p| p.name == *name)?;
                pool.projects.retain(|p| p != project);
                if allow {
                    pool.projects.push(project.to_string());
                    pool.projects.sort();
                }
                Some(pool.clone())
            });
            match got {
                Some(pool) => json(StatusCode::OK, &pool),
                None => json(
                    StatusCode::NOT_FOUND,
                    &ApiError {
                        error: format!("no pool {name}"),
                        ..Default::default()
                    },
                ),
            }
        }
        (Method::PUT, ["v1", "pools", name]) => {
            let Ok(req) = serde_json::from_slice::<PoolConnectRequest>(&body) else {
                return Ok(json(
                    StatusCode::BAD_REQUEST,
                    &ApiError {
                        error: "a pool needs a hub and a token".into(),
                        ..Default::default()
                    },
                ));
            };
            if req.token.is_empty() || !req.hub.starts_with("http") {
                return Ok(json(
                    StatusCode::BAD_REQUEST,
                    &ApiError {
                        error: format!("{} doesn't answer: is that a hub's URL?", req.hub),
                        ..Default::default()
                    },
                ));
            }
            let pool = Pool {
                name: name.to_string(),
                hub: req.hub.trim_end_matches('/').into(),
                projects: vec![],
            };
            with(|st| {
                st.pools.retain(|p| p.name != *name);
                st.pools.push(pool.clone());
            });
            json(StatusCode::OK, &pool)
        }
        (Method::DELETE, ["v1", "pools", name]) => {
            let used = fake
                .fleet
                .lock()
                .unwrap()
                .iter()
                .any(|a| a.placement == format!("pool:{name}"));
            let default = with(|st| st.placement == format!("pool:{name}"));
            if used || default {
                return Ok(json(
                    StatusCode::CONFLICT,
                    &ApiError {
                        error: format!(
                            "pool {name} is still used by projects {}: move them off it first",
                            fake.opts.project
                        ),
                        ..Default::default()
                    },
                ));
            }
            with(|st| st.pools.retain(|p| p.name != *name));
            Response::builder()
                .status(StatusCode::NO_CONTENT)
                .body(Full::new(Bytes::new()).boxed())
                .unwrap()
        }
        (Method::PATCH, ["v1", "projects", p]) => {
            let req: UpdateProjectRequest = serde_json::from_slice(&body).unwrap_or_default();
            if let Some(placement) = req.placement {
                with(|st| {
                    st.placement = if placement == "local" {
                        String::new()
                    } else {
                        placement
                    }
                });
            }
            let mut out = Project {
                name: p.to_string(),
                display_name: p.to_string(),
                pull_requests: true,
                ..Default::default()
            };
            project(&mut out, fake);
            json(StatusCode::OK, &out)
        }
        (Method::POST, ["v1", "jobs", id, "cancel"]) => {
            let name = id.trim_start_matches("job-create-").to_string();
            let r#ref = format!("{}/{name}", fake.opts.project);
            fake.fleet.lock().unwrap().retain(|a| a.name != name);
            fake.emit(
                EVENT_AGENT,
                &AgentChange {
                    r#ref,
                    removed: true,
                    ..Default::default()
                },
            );
            json(
                StatusCode::OK,
                &Job {
                    id: id.to_string(),
                    kind: "create".into(),
                    status: "cancelled".into(),
                    ..Default::default()
                },
            )
        }
        _ => not_found(&path),
    })
}
