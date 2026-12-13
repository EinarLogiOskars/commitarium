//! Follows the projects for the work that used to wait for an open window
//! (THIN_CLIENT_PLAN.md, T2). Each look reads what the coordinator says of
//! every project and compares it with the last look, acting only on what
//! changed:
//!
//! - work that merged moves the real app on this computer to the new head,
//!   when it is up. One the user stopped stays stopped, and one not running
//!   builds the head when it is next opened. A server deploys only when
//!   asked, from a card.
//! - a session that merged or was discarded loses its preview. Every
//!   project is pruned once when the host starts, too.
//! - work setting the preview up that merged starts the main preview, here
//!   and on a server. If it fails, the coordinator starts an automatic fix
//!   (`preview::report_failure`).
//!
//! Following does nothing at the head, and a prune keeps what is open, so
//! both are safe to repeat; a setup merges once.

use std::collections::{BTreeMap, HashMap, HashSet};
use std::sync::{Arc, Mutex};
use std::thread;

use serde::Deserialize;

use crate::preview;
use crate::runtime::block_on;
use crate::server::Shared;

#[derive(Clone, Debug, Deserialize, PartialEq)]
pub(crate) struct Project {
    id: String,
    /// What the user calls it: the deploy page's suggested address.
    #[serde(default)]
    name: String,
    #[serde(default)]
    last_merged_at: Option<String>,
    #[serde(default)]
    open_sessions: Vec<String>,
    /// The newest work setting the preview up.
    #[serde(default)]
    preview_work: Option<PreviewWork>,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
struct PreviewWork {
    id: String,
    state: String,
}

#[derive(Deserialize)]
pub(crate) struct Projects {
    projects: Vec<Project>,
}

/// What a change asks of the host.
#[derive(Debug, PartialEq)]
enum Step {
    /// Move the real app to the default branch's head.
    Follow(String),
    /// Remove the previews of the project's sessions that are not open.
    Prune(String, Vec<String>),
    /// Start the main preview, now that its setup merged.
    StartPreview(String),
}

/// What the host saw last, and the real apps it is moving.
#[derive(Default)]
pub struct Lifecycle {
    seen: Option<BTreeMap<String, Project>>,
    /// Projects whose real app is being moved, and whether more merged
    /// meanwhile.
    following: Arc<Mutex<HashMap<String, bool>>>,
    /// The projects in the coordinator's latest answer: one deleted
    /// meanwhile is not moved, so its deployment is not made again.
    known: Arc<Mutex<HashSet<String>>>,
}

impl Lifecycle {
    /// Acts on what changed since the last look. Only a full answer from the
    /// coordinator counts: anything less would read as closed sessions.
    pub(crate) fn look(&mut self, shared: &Arc<Shared>, projects: Projects) {
        let on_a_server = shared.on_a_server().is_ok();
        let deployments = shared.deployments_ref();
        let steps = steps(self.seen.as_ref(), &projects.projects, on_a_server, |id| {
            deployments.is_up(id)
        });
        // A merge makes the deploy page read its versions again, and its
        // suggested address needs the name.
        shared
            .versions()
            .saw_projects(projects.projects.iter().map(|project| {
                (
                    project.id.clone(),
                    project.name.clone(),
                    project.last_merged_at.clone(),
                )
            }));
        if let Ok(mut known) = self.known.lock() {
            *known = projects
                .projects
                .iter()
                .map(|project| project.id.clone())
                .collect();
        }
        self.seen = Some(
            projects
                .projects
                .into_iter()
                .map(|project| (project.id.clone(), project))
                .collect(),
        );
        for step in steps {
            match step {
                Step::Follow(project_id) => self.follow(shared, project_id),
                Step::StartPreview(project_id) => {
                    let shared = shared.clone();
                    thread::spawn(move || {
                        shared.wait_for_sweep();
                        if let Err(error) = block_on(preview::start_preview(
                            shared.events(),
                            shared.previews_ref(),
                            project_id.clone(),
                            preview::PreviewTarget::Canonical,
                        )) {
                            eprintln!("[lifecycle] start the preview of {project_id}: {error}");
                        }
                    });
                }
                Step::Prune(project_id, open_sessions) => {
                    let shared = shared.clone();
                    thread::spawn(move || {
                        shared.wait_for_sweep();
                        if let Err(error) = block_on(preview::prune_session_previews(
                            shared.events(),
                            shared.previews_ref(),
                            project_id.clone(),
                            open_sessions,
                        )) {
                            eprintln!("[lifecycle] prune the previews of {project_id}: {error}");
                        }
                    });
                }
            }
        }
    }

