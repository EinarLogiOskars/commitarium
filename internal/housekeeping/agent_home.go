package housekeeping

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// cacheKeep is how long a cached download stays after its last use. A
	// package an agent installs again is back in the cache within minutes,
	// so two weeks only drops what no current work asks for.
	cacheKeep = 14 * 24 * time.Hour
	// recordKeep is how long an agent's own record of a conversation stays
	// after it was last written. The worker cannot tell which conversations
	// the coordinator may still resume, so this goes by age alone: thirty
	// days, which is also when Claude Code drops its own. Work resumed after
	// that starts a fresh conversation from the goal, plan and history the
	// coordinator keeps (remote_lead.go, resumeLaunchUnavailable).
	recordKeep = 30 * 24 * time.Hour
)

// fileCaches are caches, relative to an agent's home, that fetch a missing
// file again: each file goes on its own.
var fileCaches = []string{
	".npm/_cacache",
	".npm/_logs",
	".cache/pip",
	".cache/go-build",
}

// wholeCaches are caches whose entries only work complete, such as one Node
// version's headers: an entry goes whole once nothing in it was used.
var wholeCaches = []string{
	".npm/_npx",
	".cache/node-gyp",
}

// recordDirectories hold an agent CLI's own records by conversation, one
// file each or a few: Claude Code's first, then Codex's.
var recordDirectories = []string{
	"todos", "shell-snapshots", "file-history", "debug", "session-env", "paste-cache",
	"sessions", "archived_sessions", "log",
}

// TrimCaches removes the package caches in an agent's home that nothing
// used for two weeks. Everything here is downloaded again when asked for.
// A cache is read by its last use, which the system may record up to a day
// late; where it records none, a cache is dropped two weeks after it was
// written and fetched again, which costs time and nothing else.
func TrimCaches(ctx context.Context, home string, now time.Time) Removed {
	var removed Removed
	cutoff := now.Add(-cacheKeep)
	known := make(map[string]bool, len(fileCaches)+len(wholeCaches))
	for _, cache := range fileCaches {
		known[cache] = true
		removed.add(trimFiles(ctx, filepath.Join(home, filepath.FromSlash(cache)), cutoff, true))
	}
	for _, cache := range wholeCaches {
		known[cache] = true
		removed.add(trimWholes(ctx, filepath.Join(home, filepath.FromSlash(cache)), cutoff, true))
	}
	// Whatever else a tool keeps under .cache is a cache by the name of the
	// directory; its entries go whole, the safe way for a layout not known.
	shared := filepath.Join(home, ".cache")
	if !ordinaryDirectory(shared) {
		return removed
	}
	entries, err := os.ReadDir(shared)
	if err != nil {
		return removed
	}
	for _, entry := range entries {
		if known[".cache/"+entry.Name()] {
			continue
		}
		path := filepath.Join(shared, entry.Name())
		if entry.IsDir() {
			removed.add(trimWholes(ctx, path, cutoff, true))
		} else if entry.Type().IsRegular() && !usedSince(path, cutoff, true) {
			removed.add(removeWhole(path))
		}
	}
	return removed
}

// TrimRecords removes the conversation records and logs an agent CLI wrote
// in its home and has not touched for thirty days. Its sign-in, settings
// and memory are never looked at.
func TrimRecords(ctx context.Context, home string, now time.Time) Removed {
	var removed Removed
	cutoff := now.Add(-recordKeep)
	removed.add(trimClaudeConversations(ctx, filepath.Join(home, "projects"), cutoff))
	for _, directory := range recordDirectories {
		removed.add(trimFiles(ctx, filepath.Join(home, directory), cutoff, false))
	}
	return removed
}

// claudeConversation matches the name Claude Code gives a conversation.
var claudeConversation = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// trimClaudeConversations removes Claude Code's records of conversations
// not written for a while. It keeps them per working directory, a
// conversation as <id>.jsonl with an optional <id> directory beside it;
// both go together or stay together. Anything not named like a
// conversation stays, which includes the memory Claude Code keeps there.
func trimClaudeConversations(ctx context.Context, projects string, cutoff time.Time) Removed {
	var removed Removed
	if !ordinaryDirectory(projects) {
		return removed
	}
	directories, err := os.ReadDir(projects)
	if err != nil {
		return removed
	}
	for _, directory := range directories {
		if ctx.Err() != nil {
			return removed
		}
		path := filepath.Join(projects, directory.Name())
		if !ordinaryDirectory(path) {
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		conversations := map[string][]string{}
		for _, entry := range entries {
			id := strings.TrimSuffix(entry.Name(), ".jsonl")
			if claudeConversation.MatchString(id) {
				conversations[id] = append(conversations[id], filepath.Join(path, entry.Name()))
			}
		}
		emptied := false
		for _, parts := range conversations {
			used := false
			for _, part := range parts {
				used = used || usedSince(part, cutoff, false)
			}
			if used {
				continue
			}
			for _, part := range parts {
				removed.add(removeWhole(part))
			}
			emptied = true
		}
		if emptied {
			// Fails, as it should, while the directory holds anything.
			_ = os.Remove(path)
		}
	}
	return removed
}
