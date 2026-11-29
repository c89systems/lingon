package ptytest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/protocolpb"
)

type shutdownOutput struct {
	io.Writer
	file    *os.File
	blocked atomic.Bool
	entered chan struct{}
	once    sync.Once
}

func (w *shutdownOutput) Write(data []byte) (int, error) {
	if w.blocked.Load() {
		return 0, syscall.EAGAIN
	}
	return w.Writer.Write(data)
}

func (w *shutdownOutput) SyscallConn() (syscall.RawConn, error) {
	raw, err := w.file.SyscallConn()
	if err != nil {
		return nil, err
	}
	return shutdownRaw{RawConn: raw, entered: func() { w.once.Do(func() { close(w.entered) }) }}, nil
}

type shutdownRaw struct {
	syscall.RawConn
	entered func()
}

func outputShutdownShell(t *testing.T) string {
	t.Helper()
	shell := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf '\\nREADY> '\nwhile IFS= read -r line; do printf '\\nREPLY:%s\\nREADY> ' \"$line\"; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return shell
}

func (r shutdownRaw) Write(fn func(uintptr) bool) error {
	return r.RawConn.Write(func(fd uintptr) bool { r.entered(); return fn(fd) })
}

func TestAttachCancellationUnderOutputBackpressurePTY(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(fmt.Sprintf("multi=%v", multi), func(t *testing.T) {
			clk := clock.NewMock()
			initialTime := clk.Now()
			recorder := NewWSRecorder()
			h := New(t, WithClock(clk), WithWSRecorder(recorder))
			shell := outputShutdownShell(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			host := h.StartHost(HostOptions{SessionID: "output-shutdown", Shell: shell, Cols: 80, Rows: 24, DisableDesktopNotifications: true})
			t.Cleanup(host.Cancel)
			if err := host.WaitForScreen(ctx, func(s Screen) bool { return s.Contains("READY>") }); err != nil {
				t.Fatal(err)
			}
			if err := recorder.WaitForFrame(ctx, func(record FrameRecord) bool {
				var frame protocolpb.Frame
				return record.Role == "host" && record.Direction == DirServerToClient && proto.Unmarshal(record.Raw, &frame) == nil && len(frame.GetSessions().GetSessions()) > 0
			}); err != nil {
				t.Fatal(err)
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = writer.Close(); _ = reader.Close() })
			raw, err := writer.SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			var fillErr error
			if err := raw.Control(func(fd uintptr) {
				fillErr = unix.SetNonblock(int(fd), true)
				if fillErr != nil {
					return
				}
				for {
					_, fillErr = unix.Write(int(fd), make([]byte, 4096))
					if errors.Is(fillErr, syscall.EINTR) {
						continue
					}
					if fillErr != nil {
						return
					}
				}
			}); err != nil || !errors.Is(fillErr, syscall.EAGAIN) {
				t.Fatalf("fill owned pipe: %v / %v", err, fillErr)
			}
			var output *shutdownOutput
			wrap := func(w io.Writer) io.Writer {
				output = &shutdownOutput{Writer: w, file: writer, entered: make(chan struct{})}
				return output
			}
			var viewer *PTYSession
			if multi {
				viewer = h.StartMultiAttach(MultiAttachOptions{SessionID: "output-shutdown", Cols: 80, Rows: 24, WrapOutput: wrap, DisableDesktopNotifications: true})
			} else {
				viewer = h.StartAttach(AttachOptions{SessionID: "output-shutdown", Cols: 80, Rows: 24, WrapOutput: wrap, RequestControl: true, DisableDesktopNotifications: true})
			}
			t.Cleanup(viewer.Cancel)
			if err := viewer.WaitForScreen(ctx, func(s Screen) bool { return s.Contains("READY>") }); err != nil {
				t.Fatal(err)
			}
			output.blocked.Store(true)
			viewer.Send("blocked-render\r")
			select {
			case <-output.entered:
			case <-ctx.Done():
				t.Fatal("render did not reach native output backpressure")
			}
			// Cancel only the application. Keep the output descriptor open and
			// full until Run exits, so descriptor closure cannot mask a stuck wait.
			viewer.cancel()
			// Release a pending read on the separate owned input PTY. Otherwise
			// the existing input-reader grace timer can wait on frozen model time.
			// This neither drains nor closes the backpressured output descriptor.
			viewer.Send("\r")
			exitCtx, exitCancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer exitCancel()
			select {
			case <-viewer.runErr:
			case <-exitCtx.Done():
				t.Fatal("attach did not exit while output remained backpressured")
			}
			if !clk.Now().Equal(initialTime) {
				t.Fatal("shutdown required model time to advance")
			}
			host.Send("host-still-live\r")
			if err := host.WaitForScreen(ctx, func(s Screen) bool { return s.Contains("REPLY:host-still-live") }); err != nil {
				t.Fatal("attach shutdown blocked the host local TTY:", err)
			}
		})
	}
}

func TestHostLocalTTYDoesNotWaitForRelayRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	recorder := NewWSRecorder()
	requested := make(chan struct{})
	release := make(chan struct{})
	var entered, resumed sync.Once
	resume := func() { resumed.Do(func() { close(release) }) }
	h := New(t, WithClock(clock.NewMock()), WithWSRecorder(recorder), WithRequestHook(func(request *http.Request) {
		if !strings.HasSuffix(request.URL.Path, "/ws/host") {
			return
		}
		entered.Do(func() { close(requested) })
		select {
		case <-release:
		case <-ctx.Done():
		}
	}))
	t.Cleanup(resume)
	host := h.StartHost(HostOptions{SessionID: "registration-independent", Shell: outputShutdownShell(t), Cols: 80, Rows: 24, DisableDesktopNotifications: true})
	t.Cleanup(host.Cancel)
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("publisher never attempted registration")
	}
	host.Send("before-registration\r")
	if err := host.WaitForScreen(ctx, func(s Screen) bool { return s.Contains("REPLY:before-registration") }); err != nil {
		t.Fatal("host local TTY waited for relay registration:", err)
	}
	resume()
	if err := recorder.WaitForFrame(ctx, func(record FrameRecord) bool {
		var frame protocolpb.Frame
		return record.Role == "host" && record.Direction == DirServerToClient && proto.Unmarshal(record.Raw, &frame) == nil && len(frame.GetSessions().GetSessions()) > 0
	}); err != nil {
		t.Fatal(err)
	}
	host.Send("after-registration\r")
	if err := host.WaitForScreen(ctx, func(s Screen) bool { return s.Contains("REPLY:after-registration") }); err != nil {
		t.Fatal("host local TTY stopped after registration:", err)
	}
}
