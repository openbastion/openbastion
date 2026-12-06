//go:build unix

package engine

import (
	"io/fs"
	"path/filepath"
	"syscall"
)

// allocatedBytes is the space dir takes on disk, its sparse files counted by their blocks — the
// virtual disk is a 40 GB sparse file that Setup fills. -1 when it cannot be read.
func allocatedBytes(dir string) int64 {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				total += int64(st.Blocks) * 512
			}
		}
		return nil
	})
	if err != nil {
		return -1
	}
	return total
}
