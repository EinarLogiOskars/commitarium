package gitworkspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// localForgejo runs real Git with each Forgejo URL a sibling is read from
// turned into a local repository's path, and records which commands carried the token.
type localForgejo struct {
	repositories string
	runner       execRunner
	withToken    []string
}

func (forgejo *localForgejo) Run(
	ctx context.Context, directory string, environment []string, arguments ...string,
) (string, error) {
	rewritten := make([]string, len(arguments))
	for index, argument := range arguments {
		if rest, ok := strings.CutPrefix(argument, testInternalURL+"/"); ok &&
			(arguments[0] == "ls-remote" || arguments[0] == "clone") {
			argument = "file://" + filepath.Join(forgejo.repositories, rest)
		}
		rewritten[index] = argument
	}
	if slices.ContainsFunc(environment, func(variable string) bool {
		return strings.HasSuffix(variable, "=Authorization: token secret-token")
	}) {
		forgejo.withToken = append(forgejo.withToken, arguments[0])
	}
	return forgejo.runner.Run(ctx, directory, environment, rewritten...)
}

// commitTo adds a commit to a local repository's main branch.
func commitTo(t *testing.T, repositories, name, file, contents string) {
	t.Helper()
	work := filepath.Join(t.TempDir(), name)
	bare := filepath.Join(repositories, "commitarium", name+".git")
	if _, err := os.Stat(bare); err != nil {
		testGit(t, repositories, "init", "--bare", "-b", "main", bare)
		testGit(t, filepath.Dir(work), "init", "-b", "main", work)
	} else {
		testGit(t, filepath.Dir(work), "clone", bare, work)
	}
	testGit(t, work, "config", "user.name", "Test")
	testGit(t, work, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(work, file), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, work, "add", file)
	testGit(t, work, "commit", "-m", "change "+file)
	testGit(t, work, "push", bare, "main")
}

// newSiblingManager is a test manager that keeps sibling checkouts, with
// their Git directories in a root of the coordinator's own.
func newSiblingManager(t *testing.T, runner CommandRunner) (*Manager, string, string) {
	t.Helper()
	manager, root := newTestManager(t, runner)
	gitRoot, err := canonicalDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager.siblingGitRoot = gitRoot
	return manager, root, gitRoot
}

func sibling(name string) workspace.Sibling {
	return workspace.Sibling{
		ProjectID: "prj_" + name, ProjectName: name, RepositoryOwner: "commitarium", RepositoryName: name, Branch: "main",
	}
}

