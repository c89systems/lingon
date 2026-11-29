//go:build !linux && !darwin && !freebsd

package session

import "os"

func disableTTYEcho(_ *os.File) (restore func(), caretEcho bool, err error) {
	// Without termios access, allow matching for a possible printable echo.
	return nil, true, nil
}
