//go:build integration

package integrationptyattach_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pkt.systems/lingon"
	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/ptytest"
)

// Only a fixture-owned shell/PTY sets this marker. The application deliberately
// writes exactly the typed character, with no later cursor sequence to flush it.
func TestPopupCaretApplication(t *testing.T) {
	if os.Getenv("LINGON_POPUP_CARET_APP") != "1" {
		return
	}
	fmt.Print("\r\nCARET_READY\r\nINPUT>")
	var key [1]byte
	for {
		if _, err := io.ReadFull(os.Stdin, key[:]); err != nil {
			os.Exit(0)
		}
		if key[0] == '?' {
			fmt.Print("\x1b]10;?\x07")
			for {
				if _, err := io.ReadFull(os.Stdin, key[:]); err != nil {
					os.Exit(2)
				}
				if key[0] == 7 {
					break
				}
			}
			key[0] = '^'
		}
		if _, err := os.Stdout.Write(key[:]); err != nil {
			os.Exit(1)
		}
	}
}

func TestPopupSingleCaretIsVisibleWithoutAnotherKeyPTY(t *testing.T) {
	for _, mode := range []string{"host", "attach", "lingonx-local", "lingonx-relay"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("DISPLAY", "")
			t.Setenv("XAUTHORITY", "")
			h := newHarness(t, ptytest.WithClock(clock.New()))
			home := shortHomeDir(t)
			cfg := filepath.Join(home, lingon.DefaultConfigDirName)
			cleanupManagedTerminals(t, cfg)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			shell := filepath.Join(t.TempDir(), "caret-shell")
			script := "#!/bin/sh\nstty raw -echo\nexport LINGON_POPUP_CARET_APP=1\nexec " + shellQuote(exe) + " -test.run='^TestPopupCaretApplication$'\n"
			if err := os.WriteFile(shell, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var viewer *ptytest.PTYSession
			if strings.HasPrefix(mode, "lingonx-") {
				args := []string{"-s", "caret-parent", "--shell", shell, "-g", "100x20", "--disable-desktop-notifications"}
				if mode == "lingonx-local" {
					args = append(args, "--offline")
				} else {
					args = append(args, "--endpoint", h.Endpoint(), "--token", h.AccessToken(), "--insecure")
				}
				cmd := exec.Command(lingonXAliasPath(t), args...)
				cmd.Env = testAttachCLIEnv(home)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("start lingonx: %v %s", err, output)
				}
				if mode == "lingonx-local" {
					viewer = startLingonAttachHeadlessCLI(t, home, "caret-parent", 100, 20)
				} else {
					waitForSessionsWithTimeout(t, h.Clock(), h.Endpoint(), h.AccessToken(), []string{"caret-parent"}, 8*time.Second)
					viewer = startLingonAttachCLI(t, h, "caret-parent", 100, 20)
				}
			} else {
				viewer = h.StartHost(ptytest.HostOptions{SessionID: "caret-parent", Shell: shell, Cols: 100, Rows: 20,
					ConfigDir: cfg, HeadlessExecutable: buildLingonAttachBinary(t)})
				t.Cleanup(viewer.Cancel)
				popupScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("CARET_READY") })
				if mode == "attach" {
					waitForSessionsWithTimeout(t, h.Clock(), h.Endpoint(), h.AccessToken(), []string{"caret-parent"}, 8*time.Second)
					viewer = h.StartMultiAttach(ptytest.MultiAttachOptions{SessionID: "caret-parent", Cols: 100, Rows: 20})
				}
			}
			t.Cleanup(viewer.Cancel)
			popupScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("CARET_READY") })
			viewer.Send("\x0cj")
			popupScreen(t, viewer, func(s ptytest.Screen) bool {
				return strings.Contains(s.Row(10), "j hide") && strings.Contains(strings.Join(s.Lines[11:], "\n"), "INPUT>")
			})
			wait := func(popup bool, input string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				if err := viewer.WaitForScreen(ctx, func(s ptytest.Screen) bool {
					lines := s.Lines
					if popup {
						lines = lines[11:]
					}
					for _, line := range lines {
						if strings.TrimSpace(line) == "INPUT>"+input {
							return true
						}
					}
					return false
				}); err != nil {
					t.Fatalf("single-key output %q not visible: %v\n%s", input, err, viewer.Screen().String())
				}
			}
			viewer.Send("^")
			wait(true, "^") // No second key or output byte can release the first caret.
			viewer.Send("^")
			wait(true, "^^")
			viewer.Send("?") // The app queries its color, then emits a caret alone.
			wait(true, "^^^")
			viewer.Send("x^[]10;literal^G")
			wait(true, "^^^x^[]10;literal^G")
			viewer.Send("\x0cj")
			popupScreen(t, viewer, func(s ptytest.Screen) bool { return !s.Contains("j hide") })
			viewer.Send("^")
			wait(false, "^")
		})
	}
}
