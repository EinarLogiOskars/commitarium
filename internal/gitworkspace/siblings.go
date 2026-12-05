package gitworkspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// Sibling checkouts (workspace.Siblings) are shallow clones of each sibling
// project's default branch in a checkout's workspace.SiblingsDir. They are
// read-only in practice: the clone keeps no remote, so nothing in them can
// be pushed, its files are not writable, and Git leaves the directory out
// of the checkout, so it is never committed with the project's own work.
// The token clones them from the coordinator and is never written down.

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
	target := filepath.Join(manager.root, workspaceID)
	info, err := os.Lstat(target)
	if len(siblings) == 0 && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: checkout directory is missing", workspace.ErrCheckoutUnavailable)
	}
	directory := filepath.Join(target, filepath.FromSlash(workspace.SiblingsDir))
	if len(siblings) == 0 {
		return nil, removeOrdinary(target, directory)
	}
	if err := ordinaryDirectory(target, directory); err != nil {
		return nil, err
	}
	if err := excludeSiblings(target); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("%w: sibling checkouts cannot be listed", workspace.ErrCheckoutUnavailable)
	}
	for _, entry := range entries {
		if !slices.ContainsFunc(siblings, func(sibling workspace.Sibling) bool {
			return sibling.RepositoryName == entry.Name()
		}) {
			if err := os.RemoveAll(filepath.Join(directory, entry.Name())); err != nil {
				return nil, fmt.Errorf("%w: a former sibling checkout cannot be removed", workspace.ErrCheckoutUnavailable)
			}
		}
	}
	token, err := manager.token()
	if err != nil {
		return nil, err
	}
	ready := make([]workspace.Sibling, 0, len(siblings))
	var failed []error
	for _, sibling := range siblings {
		if strings.Contains(sibling.RepositoryOwner, "/") || strings.Contains(sibling.RepositoryName, "/") ||
			!safeWorkspaceID.MatchString(sibling.RepositoryName) {
			failed = append(failed, fmt.Errorf("sibling %s: repository identity is unsafe", sibling.ProjectID))
			continue
		}
		if err := manager.syncSibling(ctx, token, directory, sibling); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ready, ctxErr
			}
			failed = append(failed, fmt.Errorf("sibling %s: %w", sibling.ProjectID, err))
			continue
		}
		ready = append(ready, sibling)
	}
	return ready, errors.Join(failed...)
}

// syncSibling keeps a sibling checkout that is still at its branch's head,
// untouched and without a remote, and clones it again otherwise.
func (manager *Manager) syncSibling(ctx context.Context, token, directory string, sibling workspace.Sibling) error {
	url := repositoryURL(manager.internalBaseURL, sibling.RepositoryOwner, sibling.RepositoryName)
	head, err := manager.runner.Run(ctx, directory, gitEnvironment(token),
		"ls-remote", "--", url, "refs/heads/"+sibling.Branch)
	if err != nil {
		return errors.New("Git could not read its default branch")
	}
	latest, _, _ := strings.Cut(head, "\t")
	if !workspace.ValidCommitID(latest) {
		return errors.New("its default branch was not found")
	}
	path := filepath.Join(directory, sibling.RepositoryName)
	if manager.siblingCurrent(ctx, path, latest) {
		return nil
	}
	if err := os.RemoveAll(path); err != nil {
		return errors.New("its former checkout cannot be removed")
	}
	if _, err := manager.runner.Run(ctx, directory, gitEnvironment(token),
		"clone", "--depth", "1", "--branch", sibling.Branch, "--single-branch", "--no-tags",
		"--", url, path); err != nil {
		_ = os.RemoveAll(path)
		return errors.New("Git could not clone it")
	}
	if _, err := manager.runner.Run(ctx, path, gitEnvironment(""), "remote", "remove", "origin"); err != nil {
		_ = os.RemoveAll(path)
		return errors.New("Git could not drop its remote")
	}
	return readOnlyFiles(path)
}

