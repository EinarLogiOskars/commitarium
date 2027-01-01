// Package housekeeping removes what a long-running stack no longer needs:
// caches that are downloaded again when missing, and records of work that
// ended long ago. It never touches a project, a checkout of work in
// progress, or anything the user made.
package housekeeping

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Removed counts what a pass deleted.
type Removed struct {
	Entries int
	Bytes   int64
}

func (removed *Removed) add(other Removed) {
	removed.Entries += other.Entries
	removed.Bytes += other.Bytes
}

// Keep runs pass once after first and then every interval, until ctx ends.
// The first pass waits so a starting stack settles before anything is
// removed; it is not a whole interval, because a desktop stack is stopped
// with the app and may never stay up that long.
func Keep(ctx context.Context, first, interval time.Duration, pass func(context.Context)) {
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		pass(ctx)
		timer.Reset(interval)
	}
}

// lastUse is when a file was last written, or read when reads count. A
// directory only counts as written: listing one to look at it reads it.
func lastUse(info fs.FileInfo, reads bool) time.Time {
	used := info.ModTime()
	if reads && !info.IsDir() {
		if read, ok := readAt(info); ok && read.After(used) {
			used = read
		}
	}
	return used
}

// ordinaryDirectory reports whether path is a directory and not a link to
// one, so nothing outside the tree it names is ever walked.
func ordinaryDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// usedSince reports whether anything under path was used at or after
// cutoff. What cannot be read counts as used, so it stays.
func usedSince(path string, cutoff time.Time, reads bool) bool {
	used := false
	err := filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !lastUse(info, reads).Before(cutoff) {
			used = true
			return fs.SkipAll
		}
		return nil
	})
	return used || err != nil
}

// size is the bytes of the files under path, as far as they can be read.
func size(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// removeWhole deletes path and everything under it.
func removeWhole(path string) Removed {
	bytes := size(path)
	if err := os.RemoveAll(path); err != nil {
		return Removed{}
	}
	return Removed{Entries: 1, Bytes: bytes}
}

// trimWholes removes each entry of directory that had no use since cutoff,
// whole or not at all: for caches whose entries only work complete, such as
// one version's headers.
func trimWholes(ctx context.Context, directory string, cutoff time.Time, reads bool) Removed {
	var removed Removed
	if !ordinaryDirectory(directory) {
		return removed
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return removed
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return removed
		}
		path := filepath.Join(directory, entry.Name())
		if !usedSince(path, cutoff, reads) {
			removed.add(removeWhole(path))
		}
	}
	return removed
}

// trimFiles removes each file under directory that had no use since cutoff,
// and the directories that leaves empty: for caches that fetch a missing
// file again, and for records kept one file each. A directory named in skip
// is left alone with everything in it.
func trimFiles(ctx context.Context, directory string, cutoff time.Time, reads bool, skip ...string) Removed {
	var removed Removed
	if !ordinaryDirectory(directory) {
		return removed
	}
	// Directories old enough to go once empty, deepest last.
	var old []string
	_ = filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path == directory {
				return nil
			}
			for _, name := range skip {
				if entry.Name() == name {
					return fs.SkipDir
				}
			}
			// Read before its files go, which would make it look new.
			if info.ModTime().Before(cutoff) {
				old = append(old, path)
			}
			return nil
		}
		if lastUse(info, reads).Before(cutoff) && os.Remove(path) == nil {
			removed.Entries++
			if info.Mode().IsRegular() {
				removed.Bytes += info.Size()
			}
		}
		return nil
	})
	for index := len(old) - 1; index >= 0; index-- {
		// Fails, as it should, on a directory that still holds something.
		_ = os.Remove(old[index])
	}
	return removed
}
