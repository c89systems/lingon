package session_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/protocolpb"
	"pkt.systems/lingon/internal/ptytest"
)

// Only the script below sets this marker, inside a fixture-owned child PTY.
func TestOSCQueryApplication(t *testing.T) {
	if os.Getenv("LINGON_OSC_QUERY_APP") != "1" {
		return
	}
	count, err := strconv.Atoi(os.Getenv("LINGON_OSC_QUERY_COUNT"))
	if err != nil || count < 1 {
		os.Exit(1)
	}
	var key [1]byte
	for range count {
		for _, code := range []int{10, 11, 12} {
			fmt.Fprintf(os.Stdout, "\x1b]%d;?\x07", code)
			var reply []byte
			for {
				if _, err := io.ReadFull(os.Stdin, key[:]); err != nil {
					os.Exit(2)
				}
				reply = append(reply, key[0])
				if key[0] == 7 {
					break
				}
				if len(reply) > 128 {
					os.Exit(3)
				}
			}
			if !bytes.HasPrefix(reply, []byte(fmt.Sprintf("\x1b]%d;rgb:", code))) {
				os.Exit(4)
			}
		}
	}
	fmt.Print("\r\nOSC_READY\r\n")
	if _, err := io.ReadFull(os.Stdin, key[:]); err != nil || key[0] != 'd' {
		os.Exit(5)
	}
	fmt.Print("\r\nOSC_DONE\r\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestLocalSessionOSCQueryDoesNotSelfSustainPublish(t *testing.T) {
	testLocalSessionOSCQueries(t, 1)
}

func TestLocalSessionRepeatedOSCQueriesBoundedAfterProcessIdle(t *testing.T) {
	testLocalSessionOSCQueries(t, 200)
}

func testLocalSessionOSCQueries(t *testing.T, count int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Echo is deliberately enabled: terminal replies must not echo printable
	// query text into the viewport. All termios changes occur on owned PTYs.
	script := fmt.Sprintf("#!/bin/sh\nstty -icanon echo echoctl min 1 time 0\nexport LINGON_TEST_OWN_PTY=1 LINGON_OSC_QUERY_APP=1 LINGON_OSC_QUERY_COUNT=%d\nexec '%s' -test.run='^TestOSCQueryApplication$'\n", count, strings.ReplaceAll(exe, "'", "'\\''"))
	path := filepath.Join(t.TempDir(), "osc-query-shell")
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var renders atomic.Int64
	var raw bytes.Buffer
	var rawMu sync.Mutex
	h := ptytest.New(t, ptytest.WithClock(clock.New()))
	host := h.StartHost(ptytest.HostOptions{SessionID: "osc-query", Shell: path, Cols: 100, Rows: 24,
		OnPTYRead: func(data []byte) { rawMu.Lock(); defer rawMu.Unlock(); _, _ = raw.Write(data) },
		OnPublishFrame: func(frame *protocolpb.Frame) {
			if frame.GetSnapshot() != nil || frame.GetDiff() != nil || frame.GetScrollback() != nil {
				renders.Add(1)
			}
		},
	})
	t.Cleanup(host.Cancel)
	if err := host.WaitForScreen(ctx, func(s ptytest.Screen) bool { return s.Contains("OSC_READY") }); err != nil {
		rawMu.Lock()
		defer rawMu.Unlock()
		t.Fatalf("query replies did not finish: %v raw=%q\n%s", err, raw.String(), host.Screen().String())
	}
	if strings.Contains(host.Screen().String(), "rgb:") {
		t.Fatalf("terminal reply echo leaked into the viewport:\n%s", host.Screen().String())
	}
	if got := renders.Load(); got > 2 {
		t.Fatalf("%d color query rounds produced %d render frames", count, got)
	}
	// READY follows consumption of every reply. A second application marker and
	// joining the host give completion fences without wall-clock idle sleeps.
	host.Send("d")
	if err := host.WaitForScreen(ctx, func(s ptytest.Screen) bool { return s.Contains("OSC_DONE") }); err != nil {
		t.Fatalf("idle query process failed to finish: %v\n%s", err, host.Screen().String())
	}
	host.Cancel()
	if exited, err := host.WaitErr(3 * time.Second); !exited || (err != nil && err != context.Canceled) {
		t.Fatalf("query fixture failed to stop: exited=%v err=%v", exited, err)
	}
	if got := renders.Load(); got > 4 {
		t.Fatalf("query fixture produced %d render frames after completion", got)
	}
}
