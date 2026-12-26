//go:build !(linux || darwin || freebsd)

package api

import "os"

// freeSpace is unknown on this platform.
func freeSpace(string) int64 { return 0 }

// writableDir reports whether files can be created in the directory path.
func writableDir(path string) bool {
	f, err := os.CreateTemp(path, ".bookarr-*")
	if err != nil {
		return false
	}
	f.Close()
	return os.Remove(f.Name()) == nil
}
