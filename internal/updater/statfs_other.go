//go:build !linux && !darwin

package updater

import "errors"

// statVolume is not implemented on this platform; the cache usage reports an error.
func statVolume(string) (volumeStat, error) {
	return volumeStat{}, errors.New("reading the volume size is not supported on this platform")
}
