//go:build !windows

package storage

import (
	"golang.org/x/sys/unix"
	"path/filepath"
)

func Probe(path string) (Space, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(path), &s); err != nil {
		return Space{}, err
	}
	return Space{Available: uint64(s.Bavail) * uint64(s.Bsize), Inodes: uint64(s.Ffree), InodesKnown: s.Files > 0, ReadOnly: s.Flags&unix.ST_RDONLY != 0}, nil
}