// siblingCurrent reports whether path is a sibling checkout as it was
// cloned at latest: no remote and no change.
func (manager *Manager) siblingCurrent(ctx context.Context, path, latest string) bool {
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return false
	}
	// An agent may have changed the clone's own config: no hook or monitor
	// it names runs here.
	run := func(arguments ...string) (string, error) {
		return manager.runner.Run(ctx, path, gitEnvironment(""),
			append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, arguments...)...)
	}
	topLevel, err := run("rev-parse", "--show-toplevel")
	if canonical, canonicalErr := canonicalDirectory(path); err != nil || canonicalErr != nil || topLevel != canonical {
		return false
	}
	if head, err := run("rev-parse", "HEAD"); err != nil || head != latest {
		return false
	}
	if remotes, err := run("remote"); err != nil || remotes != "" {
		return false
	}
	status, err := run("status", "--porcelain=v1", "--untracked-files=all")
	return err == nil && status == ""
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

// readOnlyFiles takes write permission off a checkout's files, outside its
// .git. Directories stay writable, so the checkout can still be removed,
// and links are left alone, as chmod would follow them out of the checkout.
func readOnlyFiles(path string) error {
	return filepath.WalkDir(path, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return os.Chmod(file, info.Mode().Perm()&^0o222)
	})
}

// ordinaryDirectory makes path, below target, a directory of its own: a
// link or file an agent left on the way is removed first, so nothing
// written there lands outside the checkout.
func ordinaryDirectory(target, path string) error {
	relative, err := filepath.Rel(target, path)
	if err != nil || !filepath.IsLocal(relative) {
		return fmt.Errorf("%w: sibling checkouts are outside the checkout", workspace.ErrCheckoutConflict)
	}
	current := target
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err == nil && !info.IsDir() {
			if err := os.Remove(current); err != nil {
				return fmt.Errorf("%w: sibling checkouts' directory cannot be made", workspace.ErrCheckoutUnavailable)
			}
		} else if err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: sibling checkouts' directory cannot be inspected", workspace.ErrCheckoutUnavailable)
		}
		if err := os.Mkdir(current, 0o755); err != nil {
			return fmt.Errorf("%w: sibling checkouts' directory cannot be made", workspace.ErrCheckoutUnavailable)
		}
	}
	return nil
}

// removeOrdinary removes path, below target, unless a link stands on the
// way to it: then there is no directory of Commitarium's to remove.
func removeOrdinary(target, path string) error {
	relative, err := filepath.Rel(target, path)
	if err != nil || !filepath.IsLocal(relative) {
		return fmt.Errorf("%w: sibling checkouts are outside the checkout", workspace.ErrCheckoutConflict)
	}
	current := target
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
			return nil
		} else if err != nil {
			return fmt.Errorf("%w: sibling checkouts' directory cannot be inspected", workspace.ErrCheckoutUnavailable)
		}
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("%w: former sibling checkouts cannot be removed", workspace.ErrCheckoutUnavailable)
	}
	return nil
}

// excludeSiblings leaves the sibling checkouts out of the checkout's Git,
// when it is one (the assistant's directory for a workspace is not).
func excludeSiblings(target string) error {
	if info, err := os.Lstat(filepath.Join(target, ".git")); err != nil || !info.IsDir() {
		return nil
	}
	exclude := filepath.Join(target, ".git", "info", "exclude")
	line := "/" + workspace.SiblingsDir + "/"
	current, err := os.ReadFile(exclude)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: the checkout's excludes cannot be read", workspace.ErrCheckoutUnavailable)
	}
	for _, existing := range strings.Split(string(current), "\n") {
		if strings.TrimSpace(existing) == line {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return fmt.Errorf("%w: the checkout's excludes cannot be written", workspace.ErrCheckoutUnavailable)
	}
	if len(current) > 0 && !strings.HasSuffix(string(current), "\n") {
		current = append(current, '\n')
	}
	if err := os.WriteFile(exclude, append(current, []byte(line+"\n")...), 0o644); err != nil {
		return fmt.Errorf("%w: the checkout's excludes cannot be written", workspace.ErrCheckoutUnavailable)
	}
	return nil
}
