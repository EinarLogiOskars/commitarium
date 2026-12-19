package gitworkspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

const maxGitOutputBytes = 64 * 1024

var safeWorkspaceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type Config struct {
	Root            string
	InternalBaseURL string
	HostBaseURL     string
	TokenFile       string
	GitExecutable   string
	Runner          CommandRunner
	// Ready, when set, runs on each checkout Ensure leaves ready, as when the
	// project's documents are copied in (internal/documents). Its failure is
	// logged; the checkout stays usable.
	Ready func(ctx context.Context, spec workspace.CheckoutSpec, directory string) error
	// SiblingGitRoot, when set, keeps the Git directories of the sibling
	// checkouts (siblings.go). No worker may mount it: the coordinator
	// trusts what is in it. Without it there are no sibling checkouts.
	SiblingGitRoot string
}

type CommandRunner interface {
	Run(
		ctx context.Context,
		directory string,
		environment []string,
		arguments ...string,
	) (string, error)
}

type Manager struct {
	root            string
	internalBaseURL string
	hostBaseURL     string
	tokenFile       string
	runner          CommandRunner
	ready           func(ctx context.Context, spec workspace.CheckoutSpec, directory string) error
	siblingGitRoot  string
	// advanced is the commit Advance last put each read-only checkout at.
	advanced sync.Map
}

func NewManager(config Config) (*Manager, error) {
	root, err := canonicalDirectory(config.Root)
	if err != nil {
		return nil, fmt.Errorf("workspace root: %w", err)
	}
	internalBaseURL, err := normalizeBaseURL(config.InternalBaseURL)
	if err != nil {
		return nil, fmt.Errorf("internal Forgejo URL: %w", err)
	}
	hostBaseURL, err := normalizeBaseURL(config.HostBaseURL)
	if err != nil {
		return nil, fmt.Errorf("host Forgejo URL: %w", err)
	}
	tokenFile := strings.TrimSpace(config.TokenFile)
	if tokenFile == "" {
		return nil, errors.New("Forgejo token file is required")
	}
	runner := config.Runner
	if runner == nil {
		executable := strings.TrimSpace(config.GitExecutable)
		if executable == "" {
			executable = "git"
		}
		runner = execRunner{executable: executable}
	}
	siblingGitRoot := ""
	if strings.TrimSpace(config.SiblingGitRoot) != "" {
		if err := os.MkdirAll(config.SiblingGitRoot, 0o700); err != nil {
			return nil, fmt.Errorf("sibling Git root: %w", err)
		}
		if siblingGitRoot, err = canonicalDirectory(config.SiblingGitRoot); err != nil {
			return nil, fmt.Errorf("sibling Git root: %w", err)
		}
		if relative, err := filepath.Rel(root, siblingGitRoot); err == nil && (relative == "." || filepath.IsLocal(relative)) {
			return nil, errors.New("sibling Git root must be outside the workspace root, where workers write")
		}
	}
	return &Manager{
		siblingGitRoot: siblingGitRoot,
		root:           root, internalBaseURL: internalBaseURL, hostBaseURL: hostBaseURL,
		tokenFile: tokenFile, runner: runner, ready: config.Ready,
	}, nil
}

func (manager *Manager) Ensure(ctx context.Context, spec workspace.CheckoutSpec) error {
	if err := spec.Validate(); err != nil {
		return fmt.Errorf("%w: %v", workspace.ErrCheckoutConflict, err)
	}
	if !safeWorkspaceID.MatchString(spec.WorkspaceID) ||
		strings.Contains(spec.RepositoryOwner, "/") || strings.Contains(spec.RepositoryName, "/") {
		return fmt.Errorf("%w: workspace or repository identity is unsafe", workspace.ErrCheckoutConflict)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target := filepath.Join(manager.root, spec.WorkspaceID)
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if spec.AlreadyReady {
			return fmt.Errorf("%w: recorded checkout directory is missing", workspace.ErrCheckoutConflict)
		}
		if err := manager.clone(ctx, spec, target); err != nil {
			return err
		}
	case err != nil:
		return fmt.Errorf("%w: checkout directory cannot be inspected", workspace.ErrCheckoutUnavailable)
	case info.Mode()&os.ModeSymlink != 0 || !info.IsDir():
		return fmt.Errorf("%w: checkout path is not an ordinary directory", workspace.ErrCheckoutConflict)
	}
	if err := manager.reconcile(ctx, spec, target); err != nil {
		return err
	}
	if manager.ready != nil {
		if err := manager.ready(ctx, spec, target); err != nil {
			log.Printf("prepare checkout %s: %v", spec.WorkspaceID, err)
		}
	}
	return nil
}

