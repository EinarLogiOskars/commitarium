package toolchain

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// runtimeStore is a toolchain root with projects and installed runtimes.
type runtimeStore struct {
	t       *testing.T
	root    string
	manager *Manager
	now     time.Time
	// record is the coordinator's own, outside the store agents can write.
	record string
}

func newRuntimeStore(t *testing.T) *runtimeStore {
	t.Helper()
	root := t.TempDir()
	manager, err := NewManager(root, &projectReaderStub{})
	if err != nil {
		t.Fatal(err)
	}
	store := &runtimeStore{
		t: t, root: root, manager: manager, now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		record: filepath.Join(t.TempDir(), "unused-runtimes.json"),
	}
	manager.now = func() time.Time { return store.now }
	return store
}

func (store *runtimeStore) wants(projectID string, tools map[string]string) {
	store.t.Helper()
	if err := WriteGeneratedConfig(filepath.Join(store.root, "projects", projectID, "mise.toml"), tools); err != nil {
		store.t.Fatal(err)
	}
}

func (store *runtimeStore) install(tool, version string) string {
	store.t.Helper()
	directory := filepath.Join(store.root, "data", "installs", tool, version)
	if err := os.MkdirAll(filepath.Join(directory, "bin"), 0o700); err != nil {
		store.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "bin", tool), []byte("runtime"), 0o700); err != nil {
		store.t.Fatal(err)
	}
	return directory
}

func (store *runtimeStore) link(tool, name, target string) string {
	store.t.Helper()
	path := filepath.Join(store.root, "data", "installs", tool, name)
	if err := os.Symlink(target, path); err != nil {
		store.t.Fatal(err)
	}
	return path
}

// prune runs a pass after days more have gone by.
func (store *runtimeStore) prune(days int) []string {
	store.t.Helper()
	store.now = store.now.Add(time.Duration(days) * 24 * time.Hour)
	pruned, err := store.manager.PruneRuntimes(store.t.Context(), store.record)
	if err != nil {
		store.t.Fatal(err)
	}
	names := make([]string, 0, len(pruned))
	for _, runtime := range pruned {
		names = append(names, runtime.Tool+"@"+runtime.Version)
	}
	slices.Sort(names)
	return names
}

