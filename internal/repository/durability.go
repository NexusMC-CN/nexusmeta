package repository

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

var errLimits = errors.New("manifest exceeds file or byte budget")

// Windows does not expose portable directory fsync through os.File.Sync.
// Windows guarantees here cover process interruption, not sudden power loss.
func syncDirectory(p string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, e := os.Open(p)
	if e != nil {
		return e
	}
	return errors.Join(f.Sync(), f.Close())
}
func syncTree(p string) error {
	return filepath.WalkDir(p, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return syncDirectory(path)
		}
		return nil
	})
}
func committedSync(p string) error {
	if e := syncDirectory(p); e != nil {
		return fmt.Errorf("entry renamed but commit durability is uncertain: %w", e)
	}
	return nil
}

// Change only the newly created export tree, never the private source store.
func publicExportModes(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		mode := os.FileMode(0644)
		if d.IsDir() {
			mode = 0755
		}
		return os.Chmod(p, mode)
	})
}
