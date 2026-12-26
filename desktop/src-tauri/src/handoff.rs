//! Trusted host-side synchronization of completed work.
//!
//! The coordinator identifies the exact internal base, reviewed head, and
//! Forgejo merge. This module fetches those objects into a temporary repository,
//! recreates only their net tree change on the user's current clean HEAD as one
//! user-authored commit, and then fast-forwards the imported source repository.
//! It never pushes upstream and never gives host Git credentials to a container.

pub(crate) mod plain_folder;
pub(crate) mod project;
pub(crate) mod upstream;

use serde::{Deserialize, Serialize};
use std::fs::File;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Command, Output, Stdio};
use std::sync::Mutex;
use tauri::{AppHandle, Manager};

const COORDINATOR_BASE: &str = "http://127.0.0.1:47080";
const FORGEJO_BASE: &str = "http://127.0.0.1:3001";
const RECEIPTS_FILE: &str = "handoff-receipts.json";
static HANDOFF_LOCK: Mutex<()> = Mutex::new(());

#[derive(Clone, Debug, Deserialize, PartialEq)]
struct CompletedHandoff {
    project_id: String,
    feature_id: String,
    source: HandoffSource,
    pull_request: HandoffPullRequest,
    merged_at: String,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
struct HandoffSource {
    repository: HandoffRepository,
    base_branch: String,
    feature_branch: String,
    base_commit_id: String,
    approved_commit_id: String,
    merge_commit_id: String,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
struct HandoffRepository {
    owner: String,
    name: String,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
struct HandoffPullRequest {
    number: i64,
    url: String,
}

#[derive(Clone, Debug, Deserialize, Serialize, PartialEq)]
struct HandoffReceipt {
    project_id: String,
    feature_id: String,
    internal_repository_owner: String,
    internal_repository_name: String,
    internal_base_commit_id: String,
    internal_approved_commit_id: String,
    internal_merge_commit_id: String,
    destination_repository_path: String,
    target_branch: String,
    local_base_commit_id: String,
    local_commit_id: String,
    commit_message: String,
    author_name: String,
    author_email: String,
}

#[derive(Debug, Default, Deserialize, Serialize)]
struct HandoffReceipts {
    version: u32,
    receipts: Vec<HandoffReceipt>,
}

#[derive(Debug, Serialize)]
pub struct SynchronizeResult {
    project_id: String,
    feature_id: String,
    repository_path: String,
    target_branch: String,
    local_commit_id: String,
    created: bool,
}

#[derive(Debug)]
struct GitIdentity {
    name: String,
    email: String,
}

/// Synchronize one completed work order into its originally imported Git
/// repository. This command intentionally has no push option.
#[tauri::command]
pub async fn synchronize_feature_locally(
    app: AppHandle,
    project_id: String,
    feature_id: String,
    commit_message: String,
) -> Result<SynchronizeResult, String> {
    validate_identifier("project ID", &project_id)?;
    validate_identifier("feature ID", &feature_id)?;
    validate_text("commit message", &commit_message, 4096)?;

    let handoff = fetch_handoff(&project_id, &feature_id).await?;
    if handoff.project_id != project_id || handoff.feature_id != feature_id {
        return Err("coordinator returned a handoff for another work order".into());
    }
    let source = super::import::get_project_source(app.clone(), project_id.clone())?
        .ok_or("this project has no trusted local source mapping")?;
    let receipts_path = receipts_path(&app)?;
    // An exact retry can be verified from the trusted receipt and local Git
    // without Forgejo. Missing authentication is therefore carried into the
    // blocking operation and rejected only if a new fetch is actually needed.
    let token = forgejo_token_path()
        .ok()
        .and_then(|path| std::fs::read_to_string(path).ok())
        .map(|value| value.trim().to_string())
        .filter(|value| !value.is_empty());
    let internal_url = internal_repository_url(&handoff.source.repository)?;

    tokio::task::spawn_blocking(move || {
        let _guard = HANDOFF_LOCK
            .lock()
            .map_err(|_| "the local handoff lock is unavailable".to_string())?;
        synchronize_repository(
            Path::new(&source),
            &receipts_path,
            &handoff,
            &commit_message,
            &internal_url,
            token.as_deref(),
        )
    })
    .await
    .map_err(|e| format!("local synchronization task failed: {e}"))?
}

async fn fetch_handoff(project_id: &str, feature_id: &str) -> Result<CompletedHandoff, String> {
    let response = reqwest::Client::new()
        .get(format!(
            "{COORDINATOR_BASE}/api/v1/projects/{project_id}/features/{feature_id}/handoff"
        ))
        .bearer_auth(commitarium_host::bootstrap::coordinator_token())
        .send()
        .await
        .map_err(|e| format!("request completed handoff from coordinator: {e}"))?;
    let status = response.status();
    let body = response.text().await.unwrap_or_default();
    if !status.is_success() {
        if let Ok(value) = serde_json::from_str::<serde_json::Value>(&body) {
            if let Some(message) = value.pointer("/error/message").and_then(|v| v.as_str()) {
                return Err(message.to_string());
            }
        }
        return Err(format!(
            "completed handoff request failed (HTTP {})",
            status.as_u16()
        ));
    }
    serde_json::from_str(&body).map_err(|e| format!("parse completed handoff: {e}"))
}

fn synchronize_repository(
    source_path: &Path,
    receipts_path: &Path,
    handoff: &CompletedHandoff,
    commit_message: &str,
    internal_url: &str,
    token: Option<&str>,
) -> Result<SynchronizeResult, String> {
    validate_handoff(handoff)?;
    validate_text("commit message", commit_message, 4096)?;
    let source_path = std::fs::canonicalize(source_path)
        .map_err(|e| format!("resolve imported source repository: {e}"))?;
    if !super::import::is_repo_root(&source_path) {
        return Err(
            "local synchronization currently requires a project imported from a Git repository"
                .into(),
        );
    }
    let (target_branch, local_base) = inspect_clean_target(&source_path)?;

    let mut receipts = load_receipts(receipts_path)?;
    let existing: Vec<&HandoffReceipt> = receipts
        .receipts
        .iter()
        .filter(|receipt| {
            receipt.project_id == handoff.project_id && receipt.feature_id == handoff.feature_id
        })
        .collect();
    if existing.len() > 1 {
        return Err("more than one trusted handoff record exists for this work order".into());
    }
    if let Some(receipt) = existing.first() {
        verify_existing_receipt(receipt, &source_path, handoff, commit_message)?;
        return Ok(result_from_receipt(receipt, false));
    }

    let temporary = tempfile::tempdir().map_err(|e| format!("create handoff temp dir: {e}"))?;
    let internal_repo = temporary.path().join("internal.git");
    let local_clone = temporary.path().join("local");
    let patch_path = temporary.path().join("approved.patch");

    prepare_internal_repository(&internal_repo, internal_url, handoff, token)?;
    verify_internal_history(&internal_repo, handoff)?;
    let approved_tree = git_dir_line(
        &internal_repo,
        &[
            "rev-parse",
            &format!("{}^{{tree}}", handoff.source.approved_commit_id),
        ],
    )?;
    let base_tree = git_dir_line(
        &internal_repo,
        &[
            "rev-parse",
            &format!("{}^{{tree}}", handoff.source.base_commit_id),
        ],
    )?;
    require_target_head(&source_path, &target_branch, &local_base)?;
    let local_tree = git_line(
        &source_path,
        &["rev-parse", &format!("{local_base}^{{tree}}")],
    )?;
    if local_tree == approved_tree {
        require_target_head(&source_path, &target_branch, &local_base)?;
        let identity = read_commit_identity(&source_path, &local_base)?;
        let receipt = HandoffReceipt {
            project_id: handoff.project_id.clone(),
            feature_id: handoff.feature_id.clone(),
            internal_repository_owner: handoff.source.repository.owner.clone(),
            internal_repository_name: handoff.source.repository.name.clone(),
            internal_base_commit_id: handoff.source.base_commit_id.clone(),
            internal_approved_commit_id: handoff.source.approved_commit_id.clone(),
            internal_merge_commit_id: handoff.source.merge_commit_id.clone(),
            destination_repository_path: source_path.to_string_lossy().into_owned(),
            target_branch,
            local_base_commit_id: local_base.clone(),
            local_commit_id: local_base,
            commit_message: commit_message.to_string(),
            author_name: identity.name,
            author_email: identity.email,
        };
        receipts.receipts.push(receipt.clone());
        save_receipts(receipts_path, &receipts)?;
        return Ok(result_from_receipt(&receipt, false));
    }
    let identity = read_git_identity(&source_path)?;
    prepare_local_clone(&source_path, &local_clone, &local_base)?;
    import_internal_patch_objects(&local_clone, &internal_repo, handoff)?;
    write_approved_patch(&internal_repo, handoff, &patch_path)?;
    apply_patch(&local_clone, &patch_path)?;
    let expected_tree = (local_tree == base_tree).then_some(approved_tree.as_str());
    let local_commit = create_clean_commit(
        &local_clone,
        &local_base,
        handoff,
        commit_message,
        &identity,
        expected_tree,
    )?;

    import_clean_commit(&source_path, &local_clone, &local_commit)?;
    let moved = install_clean_commit(&source_path, &target_branch, &local_base, &local_commit)?;

    let receipt = HandoffReceipt {
        project_id: handoff.project_id.clone(),
        feature_id: handoff.feature_id.clone(),
        internal_repository_owner: handoff.source.repository.owner.clone(),
        internal_repository_name: handoff.source.repository.name.clone(),
        internal_base_commit_id: handoff.source.base_commit_id.clone(),
        internal_approved_commit_id: handoff.source.approved_commit_id.clone(),
        internal_merge_commit_id: handoff.source.merge_commit_id.clone(),
        destination_repository_path: source_path.to_string_lossy().into_owned(),
        target_branch,
        local_base_commit_id: local_base,
        local_commit_id: local_commit,
        commit_message: commit_message.to_string(),
        author_name: identity.name,
        author_email: identity.email,
    };
    receipts.receipts.push(receipt.clone());
    save_receipts(receipts_path, &receipts)?;
    Ok(result_from_receipt(&receipt, moved))
}

fn validate_handoff(handoff: &CompletedHandoff) -> Result<(), String> {
    validate_identifier("handoff project ID", &handoff.project_id)?;
    validate_identifier("handoff feature ID", &handoff.feature_id)?;
    validate_coordinate("repository owner", &handoff.source.repository.owner)?;
    validate_coordinate("repository name", &handoff.source.repository.name)?;
    validate_text("base branch", &handoff.source.base_branch, 256)?;
    validate_text("feature branch", &handoff.source.feature_branch, 256)?;
    for (name, value) in [
        ("base commit", handoff.source.base_commit_id.as_str()),
        (
            "approved commit",
            handoff.source.approved_commit_id.as_str(),
        ),
        ("merge commit", handoff.source.merge_commit_id.as_str()),
    ] {
        if !valid_object_id(value) {
            return Err(format!("{name} is not a valid Git object ID"));
        }
    }
    if handoff.pull_request.number < 1 || handoff.pull_request.url.trim().is_empty() {
        return Err("completed handoff has no valid pull request identity".into());
    }
    validate_text("merge time", &handoff.merged_at, 128)?;
    Ok(())
}

fn validate_text(name: &str, value: &str, maximum: usize) -> Result<(), String> {
    if value.is_empty() || value != value.trim() || value.len() > maximum || value.contains('\0') {
        return Err(format!(
            "{name} is required, trimmed, and at most {maximum} bytes"
        ));
    }
    Ok(())
}

fn validate_identifier(name: &str, value: &str) -> Result<(), String> {
    validate_text(name, value, 256)?;
    if !value
        .bytes()
        .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'_' | b'-'))
    {
        return Err(format!("{name} contains unsupported characters"));
    }
    Ok(())
}

fn validate_coordinate(name: &str, value: &str) -> Result<(), String> {
    validate_text(name, value, 128)?;
    if value == "."
        || value == ".."
        || !value
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'.' | b'_' | b'-'))
    {
        return Err(format!("{name} contains unsupported characters"));
    }
    Ok(())
}

