package sysinfo

import (
	"io/fs"
	"path/filepath"
)

func walk(dir string, add func(int64)) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				add(fi.Size())
			}
		}
		return nil
	})
}
