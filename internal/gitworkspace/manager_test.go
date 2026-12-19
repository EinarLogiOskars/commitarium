package gitworkspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/documents"
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// A checkout's Ready step runs once it is ready, and the project's documents
// it copies in leave the checkout clean for git.
func TestManagerReadiesCheckoutsWithTheProjectsDocuments(t *testing.T) {
	manager, root := newTestManager(t, nil)
	store, err := documents.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), "prj_shop", "spec.md", []byte("# Spec")); err != nil {
		t.Fatal(err)
	}
	readied := 0
	manager.ready = func(ctx context.Context, spec workspace.CheckoutSpec, directory string) error {
		readied++
		return store.CopyInto(ctx, "prj_shop", directory)
	}
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if _, err := os.Stat(filepath.Join(target, documents.Dir, "spec.md")); err != nil || readied != 1 {
		t.Fatalf("readied %d times: %v", readied, err)
	}
	if status := testGit(t, target, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
		t.Fatalf("the documents show as changes: %q", status)
	}
	spec.AlreadyReady, spec.RequireCleanBaseline = true, true
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("a clean baseline with documents: %v", err)
	}
}

const (
	testInternalURL = "http://forgejo:3000"
	testHostURL     = "http://127.0.0.1:3001"
)

func TestManagerAdoptsCleanCheckoutAndPreservesLaterUserChanges(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)

	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if origin := testGit(t, target, "config", "--get", "remote.origin.url"); origin != repositoryURL(testHostURL, spec.RepositoryOwner, spec.RepositoryName) {
		t.Fatalf("unexpected host origin %q", origin)
	}
	if internal := testGit(t, target, "config", "--get", "remote.commitarium.url"); internal != repositoryURL(testInternalURL, spec.RepositoryOwner, spec.RepositoryName) {
		t.Fatalf("unexpected internal remote %q", internal)
	}

	if err := os.WriteFile(filepath.Join(target, "user-edit.txt"), []byte("preserve me\n"), 0o644); err != nil {
		t.Fatalf("write user edit: %v", err)
	}
	spec.AlreadyReady = true
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("reconcile dirty ready checkout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "user-edit.txt")); err != nil {
		t.Fatalf("user edit was not preserved: %v", err)
	}
}

func TestManagerRemovesOnlyExactManagedCheckoutIdempotently(t *testing.T) {
	manager, root := newTestManager(t, nil)
	target := filepath.Join(root, "wsp_delete")
	sibling := filepath.Join(root, "wsp_keep")
	if err := os.MkdirAll(filepath.Join(target, "nested"), 0o700); err != nil {
		t.Fatalf("create target: %v", err)
	}
	if err := os.Mkdir(sibling, 0o700); err != nil {
		t.Fatalf("create sibling: %v", err)
	}
	if err := manager.Remove(t.Context(), "wsp_delete"); err != nil {
		t.Fatalf("remove checkout: %v", err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target still exists: %v", err)
	}
	if _, err := os.Stat(sibling); err != nil {
		t.Fatalf("sibling was changed: %v", err)
	}
	if err := manager.Remove(t.Context(), "wsp_delete"); err != nil {
		t.Fatalf("repeat checkout removal: %v", err)
	}
}

func TestManagerRefusesUnsafeCheckoutRemoval(t *testing.T) {
	manager, root := newTestManager(t, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "wsp_link")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	for _, workspaceID := range []string{"../outside", "wsp_link"} {
		if err := manager.Remove(t.Context(), workspaceID); !errors.Is(err, workspace.ErrCheckoutConflict) {
			t.Fatalf("expected checkout conflict for %q, got %v", workspaceID, err)
		}
	}
}

func TestManagerAllowsReadyCheckoutToAdvanceFromRecordedBase(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.WriteFile(filepath.Join(target, "later.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatalf("write later commit: %v", err)
	}
	testGit(t, target, "add", "later.txt")
	testGit(t, target, "commit", "-m", "later")

	spec.AlreadyReady = true
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("reconcile advanced checkout: %v", err)
	}
}

func TestManagerVerifiesExactCleanPublishedHead(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.WriteFile(filepath.Join(target, "implemented.txt"), []byte("done\n"), 0o644); err != nil {
		t.Fatalf("write implementation: %v", err)
	}
	testGit(t, target, "add", "implemented.txt")
	testGit(t, target, "commit", "-m", "implement feature")
	publishedHead := testGit(t, target, "rev-parse", "HEAD")

	spec.AlreadyReady = true
	spec.ExpectedHeadCommitID = publishedHead
	spec.RequireClean = true
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("verify exact published head: %v", err)
	}
	if err := os.WriteFile(filepath.Join(target, "uncommitted.txt"), []byte("partial\n"), 0o644); err != nil {
		t.Fatalf("write partial change: %v", err)
	}
	if err := manager.Ensure(t.Context(), spec); !errors.Is(err, workspace.ErrCheckoutConflict) {
		t.Fatalf("expected dirty published checkout conflict, got %v", err)
	}
}

