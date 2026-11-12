package storage

import (
	"golang.org/x/sys/windows"
	"path/filepath"
)

func Probe(path string) (Space, error) {
	p, e := windows.UTF16PtrFromString(filepath.Dir(path))
	if e != nil {
		return Space{}, e
	}
	var a, t, f uint64
	e = windows.GetDiskFreeSpaceEx(p, &a, &t, &f)
	return Space{Available: a}, e
}
