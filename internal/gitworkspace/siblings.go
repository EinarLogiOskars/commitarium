package gitworkspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// Sibling checkouts (workspace.Siblings) are shallow clones of each sibling
// project's default branch in a checkout's workspace.SiblingsDir. They are
// read-only in practice: the copy holds no Git directory, so nothing in it
// can be pushed, its files are not writable, and the checkout's Git leaves
// the directory out, so it is never committed with the project's own work.
//
// The checkout is the agent's to write, so the coordinator never runs Git
// in it or reads any Git config an agent could have written: each clone's
// Git directory is kept in the coordinator's own SiblingGitRoot, which no
// worker mounts, and Git runs from there, without the system's or the
// user's config, with the work tree named outright. The token reaches Git
// only through its environment and is never written down.

// siblingTimeout bounds one sibling's refresh, and siblingsTimeout all of a
// turn's, so a Forgejo that hangs cannot hold up the turn: a sibling that
// runs out of time is left out.
var (
	siblingTimeout  = 45 * time.Second
	siblingsTimeout = 2 * time.Minute
)

// SyncSiblings brings a checkout's sibling checkouts to siblings: those no
// longer wanted are removed, and each wanted one is cloned again when its
// default branch moved on or it was changed. It answers the siblings that
// are ready; one that failed is left out, with why in the error.
func (manager *Manager) SyncSiblings(
	ctx context.Context, workspaceID string, siblings []workspace.Sibling,
) ([]workspace.Sibling, error) {
	if !safeWorkspaceID.MatchString(workspaceID) {
		return nil, fmt.Errorf("%w: workspace identity is unsafe", workspace.ErrCheckoutConflict)
	}
	gitRoot := ""
	if manager.siblingGitRoot != "" {
		gitRoot = filepath.Join(manager.siblingGitRoot, workspaceID)
	}
	target := filepath.Join(manager.root, workspaceID)
	info, err := os.Lstat(target)
	if len(siblings) == 0 && errors.Is(err, os.ErrNotExist) {
		return nil, removeGitRoot(gitRoot)
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: checkout directory is missing", workspace.ErrCheckoutUnavailable)
	}
	checkout, err := os.OpenRoot(target)
	if err != nil {
		return nil, fmt.Errorf("%w: checkout directory cannot be opened", workspace.ErrCheckoutUnavailable)
	}
	defer func() { _ = checkout.Close() }()
	if len(siblings) == 0 {
		return nil, errors.Join(removeSiblingsDir(checkout), removeGitRoot(gitRoot))
	}
	if gitRoot == "" {
		return nil, fmt.Errorf("%w: sibling checkouts have no private Git root", workspace.ErrCheckoutUnavailable)
	}
	if err := ordinaryDirectories(checkout, workspace.SiblingsDir); err != nil {
		return nil, err
	}
	if err := excludeSiblings(checkout); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(gitRoot, 0o700); err != nil {
		return nil, fmt.Errorf("%w: sibling Git directories cannot be made", workspace.ErrCheckoutUnavailable)
	}
	wanted := func(name string) bool {
		return slices.ContainsFunc(siblings, func(sibling workspace.Sibling) bool {
			return sibling.RepositoryName == name
		})
	}
	if err := removeUnwanted(checkout, workspace.SiblingsDir, wanted); err != nil {
		return nil, err
	}
	if entries, err := os.ReadDir(gitRoot); err == nil {
		for _, entry := range entries {
			if !wanted(strings.TrimSuffix(entry.Name(), ".git")) {
				_ = os.RemoveAll(filepath.Join(gitRoot, entry.Name()))
			}
		}
	}
	token, err := manager.token()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, siblingsTimeout)
	defer cancel()
	ready := make([]workspace.Sibling, 0, len(siblings))
	var failed []error
	for _, sibling := range siblings {
		if strings.Contains(sibling.RepositoryOwner, "/") || strings.Contains(sibling.RepositoryName, "/") ||
			!safeWorkspaceID.MatchString(sibling.RepositoryName) {
			failed = append(failed, fmt.Errorf("sibling %s: repository identity is unsafe", sibling.ProjectID))
			continue
		}
		if err := ctx.Err(); err != nil {
			failed = append(failed, fmt.Errorf("sibling %s: %w", sibling.ProjectID, err))
			continue
		}
		siblingCtx, cancelSibling := context.WithTimeout(ctx, siblingTimeout)
		err := manager.syncSibling(siblingCtx, token, checkout, gitRoot, sibling)
		cancelSibling()
		if err != nil {
			failed = append(failed, fmt.Errorf("sibling %s: %w", sibling.ProjectID, err))
			continue
		}
		ready = append(ready, sibling)
	}
	return ready, errors.Join(failed...)
}