    /// Moves a real app to the head, once at a time: a merge while it moves
    /// moves it again after.
    fn follow(&self, shared: &Arc<Shared>, project_id: String) {
        {
            let Ok(mut following) = self.following.lock() else {
                return;
            };
            if let Some(again) = following.get_mut(&project_id) {
                *again = true;
                return;
            }
            following.insert(project_id.clone(), false);
        }
        let (shared, following, known) =
            (shared.clone(), self.following.clone(), self.known.clone());
        thread::spawn(move || loop {
            shared.wait_for_sweep();
            if !still_known(&known, &project_id) {
                if let Ok(mut following) = following.lock() {
                    following.remove(&project_id);
                }
                return;
            }
            if let Err(error) = block_on(
                shared
                    .deployments_ref()
                    .follow_head(shared.events(), project_id.clone()),
            ) {
                eprintln!("[lifecycle] move {project_id} to the merged work: {error}");
            }
            let Ok(mut following) = following.lock() else {
                return;
            };
            if following.get(&project_id) == Some(&true) {
                following.insert(project_id.clone(), false);
                continue;
            }
            following.remove(&project_id);
            return;
        });
    }
}

fn still_known(known: &Mutex<HashSet<String>>, project_id: &str) -> bool {
    known.lock().is_ok_and(|known| known.contains(project_id))
}

/// What to do about the change from `before` to `now`. With no `before`,
/// the host has just started: every project is pruned, and nothing merged
/// is followed, since nothing is up yet.
fn steps(
    before: Option<&BTreeMap<String, Project>>,
    now: &[Project],
    on_a_server: bool,
    up: impl Fn(&str) -> bool,
) -> Vec<Step> {
    let mut steps = Vec::new();
    for project in now {
        let was = before.and_then(|before| before.get(&project.id));
        if was.map(|was| &was.open_sessions) != Some(&project.open_sessions) {
            steps.push(Step::Prune(
                project.id.clone(),
                project.open_sessions.clone(),
            ));
        }
        let merged = was.is_some_and(|was| {
            project.last_merged_at.is_some() && was.last_merged_at != project.last_merged_at
        });
        if merged && !on_a_server && up(&project.id) {
            steps.push(Step::Follow(project.id.clone()));
        }
        let set_up = match (
            was.and_then(|was| was.preview_work.as_ref()),
            &project.preview_work,
        ) {
            (Some(was), Some(now)) => {
                was.id == now.id && was.state != COMPLETED && now.state == COMPLETED
            }
            _ => false,
        };
        if set_up {
            steps.push(Step::StartPreview(project.id.clone()));
        }
    }
    steps
}

const COMPLETED: &str = "completed";

#[cfg(test)]
mod tests {
    use super::*;

    fn project(id: &str, merged: Option<&str>, sessions: &[&str]) -> Project {
        Project {
            id: id.into(),
            name: String::new(),
            last_merged_at: merged.map(str::to_string),
            open_sessions: sessions.iter().map(|s| s.to_string()).collect(),
            preview_work: None,
        }
    }

    fn setting_up(id: &str, work: &str, state: &str) -> Project {
        Project {
            preview_work: Some(PreviewWork {
                id: work.into(),
                state: state.into(),
            }),
            ..project(id, None, &[])
        }
    }

