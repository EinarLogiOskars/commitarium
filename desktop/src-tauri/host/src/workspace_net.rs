//! Projects in one workspace reach each other (WORKSPACE_NETWORK_PLAN.md).
//!
//! Every stack stays its own Compose project on its own network. A project
//! in a workspace also has the service it opens joined to the workspace's
//! shared network, where the project answers to its repository's name:
//! `http://<name>:<the port it opens>`. A workspace has two such networks,
//! one for previews and one for the real apps, so the same name finds the
//! test copy from a preview and the real app from a deployment.
//!
//! The service is connected by hand between creating and starting its
//! container, never through the Compose file: Compose would also answer to
//! the service's own name there, and a `web` or `api` of one project would
//! then shadow another project's.

use crate::docker;
use serde::Deserialize;

const COMPOSE_PROJECT_LABEL: &str = "com.docker.compose.project";
const COMPOSE_SERVICE_LABEL: &str = "com.docker.compose.service";
/// Marks the networks made here.
const WORKSPACE_LABEL: &str = "com.commitarium.workspace";

/// Which of a workspace's two networks a stack joins.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(crate) enum Side {
    /// Previews, checks and test copies: test data.
    Preview,
    /// Deployments, the real apps.
    Live,
}

/// A project's place in a workspace.
#[derive(Clone, Debug, Eq, PartialEq)]
pub(crate) struct Member {
    workspace_id: String,
    repository: String,
}

/// What a stack joins once its containers exist.
#[derive(Clone, Debug, Eq, PartialEq)]
pub(crate) struct Join {
    pub(crate) network: String,
    /// The name the project answers to there. Only its main preview and its
    /// deployment have one: a session's preview, a check and a test copy
    /// reach the others without standing in for the project.
    pub(crate) alias: Option<String>,
    /// The service the stack opens: the one that reaches and is reached.
    pub(crate) service: String,
}

#[derive(Deserialize)]
struct Project {
    #[serde(default)]
    id: String,
    #[serde(default)]
    group_id: String,
    #[serde(default)]
    forgejo_repository: Option<ProjectRepository>,
}

#[derive(Deserialize)]
struct ProjectRepository {
    name: String,
}

/// The project's workspace, if it is in one. A coordinator that cannot say
/// costs only the reach of the other projects, so every failure is none.
pub(crate) async fn member(client: &reqwest::Client, project_id: &str) -> Option<Member> {
    let response = client
        .get(crate::preview::coordinator_url(&format!(
            "/api/v1/projects/{project_id}"
        )))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .send()
        .await
        .ok()?;
    let project: Project = crate::preview::coordinator_json(response, "project")
        .await
        .ok()?;
    if project.group_id.is_empty() {
        return None;
    }
    Some(Member {
        workspace_id: project.group_id,
        repository: project.forgejo_repository?.name,
    })
}

/// The workspace's other projects, by ID. A project joins its workspace's
/// network only as it starts, so one that was already running when it, or
/// the workspace, was set up is brought along by the next start beside it
/// (see `connect_running` in preview.rs).
pub(crate) async fn others(
    client: &reqwest::Client,
    member: &Member,
    project_id: &str,
) -> Vec<(String, Member)> {
    let Ok(response) = client
        .get(crate::preview::coordinator_url("/api/v1/projects"))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .send()
        .await
    else {
        return Vec::new();
    };
    let projects: Vec<Project> = crate::preview::coordinator_json(response, "projects")
        .await
        .unwrap_or_default();
    projects
        .into_iter()
        .filter(|project| project.group_id == member.workspace_id && project.id != project_id)
        .filter_map(|project| {
            Some((
                project.id,
                Member {
                    workspace_id: project.group_id,
                    repository: project.forgejo_repository?.name,
                },
            ))
        })
        .collect()
}

/// A stack's place in its project's workspace, known before its Compose file
/// is read.
#[derive(Clone, Debug, Eq, PartialEq)]
pub(crate) struct Place {
    member: Member,
    side: Side,
    named: bool,
}

impl Member {
    /// Where a stack of the project belongs; `named` when it stands in for
    /// the project there.
    pub(crate) fn place(self, side: Side, named: bool) -> Place {
        Place {
            member: self,
            side,
            named,
        }
    }
}

impl Place {
    /// What the stack joins, given the service it opens. None when the
    /// workspace's ID cannot name a network.
    pub(crate) fn join(&self, service: &str) -> Option<Join> {
        Some(Join {
            network: network_name(&self.member.workspace_id, self.side)?,
            alias: self
                .named
                .then(|| host_name(&self.member.repository))
                .flatten(),
            service: service.to_string(),
        })
    }
}