fn valid_object_id(value: &str) -> bool {
    matches!(value.len(), 40 | 64)
        && value
            .bytes()
            .all(|byte| byte.is_ascii_hexdigit() && !byte.is_ascii_uppercase())
}

fn inspect_clean_target(repository: &Path) -> Result<(String, String), String> {
    let target = inspect_target(repository)?;
    let status = git_line_allow_empty(
        repository,
        &["status", "--porcelain=v1", "--untracked-files=all"],
    )?;
    if !status.is_empty() {
        return Err("the local repository has uncommitted or untracked files".into());
    }
    Ok(target)
}

/// The checked-out branch and its commit, whatever else is in the checkout.
fn inspect_target(repository: &Path) -> Result<(String, String), String> {
    let root = git_line(repository, &["rev-parse", "--show-toplevel"])?;
    let canonical_root =
        std::fs::canonicalize(&root).map_err(|e| format!("resolve local repository root: {e}"))?;
    if canonical_root != repository {
        return Err("the recorded source is no longer the repository root".into());
    }
    let current = git_line(repository, &["symbolic-ref", "--quiet", "--short", "HEAD"])?;
    check_branch_name(repository, &current)?;
    let head = git_line(repository, &["rev-parse", "HEAD"])?;
    Ok((current, head))
}