    #[test]
    fn the_preview_starts_once_its_setup_merges() {
        let before = seen(&[setting_up("prj_a", "fea_setup", "implementing")]);
        let merged = [setting_up("prj_a", "fea_setup", "completed")];
        // Here and on a server alike.
        for on_a_server in [false, true] {
            assert_eq!(
                steps(Some(&before), &merged, on_a_server, |_| false),
                [Step::StartPreview("prj_a".into())]
            );
        }
        // Not again, nor for a setup already done when the host started.
        assert_eq!(steps(Some(&seen(&merged)), &merged, false, |_| false), []);
        assert_eq!(
            steps(None, &merged, false, |_| false),
            [Step::Prune("prj_a".into(), vec![])]
        );
        // Nor for one cancelled.
        let cancelled = [setting_up("prj_a", "fea_setup", "cancelled")];
        assert_eq!(steps(Some(&before), &cancelled, false, |_| false), []);
    }

    fn seen(projects: &[Project]) -> BTreeMap<String, Project> {
        projects
            .iter()
            .map(|project| (project.id.clone(), project.clone()))
            .collect()
    }

    #[test]
    fn reads_the_coordinators_answer() {
        let projects: Projects = serde_json::from_str(
            r#"{"projects": [
                {"id": "prj_a", "last_merged_at": "2026-12-13T10:00:00Z", "open_sessions": ["fea_s"]},
                {"id": "prj_b", "open_sessions": [], "preview_work": {"id": "fea_setup", "state": "completed"}}
            ]}"#,
        )
        .unwrap();
        assert_eq!(
            projects.projects,
            [
                project("prj_a", Some("2026-12-13T10:00:00Z"), &["fea_s"]),
                setting_up("prj_b", "fea_setup", "completed")
            ]
        );
    }

    #[test]
    fn a_project_gone_from_the_latest_answer_is_not_moved() {
        let known = Mutex::new(HashSet::from(["prj_a".to_string()]));
        assert!(still_known(&known, "prj_a"));
        assert!(!still_known(&known, "prj_deleted"));
    }

    #[test]
    fn a_starting_host_prunes_every_project_and_follows_nothing() {
        let now = [project("prj_a", Some("t1"), &["fea_s"])];
        assert_eq!(
            steps(None, &now, false, |_| true),
            [Step::Prune("prj_a".into(), vec!["fea_s".into()])]
        );
    }

    #[test]
    fn a_merge_moves_the_real_app_only_when_it_is_up_on_this_computer() {
        let before = seen(&[project("prj_a", Some("t1"), &[])]);
        let now = [project("prj_a", Some("t2"), &[])];
        assert_eq!(
            steps(Some(&before), &now, false, |_| true),
            [Step::Follow("prj_a".into())]
        );
        // Stopped, or never started: it builds the head when next opened.
        assert_eq!(steps(Some(&before), &now, false, |_| false), []);
        // A server deploys only when asked.
        assert_eq!(steps(Some(&before), &now, true, |_| true), []);
        // Nothing new merged.
        assert_eq!(
            steps(Some(&before), &before_list(&before), false, |_| true),
            []
        );
    }

    #[test]
    fn a_first_merge_is_followed_too() {
        let before = seen(&[project("prj_a", None, &[])]);
        let now = [project("prj_a", Some("t1"), &[])];
        assert_eq!(
            steps(Some(&before), &now, false, |_| true),
            [Step::Follow("prj_a".into())]
        );
    }

    #[test]
    fn previews_are_pruned_only_when_the_open_sessions_change() {
        let before = seen(&[project("prj_a", None, &["fea_1", "fea_2"])]);
        let same = [project("prj_a", None, &["fea_1", "fea_2"])];
        assert_eq!(steps(Some(&before), &same, false, |_| true), []);
        let closed = [project("prj_a", Some("t1"), &["fea_2"])];
        assert_eq!(
            steps(Some(&before), &closed, false, |_| false),
            [Step::Prune("prj_a".into(), vec!["fea_2".into()])]
        );
        // A new project is pruned once, when first seen.
        let added = [
            project("prj_a", None, &["fea_1", "fea_2"]),
            project("prj_b", None, &[]),
        ];
        assert_eq!(
            steps(Some(&before), &added, false, |_| true),
            [Step::Prune("prj_b".into(), vec![])]
        );
    }

    fn before_list(before: &BTreeMap<String, Project>) -> Vec<Project> {
        before.values().cloned().collect()
    }
}
