//go:build !windows

package agent

import (
	"golang.org/x/sys/unix"
	"path/filepath"
)

func trafficFilesystemSpace(path string) (trafficSpace, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(path), &s); err != nil {
		return trafficSpace{}, err
	}
	return trafficSpace{available: uint64(s.Bavail) * uint64(s.Bsize), inodes: uint64(s.Ffree), hasInodes: s.Files > 0, readOnly: s.Flags&unix.ST_RDONLY != 0}, nil
}
