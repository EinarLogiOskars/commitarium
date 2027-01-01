package housekeeping

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

// put writes a file under root last written and last read the given days ago.
func put(t *testing.T, root, name string, writtenDaysAgo, readDaysAgo int) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, path, writtenDaysAgo, readDaysAgo)
	return path
}

func age(t *testing.T, path string, writtenDaysAgo, readDaysAgo int) {
	t.Helper()
	day := 24 * time.Hour
	if err := os.Chtimes(path, now.Add(-time.Duration(readDaysAgo)*day), now.Add(-time.Duration(writtenDaysAgo)*day)); err != nil {
		t.Fatal(err)
	}
}

// ageDirectories makes every directory under root one made long ago, as the
// directories of an old cache are; making the files above made them new.
func ageDirectories(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			err = os.Chtimes(path, now.Add(-1000*time.Hour), now.Add(-1000*time.Hour))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func expect(t *testing.T, kept, gone []string) {
	t.Helper()
	for _, path := range kept {
		if !exists(path) {
			t.Errorf("%s was removed", path)
		}
	}
	for _, path := range gone {
		if exists(path) {
			t.Errorf("%s was kept", path)
		}
	}
}

func TestACachedFileGoesTwoWeeksAfterItsLastUse(t *testing.T) {
	home := t.TempDir()
	unused := put(t, home, ".npm/_cacache/content-v2/sha512/aa/old", 40, 40)
	read := put(t, home, ".npm/_cacache/content-v2/sha512/bb/read", 40, 3)
	written := put(t, home, ".npm/_cacache/content-v2/sha512/cc/new", 1, 1)
	edge := put(t, home, ".cache/pip/http-v2/edge", 13, 13)
	ageDirectories(t, home)

	removed := TrimCaches(t.Context(), home, now)

	expect(t, []string{read, written, edge, filepath.Dir(read)}, []string{unused, filepath.Dir(unused)})
	if removed.Entries != 1 || removed.Bytes != 5 {
		t.Errorf("removed = %+v", removed)
	}
}

func TestACacheThatOnlyWorksCompleteGoesWholeOrStays(t *testing.T) {
	home := t.TempDir()
	// One header of this version was read lately: all of it stays.
	usedOld := put(t, home, ".cache/node-gyp/24.21.0/include/node/old.h", 60, 60)
	usedRead := put(t, home, ".cache/node-gyp/24.21.0/include/node/node.h", 60, 2)
	unused := put(t, home, ".cache/node-gyp/22.1.0/include/node/node.h", 60, 60)
	ageDirectories(t, home)

	TrimCaches(t.Context(), home, now)

	expect(t, []string{usedOld, usedRead}, []string{filepath.Join(home, ".cache/node-gyp/22.1.0"), unused})
}

// Only caches known to fetch what is missing are trimmed. What a project's
// install step put under .cache stays for the work order that comes back
// to it, however long it was paused.
func TestWhatAProjectInstalledUnderCacheStays(t *testing.T) {
	home := t.TempDir()
	kept := []string{
		put(t, home, ".cache/ms-playwright/chromium-1/chrome", 90, 90),
		put(t, home, ".cache/puppeteer/chrome/linux-1/chrome", 90, 90),
		put(t, home, ".cache/Cypress/13.0.0/Cypress/Cypress", 90, 90),
		put(t, home, ".cache/pypoetry/virtualenvs/app-py3.14/bin/python", 90, 90),
		put(t, home, ".cache/some-tool/entry/file", 90, 90),
		put(t, home, ".cache/loose-file", 90, 90),
	}
	ageDirectories(t, home)

	if removed := TrimCaches(t.Context(), home, now); removed != (Removed{}) {
		t.Errorf("removed = %+v", removed)
	}
	expect(t, kept, nil)
}

// Go makes its cache's directories when a command starts and writes into
// them until it ends: old files go, the directories stay.
func TestGoBuildCacheKeepsItsDirectories(t *testing.T) {
	home := t.TempDir()
	old := put(t, home, ".cache/go-build/aa/old-a", 40, 40)
	used := put(t, home, ".cache/go-build/bb/used-a", 40, 1)
	ageDirectories(t, home)

	TrimCaches(t.Context(), home, now)

	expect(t, []string{used, filepath.Dir(old), filepath.Dir(used)}, []string{old})
}

func TestNothingOutsideTheCachesIsTouched(t *testing.T) {
	home := t.TempDir()
	elsewhere := t.TempDir()
	outside := put(t, elsewhere, "work/file", 400, 400)
	// A cache directory that is a link is not followed.
	if err := os.MkdirAll(filepath.Join(home, ".npm"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, ".npm", "_cacache")); err != nil {
		t.Fatal(err)
	}
	// Nor is a link inside one.
	put(t, home, ".cache/pip/kept", 1, 1)
	if err := os.Symlink(elsewhere, filepath.Join(home, ".cache", "pip", "link")); err != nil {
		t.Fatal(err)
	}
	kept := []string{
		outside,
		put(t, home, ".credentials.json", 400, 400),
		put(t, home, ".claude.json", 400, 400),
		put(t, home, "auth.json", 400, 400),
		put(t, home, ".npmrc", 400, 400),
		put(t, home, ".cargo/bin/tool", 400, 400),
		put(t, home, "go/pkg/mod/module/file.go", 400, 400),
	}
	ageDirectories(t, home)
	ageDirectories(t, elsewhere)

	TrimCaches(t.Context(), home, now)
	TrimRecords(t.Context(), home, now)

	expect(t, kept, nil)
}

const (
	oldConversation  = "11111111-1111-4111-8111-111111111111"
	liveConversation = "22222222-2222-4222-8222-222222222222"
)

func TestAClaudeConversationGoesThirtyDaysAfterItsLastLine(t *testing.T) {
	home := t.TempDir()
	directory := "projects/-workspaces-wsp-one/"
	old := put(t, home, directory+oldConversation+".jsonl", 45, 1)
	oldResult := put(t, home, directory+oldConversation+"/tool-results/one.txt", 45, 45)
	// Written to lately: its older files stay with it.
	live := put(t, home, directory+liveConversation+".jsonl", 2, 2)
	liveResult := put(t, home, directory+liveConversation+"/tool-results/one.txt", 45, 45)
	memory := put(t, home, directory+"memory/MEMORY.md", 300, 300)
	unknown := put(t, home, directory+"something-else.json", 300, 300)
	// A working directory whose every conversation is old goes with them.
	lone := put(t, home, "projects/-workspaces-wsp-two/"+oldConversation+".jsonl", 31, 31)
	log := put(t, home, "debug/"+oldConversation+".txt", 31, 31)
	snapshot := put(t, home, "shell-snapshots/recent.sh", 29, 29)
	// Kept per conversation, and not to be told from a live one's by age.
	perConversation := []string{
		put(t, home, "todos/"+liveConversation+"-agent.json", 45, 45),
		put(t, home, "file-history/"+liveConversation+"/file@v1", 45, 45),
		put(t, home, "session-env/"+liveConversation+"/env", 45, 45),
		put(t, home, "paste-cache/paste.txt", 45, 45),
	}
	ageDirectories(t, home)

	removed := TrimRecords(t.Context(), home, now)

	expect(t, append([]string{live, liveResult, memory, unknown, snapshot}, perConversation...),
		[]string{old, oldResult, filepath.Join(home, directory, oldConversation), lone, filepath.Dir(lone), log})
	if removed.Bytes != 20 {
		t.Errorf("removed = %+v", removed)
	}
}

func TestCodexRecordsAreLeftAlone(t *testing.T) {
	home := t.TempDir()
	kept := []string{
		put(t, home, "sessions/2026/01/02/rollout-old.jsonl", 300, 300),
		put(t, home, "archived_sessions/rollout-older.jsonl", 300, 300),
		put(t, home, "log/codex-tui.log", 300, 300),
		put(t, home, "logs_2.sqlite", 300, 300),
		put(t, home, "thread_history_1.sqlite", 300, 300),
		put(t, home, "config.toml", 300, 300),
	}
	ageDirectories(t, home)

	if removed := TrimRecords(t.Context(), home, now); removed != (Removed{}) {
		t.Errorf("removed = %+v", removed)
	}
	expect(t, kept, nil)
}

func TestAHomeWithNothingToTrimIsFine(t *testing.T) {
	home := filepath.Join(t.TempDir(), "missing")
	if removed := TrimCaches(t.Context(), home, now); removed != (Removed{}) {
		t.Errorf("caches removed = %+v", removed)
	}
	if removed := TrimRecords(t.Context(), home, now); removed != (Removed{}) {
		t.Errorf("records removed = %+v", removed)
	}
}