func TestManagerVerifiesExactReplanningHeadWithoutCleaningLocalEdits(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.WriteFile(filepath.Join(target, "partial.txt"), []byte("preserve me\n"), 0o644); err != nil {
		t.Fatalf("write partial change: %v", err)
	}
	spec.AlreadyReady = true
	spec.ExpectedHeadCommitID = spec.BaseCommitID
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("verify dirty replanning checkout: %v", err)
	}
	contents, err := os.ReadFile(filepath.Join(target, "partial.txt"))
	if err != nil || string(contents) != "preserve me\n" {
		t.Fatalf("replanning verification changed partial work: %q err=%v", contents, err)
	}
}

func TestManagerAllowsUnpublishedCommitsWhenResumingFromExpectedHead(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.WriteFile(filepath.Join(target, "backend.txt"), []byte("done\n"), 0o644); err != nil {
		t.Fatalf("write local commit: %v", err)
	}
	testGit(t, target, "add", "backend.txt")
	testGit(t, target, "commit", "-m", "backend")
	if err := os.WriteFile(filepath.Join(target, "partial.txt"), []byte("preserve me\n"), 0o644); err != nil {
		t.Fatalf("write partial change: %v", err)
	}

	spec.AlreadyReady = true
	spec.ExpectedHeadCommitID = spec.BaseCommitID
	if err := manager.Ensure(t.Context(), spec); !errors.Is(err, workspace.ErrCheckoutConflict) {
		t.Fatalf("expected exact head check to reject local commits, got %v", err)
	}
	spec.AllowDescendantHead = true
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("verify continuation with local commits: %v", err)
	}
}

