//go:build linux

package session

import (
	"os"

	"golang.org/x/sys/unix"
)

func disableTTYEcho(file *os.File) (restore func(), caretEcho bool, err error) {
	var original unix.Termios
	changed := false
	err = withTTYDescriptor(file, func(fd int) error {
		termios, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		if err != nil {
			return err
		}
		if termios.Lflag&unix.ECHO == 0 {
			return nil
		}
		caretEcho = termios.Lflag&unix.ECHOCTL != 0
		original = *termios
		termios.Lflag &^= unix.ECHO
		changed = true
		return unix.IoctlSetTermios(fd, unix.TCSETS, termios)
	})
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return nil, false, nil
	}
	return func() {
		_ = withTTYDescriptor(file, func(fd int) error {
			return unix.IoctlSetTermios(fd, unix.TCSETS, &original)
		})
	}, caretEcho, nil
}