// Advance brings a read-only checkout, the assistant's, to a newer commit of
// its branch. Git never runs in the checkout, whose config and hooks its
// reader could have written: a new one is cloned beside it, what the turns
// kept in its .commitarium directory (documents, attachments, sibling
// copies) moves across, and the two are swapped. On any failure the
// checkout stays as it was. A checkout already at the commit is left alone.
func (manager *Manager) Advance(ctx context.Context, spec workspace.CheckoutSpec) error {
	if err := spec.Validate(); err != nil {
		return fmt.Errorf("%w: %v", workspace.ErrCheckoutConflict, err)
	}
	if !safeWorkspaceID.MatchString(spec.WorkspaceID) ||
		strings.Contains(spec.RepositoryOwner, "/") || strings.Contains(spec.RepositoryName, "/") {
		return fmt.Errorf("%w: workspace or repository identity is unsafe", workspace.ErrCheckoutConflict)
	}
	if at, ok := manager.advanced.Load(spec.WorkspaceID); ok && at == spec.BaseCommitID {
		return nil
	}
	target := filepath.Join(manager.root, spec.WorkspaceID)
	next, old := target+".next", target+".old"
	restoreSwap(target, next, old)
	if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: checkout directory is missing", workspace.ErrCheckoutConflict)
	}
	_ = os.RemoveAll(next)
	_ = os.RemoveAll(old)
	if err := manager.clone(ctx, spec, next); err != nil {
		_ = os.RemoveAll(next)
		return err
	}
	if err := manager.reconcile(ctx, spec, next); err != nil {
		_ = os.RemoveAll(next)
		return err
	}
	kept := filepath.Join(target, ".commitarium")
	if info, err := os.Lstat(kept); err == nil && info.IsDir() {
		_ = os.RemoveAll(filepath.Join(next, ".commitarium"))
		if err := os.Rename(kept, filepath.Join(next, ".commitarium")); err != nil {
			_ = os.RemoveAll(next)
			return fmt.Errorf("%w: the checkout's own files cannot be moved", workspace.ErrCheckoutUnavailable)
		}
	}
	if err := os.Rename(target, old); err != nil {
		_ = os.Rename(filepath.Join(next, ".commitarium"), kept)
		_ = os.RemoveAll(next)
		return fmt.Errorf("%w: the checkout cannot be replaced", workspace.ErrCheckoutUnavailable)
	}
	if err := os.Rename(next, target); err != nil {
		// Left as it is when this fails too: the next Advance puts it back.
		restoreSwap(target, next, old)
		return fmt.Errorf("%w: the checkout cannot be replaced", workspace.ErrCheckoutUnavailable)
	}
	_ = os.RemoveAll(old)
	manager.advanced.Store(spec.WorkspaceID, spec.BaseCommitID)
	if manager.ready != nil {
		if err := manager.ready(ctx, spec, target); err != nil {
			log.Printf("prepare checkout %s: %v", spec.WorkspaceID, err)
		}
	}
	return nil
}

// restoreSwap puts back a checkout an interrupted Advance left in its .old
// directory, with what the turns kept, which may be in .next.
func restoreSwap(target, next, old string) {
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return
	}
	if info, err := os.Lstat(old); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return
	}
	if os.Rename(old, target) != nil {
		return
	}
	kept := filepath.Join(next, ".commitarium")
	if info, err := os.Lstat(kept); err == nil && info.IsDir() {
		if _, err := os.Lstat(filepath.Join(target, ".commitarium")); errors.Is(err, os.ErrNotExist) {
			_ = os.Rename(kept, filepath.Join(target, ".commitarium"))
		}
	}
	_ = os.RemoveAll(next)
}

// Contains reports whether a checkout's HEAD already contains a commit. A
// commit the checkout has not fetched is not contained.
func (manager *Manager) Contains(ctx context.Context, workspaceID string, commitID string) (bool, error) {
	if !safeWorkspaceID.MatchString(workspaceID) || !workspace.ValidCommitID(commitID) {
		return false, fmt.Errorf("%w: workspace or commit identity is unsafe", workspace.ErrCheckoutConflict)
	}
	target := filepath.Join(manager.root, workspaceID)
	if info, err := os.Lstat(target); err != nil || !info.IsDir() {
		return false, fmt.Errorf("%w: checkout directory is missing", workspace.ErrCheckoutConflict)
	}
	if _, err := manager.runner.Run(ctx, target, gitEnvironment(""), "cat-file", "-e", commitID+"^{commit}"); err != nil {
		return false, nil
	}
	if _, err := manager.runner.Run(ctx, target, gitEnvironment(""), "merge-base", "--is-ancestor", commitID, "HEAD"); err != nil {
		return false, nil
	}
	return true, nil
}

