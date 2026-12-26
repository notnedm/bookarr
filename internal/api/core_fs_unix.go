//go:build linux || darwin || freebsd

package api

import "syscall"

// freeSpace is the number of bytes available to us on the filesystem of path.
func freeSpace(path string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return max(0, int64(st.Bavail)) * int64(st.Bsize)
}

// writableDir reports whether files can be created in the directory path.
func writableDir(path string) bool {
	const writeAndSearch = 0x2 | 0x1 // W_OK | X_OK
	return syscall.Access(path, writeAndSearch) == nil
}