fn require_clean_target(repository: &Path, branch: &str) -> Result<(), String> {
    let (current, _) = inspect_clean_target(repository)?;
    if current != branch {
        return Err(format!(
            "check out the recorded local {branch} branch before continuing this handoff"
        ));
    }
    Ok(())
}

fn require_target_head(repository: &Path, branch: &str, expected_head: &str) -> Result<(), String> {
    require_clean_target(repository, branch)?;
    let head = git_line(repository, &["rev-parse", "HEAD"])?;
    if head != expected_head {
        return Err("the local target branch advanced while synchronization was prepared".into());
    }
    Ok(())
}

fn read_git_identity(repository: &Path) -> Result<GitIdentity, String> {
    let name = git_line(repository, &["config", "--get", "user.name"])
        .map_err(|_| "configure a Git user.name before local synchronization".to_string())?;
    let email = git_line(repository, &["config", "--get", "user.email"])
        .map_err(|_| "configure a Git user.email before local synchronization".to_string())?;
    validate_identity("Git user.name", &name)?;
    validate_identity("Git user.email", &email)?;
    Ok(GitIdentity { name, email })
}

fn read_commit_identity(repository: &Path, commit: &str) -> Result<GitIdentity, String> {
    let name = git_line(repository, &["show", "-s", "--format=%an", commit])?;
    let email = git_line(repository, &["show", "-s", "--format=%ae", commit])?;
    validate_identity("existing commit author name", &name)?;
    validate_identity("existing commit author email", &email)?;
    Ok(GitIdentity { name, email })
}

fn validate_identity(name: &str, value: &str) -> Result<(), String> {
    validate_text(name, value, 512)?;
    if value.contains(['\r', '\n']) {
        return Err(format!("{name} cannot contain a line break"));
    }
    Ok(())
}

fn prepare_internal_repository(
    repository: &Path,
    remote_url: &str,
    handoff: &CompletedHandoff,
    token: Option<&str>,
) -> Result<(), String> {
    run_checked(
        crate::process::command("git")
            .arg("init")
            .arg("--bare")
            .arg(repository),
        "initialize temporary internal repository",
    )?;
    for branch in [
        handoff.source.base_branch.as_str(),
        handoff.source.feature_branch.as_str(),
    ] {
        let reference = format!("refs/heads/{branch}");
        run_git_dir_checked(
            repository,
            &["check-ref-format", &reference],
            "validate internal branch identity",
        )?;
    }
    let feature_ref = format!(
        "+refs/heads/{}:refs/heads/commitarium-feature",
        handoff.source.feature_branch
    );
    let base_ref = format!(
        "+refs/heads/{}:refs/heads/commitarium-base",
        handoff.source.base_branch
    );
    let mut command = crate::process::command("git");
    command
        .arg("--git-dir")
        .arg(repository)
        .args(["fetch", "--no-tags", "--force", "--", remote_url])
        .arg(feature_ref)
        .arg(base_ref)
        .env("GIT_TERMINAL_PROMPT", "0");
    if let Some(token) = token {
        command
            .env("GIT_CONFIG_COUNT", "2")
            .env("GIT_CONFIG_KEY_0", "http.extraHeader")
            .env(
                "GIT_CONFIG_VALUE_0",
                format!("Authorization: token {token}"),
            )
            .env("GIT_CONFIG_KEY_1", "credential.helper")
            .env("GIT_CONFIG_VALUE_1", "");
    } else if remote_url.starts_with("http://") || remote_url.starts_with("https://") {
        return Err("internal Forgejo token not found; set COMMITARIUM_FORGEJO_TOKEN_FILE".into());
    }
    run_checked(
        &mut command,
        "fetch exact completed work from internal Forgejo",
    )?;
    Ok(())
}

fn verify_internal_history(repository: &Path, handoff: &CompletedHandoff) -> Result<(), String> {
    let feature = git_dir_line(repository, &["rev-parse", "refs/heads/commitarium-feature"])?;
    if feature != handoff.source.approved_commit_id {
        return Err("the internal feature branch no longer points to the approved commit".into());
    }
    for (name, commit) in [
        ("base", handoff.source.base_commit_id.as_str()),
        ("approved", handoff.source.approved_commit_id.as_str()),
        ("merge", handoff.source.merge_commit_id.as_str()),
    ] {
        require_commit_in_git_dir(repository, commit, name)?;
    }
    require_ancestor(
        repository,
        &handoff.source.base_commit_id,
        &handoff.source.approved_commit_id,
        "the approved commit does not descend from the recorded internal base",
    )?;
    require_ancestor(
        repository,
        &handoff.source.approved_commit_id,
        &handoff.source.merge_commit_id,
        "the recorded Forgejo merge does not contain the approved commit",
    )?;
    let base_tree = git_dir_line(
        repository,
        &[
            "rev-parse",
            &format!("{}^{{tree}}", handoff.source.base_commit_id),
        ],
    )?;
    let approved_tree = git_dir_line(
        repository,
        &[
            "rev-parse",
            &format!("{}^{{tree}}", handoff.source.approved_commit_id),
        ],
    )?;
    if base_tree == approved_tree {
        return Err("the approved work order contains no net source change".into());
    }
    Ok(())
}

fn prepare_local_clone(source: &Path, clone: &Path, base: &str) -> Result<(), String> {
    run_checked(
        crate::process::command("git")
            .args(["clone", "--quiet", "--no-hardlinks", "--no-checkout", "--"])
            .arg(source)
            .arg(clone),
        "create temporary local checkout",
    )?;
    run_git_checked(
        clone,
        &["checkout", "--quiet", "--detach", base],
        "check out local base",
    )?;
    Ok(())
}