func TestManagerRejectsResumedHeadThatDoesNotDescendFromExpectedHead(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.WriteFile(filepath.Join(target, "first.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatalf("write first commit: %v", err)
	}
	testGit(t, target, "add", "first.txt")
	testGit(t, target, "commit", "-m", "first")
	expected := testGit(t, target, "rev-parse", "HEAD")
	// Rewind to the recorded base and diverge: HEAD still contains the base
	// commit but no longer contains the expected head.
	testGit(t, target, "reset", "--hard", spec.BaseCommitID)
	if err := os.WriteFile(filepath.Join(target, "other.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatalf("write divergent commit: %v", err)
	}
	testGit(t, target, "add", "other.txt")
	testGit(t, target, "commit", "-m", "other")

	spec.AlreadyReady = true
	spec.ExpectedHeadCommitID = expected
	spec.AllowDescendantHead = true
	if err := manager.Ensure(t.Context(), spec); !errors.Is(err, workspace.ErrCheckoutConflict) {
		t.Fatalf("expected divergent head conflict, got %v", err)
	}
}

func TestManagerRequiresCleanPlanningBaselineWhenRequested(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.WriteFile(filepath.Join(target, "user-edit.txt"), []byte("preserve me\n"), 0o644); err != nil {
		t.Fatalf("write user edit: %v", err)
	}
	spec.AlreadyReady = true
	spec.RequireCleanBaseline = true
	if err := manager.Ensure(t.Context(), spec); !errors.Is(err, workspace.ErrCheckoutConflict) {
		t.Fatalf("expected %v for dirty planning baseline, got %v", workspace.ErrCheckoutConflict, err)
	}
	contents, err := os.ReadFile(filepath.Join(target, "user-edit.txt"))
	if err != nil || string(contents) != "preserve me\n" {
		t.Fatalf("strict reconciliation changed the user edit: %q err=%v", contents, err)
	}
}

func TestManagerPromotesCleanClarificationCheckoutIdempotently(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	target := filepath.Join(root, spec.WorkspaceID)
	testGit(t, target, "branch", "-m", "main")
	spec.Branch = "main"
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure clarification checkout: %v", err)
	}
	promotion := workspace.CheckoutPromotionSpec{
		WorkspaceID: spec.WorkspaceID, RepositoryOwner: spec.RepositoryOwner,
		RepositoryName: spec.RepositoryName, BaseBranch: "main",
		FeatureBranch: "commitarium/fea_test", BaseCommitID: spec.BaseCommitID,
	}
	if err := manager.Promote(t.Context(), promotion); err != nil {
		t.Fatalf("promote clarification checkout: %v", err)
	}
	if branch := testGit(t, target, "branch", "--show-current"); branch != promotion.FeatureBranch {
		t.Fatalf("promoted branch = %q, want %q", branch, promotion.FeatureBranch)
	}
	if head := testGit(t, target, "rev-parse", "HEAD"); head != promotion.BaseCommitID {
		t.Fatalf("promoted head = %q, want %q", head, promotion.BaseCommitID)
	}
	if err := manager.Promote(t.Context(), promotion); err != nil {
		t.Fatalf("retry promoted checkout: %v", err)
	}
}

func TestManagerRefusesToPromoteDirtyClarificationCheckout(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	target := filepath.Join(root, spec.WorkspaceID)
	testGit(t, target, "branch", "-m", "main")
	spec.Branch = "main"
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure clarification checkout: %v", err)
	}
	partialPath := filepath.Join(target, "partial.txt")
	if err := os.WriteFile(partialPath, []byte("preserve me\n"), 0o644); err != nil {
		t.Fatalf("write partial clarification work: %v", err)
	}
	err := manager.Promote(t.Context(), workspace.CheckoutPromotionSpec{
		WorkspaceID: spec.WorkspaceID, RepositoryOwner: spec.RepositoryOwner,
		RepositoryName: spec.RepositoryName, BaseBranch: "main",
		FeatureBranch: "commitarium/fea_test", BaseCommitID: spec.BaseCommitID,
	})
	if !errors.Is(err, workspace.ErrCheckoutConflict) {
		t.Fatalf("expected dirty checkout conflict, got %v", err)
	}
	if branch := testGit(t, target, "branch", "--show-current"); branch != "main" {
		t.Fatalf("dirty checkout moved to branch %q", branch)
	}
	contents, readErr := os.ReadFile(partialPath)
	if readErr != nil || string(contents) != "preserve me\n" {
		t.Fatalf("promotion changed partial work: %q err=%v", contents, readErr)
	}
}

func TestManagerRejectsAmbiguousCheckoutWithoutChangingIt(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, string, *workspace.CheckoutSpec)
	}{
		{
			name: "dirty before readiness",
			mutate: func(t *testing.T, target string, _ *workspace.CheckoutSpec) {
				if err := os.WriteFile(filepath.Join(target, "partial.txt"), []byte("partial\n"), 0o644); err != nil {
					t.Fatalf("write partial file: %v", err)
				}
			},
		},
		{
			name: "wrong origin",
			mutate: func(t *testing.T, target string, _ *workspace.CheckoutSpec) {
				testGit(t, target, "remote", "set-url", "origin", "http://example.invalid/other.git")
			},
		},
		{
			name: "missing ready directory",
			mutate: func(t *testing.T, target string, spec *workspace.CheckoutSpec) {
				spec.AlreadyReady = true
				if err := os.Rename(target, target+"-moved"); err != nil {
					t.Fatalf("move checkout: %v", err)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, root := newTestManager(t, nil)
			spec := initializeCheckout(t, root)
			target := filepath.Join(root, spec.WorkspaceID)
			test.mutate(t, target, &spec)
			if err := manager.Ensure(t.Context(), spec); !errors.Is(err, workspace.ErrCheckoutConflict) {
				t.Fatalf("expected %v, got %v", workspace.ErrCheckoutConflict, err)
			}
		})
	}
}

