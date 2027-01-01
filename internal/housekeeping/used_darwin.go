package housekeeping

import (
	"io/fs"
	"syscall"
	"time"
)

// readAt is when a file was last read, where the system says.
func readAt(info fs.FileInfo) (time.Time, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(int64(stat.Atimespec.Sec), int64(stat.Atimespec.Nsec)), true
}
