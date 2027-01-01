package toolchain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	lock, err := os.OpenFile(filepath.Join(root, "runtimes.lock"), os.O_CREATE|os.O_RDWR, 0o600)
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
// The pass is careful rather than thorough. It does nothing while a runtime
// is being installed, or when any project's configuration cannot be read.
// It leaves a whole tool alone while a project asks for a version of it
// that cannot be matched to an installed one, which is the case before a
// project's first installation. It only removes versions of the tools
// projects can ask for, and a removed version is installed again by the
// next turn of a project that asks for it.
func (manager *Manager) PruneRuntimes(ctx context.Context) ([]PrunedRuntime, error) {
	// Configurations the coordinator writes wait for the pass.
	manager.mu.Lock()
	defer manager.mu.Unlock()
	release, err := lockRuntimes(manager.root, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer release()

	wanted, err := manager.wantedRuntimes()
	if err != nil {
		return nil, err
	}
	installs := filepath.Join(manager.root, "data", "installs")
	now := manager.now()
	statePath := filepath.Join(manager.root, "unused-runtimes.json")
	since := readUnusedRuntimes(statePath)
	unused := make(map[string]time.Time)
	var pruned []PrunedRuntime
	for tool := range allowedTools {
		if err := ctx.Err(); err != nil {
			return pruned, err
		}
		installed := installedVersions(filepath.Join(installs, tool))
		for _, version := range unwantedVersions(installed, wanted[tool], linkedVersions(filepath.Join(installs, tool), wanted[tool])) {
			key := tool + "/" + version
			first, seen := since[key]
			if !seen || first.After(now) {
				first = now
			}
			if now.Sub(first) < unusedRuntimeKeep {
				unused[key] = first
				continue
			}
			if err := manager.removeRuntime(tool, version); err != nil {
				// Tried again on the next pass.
				unused[key] = first
				continue
			}
			pruned = append(pruned, PrunedRuntime{Tool: tool, Version: version})
		}
	}
	if err := writeUnusedRuntimes(statePath, unused); err != nil {
		return pruned, fmt.Errorf("%w: record the unused runtimes", ErrUnavailable)
	}
	return pruned, nil
}

// wantedRuntimes is every version each tool is asked for, by any project.
func (manager *Manager) wantedRuntimes() (map[string][]string, error) {
	projects, err := os.ReadDir(filepath.Join(manager.root, "projects"))
	if err != nil {
		return nil, fmt.Errorf("%w: list project toolchains", ErrUnavailable)
	}
	wanted := make(map[string][]string)
	for _, entry := range projects {
		if !entry.IsDir() {
			continue
		}
		tools, err := ReadGeneratedConfig(filepath.Join(manager.root, "projects", entry.Name(), "mise.toml"))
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
// their own. mise also keeps links there, from shorter forms of a version
// to the installed one.
func installedVersions(directory string) []string {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil
	}
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			versions = append(versions, entry.Name())
		}
	}
	return versions
}

// linkedVersions are the installed versions mise's own links lead to from
// the versions asked for.
func linkedVersions(directory string, wanted []string) map[string]bool {
	linked := make(map[string]bool)
	for _, version := range wanted {
		path := filepath.Join(directory, version)
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if target, err := filepath.EvalSymlinks(path); err == nil {
			linked[filepath.Base(target)] = true
		}
	}
	return linked
}

// unwantedVersions are the installed versions of a tool that none of the
// versions asked for can mean. Asked for "24", every installed 24.x is
// wanted; asked for "21.0.2", so is "temurin-21.0.2". It returns nothing
// while a version asked for matches no installed one: then either it is not
// installed yet, or it is installed under a name this cannot tell.
func unwantedVersions(installed, wanted []string, linked map[string]bool) []string {
	used := make(map[string]bool, len(installed))
	for _, version := range wanted {
		matched := false
		for _, candidate := range installed {
			if candidate == version || strings.HasPrefix(candidate, version) ||
				strings.Contains(candidate, "-"+version) || linked[candidate] {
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
func (manager *Manager) removeRuntime(tool, version string) error {
	if _, _, err := ValidateRequirement(tool, version); err != nil || strings.Contains(version, "..") {
		return fmt.Errorf("%w: runtime identity is unsafe", ErrUnavailable)
	}
	directory := filepath.Join(manager.root, "data", "installs", tool)
	if err := os.RemoveAll(filepath.Join(directory, version)); err != nil {
		return fmt.Errorf("%w: remove runtime %s %s", ErrUnavailable, tool, version)
	}
	_ = os.RemoveAll(filepath.Join(manager.root, "data", "downloads", tool, version))
	_ = os.RemoveAll(filepath.Join(manager.root, "cache", tool, version))
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		// Only a link to the version just removed: one that leads elsewhere
		// may be sound where the runtime is used, whatever it looks like here.
		path := filepath.Join(directory, entry.Name())
		target, err := os.Readlink(path)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(directory, target)
		}
		if filepath.Clean(target) == filepath.Join(directory, version) {
			_ = os.Remove(path)
		}
	}
	return nil
}

// readUnusedRuntimes reads when each unused runtime was first seen unused.
// Without a readable record every one counts from now.
func readUnusedRuntimes(path string) map[string]time.Time {
	since := make(map[string]time.Time)
	contents, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(contents, &since) != nil {
		return map[string]time.Time{}
	}
	return since
}

func writeUnusedRuntimes(path string, since map[string]time.Time) error {
	encoded, err := json.Marshal(since)
	if err != nil {
		return err
	}
	return atomicWrite(path, append(encoded, '\n'), 0o600)
}