fn import_internal_patch_objects(
    local_clone: &Path,
    internal: &Path,
    handoff: &CompletedHandoff,
) -> Result<(), String> {
    let base_ref = format!(
        "+{}:refs/commitarium/handoff-base",
        handoff.source.base_commit_id
    );
    let approved_ref = format!(
        "+{}:refs/commitarium/handoff-approved",
        handoff.source.approved_commit_id
    );
    run_checked(
        crate::process::command("git")
            .arg("-C")
            .arg(local_clone)
            .args([
                "fetch",
                "--quiet",
                "--no-tags",
                "--no-write-fetch-head",
                "--",
            ])
            .arg(internal)
            .arg(base_ref)
            .arg(approved_ref),
        "load reviewed patch objects into temporary checkout",
    )
}

fn write_approved_patch(
    internal: &Path,
    handoff: &CompletedHandoff,
    patch_path: &Path,
) -> Result<(), String> {
    let patch = File::create(patch_path).map_err(|e| format!("create temporary patch: {e}"))?;
    let output = crate::process::command("git")
        .arg("--git-dir")
        .arg(internal)
        .args([
            "diff",
            "--binary",
            "--full-index",
            "--no-ext-diff",
            "--no-textconv",
            "--no-renames",
        ])
        .arg(&handoff.source.base_commit_id)
        .arg(&handoff.source.approved_commit_id)
        .stdout(Stdio::from(patch))
        .stderr(Stdio::piped())
        .output()
        .map_err(|e| format!("generate reviewed source change: {e}"))?;
    require_success(output, "generate reviewed source change")
}

fn apply_patch(repository: &Path, patch_path: &Path) -> Result<(), String> {
    let output = crate::process::command("git")
        .arg("-C")
        .arg(repository)
        .args([
            "apply",
            "--3way",
            "--index",
            "--binary",
            "--whitespace=nowarn",
            "--",
        ])
        .arg(patch_path)
        .output()
        .map_err(|e| format!("apply reviewed source change to temporary checkout: {e}"))?;
    if output.status.success() {
        return Ok(());
    }
    Err(conflict_message(&String::from_utf8_lossy(&output.stderr)))
}

/// Say in plain words which files clash, from `git apply`'s report.
fn conflict_message(report: &str) -> String {
    let mut files: Vec<&str> = report
        .lines()
        .filter_map(|line| {
            if line.ends_with("with conflicts.") {
                line.split('\'').nth(1)
            } else {
                let (file, _) = line.strip_prefix("error: ")?.split_once(": ")?;
                (file != "patch failed").then_some(file)
            }
        })
        .collect();
    files.sort_unstable();
    files.dedup();
    let mut message = String::from(
        "Your computer and Commitarium both changed the same files, so nothing was pulled and your copy is unchanged.",
    );
    if !files.is_empty() {
        message.push_str(&format!(" Files in conflict {}.", file_list(&files)));
    }
    message.push_str(" Commit your work and use Bring in, and Mayka will merge both sides.");
    message
}

/// `(7): a, b, c, d, e and 2 more`
fn file_list(files: &[&str]) -> String {
    const SHOWN: usize = 5;
    let shown = files[..files.len().min(SHOWN)].join(", ");
    let more = files.len().saturating_sub(SHOWN);
    match more {
        0 => format!("({}): {shown}", files.len()),
        _ => format!("({}): {shown} and {more} more", files.len()),
    }
}

/// Move the branch to a commit made on top of it, leaving uncommitted work
/// alone. Git refuses, changing nothing, when that work is in a file the
/// commit changes.
fn fast_forward_keeping_changes(
    repository: &Path,
    branch: &str,
    expected_base: &str,
    commit: &str,
) -> Result<(), String> {
    let (current, head) = inspect_target(repository)?;
    if current != branch || head != expected_base {
        return Err("the local branch moved while synchronization was prepared".into());
    }
    let output = crate::process::command("git")
        .arg("-C")
        .arg(repository)
        .args(["-c", "core.hooksPath=/dev/null"])
        .args(["merge", "--quiet", "--ff-only", "--no-stat", commit])
        .output()
        .map_err(|e| format!("fast-forward local target branch: {e}"))?;
    if output.status.success() {
        return Ok(());
    }
    let report = String::from_utf8_lossy(&output.stderr);
    let files: Vec<&str> = report
        .lines()
        .filter_map(|line| line.strip_prefix('\t'))
        .collect();
    if files.is_empty() {
        return Err(format!(
            "fast-forward local target branch: {}",
            report.trim()
        ));
    }
    Err(format!(
        "Your uncommitted changes would be overwritten, so nothing was pulled. Files {}. Commit them, then try again.",
        file_list(&files)
    ))
}

fn create_clean_commit(
    repository: &Path,
    local_base: &str,
    handoff: &CompletedHandoff,
    message: &str,
    identity: &GitIdentity,
    expected_tree: Option<&str>,
) -> Result<String, String> {
    let approved_tree = git_line(repository, &["write-tree"])?;
    let base_tree = git_line(repository, &["rev-parse", "HEAD^{tree}"])?;
    if approved_tree == base_tree {
        return Err("the reviewed source change produced an empty local commit".into());
    }
    if expected_tree.is_some_and(|expected| approved_tree != expected) {
        return Err(
            "the recreated local source tree differs from the approved Forgejo tree".into(),
        );
    }
    let mut command = crate::process::command("git");
    command
        .arg("-C")
        .arg(repository)
        .args([
            "-c",
            "core.hooksPath=/dev/null",
            "-c",
            "commit.gpgSign=false",
        ])
        .args([
            "commit",
            "--quiet",
            "--no-verify",
            "--no-gpg-sign",
            "-m",
            message,
        ])
        .env("GIT_AUTHOR_NAME", &identity.name)
        .env("GIT_AUTHOR_EMAIL", &identity.email)
        .env("GIT_COMMITTER_NAME", &identity.name)
        .env("GIT_COMMITTER_EMAIL", &identity.email)
        .env("GIT_AUTHOR_DATE", &handoff.merged_at)
        .env("GIT_COMMITTER_DATE", &handoff.merged_at);
    run_checked(&mut command, "create clean local handoff commit")?;
    let commit = git_line(repository, &["rev-parse", "HEAD"])?;
    let parent = git_line(repository, &["rev-parse", "HEAD^"])?;
    if parent != local_base {
        return Err("the clean handoff commit has an unexpected parent".into());
    }
    let committed_tree = git_line(repository, &["rev-parse", "HEAD^{tree}"])?;
    if committed_tree != approved_tree {
        return Err("the clean handoff commit changed after staging".into());
    }
    Ok(commit)
}

