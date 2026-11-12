package agent

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

func readLedgerFile(path string, limit int) ([]byte, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("traffic state must be a regular file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e == nil && len(data) > limit {
		return nil, errors.New("traffic state file exceeds limit")
	}
	return data, e
}
func writeLedgerFile(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".traffic-transfer-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	closed := f.Close()
	if e == nil {
		e = closed
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	if runtime.GOOS != "windows" {
		d, e := os.Open(filepath.Dir(path))
		if e != nil {
			return journalCommitError{e}
		}
		defer d.Close()
		if e = d.Sync(); e != nil {
			return journalCommitError{e}
		}
	}
	return nil
}

// Persist every newly created directory entry before fencing the source. Syncing
// only the destination's contents does not make its name durable in its parent.
func makeLedgerDirectory(path string) error {
	var missing []string
	for p := path; ; p = filepath.Dir(p) {
		if _, e := os.Stat(p); e == nil {
			break
		} else if !os.IsNotExist(e) {
			return e
		}
		missing = append(missing, p)
		if filepath.Dir(p) == p {
			return errors.New("traffic directory has no existing ancestor")
		}
	}
	if e := os.MkdirAll(path, 0700); e != nil {
		return e
	}
	if runtime.GOOS != "windows" {
		for i := len(missing) - 1; i >= 0; i-- {
			d, e := os.Open(filepath.Dir(missing[i]))
			if e != nil {
				return e
			}
			e = d.Sync()
			_ = d.Close()
			if e != nil {
				return e
			}
		}
	}
	return nil
}
