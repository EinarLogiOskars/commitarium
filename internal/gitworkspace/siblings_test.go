package gitworkspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if containsEnvironment(environment, "GIT_CONFIG_VALUE_0=Authorization: token secret-token") {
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
	manager, root := newTestManager(t, forgejo)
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
	if remotes := testGit(t, api, "remote"); remotes != "" {
		t.Fatalf("a sibling keeps remotes %q", remotes)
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
	if config, err := os.ReadFile(filepath.Join(api, ".git", "config")); err != nil || strings.Contains(string(config), "secret-token") {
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
	if err := manager.Remove(t.Context(), spec.WorkspaceID); err != nil {
		t.Fatalf("remove a checkout that had siblings: %v", err)
	}
}

// A missing branch costs only that sibling, and a link an agent put in the
// siblings' place is replaced, never followed.
func TestManagerSiblingCheckoutsStayInTheCheckout(t *testing.T) {
	repositories := t.TempDir()
	manager, root := newTestManager(t, &localForgejo{repositories: repositories, runner: execRunner{executable: "git"}})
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