fn import_clean_commit(source: &Path, clone: &Path, commit: &str) -> Result<(), String> {
    run_checked(
        crate::process::command("git")
            .arg("-C")
            .arg(source)
            .args([
                "fetch",
                "--quiet",
                "--no-tags",
                "--no-write-fetch-head",
                "--",
            ])
            .arg(clone)
            .arg(commit),
        "copy clean handoff commit into local repository",
    )
}

fn install_clean_commit(
    repository: &Path,
    branch: &str,
    expected_base: &str,
    commit: &str,
) -> Result<bool, String> {
    require_target_head(repository, branch, expected_base)?;
    run_checked(
        crate::process::command("git")
            .arg("-C")
            .arg(repository)
            .args(["-c", "core.hooksPath=/dev/null"])
            .args(["merge", "--quiet", "--ff-only", "--no-stat", commit]),
        "fast-forward local target branch to clean handoff commit",
    )?;
    let installed = git_line(repository, &["rev-parse", "HEAD"])?;
    if installed != commit {
        return Err("local target branch did not reach the clean handoff commit".into());
    }
    require_clean_target(repository, branch)?;
    Ok(true)
}

fn verify_existing_receipt(
    receipt: &HandoffReceipt,
    repository: &Path,
    handoff: &CompletedHandoff,
    commit_message: &str,
) -> Result<(), String> {
    require_clean_target(repository, &receipt.target_branch)?;
    let exact = receipt.project_id == handoff.project_id
        && receipt.internal_repository_owner == handoff.source.repository.owner
        && receipt.internal_repository_name == handoff.source.repository.name
        && receipt.internal_base_commit_id == handoff.source.base_commit_id
        && receipt.internal_approved_commit_id == handoff.source.approved_commit_id
        && receipt.internal_merge_commit_id == handoff.source.merge_commit_id
        && receipt.destination_repository_path == repository.to_string_lossy()
        && receipt.commit_message == commit_message;
    if !exact {
        return Err("an existing local handoff record disagrees with this request".into());
    }
    verify_receipt_commit(repository, receipt)?;
    let branch_head = git_line(repository, &["rev-parse", "HEAD"])?;
    let status = crate::process::command("git")
        .arg("-C")
        .arg(repository)
        .args([
            "merge-base",
            "--is-ancestor",
            &receipt.local_commit_id,
            &branch_head,
        ])
        .status()
        .map_err(|e| format!("verify recorded local handoff ancestry: {e}"))?;
    if !status.success() {
        return Err(
            "the local target branch no longer contains the recorded handoff commit".into(),
        );
    }
    Ok(())
}

fn verify_receipt_commit(repository: &Path, receipt: &HandoffReceipt) -> Result<(), String> {
    require_commit(
        repository,
        &receipt.local_commit_id,
        "recorded local handoff",
    )?;
    if receipt.local_commit_id != receipt.local_base_commit_id {
        let parent = git_line(
            repository,
            &["rev-parse", &format!("{}^", receipt.local_commit_id)],
        )?;
        if parent != receipt.local_base_commit_id {
            return Err("the recorded local handoff has an unexpected parent".into());
        }
    }
    Ok(())
}

fn result_from_receipt(receipt: &HandoffReceipt, created: bool) -> SynchronizeResult {
    SynchronizeResult {
        project_id: receipt.project_id.clone(),
        feature_id: receipt.feature_id.clone(),
        repository_path: receipt.destination_repository_path.clone(),
        target_branch: receipt.target_branch.clone(),
        local_commit_id: receipt.local_commit_id.clone(),
        created,
    }
}

fn load_receipts(path: &Path) -> Result<HandoffReceipts, String> {
    match std::fs::read_to_string(path) {
        Ok(contents) => {
            let receipts: HandoffReceipts = serde_json::from_str(&contents)
                .map_err(|e| format!("parse trusted handoff records: {e}"))?;
            if receipts.version != 1 {
                return Err("trusted handoff record version is unsupported".into());
            }
            for receipt in &receipts.receipts {
                validate_receipt(receipt)?;
            }
            Ok(receipts)
        }
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(HandoffReceipts {
            version: 1,
            receipts: Vec::new(),
        }),
        Err(error) => Err(format!("read trusted handoff records: {error}")),
    }
}

fn validate_receipt(receipt: &HandoffReceipt) -> Result<(), String> {
    validate_identifier("receipt project ID", &receipt.project_id)?;
    validate_identifier("receipt feature ID", &receipt.feature_id)?;
    validate_coordinate(
        "receipt repository owner",
        &receipt.internal_repository_owner,
    )?;
    validate_coordinate("receipt repository name", &receipt.internal_repository_name)?;
    for (name, value) in [
        (
            "receipt internal base",
            receipt.internal_base_commit_id.as_str(),
        ),
        (
            "receipt internal approved commit",
            receipt.internal_approved_commit_id.as_str(),
        ),
        (
            "receipt internal merge commit",
            receipt.internal_merge_commit_id.as_str(),
        ),
        ("receipt local base", receipt.local_base_commit_id.as_str()),
        ("receipt local commit", receipt.local_commit_id.as_str()),
    ] {
        if !valid_object_id(value) {
            return Err(format!("{name} is not a valid Git object ID"));
        }
    }
    validate_text(
        "receipt destination repository",
        &receipt.destination_repository_path,
        32 * 1024,
    )?;
    validate_text("receipt target branch", &receipt.target_branch, 256)?;
    validate_text("receipt commit message", &receipt.commit_message, 4096)?;
    validate_identity("receipt author name", &receipt.author_name)?;
    validate_identity("receipt author email", &receipt.author_email)?;
    Ok(())
}

