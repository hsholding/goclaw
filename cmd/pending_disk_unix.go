//go:build !windows

package cmd

import "syscall"

// diskUsage reports how full the filesystem holding path is, in percent of
// the space usable by unprivileged processes, and how much of it is free.
func diskUsage(path string) (pct int, free string, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, "", false
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	avail := st.Bavail * bsize
	used := total - st.Bfree*bsize
	if used+avail == 0 {
		return 0, "", false
	}
	return int(used * 100 / (used + avail)), humanBytes(avail), true
}
