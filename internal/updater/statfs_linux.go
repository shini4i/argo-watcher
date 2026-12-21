package updater

import "syscall"

// statVolume reads the filesystem holding path. Linux counts blocks in fragment-size units.
func statVolume(path string) (volumeStat, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return volumeStat{}, err
	}
	return volumeStat{
		fragmentSize: stat.Frsize,
		blockSize:    stat.Bsize,
		blocks:       stat.Blocks,
		free:         stat.Bfree,
		available:    stat.Bavail,
	}, nil
}