// syncSibling keeps a sibling checkout that is still at its branch's head
// and untouched, and clones it again otherwise.
func (manager *Manager) syncSibling(
	ctx context.Context, token string, checkout *os.Root, gitRoot string, sibling workspace.Sibling,
) error {
	url := repositoryURL(manager.internalBaseURL, sibling.RepositoryOwner, sibling.RepositoryName)
	head, err := manager.runner.Run(ctx, gitRoot, siblingEnvironment(gitRoot, token),
		"ls-remote", "--", url, "refs/heads/"+sibling.Branch)
	if err != nil {
		return errors.New("Git could not read its default branch")
	}
	latest, _, _ := strings.Cut(head, "\t")
	if !workspace.ValidCommitID(latest) {
		return errors.New("its default branch was not found")
	}
	relative := path.Join(workspace.SiblingsDir, sibling.RepositoryName)
	work := filepath.Join(checkout.Name(), filepath.FromSlash(relative))
	gitDirectory := filepath.Join(gitRoot, sibling.RepositoryName+".git")
	if manager.siblingCurrent(ctx, checkout, relative, work, gitRoot, gitDirectory, latest) {
		return nil
	}
	if err := checkout.RemoveAll(relative); err != nil {
		return errors.New("its former checkout cannot be removed")
	}
	if err := os.RemoveAll(gitDirectory); err != nil {
		return errors.New("its former Git directory cannot be removed")
	}
	if _, err := manager.runner.Run(ctx, gitRoot, siblingEnvironment(gitRoot, token),
		"clone", "--separate-git-dir="+gitDirectory, "--depth", "1", "--branch", sibling.Branch,
		"--single-branch", "--no-tags", "--no-recurse-submodules", "--", url, work); err != nil {
		_ = checkout.RemoveAll(relative)
		_ = os.RemoveAll(gitDirectory)
		return errors.New("Git could not clone it")
	}
	// The copy keeps no link to its Git directory: an agent's Git in it
	// finds only the enclosing checkout, which leaves it out.
	if err := checkout.Remove(path.Join(relative, ".git")); err != nil {
		_ = checkout.RemoveAll(relative)
		_ = os.RemoveAll(gitDirectory)
		return errors.New("its Git link cannot be removed")
	}
	return readOnlyFiles(checkout, relative)
}

// siblingCurrent reports whether the sibling's copy is as it was cloned at
// latest. Git reads only the Git directory the coordinator keeps, and no
// hook or monitor runs.
func (manager *Manager) siblingCurrent(
	ctx context.Context, checkout *os.Root, relative, work, gitRoot, gitDirectory, latest string,
) bool {
	if info, err := checkout.Lstat(relative); err != nil || !info.IsDir() {
		return false
	}
	if info, err := os.Lstat(gitDirectory); err != nil || !info.IsDir() {
		return false
	}
	run := func(arguments ...string) (string, error) {
		return manager.runner.Run(ctx, gitRoot, siblingEnvironment(gitRoot, ""), append([]string{
			"--git-dir=" + gitDirectory, "--work-tree=" + work, "-c", "protocol.allow=never",
		}, arguments...)...)
	}
	if head, err := run("rev-parse", "HEAD"); err != nil || head != latest {
		return false
	}
	// A submodule's directory is the agent's to fill with a repository of
	// its own, whose config Git would use if status went into it.
	status, err := run("status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=all")
	return err == nil && status == ""
}

// siblingEnvironment is Git's environment for sibling checkouts: none of
// the process's own Git settings, no system or user config, no looking for
// a repository above directory, no hook, monitor or submodule, and the
// token, when given, as a header.
func siblingEnvironment(directory, token string) []string {
	environment := make([]string, 0, len(os.Environ())+8)
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "GIT_") {
			environment = append(environment, variable)
		}
	}
	environment = append(environment,
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CEILING_DIRECTORIES="+directory,
	)
	settings := [][2]string{
		{"core.fsmonitor", "false"}, {"core.hooksPath", os.DevNull},
		{"submodule.recurse", "false"}, {"diff.ignoreSubmodules", "all"}, {"protocol.ext.allow", "never"},
	}
	if token != "" {
		settings = append(settings, [2]string{"http.extraHeader", "Authorization: token " + token})
	}
	environment = append(environment, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(settings)))
	for index, setting := range settings {
		environment = append(environment,
			fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", index, setting[0]),
			fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", index, setting[1]))
	}
	return environment
}