// Remove deletes one exact managed checkout without running Git or resolving
// any branch. It is safe to repeat after a partial work-order deletion.
func (manager *Manager) Remove(ctx context.Context, workspaceID string) error {
	if !safeWorkspaceID.MatchString(workspaceID) {
		return fmt.Errorf("%w: workspace identity is unsafe", workspace.ErrCheckoutConflict)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target := filepath.Join(manager.root, workspaceID)
	if filepath.Dir(target) != manager.root || target == manager.root {
		return fmt.Errorf("%w: checkout path is outside the managed root", workspace.ErrCheckoutConflict)
	}
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%w: checkout directory cannot be inspected", workspace.ErrCheckoutUnavailable)
	case info.Mode()&os.ModeSymlink != 0 || !info.IsDir():
		return fmt.Errorf("%w: checkout path is not an ordinary directory", workspace.ErrCheckoutConflict)
	}
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("%w: checkout directory cannot be removed", workspace.ErrCheckoutUnavailable)
	}
	if manager.siblingGitRoot != "" {
		return removeGitRoot(filepath.Join(manager.siblingGitRoot, workspaceID))
	}
	return nil
}

// Promote moves a clean clarification checkout from the pinned default branch
// onto its feature branch. It also accepts the already-promoted state so a
// coordinator crash after Git switched branches can be retried safely.
func (manager *Manager) Promote(
	ctx context.Context,
	spec workspace.CheckoutPromotionSpec,
) error {
	if err := spec.Validate(); err != nil {
		return fmt.Errorf("%w: %v", workspace.ErrCheckoutConflict, err)
	}
	if !safeWorkspaceID.MatchString(spec.WorkspaceID) ||
		strings.Contains(spec.RepositoryOwner, "/") || strings.Contains(spec.RepositoryName, "/") {
		return fmt.Errorf("%w: workspace or repository identity is unsafe", workspace.ErrCheckoutConflict)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	target := filepath.Join(manager.root, spec.WorkspaceID)
	canonicalTarget, err := canonicalDirectory(target)
	if err != nil || canonicalTarget != target {
		return fmt.Errorf("%w: checkout directory resolves outside its assigned path", workspace.ErrCheckoutConflict)
	}
	run := func(arguments ...string) (string, error) {
		return manager.runner.Run(ctx, target, gitEnvironment(""), arguments...)
	}
	currentBranch, err := run("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return manager.localConflict(ctx, "checkout branch is unavailable")
	}
	final := workspace.CheckoutSpec{
		WorkspaceID: spec.WorkspaceID, RepositoryOwner: spec.RepositoryOwner,
		RepositoryName: spec.RepositoryName, Branch: spec.FeatureBranch,
		BaseCommitID: spec.BaseCommitID, AlreadyReady: true,
		RequireCleanBaseline: true,
	}
	if currentBranch == spec.FeatureBranch {
		return manager.reconcile(ctx, final, target)
	}
	if currentBranch != spec.BaseBranch {
		return manager.localConflict(ctx, "checkout is not on its pinned base or feature branch")
	}
	baseline := workspace.CheckoutSpec{
		WorkspaceID: spec.WorkspaceID, RepositoryOwner: spec.RepositoryOwner,
		RepositoryName: spec.RepositoryName, Branch: spec.BaseBranch,
		BaseCommitID: spec.BaseCommitID, AlreadyReady: true,
		RequireCleanBaseline: true,
	}
	if err := manager.reconcile(ctx, baseline, target); err != nil {
		return err
	}
	localRef := "refs/heads/" + spec.FeatureBranch
	_, localBranchErr := run("show-ref", "--verify", "--quiet", "--", localRef)
	switch localBranchErr {
	case nil:
		commitID, resolveErr := run("rev-parse", localRef)
		if resolveErr != nil || commitID != spec.BaseCommitID {
			return manager.localConflict(ctx, "existing local feature branch has an unexpected commit")
		}
		_, err = run("switch", "--", spec.FeatureBranch)
	default:
		var exitError interface{ ExitCode() int }
		if !errors.As(localBranchErr, &exitError) || exitError.ExitCode() != 1 {
			return manager.localUnavailable(ctx, "Git could not inspect the local feature branch")
		}
		_, err = run("switch", "--create", spec.FeatureBranch, "--", spec.BaseCommitID)
	}
	if err != nil {
		return manager.localUnavailable(ctx, "Git could not enter the feature branch")
	}
	return manager.reconcile(ctx, final, target)
}

func (manager *Manager) clone(
	ctx context.Context,
	spec workspace.CheckoutSpec,
	target string,
) error {
	token, err := manager.token()
	if err != nil {
		return err
	}
	internalURL := repositoryURL(
		manager.internalBaseURL, spec.RepositoryOwner, spec.RepositoryName,
	)
	environment := gitEnvironment(token)
	_, err = manager.runner.Run(
		ctx,
		manager.root,
		environment,
		"clone", "--branch", spec.Branch, "--single-branch", "--no-tags",
		"--", internalURL, target,
	)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: Git could not clone the feature branch", workspace.ErrCheckoutUnavailable)
	}
	return nil
}

