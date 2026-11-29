package attach

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/protocolpb"
	"pkt.systems/lingon/internal/terminal"
	"pkt.systems/lingon/internal/testutil"
)

func TestStoppedRenderLoopIgnoresLateRequestsAndCanRestart(t *testing.T) {
	var output testutil.OutputBuffer
	client := &Client{Stdout: &output, Clock: clock.NewMock(), TermSize: func() (int, int) { return 2, 2 }}
	client.lastSnapshot = &protocolpb.Snapshot{Cols: 2, Rows: 2, Runes: []uint32{'a', 'b', 'c', 'd'}}
	stop := client.startRenderLoop(context.Background())
	client.requestRenderCurrent()
	stop()
	before := output.String()
	client.requestRenderCurrent() // models a late timer/frame notification
	if output.String() != before {
		t.Fatal("stopped render worker wrote after shutdown")
	}
	// A new connection can own a fresh worker; the old stop remains idempotent.
	stopNext := client.startRenderLoop(context.Background())
	stop()
	client.requestRenderCurrent()
	stopNext()
	before = output.String()
	client.requestRenderCurrent()
	if output.String() != before {
		t.Fatal("restarted worker wrote after its shutdown")
	}
}

func TestStoppedClientStillRendersLiveWindowButNotCancelledWorker(t *testing.T) {
	var output testutil.OutputBuffer
	owner, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &Client{Stdout: terminal.NewLockedWriter(owner, &output, nil), Clock: clock.NewMock(), TermSize: func() (int, int) { return 2, 2 }}
	client.lastSnapshot = &protocolpb.Snapshot{Cols: 2, Rows: 2, Runes: []uint32{'a', 'b', 'c', 'd'}}
	stop := client.startRenderLoop(owner)
	stop()
	operation, stopOperation := context.WithCancel(owner)
	stopOperation()
	client.renderSnapshotWithContext(operation, client.snapshotOrBlank())
	if output.String() != "" {
		t.Fatal("cancelled worker fell back to the live window context")
	}
	client.RenderDisabled()
	before := output.String()
	if before == "" {
		t.Fatal("stopped transport prevented live window rendering")
	}
	cancel()
	client.RenderDisabled()
	if output.String() != before {
		t.Fatal("closed window still accepted output")
	}
}

type blockedRenderOutput struct {
	*os.File
	entered chan struct{}
	once    sync.Once
}

func (w *blockedRenderOutput) Write(data []byte) (int, error) {
	raw, err := w.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var writeErr error
	if err := raw.Write(func(fd uintptr) bool { n, writeErr = unix.Write(int(fd), data); return true }); err != nil {
		return 0, err
	}
	if errors.Is(writeErr, syscall.EAGAIN) {
		w.once.Do(func() { close(w.entered) })
	}
	return max(n, 0), writeErr
}

func TestStopRenderLoopCancelsBackpressureWithLiveOwner(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "shared"}[shared], func(t *testing.T) {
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
			blocked := &blockedRenderOutput{File: writer, entered: make(chan struct{})}
			var output io.Writer = blocked
			if shared {
				output = terminal.NewLockedWriter(t.Context(), blocked, nil)
			}
			client := &Client{Stdout: output, Clock: clock.NewMock(), TermSize: func() (int, int) { return 2, 2 }}
			client.lastSnapshot = &protocolpb.Snapshot{Cols: 2, Rows: 2, Runes: []uint32{'a', 'b', 'c', 'd'}}
			stop := client.startRenderLoop(context.Background())
			client.requestRenderCurrent()
			bound, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			select {
			case <-blocked.entered:
			case <-bound.Done():
				t.Fatal("worker did not reach output backpressure")
			}
			done := make(chan struct{})
			go func() { stop(); close(done) }()
			select {
			case <-done:
			case <-bound.Done():
				t.Fatal("worker stop waited for output readiness with a live owner")
			}
		})
	}
}