fn save_receipts(path: &Path, receipts: &HandoffReceipts) -> Result<(), String> {
    let parent = path
        .parent()
        .ok_or("trusted handoff record path has no parent")?;
    std::fs::create_dir_all(parent)
        .map_err(|e| format!("create trusted handoff record directory: {e}"))?;
    let contents = serde_json::to_vec_pretty(receipts)
        .map_err(|e| format!("encode trusted handoff records: {e}"))?;
    let mut temporary = tempfile::NamedTempFile::new_in(parent)
        .map_err(|e| format!("create temporary handoff record: {e}"))?;
    temporary
        .write_all(&contents)
        .and_then(|_| temporary.as_file().sync_all())
        .map_err(|e| format!("write trusted handoff records: {e}"))?;
    temporary
        .persist(path)
        .map_err(|e| format!("replace trusted handoff records: {}", e.error))?;
    Ok(())
}

fn receipts_path(app: &AppHandle) -> Result<PathBuf, String> {
    let directory = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("resolve app data directory: {e}"))?;
    Ok(directory.join(RECEIPTS_FILE))
}

fn forgejo_token_path() -> Result<PathBuf, String> {
    if let Ok(configured) = std::env::var("COMMITARIUM_FORGEJO_TOKEN_FILE") {
        let path = PathBuf::from(configured);
        if path.is_file() {
            return Ok(path);
        }
        return Err("COMMITARIUM_FORGEJO_TOKEN_FILE does not name a file".into());
    }
    if let Ok(compose) = std::env::var("COMMITARIUM_COMPOSE_FILE") {
        if let Some(parent) = Path::new(&compose).parent() {
            let candidate = parent.join(".commitarium/forgejo-token");
            if candidate.is_file() {
                return Ok(candidate);
            }
        }
    }
    let mut directory = std::env::current_dir().map_err(|e| format!("current directory: {e}"))?;
    loop {
        let candidate = directory.join(".commitarium/forgejo-token");
        if candidate.is_file() {
            return Ok(candidate);
        }
        if !directory.pop() {
            return Err(
                "internal Forgejo token not found; set COMMITARIUM_FORGEJO_TOKEN_FILE".into(),
            );
        }
    }
}

fn internal_repository_url(repository: &HandoffRepository) -> Result<String, String> {
    validate_coordinate("repository owner", &repository.owner)?;
    validate_coordinate("repository name", &repository.name)?;
    Ok(format!(
        "{FORGEJO_BASE}/{}/{}.git",
        repository.owner, repository.name
    ))
}

fn check_branch_name(repository: &Path, branch: &str) -> Result<(), String> {
    validate_text("target branch", branch, 256)?;
    let full = format!("refs/heads/{branch}");
    run_git_checked(
        repository,
        &["check-ref-format", &full],
        "validate target branch",
    )
}

fn require_commit(repository: &Path, commit: &str, name: &str) -> Result<(), String> {
    let object = format!("{commit}^{{commit}}");
    run_git_checked(repository, &["cat-file", "-e", &object], name)
}

fn require_commit_in_git_dir(repository: &Path, commit: &str, name: &str) -> Result<(), String> {
    let object = format!("{commit}^{{commit}}");
    run_git_dir_checked(repository, &["cat-file", "-e", &object], name)
}

fn require_ancestor(
    repository: &Path,
    ancestor: &str,
    descendant: &str,
    message: &str,
) -> Result<(), String> {
    let status = crate::process::command("git")
        .arg("--git-dir")
        .arg(repository)
        .args(["merge-base", "--is-ancestor", ancestor, descendant])
        .status()
        .map_err(|e| format!("verify internal history: {e}"))?;
    if !status.success() {
        return Err(message.into());
    }
    Ok(())
}

fn git_line(repository: &Path, args: &[&str]) -> Result<String, String> {
    let output = crate::process::command("git")
        .arg("-C")
        .arg(repository)
        .args(args)
        .output()
        .map_err(|e| format!("run git {}: {e}", args.join(" ")))?;
    output_line(output, args)
}

fn git_line_allow_empty(repository: &Path, args: &[&str]) -> Result<String, String> {
    let output = crate::process::command("git")
        .arg("-C")
        .arg(repository)
        .args(args)
        .output()
        .map_err(|e| format!("run git {}: {e}", args.join(" ")))?;
    if !output.status.success() {
        return Err(git_failure(args, &output));
    }
    Ok(String::from_utf8_lossy(&output.stdout).trim().to_string())
}

fn git_dir_line(repository: &Path, args: &[&str]) -> Result<String, String> {
    let output = crate::process::command("git")
        .arg("--git-dir")
        .arg(repository)
        .args(args)
        .output()
        .map_err(|e| format!("run git {}: {e}", args.join(" ")))?;
    output_line(output, args)
}

fn output_line(output: Output, args: &[&str]) -> Result<String, String> {
    if !output.status.success() {
        return Err(git_failure(args, &output));
    }
    let value = String::from_utf8_lossy(&output.stdout).trim().to_string();
    if value.is_empty() {
        return Err(format!("git {} returned no value", args.join(" ")));
    }
    Ok(value)
}

fn git_failure(args: &[&str], output: &Output) -> String {
    let stderr = String::from_utf8_lossy(&output.stderr);
    format!("git {} failed: {}", args.join(" "), stderr.trim())
}

fn run_git_checked(repository: &Path, args: &[&str], action: &str) -> Result<(), String> {
    run_checked(
        crate::process::command("git")
            .arg("-C")
            .arg(repository)
            .args(args),
        action,
    )
}

fn run_git_dir_checked(repository: &Path, args: &[&str], action: &str) -> Result<(), String> {
    run_checked(
        crate::process::command("git")
            .arg("--git-dir")
            .arg(repository)
            .args(args),
        action,
    )
}

fn run_checked(command: &mut Command, action: &str) -> Result<(), String> {
    let output = command.output().map_err(|e| format!("{action}: {e}"))?;
    require_success(output, action)
}

