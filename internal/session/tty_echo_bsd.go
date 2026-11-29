//go:build darwin || freebsd

package session

import (
	"os"

	"golang.org/x/sys/unix"
)

func disableTTYEcho(file *os.File) (restore func(), caretEcho bool, err error) {
	err = withTTYDescriptor(file, func(fd int) error {
		settings, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
		if err == nil {
			const flags = unix.ECHO | unix.ECHOCTL
			caretEcho = settings.Lflag&flags == flags
		}
		return err
	})
	// BSD leaves echo enabled and filters the exact caret-encoded reply.
	return nil, caretEcho, err
}
