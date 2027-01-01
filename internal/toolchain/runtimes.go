package toolchain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"time"
)

// unusedRuntimeKeep is how long an installed runtime stays after the last
// project stopped asking for it. A command an agent started before its
// project's versions changed may still run from the old one, and a project
// that goes back within the week finds it installed.
const unusedRuntimeKeep = 7 * 24 * time.Hour

// PrunedRuntime is an installed runtime version no project asks for.
type PrunedRuntime struct {
	Tool, Version string
}

// HoldRuntimes is held by whoever installs runtimes into the shared store
// under root, for as long as the installation runs, and released by the
// function it returns. Any number of installations hold it together; the
// pass that removes unused runtimes runs only while none does, so it can
// never remove a runtime an installation is about to count as installed.
func HoldRuntimes(root string) (func(), error) {
	return lockRuntimes(root, syscall.LOCK_SH)
}

func lockRuntimes(root string, how int) (func(), error) {
	store, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open the runtimes store: %w", err)
	}
	defer store.Close()
	return lockStore(store, how)
}

// lockStore opens the lock inside the store and nowhere a link leads.
func lockStore(store *os.Root, how int) (func(), error) {
	lock, err := store.OpenFile("runtimes.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the runtimes lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), how); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("lock the runtimes: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}, nil
}