/// The name a project answers to on its workspace's network: its
/// repository's name as a host name. The coordinator tells agents the same
/// name (workspace.Sibling.Host); keep the two alike.
pub(crate) fn host_name(repository: &str) -> Option<String> {
    let name: String = repository
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() {
                c.to_ascii_lowercase()
            } else {
                '-'
            }
        })
        .collect();
    let name = name.trim_matches('-');
    (!name.is_empty() && name.len() <= 63).then(|| name.to_string())
}

fn network_name(workspace_id: &str, side: Side) -> Option<String> {
    let safe = !workspace_id.is_empty()
        && workspace_id.len() <= 80
        && workspace_id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-');
    let side = match side {
        Side::Preview => "preview",
        Side::Live => "live",
    };
    safe.then(|| {
        format!(
            "commitarium-workspace-{}-{side}",
            workspace_id.to_ascii_lowercase()
        )
    })
}

/// Connects the stack's open service to the workspace's network, making the
/// network first. Called once the containers exist and before they start,
/// so an app that looks the other project up as it starts finds it.
pub(crate) fn connect(project_name: &str, join: &Join) -> Result<(), String> {
    create(&join.network)?;
    let listed = docker::docker_command()
        .args(["ps", "-a", "-q", "--filter"])
        .arg(format!("label={COMPOSE_PROJECT_LABEL}={project_name}"))
        .arg("--filter")
        .arg(format!("label={COMPOSE_SERVICE_LABEL}={}", join.service))
        .output()
        .map_err(|e| format!("find the app's container: {e}"))?;
    if !listed.status.success() {
        return Err("find the app's container: Docker could not list it".into());
    }
    let containers = String::from_utf8_lossy(&listed.stdout);
    let mut containers = containers.split_whitespace().peekable();
    if containers.peek().is_none() {
        return Err("the service the app opens has no container".into());
    }
    for container in containers {
        // The tidy-up removes a workspace's network while nothing is on it,
        // which can fall between making it and joining it: made again once.
        if let Err(error) = connect_one(join, container) {
            if !error.contains("not found") {
                return Err(error);
            }
            create(&join.network)?;
            connect_one(join, container)?;
        }
    }
    Ok(())
}

fn create(network: &str) -> Result<(), String> {
    let created = docker::docker_command()
        .args(["network", "create", "--label"])
        .arg(format!("{WORKSPACE_LABEL}=1"))
        .arg(network)
        .output()
        .map_err(|e| format!("make the workspace's network: {e}"))?;
    let stderr = String::from_utf8_lossy(&created.stderr);
    if !created.status.success() && !stderr.contains("already exists") {
        return Err(format!(
            "make the workspace's network: {}",
            crate::preview::bounded(stderr.trim())
        ));
    }
    Ok(())
}

fn connect_one(join: &Join, container: &str) -> Result<(), String> {
    let mut command = docker::docker_command();
    command.args(["network", "connect"]);
    if let Some(alias) = &join.alias {
        command.args(["--alias", alias]);
    }
    let connected = command
        .arg(&join.network)
        .arg(container)
        .output()
        .map_err(|e| format!("join the workspace's network: {e}"))?;
    let stderr = String::from_utf8_lossy(&connected.stderr);
    if !connected.status.success() && !stderr.contains("already exists") {
        return Err(format!(
            "join the workspace's network: {}",
            crate::preview::bounded(stderr.trim())
        ));
    }
    Ok(())
}

/// Held from before a starting app joins its workspace's network until its
/// containers have started. A container that is created but not yet running
/// does not hold a network for Docker, so the tidy-up could remove the
/// network in between, and the app then cannot start at all.
static JOINING: std::sync::RwLock<()> = std::sync::RwLock::new(());

/// Keeps the tidy-up from removing workspace networks while an app joins
/// one and starts. Apps start side by side and never wait here.
pub(crate) fn joining() -> std::sync::RwLockReadGuard<'static, ()> {
    JOINING
        .read()
        .unwrap_or_else(|poisoned| poisoned.into_inner())
}

