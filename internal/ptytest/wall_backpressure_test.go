package ptytest_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/ptytest"
	"pkt.systems/lingon/internal/relayclient"
)

// interruptedWallOutput reproduces an OS write that delivers a frame prefix
// before reporting temporary backpressure. Its descriptor is test-owned.
type interruptedWallOutput struct {
	*os.File
	armed   atomic.Bool
	hit     chan struct{}
	release chan struct{}
}

func (w *interruptedWallOutput) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "Implemented delayed") && w.armed.CompareAndSwap(true, false) && len(data) > 1 {
		n, err := w.File.Write(data[:1])
		if err != nil {
			return n, err
		}
		close(w.hit)
		<-w.release
		return n, syscall.EAGAIN
	}
	return w.File.Write(data)
}

func TestWallBackpressurePreservesControlStreamPTY(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(fmt.Sprintf("multi=%v", multi), func(t *testing.T) {
			clk := clock.NewMock()
			recorder := ptytest.NewWSRecorder()
			h := ptytest.New(t, ptytest.WithClock(clk), ptytest.WithWSRecorder(recorder))
			host := h.StartHost(ptytest.HostOptions{SessionID: "wall-output", Cols: 80, Rows: 24, Shell: restoreShell(t), DisableDesktopNotifications: true})
			t.Cleanup(host.Cancel)
			waitSearchScreen(t, host, func(s ptytest.Screen) bool { return s.Contains("READY>") })
			waitRestoreHost(t, recorder, "wall-output")
			var output *interruptedWallOutput
			wrap := func(w io.Writer) io.Writer {
				output = &interruptedWallOutput{File: w.(*os.File), hit: make(chan struct{}), release: make(chan struct{})}
				return output
			}
			var viewer *ptytest.PTYSession
			if multi {
				viewer = h.StartMultiAttach(ptytest.MultiAttachOptions{SessionID: "wall-output", Cols: 80, Rows: 24, WrapOutput: wrap, DisableDesktopNotifications: true})
			} else {
				viewer = h.StartAttach(ptytest.AttachOptions{SessionID: "wall-output", Cols: 80, Rows: 24, WrapOutput: wrap, RequestControl: true, DisableDesktopNotifications: true})
			}
			var once sync.Once
			resume := func() { once.Do(func() { close(output.release) }) }
			t.Cleanup(func() { resume(); viewer.Cancel() })
			waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("READY>") })
			// The application clock remains frozen: output recovery must use OS
			// readiness, rather than sleeping on a UI timer.
			output.armed.Store(true)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if _, err := relayclient.SendWall(ctx, h.Endpoint(), h.AccessToken(), reportedWallMessage, filepath.Join(filepath.Dir(h.AuthFile()), "tls"), false); err != nil {
				t.Fatal(err)
			}
			select {
			case <-output.hit:
			case <-ctx.Done():
				t.Fatal("wall output did not reach the injected backpressure")
			}
			if _, err := relayclient.SendWall(ctx, h.Endpoint(), h.AccessToken(), "SECOND complete notification; "+reportedWallMessage, filepath.Join(filepath.Dir(h.AuthFile()), "tls"), false); err != nil {
				t.Fatal(err)
			}
			resume()
			if err := viewer.WaitForScreen(ctx, func(s ptytest.Screen) bool {
				return s.Contains("Broadcast from") && s.Contains("SECOND complete notification")
			}); err != nil {
				t.Fatalf("interrupted wall control stream was lost: %v\n%s", err, viewer.Screen().String())
			}
			if screen := viewer.Screen().String(); strings.Contains(screen, "[0m") || strings.ContainsRune(screen, '\ufffd') {
				t.Fatalf("wall leaked control sequence fragments: %s", screen)
			}
			viewer.Send("after-backpressure\r")
			waitSearchScreen(t, viewer, func(s ptytest.Screen) bool { return s.Contains("REPLY:after-backpressure") })
		})
	}
}
