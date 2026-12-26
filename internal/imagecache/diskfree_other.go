//go:build !linux && !darwin

package imagecache

// freeSpace is not detected here.
func freeSpace(string) (uint64, bool) { return 0, false }