func (manager *Manager) token() (string, error) {
	tokenBytes, err := os.ReadFile(manager.tokenFile)
	if err != nil {
		return "", fmt.Errorf("%w: Forgejo token file cannot be read", workspace.ErrCheckoutUnavailable)
	}
	token := strings.TrimSpace(string(tokenBytes))
	if token == "" {
		return "", fmt.Errorf("%w: Forgejo token file is empty", workspace.ErrCheckoutUnavailable)
	}
	return token, nil
}

// readOnlyFiles takes write permission off the files below relative. The
// checkout's root keeps it from following a link out of the checkout;
// directories stay writable, so the copy can still be removed.
func readOnlyFiles(checkout *os.Root, relative string) error {
	return fs.WalkDir(checkout.FS(), relative, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return checkout.Chmod(file, info.Mode().Perm()&^0o222)
	})
}

// ordinaryDirectories makes relative a directory of its own in checkout:
// a link or file an agent left on the way is removed first, so nothing
// written there lands elsewhere.
func ordinaryDirectories(checkout *os.Root, relative string) error {
	current := ""
	for _, part := range strings.Split(relative, "/") {
		current = path.Join(current, part)
		info, err := checkout.Lstat(current)
		if err == nil && info.IsDir() {
			continue
		}
		if err == nil {
			if err := checkout.Remove(current); err != nil {
				return fmt.Errorf("%w: sibling checkouts' directory cannot be made", workspace.ErrCheckoutUnavailable)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: sibling checkouts' directory cannot be inspected", workspace.ErrCheckoutUnavailable)
		}
		if err := checkout.Mkdir(current, 0o755); err != nil {
			return fmt.Errorf("%w: sibling checkouts' directory cannot be made", workspace.ErrCheckoutUnavailable)
		}
	}
	return nil
}

// removeUnwanted removes what directory holds but the wanted names.
func removeUnwanted(checkout *os.Root, directory string, wanted func(string) bool) error {
	entries, err := fs.ReadDir(checkout.FS(), directory)
	if err != nil {
		return fmt.Errorf("%w: sibling checkouts cannot be listed", workspace.ErrCheckoutUnavailable)
	}
	for _, entry := range entries {
		if !wanted(entry.Name()) {
			if err := checkout.RemoveAll(path.Join(directory, entry.Name())); err != nil {
				return fmt.Errorf("%w: a former sibling checkout cannot be removed", workspace.ErrCheckoutUnavailable)
			}
		}
	}
	return nil
}

// removeSiblingsDir removes the sibling checkouts, never following a link.
func removeSiblingsDir(checkout *os.Root) error {
	if err := checkout.RemoveAll(workspace.SiblingsDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: former sibling checkouts cannot be removed", workspace.ErrCheckoutUnavailable)
	}
	return nil
}

func removeGitRoot(gitRoot string) error {
	if gitRoot == "" {
		return nil
	}
	if err := os.RemoveAll(gitRoot); err != nil {
		return fmt.Errorf("%w: former sibling Git directories cannot be removed", workspace.ErrCheckoutUnavailable)
	}
	return nil
}

// excludeSiblings leaves the sibling checkouts out of the checkout's Git,
// when it is one (the assistant's directory for a workspace is not). A link
// an agent put in the way is replaced, never written through.
func excludeSiblings(checkout *os.Root) error {
	if info, err := checkout.Lstat(".git"); err != nil || !info.IsDir() {
		return nil
	}
	if err := ordinaryDirectories(checkout, ".git/info"); err != nil {
		return err
	}
	const exclude = ".git/info/exclude"
	if info, err := checkout.Lstat(exclude); err == nil && !info.Mode().IsRegular() {
		if err := checkout.Remove(exclude); err != nil {
			return fmt.Errorf("%w: the checkout's excludes cannot be written", workspace.ErrCheckoutUnavailable)
		}
	}
	line := "/" + workspace.SiblingsDir + "/"
	current, err := checkout.ReadFile(exclude)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: the checkout's excludes cannot be read", workspace.ErrCheckoutUnavailable)
	}
	for _, existing := range strings.Split(string(current), "\n") {
		if strings.TrimSpace(existing) == line {
			return nil
		}
	}
	file, err := checkout.OpenFile(exclude, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("%w: the checkout's excludes cannot be written", workspace.ErrCheckoutUnavailable)
	}
	defer func() { _ = file.Close() }()
	if len(current) > 0 && !strings.HasSuffix(string(current), "\n") {
		line = "\n" + line
	}
	if _, err := file.WriteString(line + "\n"); err != nil {
		return fmt.Errorf("%w: the checkout's excludes cannot be written", workspace.ErrCheckoutUnavailable)
	}
	return nil
}