func TestManagerPassesCredentialOutsideGitArguments(t *testing.T) {
	runner := &recordingRunner{err: errors.New("expected clone failure")}
	manager, _ := newTestManager(t, runner)
	spec := workspace.CheckoutSpec{
		WorkspaceID: "wsp_fea_test", RepositoryOwner: "owner",
		RepositoryName: "repository", Branch: "commitarium/fea_test",
		BaseCommitID: "0123456789abcdef0123456789abcdef01234567",
	}

	err := manager.Ensure(t.Context(), spec)
	if !errors.Is(err, workspace.ErrCheckoutUnavailable) {
		t.Fatalf("expected %v, got %v", workspace.ErrCheckoutUnavailable, err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("expected one clone command, got %+v", runner.calls)
	}
	call := runner.calls[0]
	if strings.Contains(strings.Join(call.arguments, " "), "secret-token") {
		t.Fatal("Git arguments exposed the token")
	}
	if !containsEnvironment(call.environment, "GIT_CONFIG_VALUE_0=Authorization: token secret-token") {
		t.Fatalf("clone did not receive the ephemeral credential header")
	}
}

func TestNewManagerRejectsUnsafeConfiguration(t *testing.T) {
	root := t.TempDir()
	tokenFile := filepath.Join(root, "token")
	if err := os.WriteFile(tokenFile, []byte("token"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	for _, config := range []Config{
		{},
		{Root: "relative", InternalBaseURL: testInternalURL, HostBaseURL: testHostURL, TokenFile: tokenFile},
		{Root: root, InternalBaseURL: "file:///tmp/forgejo", HostBaseURL: testHostURL, TokenFile: tokenFile},
		{Root: root, InternalBaseURL: testInternalURL, HostBaseURL: "http://user:password@localhost", TokenFile: tokenFile},
	} {
		if _, err := NewManager(config); err == nil {
			t.Fatalf("accepted unsafe configuration %+v", config)
		}
	}
}

type commandCall struct {
	directory   string
	environment []string
	arguments   []string
}

type recordingRunner struct {
	calls []commandCall
	err   error
}

func (runner *recordingRunner) Run(
	_ context.Context,
	directory string,
	environment []string,
	arguments ...string,
) (string, error) {
	runner.calls = append(runner.calls, commandCall{
		directory: directory, environment: append([]string(nil), environment...),
		arguments: append([]string(nil), arguments...),
	})
	return "", runner.err
}

func newTestManager(t *testing.T, runner CommandRunner) (*Manager, string) {
	t.Helper()
	root, err := canonicalDirectory(t.TempDir())
	if err != nil {
		t.Fatalf("canonicalize test root: %v", err)
	}
	tokenFile := filepath.Join(root, "token")
	if err := os.WriteFile(tokenFile, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	manager, err := NewManager(Config{
		Root: root, InternalBaseURL: testInternalURL, HostBaseURL: testHostURL,
		TokenFile: tokenFile, Runner: runner,
	})
	if err != nil {
		t.Fatalf("create manager: %v", err)
	}
	return manager, root
}

func initializeCheckout(t *testing.T, root string) workspace.CheckoutSpec {
	t.Helper()
	spec := workspace.CheckoutSpec{
		WorkspaceID: "wsp_fea_test", RepositoryOwner: "owner",
		RepositoryName: "repository", Branch: "commitarium/fea_test",
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("create checkout: %v", err)
	}
	testGit(t, target, "init", "-b", spec.Branch)
	testGit(t, target, "config", "user.name", "Commitarium Test")
	testGit(t, target, "config", "user.email", "commitarium@example.invalid")
	if err := os.WriteFile(filepath.Join(target, "README.md"), []byte("test\n"), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	testGit(t, target, "add", "README.md")
	testGit(t, target, "commit", "-m", "initial")
	spec.BaseCommitID = testGit(t, target, "rev-parse", "HEAD")
	testGit(
		t, target, "remote", "add", "origin",
		repositoryURL(testInternalURL, spec.RepositoryOwner, spec.RepositoryName),
	)
	return spec
}

func testGit(t *testing.T, directory string, arguments ...string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", arguments...)
	command.Dir = directory
	command.Env = gitEnvironment("")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(arguments, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func containsEnvironment(environment []string, wanted string) bool {
	for _, variable := range environment {
		if variable == wanted {
			return true
		}
	}
	return false
}

func TestManagerReportsWhetherACheckoutContainsACommit(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if contained, err := manager.Contains(t.Context(), spec.WorkspaceID, spec.BaseCommitID); err != nil || !contained {
		t.Fatalf("base commit contained=%t err=%v", contained, err)
	}
	testGit(t, target, "checkout", "-q", "-b", "elsewhere")
	if err := os.WriteFile(filepath.Join(target, "main.txt"), []byte("main moved\n"), 0o644); err != nil {
		t.Fatalf("write main change: %v", err)
	}
	testGit(t, target, "add", "main.txt")
	testGit(t, target, "commit", "-q", "-m", "main moved")
	moved := testGit(t, target, "rev-parse", "HEAD")
	testGit(t, target, "checkout", "-q", spec.Branch)
	if contained, err := manager.Contains(t.Context(), spec.WorkspaceID, moved); err != nil || contained {
		t.Fatalf("unmerged commit contained=%t err=%v", contained, err)
	}
	if contained, err := manager.Contains(t.Context(), spec.WorkspaceID, strings.Repeat("e", 40)); err != nil || contained {
		t.Fatalf("unknown commit contained=%t err=%v", contained, err)
	}
	testGit(t, target, "merge", "-q", "--no-edit", moved)
	if contained, err := manager.Contains(t.Context(), spec.WorkspaceID, moved); err != nil || !contained {
		t.Fatalf("merged commit contained=%t err=%v", contained, err)
	}
}

// The assistant's read-only checkout moves to a newer commit of its branch
// without Git running in it: what the turns kept under .commitarium stays,
// and a hook the checkout holds never runs.
func TestManagerAdvancesAReadOnlyCheckoutWithoutRunningGitInIt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	bare := filepath.Join(t.TempDir(), "remote.git")
	testGit(t, root, "clone", "-q", "--bare", target, bare)
	work := filepath.Join(t.TempDir(), "work")
	testGit(t, root, "clone", "-q", "--branch", spec.Branch, bare, work)
	testGit(t, work, "config", "user.name", "Commitarium Test")
	testGit(t, work, "config", "user.email", "commitarium@example.invalid")
	if err := os.WriteFile(filepath.Join(work, "merged.txt"), []byte("merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, work, "add", "merged.txt")
	testGit(t, work, "commit", "-q", "-m", "merged work")
	testGit(t, work, "push", "-q", "origin", "HEAD:"+spec.Branch)
	latest := testGit(t, work, "rev-parse", "HEAD")
	gitconfig := "[url \"" + bare + "\"]\n\tinsteadOf = " +
		repositoryURL(testInternalURL, spec.RepositoryOwner, spec.RepositoryName) + "\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(gitconfig), 0o644); err != nil {
		t.Fatal(err)
	}
	attached := filepath.Join(target, ".commitarium", "documents", "spec.pdf")
	if err := os.MkdirAll(filepath.Dir(attached), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attached, []byte("attachment\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(t.TempDir(), "hook-ran")
	hook := filepath.Join(target, ".git", "hooks", "reference-transaction")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	moved := spec
	moved.BaseCommitID = latest
	if err := manager.Advance(t.Context(), moved); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if head := testGit(t, target, "rev-parse", "HEAD"); head != latest {
		t.Fatalf("HEAD = %s, want %s", head, latest)
	}
	for _, path := range []string{filepath.Join(target, "merged.txt"), attached} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("a hook in the checkout ran")
	}
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Fatalf("the former checkout is left: %v", err)
	}
	// At that commit already: nothing to do, even with the remote gone.
	if err := os.RemoveAll(bare); err != nil {
		t.Fatal(err)
	}
	if err := manager.Advance(t.Context(), moved); err != nil {
		t.Fatalf("advance again: %v", err)
	}
	missing := spec
	missing.WorkspaceID = "wsp_missing"
	if err := manager.Advance(t.Context(), missing); err == nil {
		t.Fatal("advanced a checkout that is not there")
	}
}

// A swap cut off between its two renames is put back by the next Advance.
func TestManagerRestoresAnInterruptedSwap(t *testing.T) {
	manager, root := newTestManager(t, nil)
	spec := initializeCheckout(t, root)
	if err := manager.Ensure(t.Context(), spec); err != nil {
		t.Fatalf("ensure new checkout: %v", err)
	}
	target := filepath.Join(root, spec.WorkspaceID)
	if err := os.MkdirAll(filepath.Join(target+".next", ".commitarium", "documents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target+".next", ".commitarium", "documents", "spec.pdf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, target+".old"); err != nil {
		t.Fatal(err)
	}
	restoreSwap(target, target+".next", target+".old")
	if head := testGit(t, target, "rev-parse", "HEAD"); head != spec.BaseCommitID {
		t.Fatalf("HEAD = %s", head)
	}
	if _, err := os.Stat(filepath.Join(target, ".commitarium", "documents", "spec.pdf")); err != nil {
		t.Fatalf("kept files: %v", err)
	}
	for _, left := range []string{target + ".next", target + ".old"} {
		if _, err := os.Lstat(left); !os.IsNotExist(err) {
			t.Fatalf("%s is left: %v", left, err)
		}
	}
}