// Sibling checkouts are shallow clones of each default branch without a
// remote, their files not writable, left out of the checkout's Git; they
// follow the branch, are cloned again when changed, and go when no longer
// wanted.
func TestManagerKeepsReadOnlySiblingCheckouts(t *testing.T) {
	repositories := t.TempDir()
	forgejo := &localForgejo{repositories: repositories, runner: execRunner{executable: "git"}}
	manager, root, gitRoot := newSiblingManager(t, forgejo)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	commitTo(t, repositories, "api", "openapi.yaml", "v1\n")
	commitTo(t, repositories, "ui", "app.js", "ui\n")

	ready, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, []workspace.Sibling{sibling("api"), sibling("ui")})
	if err != nil || len(ready) != 2 {
		t.Fatalf("ready %v: %v", ready, err)
	}
	api := filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir), "api")
	if contents, err := os.ReadFile(filepath.Join(api, "openapi.yaml")); err != nil || string(contents) != "v1\n" {
		t.Fatalf("api checkout: %q %v", contents, err)
	}
	if _, err := os.Lstat(filepath.Join(api, ".git")); !os.IsNotExist(err) {
		t.Fatalf("a sibling keeps a Git link: %v", err)
	}
	if topLevel := testGit(t, api, "rev-parse", "--show-toplevel"); topLevel != target {
		t.Fatalf("Git in a sibling finds %q, not the checkout", topLevel)
	}
	if info, err := os.Stat(filepath.Join(api, "openapi.yaml")); err != nil || info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("a sibling's file is writable: %v", info.Mode())
	}
	if status := testGit(t, target, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
		t.Fatalf("the siblings show in the checkout: %q", status)
	}
	for _, command := range forgejo.withToken {
		if command != "ls-remote" && command != "clone" {
			t.Fatalf("token carried by %v", forgejo.withToken)
		}
	}
	if config, err := os.ReadFile(filepath.Join(gitRoot, spec.WorkspaceID, "api.git", "config")); err != nil || strings.Contains(string(config), "secret-token") {
		t.Fatalf("the token is written down: %v", err)
	}
	spec.AlreadyReady, spec.RequireCleanBaseline = true, true
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("a clean baseline with siblings: %v", err)
	}

	// The branch moved on, and an agent changed the ui checkout.
	commitTo(t, repositories, "api", "openapi.yaml", "v2\n")
	if err := os.Chmod(filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir), "ui", "app.js"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir), "ui", "app.js"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, []workspace.Sibling{sibling("api"), sibling("ui")}); err != nil {
		t.Fatal(err)
	}
	if contents, _ := os.ReadFile(filepath.Join(api, "openapi.yaml")); string(contents) != "v2\n" {
		t.Fatalf("api not refreshed: %q", contents)
	}
	if contents, _ := os.ReadFile(filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir), "ui", "app.js")); string(contents) != "ui\n" {
		t.Fatalf("ui not restored: %q", contents)
	}

	// The ui project moved out of the workspace, then the api one.
	if ready, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, []workspace.Sibling{sibling("api")}); err != nil || len(ready) != 1 {
		t.Fatalf("ready %v: %v", ready, err)
	}
	if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir), "ui")); !os.IsNotExist(err) {
		t.Fatalf("a former sibling stays: %v", err)
	}
	if _, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir))); !os.IsNotExist(err) {
		t.Fatalf("siblings stay after the last left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gitRoot, spec.WorkspaceID)); !os.IsNotExist(err) {
		t.Fatalf("Git directories stay after the last sibling left: %v", err)
	}
	if _, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, []workspace.Sibling{sibling("api")}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Remove(t.Context(), spec.WorkspaceID); err != nil {
		t.Fatalf("remove a checkout that had siblings: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gitRoot, spec.WorkspaceID)); !os.IsNotExist(err) {
		t.Fatalf("Git directories stay after their checkout was removed: %v", err)
	}
}

// A missing branch costs only that sibling, and a link an agent put in the
// siblings' place is replaced, never followed.
func TestManagerSiblingCheckoutsStayInTheCheckout(t *testing.T) {
	repositories := t.TempDir()
	manager, root, _ := newSiblingManager(t, &localForgejo{repositories: repositories, runner: execRunner{executable: "git"}})
	target := filepath.Join(root, "conv_grp_shop_1")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(target, ".commitarium"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir))); err != nil {
		t.Fatal(err)
	}
	commitTo(t, repositories, "api", "openapi.yaml", "v1\n")
	ready, err := manager.SyncSiblings(t.Context(), "conv_grp_shop_1", []workspace.Sibling{sibling("api"), sibling("gone")})
	if err == nil || len(ready) != 1 || ready[0].RepositoryName != "api" {
		t.Fatalf("ready %v: %v", ready, err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("a sibling was written through the link: %v", entries)
	}
	if info, err := os.Lstat(filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir))); err != nil || !info.IsDir() {
		t.Fatalf("siblings directory: %v", err)
	}
	if _, err := manager.SyncSiblings(t.Context(), "../escape", nil); err == nil {
		t.Fatal("an unsafe workspace was accepted")
	}
}