func present(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestARuntimeGoesAWeekAfterTheLastProjectStoppedAskingForIt(t *testing.T) {
	store := newRuntimeStore(t)
	store.wants("prj_one", map[string]string{"node": "24.21.0", "python": "3.14.7"})
	store.wants("prj_two", map[string]string{"node": "22.1.0"})
	current := store.install("node", "24.21.0")
	other := store.install("node", "22.1.0")
	replaced := store.install("node", "20.9.0")
	python := store.install("python", "3.14.7")
	// mise's links from shorter forms, and a link that leads somewhere this
	// container cannot see.
	replacedLink := store.link("node", "20", "./20.9.0")
	currentLink := store.link("node", "24", "./24.21.0")
	elsewhere := store.link("node", "lts-elsewhere", "/somewhere/else")
	// A tool projects cannot ask for is not this pass's to judge.
	unknown := filepath.Join(store.root, "data", "installs", "terraform", "1.0.0")
	if err := os.MkdirAll(unknown, 0o700); err != nil {
		t.Fatal(err)
	}
	cached := filepath.Join(store.root, "cache", "node", "20.9.0")
	if err := os.MkdirAll(cached, 0o700); err != nil {
		t.Fatal(err)
	}

	if pruned := store.prune(0); len(pruned) != 0 {
		t.Fatalf("pruned on first sight: %v", pruned)
	}
	if pruned := store.prune(6); len(pruned) != 0 {
		t.Fatalf("pruned within the week: %v", pruned)
	}
	if pruned := store.prune(1); !slices.Equal(pruned, []string{"node@20.9.0"}) {
		t.Fatalf("pruned after a week: %v", pruned)
	}
	for _, path := range []string{current, other, python, currentLink, elsewhere, unknown} {
		if !present(path) {
			t.Errorf("%s was removed", path)
		}
	}
	for _, path := range []string{replaced, replacedLink, cached} {
		if present(path) {
			t.Errorf("%s was kept", path)
		}
	}
}

func TestARuntimeAskedForAgainStartsItsWeekOver(t *testing.T) {
	store := newRuntimeStore(t)
	store.wants("prj_one", map[string]string{"node": "24.21.0"})
	store.install("node", "24.21.0")
	old := store.install("node", "22.1.0")
	store.prune(0)
	store.prune(5)
	// A project goes back to it for a while.
	store.wants("prj_two", map[string]string{"node": "22.1.0"})
	store.prune(1)
	if err := os.RemoveAll(filepath.Join(store.root, "projects", "prj_two")); err != nil {
		t.Fatal(err)
	}
	if pruned := store.prune(3); len(pruned) != 0 || !present(old) {
		t.Fatalf("pruned %v three days after it was last asked for", pruned)
	}
	if pruned := store.prune(7); !slices.Equal(pruned, []string{"node@22.1.0"}) {
		t.Fatalf("pruned = %v", pruned)
	}
}

func TestShorterFormsOfAVersionKeepWhatTheyMean(t *testing.T) {
	store := newRuntimeStore(t)
	store.wants("prj_one", map[string]string{"node": "24", "java": "21.0.2", "go": "stable"})
	minor := store.install("node", "24.21.0")
	vendor := store.install("java", "temurin-21.0.2+13.0.LTS")
	otherJava := store.install("java", "temurin-17.0.9+9")
	aliased := store.install("go", "1.27.1")
	otherGo := store.install("go", "1.20.0")
	store.link("go", "stable", "./1.27.1")
	store.install("node", "18.0.0")
	store.prune(0)
	if pruned := store.prune(8); !slices.Equal(pruned, []string{"go@1.20.0", "java@temurin-17.0.9+9", "node@18.0.0"}) {
		t.Fatalf("pruned = %v", pruned)
	}
	for _, path := range []string{minor, vendor, aliased} {
		if !present(path) {
			t.Errorf("%s was removed", path)
		}
	}
	for _, path := range []string{otherJava, otherGo} {
		if present(path) {
			t.Errorf("%s was kept", path)
		}
	}
}

func TestNothingIsPrunedOnAPartialPicture(t *testing.T) {
	t.Run("a version asked for matches nothing installed", func(t *testing.T) {
		store := newRuntimeStore(t)
		store.wants("prj_one", map[string]string{"node": "lts"})
		kept := store.install("node", "22.1.0")
		store.prune(0)
		if pruned := store.prune(30); len(pruned) != 0 || !present(kept) {
			t.Fatalf("pruned %v", pruned)
		}
	})
	t.Run("a project's configuration cannot be read", func(t *testing.T) {
		store := newRuntimeStore(t)
		store.wants("prj_one", map[string]string{"node": "24.21.0"})
		store.install("node", "24.21.0")
		kept := store.install("node", "22.1.0")
		store.prune(0)
		broken := filepath.Join(store.root, "projects", "prj_two", "mise.toml")
		if err := os.MkdirAll(filepath.Dir(broken), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(broken, []byte("[settings]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		store.now = store.now.Add(30 * 24 * time.Hour)
		if pruned, err := store.manager.PruneRuntimes(t.Context(), store.record); err == nil || len(pruned) != 0 || !present(kept) {
			t.Fatalf("pruned %v, err %v", pruned, err)
		}
	})
	t.Run("a runtime is being installed", func(t *testing.T) {
		store := newRuntimeStore(t)
		kept := store.install("node", "22.1.0")
		store.prune(0)
		release, err := HoldRuntimes(store.root)
		if err != nil {
			t.Fatal(err)
		}
		if pruned := store.prune(30); len(pruned) != 0 || !present(kept) {
			t.Fatalf("pruned %v during an installation", pruned)
		}
		release()
		if pruned := store.prune(0); len(pruned) != 0 {
			t.Fatalf("pruned %v straight after the installation", pruned)
		}
		if pruned := store.prune(7); !slices.Equal(pruned, []string{"node@22.1.0"}) {
			t.Fatalf("pruned %v a week after the installation ended", pruned)
		}
	})
}

// Two projects ask for versions by name: one has mise's link, one has not.
// The link answers only for the name it is.
func TestALinkAnswersOnlyForTheVersionItNames(t *testing.T) {
	store := newRuntimeStore(t)
	store.wants("prj_one", map[string]string{"node": "24"})
	store.wants("prj_two", map[string]string{"node": "lts"})
	store.install("node", "24.11.0")
	store.link("node", "24", "./24.11.0")
	used := store.install("node", "22.1.0")
	store.prune(0)
	if pruned := store.prune(30); len(pruned) != 0 || !present(used) {
		t.Fatalf("pruned %v, which a project may be using under a name", pruned)
	}
}

// Agents can write the whole store. Whatever they put where a directory
// should be, nothing outside the store is removed.
func TestALinkInTheStoreLeadsThePassNowhere(t *testing.T) {
	outside := func(t *testing.T) (string, string) {
		t.Helper()
		directory := t.TempDir()
		victim := filepath.Join(directory, "coordinator-data")
		if err := os.MkdirAll(filepath.Join(victim, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		return directory, victim
	}
	check := func(t *testing.T, store *runtimeStore, victim string) {
		t.Helper()
		store.now = store.now.Add(30 * 24 * time.Hour)
		pruned, _ := store.manager.PruneRuntimes(t.Context(), store.record)
		store.now = store.now.Add(30 * 24 * time.Hour)
		again, _ := store.manager.PruneRuntimes(t.Context(), store.record)
		if len(pruned)+len(again) != 0 || !present(victim) || !present(filepath.Join(victim, "bin")) {
			t.Fatalf("pruned %v then %v; outside directory kept: %t", pruned, again, present(victim))
		}
	}
	replace := func(t *testing.T, path, target string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("the version", func(t *testing.T) {
		store := newRuntimeStore(t)
		_, victim := outside(t)
		replace(t, filepath.Join(store.root, "data", "installs", "node", "20.9.0"), victim)
		check(t, store, victim)
	})
	t.Run("the tool", func(t *testing.T) {
		store := newRuntimeStore(t)
		directory, victim := outside(t)
		replace(t, filepath.Join(store.root, "data", "installs", "node"), directory)
		check(t, store, victim)
	})
	t.Run("the installs", func(t *testing.T) {
		store := newRuntimeStore(t)
		directory, victim := outside(t)
		if err := os.Rename(victim, filepath.Join(directory, "node")); err != nil {
			t.Fatal(err)
		}
		victim = filepath.Join(directory, "node")
		if err := os.MkdirAll(filepath.Join(victim, "20.9.0", "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		replace(t, filepath.Join(store.root, "data", "installs"), directory)
		check(t, store, filepath.Join(victim, "20.9.0"))
	})
	t.Run("the data", func(t *testing.T) {
		store := newRuntimeStore(t)
		directory, _ := outside(t)
		victim := filepath.Join(directory, "installs", "node", "20.9.0")
		if err := os.MkdirAll(filepath.Join(victim, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		replace(t, filepath.Join(store.root, "data"), directory)
		check(t, store, victim)
	})
	t.Run("what mise cached for a version", func(t *testing.T) {
		store := newRuntimeStore(t)
		directory, victim := outside(t)
		store.install("node", "20.9.0")
		replace(t, filepath.Join(store.root, "cache", "node"), directory)
		if err := os.Rename(victim, filepath.Join(directory, "20.9.0")); err != nil {
			t.Fatal(err)
		}
		victim = filepath.Join(directory, "20.9.0")
		store.prune(0)
		if pruned := store.prune(8); !slices.Equal(pruned, []string{"node@20.9.0"}) || !present(victim) {
			t.Fatalf("pruned %v; outside directory kept: %t", pruned, present(victim))
		}
	})
	t.Run("a project", func(t *testing.T) {
		store := newRuntimeStore(t)
		directory, _ := outside(t)
		kept := store.install("node", "20.9.0")
		replace(t, filepath.Join(store.root, "projects", "prj_one"), directory)
		store.now = store.now.Add(30 * 24 * time.Hour)
		if pruned, err := store.manager.PruneRuntimes(t.Context(), store.record); err == nil || len(pruned) != 0 || !present(kept) {
			t.Fatalf("pruned %v, err %v", pruned, err)
		}
	})
}

// A record of unused runtimes written into the store is not the pass's own
// and cannot cut the week short.
func TestARecordInTheStoreIsNotBelieved(t *testing.T) {
	store := newRuntimeStore(t)
	kept := store.install("node", "20.9.0")
	forged := []byte(`{"node/20.9.0":"2020-01-01T00:00:00Z"}` + "\n")
	if err := os.WriteFile(filepath.Join(store.root, "unused-runtimes.json"), forged, 0o600); err != nil {
		t.Fatal(err)
	}
	if pruned := store.prune(0); len(pruned) != 0 || !present(kept) {
		t.Fatalf("pruned %v on a forged record", pruned)
	}
	if pruned := store.prune(6); len(pruned) != 0 || !present(kept) {
		t.Fatalf("pruned %v within the week", pruned)
	}
}

// A pass that could not finish does not know what was asked for meanwhile.
func TestAPassThatCouldNotFinishStartsEveryWeekOver(t *testing.T) {
	store := newRuntimeStore(t)
	kept := store.install("node", "20.9.0")
	store.prune(0)
	release, err := HoldRuntimes(store.root)
	if err != nil {
		t.Fatal(err)
	}
	store.prune(6)
	release()
	if pruned := store.prune(6); len(pruned) != 0 || !present(kept) {
		t.Fatalf("pruned %v on a week counted across a pass that did not run", pruned)
	}
	if pruned := store.prune(7); !slices.Equal(pruned, []string{"node@20.9.0"}) {
		t.Fatalf("pruned = %v", pruned)
	}
}
