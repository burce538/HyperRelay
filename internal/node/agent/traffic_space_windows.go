package agent

import (
	"golang.org/x/sys/windows"
	"path/filepath"
)

func trafficFilesystemSpace(path string) (trafficSpace, error) {
	p, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return trafficSpace{}, err
	}
	var available, total, free uint64
	if err = windows.GetDiskFreeSpaceEx(p, &available, &total, &free); err != nil {
		return trafficSpace{}, err
	}
	return trafficSpace{available: available}, nil
}