func (manager *Manager) reconcile(
	ctx context.Context,
	spec workspace.CheckoutSpec,
	target string,
) error {
	canonicalTarget, err := canonicalDirectory(target)
	if err != nil || canonicalTarget != target {
		return fmt.Errorf("%w: checkout directory resolves outside its assigned path", workspace.ErrCheckoutConflict)
	}
	run := func(arguments ...string) (string, error) {
		return manager.runner.Run(ctx, target, gitEnvironment(""), arguments...)
	}
	topLevel, err := run("rev-parse", "--show-toplevel")
	if err != nil {
		return manager.localConflict(ctx, "checkout is not a complete Git working tree")
	}
	canonicalTopLevel, err := canonicalDirectory(topLevel)
	if err != nil || canonicalTopLevel != target {
		return fmt.Errorf("%w: Git working tree has an unexpected root", workspace.ErrCheckoutConflict)
	}
	branch, err := run("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || branch != spec.Branch {
		found := "a detached HEAD"
		if err == nil {
			found = "branch " + branch
		}
		return manager.agentConflict(ctx, fmt.Sprintf(
			"the checkout must be on its feature branch %s but is on %s; switch back with 'git switch %s' "+
				"and bring any commits made elsewhere onto it", spec.Branch, found, spec.Branch))
	}
	head, err := run("rev-parse", "HEAD")
	if err != nil {
		return manager.localConflict(ctx, "checkout HEAD is unavailable")
	}

	internalURL := repositoryURL(
		manager.internalBaseURL, spec.RepositoryOwner, spec.RepositoryName,
	)
	hostURL := repositoryURL(manager.hostBaseURL, spec.RepositoryOwner, spec.RepositoryName)
	origin, originExists, err := readRemote(run, "origin")
	if err != nil || !originExists || (origin != internalURL && origin != hostURL) {
		return manager.localConflict(ctx, "checkout origin points to an unexpected repository")
	}
	internalRemote, internalRemoteExists, err := readRemote(run, "commitarium")
	if err != nil || (internalRemoteExists && internalRemote != internalURL) {
		return manager.localConflict(ctx, "checkout internal remote is inconsistent")
	}

	if spec.AlreadyReady {
		if origin != hostURL || !internalRemoteExists {
			return manager.localConflict(ctx, "ready checkout remotes were changed")
		}
		if spec.RequireCleanBaseline && head != spec.BaseCommitID {
			return manager.localConflict(ctx, "checkout HEAD moved after the planning baseline was recorded")
		}
		if head != spec.BaseCommitID {
			if _, err := run("merge-base", "--is-ancestor", spec.BaseCommitID, head); err != nil {
				return manager.agentConflict(ctx, fmt.Sprintf(
					"the checkout's HEAD %s no longer contains its base commit %s, so history was rewritten "+
						"(a rebase or reset); bring the base commit back into the branch without rewriting "+
						"published commits", head, spec.BaseCommitID))
			}
		}
		if spec.ExpectedHeadCommitID != "" && head != spec.ExpectedHeadCommitID {
			if !spec.AllowDescendantHead {
				return manager.agentConflict(ctx, fmt.Sprintf(
					"the result reports commit %s but the checkout's HEAD is %s; report the HEAD you "+
						"pushed in commit_id, or check out and push the commit you meant",
					spec.ExpectedHeadCommitID, head))
			}
			if _, err := run("merge-base", "--is-ancestor", spec.ExpectedHeadCommitID, head); err != nil {
				return manager.agentConflict(ctx, fmt.Sprintf(
					"the checkout's HEAD %s does not descend from commit %s; build on that commit "+
						"instead of replacing it", head, spec.ExpectedHeadCommitID))
			}
		}
		if spec.RequireCleanBaseline || spec.RequireClean {
			status, err := run("status", "--porcelain=v1", "--untracked-files=all")
			if err != nil {
				return manager.localConflict(ctx, "checkout status is unavailable")
			}
			status = withoutSeeded(target, status)
			if status != "" {
				return manager.agentConflict(ctx, "the checkout must be clean at the reported commit but has "+
					"uncommitted changes ("+changedPaths(status)+"); commit what belongs to the work and "+
					"remove the rest, push, and report the new HEAD")
			}
		}
		// Deliberately do not reject a dirty ready checkout: it may contain
		// first-class user edits that the next agent turn must reconcile.
		return nil
	}

	if head != spec.BaseCommitID {
		return manager.localConflict(ctx, "new checkout does not match its recorded base commit")
	}
	status, err := run("status", "--porcelain=v1", "--untracked-files=all")
	if err != nil || status != "" {
		return manager.localConflict(ctx, "new checkout is incomplete or already modified")
	}
	if origin != hostURL {
		if _, err := run("remote", "set-url", "origin", hostURL); err != nil {
			return manager.localUnavailable(ctx, "Git could not configure the host remote")
		}
	}
	if !internalRemoteExists {
		if _, err := run("remote", "add", "commitarium", internalURL); err != nil {
			return manager.localUnavailable(ctx, "Git could not configure the agent remote")
		}
	}
	return nil
}

