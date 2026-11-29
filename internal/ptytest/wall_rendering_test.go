package ptytest_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/protocolpb"
	"pkt.systems/lingon/internal/ptytest"
	"pkt.systems/lingon/internal/relayclient"
	"pkt.systems/lingon/internal/terminal"
)

const reportedWallMessage = "Implemented delayed last-client shutdown and /terminate as /quit now. 32 focused Debug and 13 musl checks passed; x86_64 musl cai rebuilt. Commit 1453512; worktree clean."

func TestWallReportedMessageRenderingPTY(t *testing.T) {
	for _, cols := range []int{40, 80, 132} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			testWallRenderingPTY(t, cols, false)
		})
	}
}

func TestConcurrentWallRenderingPTY(t *testing.T) {
	for _, cols := range []int{40, 80, 132} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			testWallRenderingPTY(t, cols, true)
		})
	}
}

func testWallRenderingPTY(t *testing.T, cols int, concurrent bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	recorder := ptytest.NewWSRecorder()
	clk := clock.NewMock()
	h := ptytest.New(t, ptytest.WithClock(clk), ptytest.WithWSRecorder(recorder))
	shell := filepath.Join(t.TempDir(), "shell")
	// All terminal controls stay in the child PTYs owned by the harness.
	if err := os.WriteFile(shell, []byte(`#!/bin/sh
draw() {
 row=2
 while [ "$row" -le 23 ]; do
  printf '\033[%s;1H\033[38;5;%smROW-%02d background content' "$row" "$((row+30))" "$row"
  row=$((row+1))
 done
 printf '\033[0m\033[24;1HREADY> '
}
draw
while IFS= read -r line; do
 draw
 printf '\033[23;1HREPLY:%s\033[24;8H' "$line"
done
`), 0700); err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	t.Cleanup(resume)
	host := h.StartHost(ptytest.HostOptions{SessionID: "wall-render", SessionName: "wall-render", Cols: cols, Rows: 24, Shell: shell, DisableDesktopNotifications: true,
		OnPublishWall: func(wall *protocolpb.Wall) {
			if !concurrent || wall.Message != reportedWallMessage {
				return
			}
			arrived <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
		},
	})
	t.Cleanup(host.Cancel)
	waitSearchScreen(t, host, func(s ptytest.Screen) bool { return s.Contains("READY>") })
	waitRestoreHost(t, recorder, "wall-render")
	if concurrent {
		// Two publishers belong to one host viewport. Their WebSocket readers
		// can enter the host wall callback concurrently, unlike one attach reader.
		host.Send("\x0cc")
		if err := recorder.WaitForFrame(ctx, func(record ptytest.FrameRecord) bool {
			if record.Role != "host" || record.Direction != ptytest.DirServerToClient {
				return false
			}
			var frame protocolpb.Frame
			if proto.Unmarshal(record.Raw, &frame) != nil {
				return false
			}
			return len(frame.GetSessions().GetSessions()) == 2
		}); err != nil {
			t.Fatal(err)
		}
		host.Send("\x0c/wall-render\rparent-ready\r")
		waitSearchScreen(t, host, func(s ptytest.Screen) bool { return s.Contains("REPLY:parent-ready") })
	}
	viewer := h.StartMultiAttach(ptytest.MultiAttachOptions{SessionID: "wall-render", Cols: cols, Rows: 24, DisableDesktopNotifications: true})
	t.Cleanup(viewer.Cancel)
	waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("READY>") })
	before := []terminal.Snapshot{host.Snapshot(), viewer.Snapshot()}
	sendWall := func(message string) error {
		_, err := relayclient.SendWall(ctx, h.Endpoint(), h.AccessToken(), message, filepath.Join(filepath.Dir(h.AuthFile()), "tls"), false)
		return err
	}
	if concurrent {
		if err := sendWall(reportedWallMessage); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			select {
			case <-arrived:
			case <-ctx.Done():
				t.Fatal("both host publishers did not enter the wall callback")
			}
		}
		// Queue a distinct replacement while both host readers are paused on
		// the first wall, then release both callbacks at the same instant.
		if err := sendWall("Implemented delayed SECOND wall; distinct replacement text. " + reportedWallMessage); err != nil {
			t.Fatal(err)
		}
		resume()
		for _, terminal := range []*ptytest.PTYSession{host, viewer} {
			waitSearchScreen(t, terminal, func(s ptytest.Screen) bool { return s.Contains("Implemented delayed SECOND") })
		}
	} else if err := sendWall(reportedWallMessage); err != nil {
		t.Fatal(err)
	}
	for _, terminal := range []*ptytest.PTYSession{host, viewer} {
		waitSearchScreen(t, terminal, func(s ptytest.Screen) bool { return s.Contains("Implemented delayed") })
		screen := terminal.Screen()
		if !screen.Contains("READY>") || strings.ContainsAny(screen.String(), "\x1b\ufffd") {
			t.Fatalf("wall corrupted terminal: %s", screen.String())
		}
	}
	viewer.Send("live-wall\r")
	for _, terminal := range []*ptytest.PTYSession{host, viewer} {
		waitSearchScreen(t, terminal, func(s ptytest.Screen) bool { return s.Contains("REPLY:live-wall") && s.Contains("Implemented delayed") })
	}
	// A second notification must replace the first, including its longer text.
	if _, err := relayclient.SendWall(ctx, h.Endpoint(), h.AccessToken(), "SHORT-WALL", filepath.Join(filepath.Dir(h.AuthFile()), "tls"), false); err != nil {
		t.Fatal(err)
	}
	for _, terminal := range []*ptytest.PTYSession{host, viewer} {
		waitSearchScreen(t, terminal, func(s ptytest.Screen) bool { return s.Contains("SHORT-WALL") && !s.Contains("Implemented delayed") })
	}
	// Advance the application clock rather than waiting for the wall timeout.
	clk.Add(6 * time.Second)
	for i, terminal := range []*ptytest.PTYSession{host, viewer} {
		waitSearchScreen(t, terminal, func(s ptytest.Screen) bool {
			return !s.Contains("SHORT-WALL") && s.Contains("ROW-12 background content")
		})
		after := terminal.Snapshot()
		// Row 1 contains timed status; row 23 contains the new reply.
		for cell := cols; cell < 22*cols; cell++ {
			if before[i].Cells[cell] != after.Cells[cell] {
				t.Fatalf("wall did not restore row %d col %d: before=%+v after=%+v", cell/cols+1, cell%cols+1, before[i].Cells[cell], after.Cells[cell])
			}
		}
	}
	viewer.Send("after-wall\r")
	waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("REPLY:after-wall") })
}
