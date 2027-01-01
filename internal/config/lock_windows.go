// SPDX-License-Identifier: Apache-2.0

package config

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile waits until no other process has the lock. The system releases it
// when the process ends.
func lockFile(path string) (unlock func(), err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}