fn require_success(output: Output, action: &str) -> Result<(), String> {
    if output.status.success() {
        Ok(())
    } else {
        Err(format!(
            "{action}: {}",
            String::from_utf8_lossy(&output.stderr).trim()
        ))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_the_conflicting_files_plainly() {
        let message = conflict_message(
            "Applied patch to 'README.md' with conflicts.\n\
             Applied patch to 'docs/pwa.md' cleanly.\n\
             error: patch failed: server/app.ts:12\n\
             error: scripts/check.mjs: does not exist in index\n\
             Falling back to direct application...\n\
             Applied patch to 'server/db.ts' with conflicts.",
        );
        assert!(message.contains("nothing was pulled"), "{message}");
        assert!(
            message.contains("(3): README.md, scripts/check.mjs, server/db.ts."),
            "{message}"
        );
        let many = (0..7)
            .map(|file| format!("Applied patch to 'f{file}' with conflicts."))
            .collect::<Vec<_>>()
            .join("\n");
        assert!(conflict_message(&many).contains("and 2 more."));
    }

    struct GitFixture {
        _root: tempfile::TempDir,
        source: PathBuf,
        internal: PathBuf,
        internal_work: PathBuf,
        receipts: PathBuf,
        initial: String,
    }

    fn fixture() -> GitFixture {
        let root = tempfile::tempdir().expect("temp root");
        let source = root.path().join("source");
        let internal = root.path().join("internal.git");
        let internal_work = root.path().join("internal-work");
        let receipts = root.path().join("state/handoff-receipts.json");
        std::fs::create_dir(&source).expect("source dir");
        command(&source, &["init", "--initial-branch=main"]);
        command(&source, &["config", "user.name", "Local User"]);
        command(&source, &["config", "user.email", "local@example.test"]);
        std::fs::write(source.join("README.md"), "initial\n").expect("initial file");
        command(&source, &["add", "README.md"]);
        command(&source, &["commit", "-m", "Initial source"]);
        let initial = line(&source, &["rev-parse", "HEAD"]);

        checked(
            crate::process::command("git")
                .args(["clone", "--quiet", "--bare", "--"])
                .arg(&source)
                .arg(&internal),
        );
        checked(
            crate::process::command("git")
                .args(["clone", "--quiet", "--"])
                .arg(&internal)
                .arg(&internal_work),
        );
        command(&internal_work, &["config", "user.name", "Agent Author"]);
        command(
            &internal_work,
            &["config", "user.email", "agent@commitarium.test"],
        );
        GitFixture {
            _root: root,
            source,
            internal,
            internal_work,
            receipts,
            initial,
        }
    }

    fn add_internal_feature(
        fixture: &GitFixture,
        branch: &str,
        file: &str,
        contents: &str,
    ) -> CompletedHandoff {
        command(&fixture.internal_work, &["checkout", "--quiet", "main"]);
        command(
            &fixture.internal_work,
            &["pull", "--quiet", "--ff-only", "origin", "main"],
        );
        let base = line(&fixture.internal_work, &["rev-parse", "HEAD"]);
        command(
            &fixture.internal_work,
            &["checkout", "--quiet", "-b", branch],
        );
        std::fs::write(fixture.internal_work.join(file), contents).expect("feature file");
        command(&fixture.internal_work, &["add", file]);
        command(
            &fixture.internal_work,
            &["commit", "-m", "Agent implementation"],
        );
        let approved = line(&fixture.internal_work, &["rev-parse", "HEAD"]);
        command(
            &fixture.internal_work,
            &["push", "--quiet", "origin", branch],
        );
        command(&fixture.internal_work, &["checkout", "--quiet", "main"]);
        command(
            &fixture.internal_work,
            &[
                "merge",
                "--quiet",
                "--no-ff",
                branch,
                "-m",
                "Internal merge",
            ],
        );
        let merged = line(&fixture.internal_work, &["rev-parse", "HEAD"]);
        command(
            &fixture.internal_work,
            &["push", "--quiet", "origin", "main"],
        );
        CompletedHandoff {
            project_id: "prj_test".into(),
            feature_id: format!("fea_{}", branch.replace('/', "_")),
            source: HandoffSource {
                repository: HandoffRepository {
                    owner: "commitarium".into(),
                    name: "project".into(),
                },
                base_branch: "main".into(),
                feature_branch: branch.into(),
                base_commit_id: base,
                approved_commit_id: approved,
                merge_commit_id: merged,
            },
            pull_request: HandoffPullRequest {
                number: 7,
                url: "http://127.0.0.1:3001/commitarium/project/pulls/7".into(),
            },
            merged_at: "2026-09-11T14:00:00Z".into(),
        }
    }

    #[test]
    fn synchronizes_exact_tree_as_one_local_user_commit_and_retries() {
        let fixture = fixture();
        let handoff =
            add_internal_feature(&fixture, "commitarium/feature-one", "feature.txt", "done\n");
        let internal_url = fixture.internal.to_string_lossy();

        let created = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Complete feature one",
            &internal_url,
            None,
        )
        .expect("synchronize");
        assert!(created.created);
        assert_eq!(
            created.local_commit_id,
            line(&fixture.source, &["rev-parse", "HEAD"])
        );
        assert_eq!(
            line(&fixture.source, &["rev-parse", "HEAD^"]),
            fixture.initial
        );
        assert_eq!(
            line(
                &fixture.source,
                &["show", "-s", "--format=%an <%ae>", "HEAD"]
            ),
            "Local User <local@example.test>"
        );
        assert_eq!(
            line(&fixture.source, &["show", "-s", "--format=%s", "HEAD"]),
            "Complete feature one"
        );
        assert_eq!(
            line(&fixture.source, &["rev-parse", "HEAD^{tree}"]),
            git_dir_line(
                &fixture.internal,
                &[
                    "rev-parse",
                    &format!("{}^{{tree}}", handoff.source.approved_commit_id)
                ]
            )
            .expect("approved tree")
        );
        assert!(!crate::process::command("git")
            .arg("-C")
            .arg(&fixture.source)
            .args([
                "cat-file",
                "-e",
                &format!("{}^{{commit}}", handoff.source.approved_commit_id)
            ])
            .output()
            .expect("inspect agent commit")
            .status
            .success());

        let retried = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Complete feature one",
            &internal_url,
            None,
        )
        .expect("retry");
        assert!(!retried.created);
        assert_eq!(retried.local_commit_id, created.local_commit_id);
    }

    #[test]
    fn adopts_deterministic_commit_if_receipt_write_was_interrupted() {
        let fixture = fixture();
        let handoff =
            add_internal_feature(&fixture, "commitarium/recovery", "recovered.txt", "safe\n");
        let internal_url = fixture.internal.to_string_lossy();
        let first = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Recover handoff",
            &internal_url,
            None,
        )
        .expect("first sync");
        std::fs::remove_file(&fixture.receipts).expect("remove receipt to simulate interruption");
        command(&fixture.source, &["config", "--unset", "user.name"]);
        command(&fixture.source, &["config", "--unset", "user.email"]);

        let adopted = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Recover handoff",
            &internal_url,
            None,
        )
        .expect("adopt deterministic commit");
        assert!(!adopted.created);
        assert_eq!(adopted.local_commit_id, first.local_commit_id);
        assert!(fixture.receipts.is_file());

        let retried = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Recover handoff",
            &internal_url,
            None,
        )
        .expect("retry adopted matching tree");
        assert!(!retried.created);
        assert_eq!(retried.local_commit_id, first.local_commit_id);
    }

    #[test]
    fn synchronizes_chained_work_when_internal_base_is_not_a_local_commit() {
        let fixture = fixture();
        let first = add_internal_feature(&fixture, "commitarium/one", "one.txt", "one\n");
        let internal_url = fixture.internal.to_string_lossy();
        let first_result = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &first,
            "Complete one",
            &internal_url,
            None,
        )
        .expect("first sync");
        let second = add_internal_feature(&fixture, "commitarium/two", "two.txt", "two\n");
        assert_eq!(second.source.base_commit_id, first.source.merge_commit_id);
        assert!(!crate::process::command("git")
            .arg("-C")
            .arg(&fixture.source)
            .args([
                "cat-file",
                "-e",
                &format!("{}^{{commit}}", second.source.base_commit_id)
            ])
            .output()
            .expect("inspect internal base")
            .status
            .success());

        let second_result = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &second,
            "Complete two",
            &internal_url,
            None,
        )
        .expect("second sync");
        assert_eq!(
            line(&fixture.source, &["rev-parse", "HEAD^"]),
            first_result.local_commit_id
        );
        assert_eq!(
            line(&fixture.source, &["rev-parse", "HEAD"]),
            second_result.local_commit_id
        );
    }

    #[test]
    fn synchronizes_when_first_internal_base_commit_is_not_local() {
        let fixture = fixture();
        command(&fixture.internal_work, &["checkout", "--quiet", "main"]);
        command(
            &fixture.internal_work,
            &["commit", "--amend", "-m", "Internal import identity"],
        );
        command(
            &fixture.internal_work,
            &["push", "--quiet", "--force", "origin", "main"],
        );
        let handoff =
            add_internal_feature(&fixture, "commitarium/unrelated-base", "work.txt", "work\n");
        assert!(!crate::process::command("git")
            .arg("-C")
            .arg(&fixture.source)
            .args([
                "cat-file",
                "-e",
                &format!("{}^{{commit}}", handoff.source.base_commit_id)
            ])
            .output()
            .expect("inspect internal base")
            .status
            .success());

        let result = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Apply unrelated-base handoff",
            &fixture.internal.to_string_lossy(),
            None,
        )
        .expect("synchronize without local internal base");
        assert!(result.created);
        assert_eq!(
            line(&fixture.source, &["rev-parse", "HEAD^"]),
            fixture.initial
        );
        assert_eq!(
            std::fs::read_to_string(fixture.source.join("work.txt")).expect("work file"),
            "work\n"
        );
    }

    #[test]
    fn applies_onto_clean_advanced_head_and_current_branch() {
        let fixture = fixture();
        let handoff = add_internal_feature(&fixture, "commitarium/advanced", "work.txt", "work\n");
        command(&fixture.source, &["checkout", "-b", "release/test"]);
        std::fs::write(fixture.source.join("local.txt"), "local\n").expect("local file");
        command(&fixture.source, &["add", "local.txt"]);
        command(&fixture.source, &["commit", "-m", "Local work"]);
        let local_head = line(&fixture.source, &["rev-parse", "HEAD"]);

        let result = synchronize_repository(
            &fixture.source,
            &fixture.receipts,
            &handoff,
            "Advanced target",
            &fixture.internal.to_string_lossy(),
            None,
        )
        .expect("advanced repository should merge a non-conflicting patch");
        assert!(result.created);
        assert_eq!(result.target_branch, "release/test");
        assert_eq!(line(&fixture.source, &["rev-parse", "HEAD^"]), local_head);
        assert_eq!(
            std::fs::read_to_string(fixture.source.join("local.txt")).expect("local change"),
            "local\n"
        );
        assert_eq!(
            std::fs::read_to_string(fixture.source.join("work.txt")).expect("handoff change"),
            "work\n"
        );
    }

    #[test]
    fn refuses_dirty_or_conflicting_local_target_without_partial_changes() {
        let dirty = fixture();
        let dirty_handoff = add_internal_feature(&dirty, "commitarium/dirty", "work.txt", "work\n");
        std::fs::write(dirty.source.join("untracked.txt"), "mine\n").expect("dirty file");
        let error = synchronize_repository(
            &dirty.source,
            &dirty.receipts,
            &dirty_handoff,
            "Dirty target",
            &dirty.internal.to_string_lossy(),
            None,
        )
        .expect_err("dirty repository must fail");
        assert!(error.contains("uncommitted or untracked"), "{error}");

        let conflict = fixture();
        let conflict_handoff = add_internal_feature(
            &conflict,
            "commitarium/conflict",
            "README.md",
            "agent edit\n",
        );
        std::fs::write(conflict.source.join("README.md"), "user edit\n").expect("local file");
        command(&conflict.source, &["add", "README.md"]);
        command(&conflict.source, &["commit", "-m", "Local conflict"]);
        let local_head = line(&conflict.source, &["rev-parse", "HEAD"]);
        let error = synchronize_repository(
            &conflict.source,
            &conflict.receipts,
            &conflict_handoff,
            "Conflicting target",
            &conflict.internal.to_string_lossy(),
            None,
        )
        .expect_err("conflicting repository must fail");
        assert!(error.contains("both changed the same files"), "{error}");
        assert_eq!(line(&conflict.source, &["rev-parse", "HEAD"]), local_head);
        assert_eq!(
            git_line_allow_empty(
                &conflict.source,
                &["status", "--porcelain=v1", "--untracked-files=all"]
            )
            .expect("clean status"),
            ""
        );
        assert_eq!(
            std::fs::read_to_string(conflict.source.join("README.md"))
                .expect("unchanged local file"),
            "user edit\n"
        );
    }

    fn command(repository: &Path, args: &[&str]) {
        run_git_checked(repository, args, &format!("git {}", args.join(" ")))
            .unwrap_or_else(|error| panic!("{error}"));
    }

    fn line(repository: &Path, args: &[&str]) -> String {
        git_line(repository, args).unwrap_or_else(|error| panic!("{error}"))
    }

    fn checked(command: &mut Command) {
        run_checked(command, "test git command").unwrap_or_else(|error| panic!("{error}"));
    }
}
