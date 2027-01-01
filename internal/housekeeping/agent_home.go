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
	// recordKeep is how long Claude Code's record of a conversation stays
	// after it was last written. The worker cannot tell which conversations
	// the coordinator may still resume, so this goes by age alone: thirty
	// days, which is when Claude Code drops its own records by default, so
	// a conversation that old is one the coordinator could already not
	// count on.
	recordKeep = 30 * 24 * time.Hour
)

// A cache is only trimmed when it is known to fetch what is missing again,
// by itself, the next time it is asked. Whatever else sits under .cache is
// left alone: some of it is installed by a project's own install step
// (browsers for tests, virtual environments) and would not come back for a
// work order that was paused meanwhile.

// fileCaches are such caches, relative to an agent's home, that fetch one
// missing file again: each file goes on its own.
var fileCaches = []string{
	".npm/_cacache",
	".npm/_logs",
	".cache/pip",
}

// goBuildCache goes file by file as well, but keeps its directories: Go
// makes all of them when a command starts and writes into them throughout.
const goBuildCache = ".cache/go-build"

// wholeCaches are such caches whose entries only work complete, one Node
// version's headers or one package npx ran: an entry goes whole once
// nothing in it was used, and is fetched whole when next asked for.
var wholeCaches = []string{
	".npm/_npx",
	".cache/node-gyp",
}

// TrimCaches removes the package caches in an agent's home that nothing
// used for two weeks. Everything here is downloaded again when asked for.
// A cache is read by its last use, which the system may record up to a day
// late; where it records none, a cache is dropped two weeks after it was
// written and fetched again, which costs time and nothing else.
func TrimCaches(ctx context.Context, home string, now time.Time) Removed {
	var removed Removed
	cutoff := now.Add(-cacheKeep)
	for _, cache := range fileCaches {
		removed.add(trimFiles(ctx, filepath.Join(home, filepath.FromSlash(cache)), cutoff, true, true))
	}
	removed.add(trimFiles(ctx, filepath.Join(home, filepath.FromSlash(goBuildCache)), cutoff, true, false))
	for _, cache := range wholeCaches {
		removed.add(trimWholes(ctx, filepath.Join(home, filepath.FromSlash(cache)), cutoff, true))
	}
	return removed
}

// claudeLogs hold what Claude Code writes beside a conversation and never
// reads back into one: its debug logs and the shell snapshot each run makes.
var claudeLogs = []string{"debug", "shell-snapshots"}

// TrimRecords removes Claude Code's records of conversations it has not
// written to for thirty days, and its logs of that age. Its sign-in,
// settings and memory are never looked at, nor is what it keeps per
// conversation elsewhere (todos, file history, session environment), which
// cannot be told from a live conversation's by age. Codex's records are
// left alone altogether: what it does when asked to resume a conversation
// whose file is gone has not been tried.
func TrimRecords(ctx context.Context, home string, now time.Time) Removed {
	var removed Removed
	cutoff := now.Add(-recordKeep)
	removed.add(trimClaudeConversations(ctx, filepath.Join(home, "projects"), cutoff))
	for _, directory := range claudeLogs {
		removed.add(trimFiles(ctx, filepath.Join(home, directory), cutoff, false, true))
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