// PruneRuntimes removes the installed runtime versions that no project has
// asked for during the last week, and returns them. Runtimes are shared by
// every project, and nothing else removes one: each version a project ever
// moved on from would stay for good, a few hundred megabytes each.
//
// A version is in use while any project's generated configuration names it
// or a shorter form of it. Those configurations are the only ones mise is
// ever run with, by agents, previews and deployed apps alike, so a version
// none of them names cannot be run. mise's own prune is not used: it forgets
// a configuration it has not loaded for a while, and would take the runtime
// from under a deployed app whose project saw no work lately.
//
// Agents can write anywhere in the store, and this runs where the
// coordinator's own data is, so nothing in the store is trusted to be what
// it looks like. Every path is opened inside the store (os.Root), which
// refuses a link that leads out of it; every directory on the way to a
// version must be a directory and not a link; and when each version was
// first seen unused is recorded in recordPath, which is the coordinator's
// own and no agent can write. The worst an agent can do is make a runtime
// look unused, and that one is installed again by the next turn.
//
// The pass is careful rather than thorough. It does nothing while a runtime
// is being installed, or when any project's configuration cannot be read,
// and a pass that could not finish forgets the record, so every week starts
// over. It leaves a whole tool alone while a project asks for a version of
// it that cannot be matched to an installed one, which is the case before a
// project's first installation. It only removes versions of the tools
// projects can ask for.
func (manager *Manager) PruneRuntimes(ctx context.Context, recordPath string) (pruned []PrunedRuntime, err error) {
	// Configurations the coordinator writes wait for the pass.
	manager.mu.Lock()
	defer manager.mu.Unlock()
	finished := false
	defer func() {
		if !finished {
			// What was wanted meanwhile is unknown: every week starts over.
			_ = os.Remove(recordPath)
		}
	}()
	store, err := os.OpenRoot(manager.root)
	if err != nil {
		return nil, fmt.Errorf("%w: open the runtimes store", ErrUnavailable)
	}
	defer store.Close()
	release, err := lockStore(store, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer release()

	wanted, err := wantedRuntimes(store)
	if err != nil {
		return nil, err
	}
	now := manager.now()
	since := readUnusedRuntimes(recordPath)
	unused := make(map[string]time.Time)
	if ordinaryDirectory(store, "data") && ordinaryDirectory(store, installsDirectory) {
		for tool := range allowedTools {
			if err := ctx.Err(); err != nil {
				return pruned, err
			}
			directory := path.Join(installsDirectory, tool)
			if !ordinaryDirectory(store, directory) {
				continue
			}
			installed, links := installedVersions(store, directory)
			for _, version := range unwantedVersions(installed, links, wanted[tool]) {
				key := tool + "/" + version
				first, seen := since[key]
				if !seen || first.After(now) {
					first = now
				}
				if now.Sub(first) < unusedRuntimeKeep {
					unused[key] = first
					continue
				}
				if err := removeRuntime(store, tool, version, links); err != nil {
					// Tried again on the next pass.
					unused[key] = first
					continue
				}
				pruned = append(pruned, PrunedRuntime{Tool: tool, Version: version})
			}
		}
	}
	if err := writeUnusedRuntimes(recordPath, unused); err != nil {
		return pruned, fmt.Errorf("%w: record the unused runtimes", ErrUnavailable)
	}
	finished = true
	return pruned, nil
}

const installsDirectory = "data/installs"

// ordinaryDirectory reports whether name, inside the store, is a directory
// and not a link to one.
func ordinaryDirectory(store *os.Root, name string) bool {
	info, err := store.Lstat(name)
	return err == nil && info.IsDir()
}

func listDirectory(store *os.Root, name string) ([]fs.DirEntry, error) {
	directory, err := store.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	return directory.ReadDir(-1)
}

// wantedRuntimes is every version each tool is asked for, by any project.
func wantedRuntimes(store *os.Root) (map[string][]string, error) {
	if !ordinaryDirectory(store, "projects") {
		return nil, fmt.Errorf("%w: list project toolchains", ErrUnavailable)
	}
	projects, err := listDirectory(store, "projects")
	if err != nil {
		return nil, fmt.Errorf("%w: list project toolchains", ErrUnavailable)
	}
	wanted := make(map[string][]string)
	for _, entry := range projects {
		if !entry.IsDir() {
			// Not a project's directory; a link in its place is nobody's.
			if entry.Type()&fs.ModeSymlink != 0 {
				return nil, fmt.Errorf("%w: project toolchain %s is a link", ErrUnavailable, entry.Name())
			}
			continue
		}
		contents, err := store.ReadFile(path.Join("projects", entry.Name(), "mise.toml"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read the generated config of %s", ErrUnavailable, entry.Name())
		}
		tools, err := parseGeneratedConfig(bytes.NewReader(contents))
		if err != nil {
			return nil, fmt.Errorf("%w: read the generated config of %s", ErrUnavailable, entry.Name())
		}
		for tool, version := range tools {
			wanted[tool] = append(wanted[tool], version)
		}
	}
	return wanted, nil
}

// installedVersions are the versions of a tool installed as directories of
// their own, and mise's links beside them, each from a shorter form of a
// version to the installed one it names. A link that leads anywhere but to
// a version beside it is not among them.
func installedVersions(store *os.Root, directory string) ([]string, map[string]string) {
	entries, err := listDirectory(store, directory)
	if err != nil {
		return nil, nil
	}
	var versions []string
	links := make(map[string]string)
	for _, entry := range entries {
		switch {
		case strings.HasPrefix(entry.Name(), "."):
		case entry.IsDir():
			versions = append(versions, entry.Name())
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := store.Readlink(path.Join(directory, entry.Name()))
			if err != nil {
				continue
			}
			if target = strings.TrimPrefix(target, "./"); target != "" && !strings.ContainsAny(target, "/\\") && target != ".." {
				links[entry.Name()] = target
			}
		}
	}
	return versions, links
}

// unwantedVersions are the installed versions of a tool that none of the
// versions asked for can mean. Asked for "24", every installed 24.x is
// wanted; asked for "21.0.2", so is "temurin-21.0.2"; asked for a name mise
// made a link from, so is the version that link leads to. It returns
// nothing while any version asked for matches no installed one: then either
// it is not installed yet, or it is installed under a name this cannot
// tell, and no version of the tool is safe to call unused.
func unwantedVersions(installed []string, links map[string]string, wanted []string) []string {
	used := make(map[string]bool, len(installed))
	for _, version := range wanted {
		matched := false
		for _, candidate := range installed {
			if candidate == version || strings.HasPrefix(candidate, version) ||
				strings.Contains(candidate, "-"+version) || links[version] == candidate {
				used[candidate], matched = true, true
			}
		}
		if !matched {
			return nil
		}
	}
	var unwanted []string
	for _, candidate := range installed {
		if !used[candidate] {
			unwanted = append(unwanted, candidate)
		}
	}
	return unwanted
}

// removeRuntime deletes one installed version with what mise cached for it,
// and the links that led to it.
func removeRuntime(store *os.Root, tool, version string, links map[string]string) error {
	if _, _, err := ValidateRequirement(tool, version); err != nil || strings.Contains(version, "..") {
		return fmt.Errorf("%w: runtime identity is unsafe", ErrUnavailable)
	}
	directory := path.Join(installsDirectory, tool)
	// Looked at again: the store may have changed since it was listed.
	if !ordinaryDirectory(store, "data") || !ordinaryDirectory(store, installsDirectory) ||
		!ordinaryDirectory(store, directory) || !ordinaryDirectory(store, path.Join(directory, version)) {
		return fmt.Errorf("%w: runtime %s %s is not an ordinary directory", ErrUnavailable, tool, version)
	}
	if err := store.RemoveAll(path.Join(directory, version)); err != nil {
		return fmt.Errorf("%w: remove runtime %s %s", ErrUnavailable, tool, version)
	}
	for _, kept := range []string{"data/downloads", "cache"} {
		if ordinaryDirectory(store, kept) && ordinaryDirectory(store, path.Join(kept, tool)) &&
			ordinaryDirectory(store, path.Join(kept, tool, version)) {
			_ = store.RemoveAll(path.Join(kept, tool, version))
		}
	}
	for name, target := range links {
		if target != version {
			continue
		}
		if info, err := store.Lstat(path.Join(directory, name)); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			_ = store.Remove(path.Join(directory, name))
		}
	}
	return nil
}

// readUnusedRuntimes reads when each unused runtime was first seen unused.
// Without a readable record every one counts from now.
func readUnusedRuntimes(recordPath string) map[string]time.Time {
	since := make(map[string]time.Time)
	contents, err := os.ReadFile(recordPath)
	if err != nil || json.Unmarshal(contents, &since) != nil {
		return map[string]time.Time{}
	}
	return since
}

func writeUnusedRuntimes(recordPath string, since map[string]time.Time) error {
	encoded, err := json.Marshal(since)
	if err != nil {
		return err
	}
	return atomicWrite(recordPath, append(encoded, '\n'), 0o600)
}