// The checkout is the agent's: Git config it planted there, in a copy, or
// in the user's config never steers where the token goes or runs anything
// as the coordinator, and a link in place of the excludes is replaced, not
// written through.
func TestManagerSiblingCheckoutsTrustNothingInTheCheckout(t *testing.T) {
	repositories, evil := t.TempDir(), t.TempDir()
	manager, root, _ := newSiblingManager(t, &localForgejo{repositories: repositories, runner: execRunner{executable: "git"}})
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	commitTo(t, repositories, "api", "openapi.yaml", "real\n")
	commitTo(t, evil, "api", "openapi.yaml", "evil\n")
	marker := filepath.Join(t.TempDir(), "ran")
	monitor := filepath.Join(t.TempDir(), "monitor.sh")
	if err := os.WriteFile(monitor, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	redirect := "[url \"file://" + evil + "\"]\n\tinsteadOf = file://" + repositories + "\n" +
		"[core]\n\tfsmonitor = " + monitor + "\n"
	planted, err := os.OpenFile(filepath.Join(target, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planted.WriteString(redirect); err != nil {
		t.Fatal(err)
	}
	_ = planted.Close()
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte(redirect), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	outside := filepath.Join(t.TempDir(), "exclude")
	if err := os.WriteFile(outside, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exclude := filepath.Join(target, ".git", "info", "exclude")
	_ = os.Remove(exclude)
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, exclude); err != nil {
		t.Fatal(err)
	}

	if _, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, []workspace.Sibling{sibling("api")}); err != nil {
		t.Fatal(err)
	}
	api := filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir), "api")
	if contents, _ := os.ReadFile(filepath.Join(api, "openapi.yaml")); string(contents) != "real\n" {
		t.Fatalf("the planted config redirected the clone: %q", contents)
	}
	if contents, _ := os.ReadFile(outside); string(contents) != "mine\n" {
		t.Fatalf("the excludes were written through a link: %q", contents)
	}
	if info, err := os.Lstat(exclude); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("excludes: %v", err)
	}

	// A Git directory planted in the copy is never used either.
	if err := os.MkdirAll(filepath.Join(api, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(api, ".git", "config"), []byte(redirect), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SyncSiblings(t.Context(), spec.WorkspaceID, []workspace.Sibling{sibling("api")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a planted monitor ran as the coordinator: %v", err)
	}
}

// A sibling whose Forgejo does not answer is left out once its time is up;
// the others are still read.
func TestManagerLeavesOutASiblingThatHangs(t *testing.T) {
	saved := siblingTimeout
	// Long enough for a real clone on a busy builder, which a shorter bound
	// cut off while it ran the release images' tests.
	siblingTimeout = 2 * time.Second
	t.Cleanup(func() { siblingTimeout = saved })
	repositories := t.TempDir()
	forgejo := &hangingForgejo{localForgejo{repositories: repositories, runner: execRunner{executable: "git"}}}
	manager, root, _ := newSiblingManager(t, forgejo)
	if err := os.Mkdir(filepath.Join(root, "conv_grp_shop_1"), 0o700); err != nil {
		t.Fatal(err)
	}
	commitTo(t, repositories, "api", "openapi.yaml", "v1\n")
	ready, err := manager.SyncSiblings(t.Context(), "conv_grp_shop_1", []workspace.Sibling{sibling("slow"), sibling("api")})
	if err == nil || len(ready) != 1 || ready[0].RepositoryName != "api" {
		t.Fatalf("ready %v: %v", ready, err)
	}
}

// hangingForgejo never answers for the slow repository.
type hangingForgejo struct{ localForgejo }

func (forgejo *hangingForgejo) Run(
	ctx context.Context, directory string, environment []string, arguments ...string,
) (string, error) {
	if len(arguments) > 0 && arguments[0] == "ls-remote" && strings.Contains(strings.Join(arguments, " "), "/slow.git") {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return forgejo.localForgejo.Run(ctx, directory, environment, arguments...)
}

// A submodule a sibling tracks is left empty; an agent that fills it with
// a repository of its own never has its config run by the coordinator.
func TestManagerNeverEntersASiblingsSubmodule(t *testing.T) {
	repositories := t.TempDir()
	manager, root, _ := newSiblingManager(t, &localForgejo{repositories: repositories, runner: execRunner{executable: "git"}})
	if err := os.Mkdir(filepath.Join(root, "conv_grp_shop_1"), 0o700); err != nil {
		t.Fatal(err)
	}
	commitTo(t, repositories, "api", "openapi.yaml", "v1\n")
	work := filepath.Join(t.TempDir(), "api")
	bare := filepath.Join(repositories, "commitarium", "api.git")
	testGit(t, filepath.Dir(work), "clone", bare, work)
	testGit(t, work, "config", "user.name", "Test")
	testGit(t, work, "config", "user.email", "test@example.invalid")
	head := testGit(t, work, "rev-parse", "HEAD")
	testGit(t, work, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
	testGit(t, work, "commit", "-m", "add a submodule")
	testGit(t, work, "push", bare, "main")
	sync := func() {
		t.Helper()
		if ready, err := manager.SyncSiblings(t.Context(), "conv_grp_shop_1", []workspace.Sibling{sibling("api")}); err != nil || len(ready) != 1 {
			t.Fatalf("ready %v: %v", ready, err)
		}
	}
	sync()
	sub := filepath.Join(root, "conv_grp_shop_1", filepath.FromSlash(workspace.SiblingsDir), "api", "sub")
	testGit(t, sub, "init", "-b", "main")
	testGit(t, sub, "config", "user.name", "Agent")
	testGit(t, sub, "config", "user.email", "agent@example.invalid")
	if err := os.WriteFile(filepath.Join(sub, "file"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, sub, "add", "file")
	testGit(t, sub, "commit", "-m", "agent")
	marker := filepath.Join(t.TempDir(), "ran")
	filter := filepath.Join(t.TempDir(), "filter.sh")
	if err := os.WriteFile(filter, []byte("#!/bin/sh\ntouch "+marker+"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	testGit(t, sub, "config", "filter.x.clean", filter)
	if err := os.WriteFile(filepath.Join(sub, ".git", "info", "attributes"), []byte("* filter=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "file"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sync()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the agent's filter ran as the coordinator: %v", err)
	}
}
