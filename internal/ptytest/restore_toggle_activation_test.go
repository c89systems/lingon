package ptytest_test

import (
	"context"
	"fmt"
	"regexp"
	"testing"
	"time"

	"pkt.systems/lingon/internal/attach"
	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/ptytest"
	"pkt.systems/lingon/internal/terminal"
)

func TestRestoreOffResizesActivatedRemoteSessionPTY(t *testing.T) {
	for _, tc := range []struct{ cached, geometry bool }{{false, false}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("cached=%v/geometry=%v", tc.cached, tc.geometry), func(t *testing.T) {
			cached := tc.cached
			recorder := ptytest.NewWSRecorder()
			h := ptytest.New(t, ptytest.WithClock(clock.NewMock()), ptytest.WithWSRecorder(recorder))
			first := h.StartHost(ptytest.HostOptions{SessionID: "alpha", SessionName: "alpha", Cols: 100, Rows: 30, Shell: restoreShell(t), AllowRemoteResize: true})
			t.Cleanup(first.Cancel)
			waitSearchScreen(t, first, func(s ptytest.Screen) bool { return s.Contains("READY>") })
			waitRestoreHost(t, recorder, "alpha")
			discovered := make(chan struct{}, 1)
			var geometry *terminal.WindowSize
			if tc.geometry {
				geometry = &terminal.WindowSize{Cols: 100, Rows: 30}
			}
			viewer := h.StartMultiAttach(ptytest.MultiAttachOptions{SessionID: "alpha", Cols: 80, Rows: 24, Restore: true, Geometry: geometry,
				OnView: func(_ string, client *attach.Client) {
					onSessions := client.OnSessions
					client.OnSessions = func(sessions []attach.SessionInfo) {
						onSessions(sessions)
						for _, session := range sessions {
							if session.ID == "beta" {
								select {
								case discovered <- struct{}{}:
								default:
								}
							}
						}
					}
				},
			})
			t.Cleanup(viewer.Cancel)
			waitRestoreRequest(t, viewer, 100, 30)
			viewer.Resize(100, 30)
			viewer.Send("alpha-ready\r")
			waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("REPLY:alpha-ready SIZE:30 100") })
			startTarget := func() {
				target := h.StartHost(ptytest.HostOptions{SessionID: "beta", SessionName: "beta", Cols: 80, Rows: 24, Shell: restoreShell(t), AllowRemoteResize: true})
				t.Cleanup(target.Cancel)
				waitSearchScreen(t, target, func(s ptytest.Screen) bool { return s.Contains("READY>") })
				waitRestoreHost(t, recorder, "beta")
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				select {
				case <-discovered:
				case <-ctx.Done():
					t.Fatal("attach did not discover beta")
				}
			}
			if cached {
				startTarget()
				viewer.Send("\x0c/beta\r")
				waitRestoreRequest(t, viewer, 80, 24)
				viewer.Resize(80, 24)
				viewer.Send("beta-ready\r")
				waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("REPLY:beta-ready SIZE:24 80") })
				viewer.Send("\x0c/alpha\r")
				waitRestoreRequest(t, viewer, 100, 30)
				viewer.Resize(100, 30)
				viewer.Send("back-alpha\r")
				waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("REPLY:back-alpha SIZE:30 100") })
			}
			viewer.Send("\x0c!")
			waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("Restore off") })
			if !cached {
				startTarget()
			}
			viewer.DrainRaw()
			viewer.Send("\x0c/beta\r")
			// No keyboard input or Ctrl+L 0 is sent to repair the activated PTY.
			// Its authoritative snapshot must acknowledge the current outer size.
			waitGeometrySnapshot(t, recorder, "beta", 100, 30)
			viewer.Send("after-switch\r")
			waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("REPLY:after-switch SIZE:30 100") })
			if cols, rows := viewer.TTYSize(); cols != 100 || rows != 30 {
				t.Fatalf("outer terminal changed to %dx%d", cols, rows)
			}
			if raw := viewer.DrainRaw(); regexp.MustCompile("\x1b\\[8;[0-9]+;[0-9]+t").MatchString(raw) {
				t.Fatalf("restore-off activation resized the outer window: %q", raw)
			}
		})
	}
}
