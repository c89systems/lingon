//go:build linux || darwin || freebsd

package session

import "os"

// withTTYDescriptor retains the descriptor throughout the ioctl operation,
// including a read-modify-write pair. Concurrent Close cannot reuse it.
func withTTYDescriptor(file *os.File, fn func(int) error) error {
	raw, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var ioctlErr error
	if err := raw.Control(func(fd uintptr) {
		ioctlErr = fn(int(fd))
	}); err != nil {
		return err
	}
	return ioctlErr
}