/// Removes the workspace networks nothing is on: Docker refuses to remove
/// one in use, and the next start makes it again. Docker has only some
/// thirty networks to give, shared with every stack's own. While an app is
/// between joining a network and starting, nothing is removed: the next
/// tidy-up does it, and a start never waits for this one.
pub(crate) fn prune() {
    let _idle = match JOINING.try_write() {
        Ok(idle) => idle,
        Err(std::sync::TryLockError::Poisoned(poisoned)) => poisoned.into_inner(),
        Err(std::sync::TryLockError::WouldBlock) => return,
    };
    let Ok(listed) = docker::docker_command()
        .args(["network", "ls", "-q", "--filter"])
        .arg(format!("label={WORKSPACE_LABEL}"))
        .output()
    else {
        return;
    };
    for network in String::from_utf8_lossy(&listed.stdout).split_whitespace() {
        let _ = docker::docker_command()
            .args(["network", "rm", network])
            .output();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_project_answers_to_its_repository_name_as_a_host_name() {
        assert_eq!(host_name("jitr-backend").as_deref(), Some("jitr-backend"));
        assert_eq!(host_name("JITR_Backend").as_deref(), Some("jitr-backend"));
        assert_eq!(host_name("our.week").as_deref(), Some("our-week"));
        assert_eq!(host_name("-api-").as_deref(), Some("api"));
        assert_eq!(host_name("___"), None);
        assert_eq!(host_name(&"a".repeat(64)), None);
    }

    #[test]
    fn a_workspace_has_a_network_for_previews_and_one_for_the_real_apps() {
        let member = Member {
            workspace_id: "grp_01HZX".into(),
            repository: "JITR_Backend".into(),
        };
        assert_eq!(
            member.clone().place(Side::Preview, true).join("api"),
            Some(Join {
                network: "commitarium-workspace-grp_01hzx-preview".into(),
                alias: Some("jitr-backend".into()),
                service: "api".into(),
            })
        );
        let live = member.place(Side::Live, false).join("api").unwrap();
        assert_eq!(live.network, "commitarium-workspace-grp_01hzx-live");
        assert_eq!(live.alias, None);
    }

    #[test]
    fn an_unsafe_workspace_id_names_no_network() {
        for id in ["", "grp 1", "grp/../x", "grp;rm"] {
            let member = Member {
                workspace_id: id.into(),
                repository: "api".into(),
            };
            assert_eq!(member.place(Side::Preview, true).join("api"), None, "{id}");
        }
    }

    /// Needs Docker and the alpine image: two created containers, as two
    /// projects' opened services, find each other by the project's name and
    /// not by the service's.
    #[test]
    #[ignore = "needs Docker"]
    fn opened_services_find_each_other_by_project_name_only() {
        let run = |args: &[&str]| {
            let output = docker::docker_command().args(args).output().unwrap();
            assert!(
                output.status.success(),
                "{args:?}: {}",
                String::from_utf8_lossy(&output.stderr)
            );
            String::from_utf8_lossy(&output.stdout).into_owned()
        };
        let clean = || {
            for name in ["wsnetprobe-api", "wsnetprobe-web"] {
                let _ = docker::docker_command().args(["rm", "-f", name]).output();
            }
            let _ = docker::docker_command()
                .args(["network", "rm", "commitarium-workspace-grp_probe-preview"])
                .output();
        };
        clean();
        for (name, project, service) in [
            ("wsnetprobe-api", "wsnetprobe-b", "api"),
            ("wsnetprobe-web", "wsnetprobe-a", "web"),
        ] {
            run(&[
                "create",
                "--name",
                name,
                "--label",
                &format!("{COMPOSE_PROJECT_LABEL}={project}"),
                "--label",
                &format!("{COMPOSE_SERVICE_LABEL}={service}"),
                "alpine:latest",
                "sleep",
                "60",
            ]);
        }
        let member = |repository: &str| Member {
            workspace_id: "grp_probe".into(),
            repository: repository.into(),
        };
        let api = member("JITR_Backend")
            .place(Side::Preview, true)
            .join("api")
            .unwrap();
        let web = member("jitr-web")
            .place(Side::Preview, false)
            .join("web")
            .unwrap();
        connect("wsnetprobe-b", &api).unwrap();
        connect("wsnetprobe-a", &web).unwrap();
        // Joining again, as every later start does, is not an error.
        connect("wsnetprobe-b", &api).unwrap();
        run(&["start", "wsnetprobe-api", "wsnetprobe-web"]);
        let found = run(&["exec", "wsnetprobe-web", "nslookup", "jitr-backend"]);
        let by_service = docker::docker_command()
            .args(["exec", "wsnetprobe-web", "nslookup", "api"])
            .output()
            .unwrap();
        let unnamed = docker::docker_command()
            .args(["exec", "wsnetprobe-api", "nslookup", "jitr-web"])
            .output()
            .unwrap();
        clean();
        assert!(found.contains("Address"), "{found}");
        assert!(!by_service.status.success(), "the service name answered");
        assert!(!unnamed.status.success(), "an unnamed stack answered");
    }
}
