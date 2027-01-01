//go:build !linux && !darwin

package housekeeping

import (
	"io/fs"
	"time"
)

// readAt is when a file was last read, where the system says.
func readAt(fs.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