func (manager *Manager) localConflict(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", workspace.ErrCheckoutConflict, message)
}

// agentConflict is a checkout the agent left in another state than its turn
// reported, which its next turn can put right.
func (manager *Manager) agentConflict(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", workspace.ErrCheckoutNotAsReported, message)
}

// changedPaths names up to five paths from git status --porcelain output.
func changedPaths(status string) string {
	lines := strings.Split(strings.TrimSpace(status), "\n")
	paths := make([]string, 0, 5)
	for _, line := range lines {
		if len(paths) == 5 {
			break
		}
		if len(line) > 3 {
			paths = append(paths, strings.TrimSpace(line[3:]))
		}
	}
	text := strings.Join(paths, ", ")
	if len(lines) > len(paths) {
		text += fmt.Sprintf(" and %d more", len(lines)-len(paths))
	}
	return text
}

func (manager *Manager) localUnavailable(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", workspace.ErrCheckoutUnavailable, message)
}

func readRemote(
	run func(...string) (string, error),
	name string,
) (string, bool, error) {
	value, err := run("config", "--get", "remote."+name+".url")
	if err == nil {
		return value, true, nil
	}
	var exitError interface{ ExitCode() int }
	if errors.As(err, &exitError) && exitError.ExitCode() == 1 {
		return "", false, nil
	}
	return "", false, err
}

func normalizeBaseURL(value string) (string, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("must be an absolute HTTP URL without credentials, query, or fragment")
	}
	return value, nil
}

func repositoryURL(baseURL, owner, repository string) string {
	return baseURL + "/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + ".git"
}

func canonicalDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("path must be absolute")
	}
	canonical, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("path is not a directory")
	}
	return canonical, nil
}

func gitEnvironment(token string) []string {
	environment := make([]string, 0, len(os.Environ())+4)
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if name == "GIT_TERMINAL_PROMPT" || strings.HasPrefix(name, "GIT_CONFIG_") {
			continue
		}
		environment = append(environment, variable)
	}
	environment = append(environment, "GIT_TERMINAL_PROMPT=0")
	if token != "" {
		environment = append(
			environment,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: token "+token,
		)
	}
	return environment
}

type execRunner struct {
	executable string
}

func (runner execRunner) Run(
	ctx context.Context,
	directory string,
	environment []string,
	arguments ...string,
) (string, error) {
	command := exec.CommandContext(ctx, runner.executable, arguments...)
	command.Dir = directory
	if environment != nil {
		command.Env = environment
	}
	output := &boundedBuffer{remaining: maxGitOutputBytes}
	command.Stdout = output
	command.Stderr = output
	err := command.Run()
	return strings.TrimSpace(output.String()), err
}

type boundedBuffer struct {
	buffer    bytes.Buffer
	remaining int
}

func (buffer *boundedBuffer) Write(value []byte) (int, error) {
	written := len(value)
	if buffer.remaining > 0 {
		kept := value
		if len(kept) > buffer.remaining {
			kept = kept[:buffer.remaining]
		}
		_, _ = buffer.buffer.Write(kept)
		buffer.remaining -= len(kept)
	}
	return written, nil
}

func (buffer *boundedBuffer) String() string {
	return buffer.buffer.String()
}
