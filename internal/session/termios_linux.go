//go:build linux

package session

import (
	"os"

	"golang.org/x/sys/unix"
)

func readTermios(file *os.File) (unix.Termios, error) {
	var value unix.Termios
	err := withTTYDescriptor(file, func(fd int) error {
		termios, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		if err == nil {
			value = *termios
		}
		return err
	})
	return value, err
}
