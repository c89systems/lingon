package terminal

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type interleavingWriter struct {
	mu     sync.Mutex
	buf    strings.Builder
	active atomic.Int32
}

type blockedContextFrame struct{ *observedWritableConn }

func (w blockedContextFrame) Write([]byte) (int, error) { return 0, syscall.EAGAIN }

func TestLockedWriterCancellationReleasesFrameLock(t *testing.T) {
	for _, tc := range []struct {
		name                string
		cancelOwner, nested bool
	}{{"operation", false, false}, {"owner", true, false}, {"nested operation", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			reader, file, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close(); _ = reader.Close() })
			raw, err := file.SyscallConn()
			if err != nil {
				t.Fatal(err)
			}
			var fillErr error
			if err := raw.Control(func(fd uintptr) {
				fillErr = unix.SetNonblock(int(fd), true)
				if fillErr != nil {
					return
				}
				chunk := make([]byte, 4096)
				for {
					_, fillErr = unix.Write(int(fd), chunk)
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
			owner, stopOwner := context.WithCancel(t.Context())
			defer stopOwner()
			operation, stopOperation := context.WithCancel(t.Context())
			defer stopOperation()
			blocked := blockedContextFrame{&observedWritableConn{Conn: file, entered: make(chan struct{})}}
			var sink io.Writer = blocked
			if tc.nested {
				sink = NewLockedWriter(owner, sink, nil)
			}
			var mu sync.Mutex
			writer := NewLockedWriter(owner, sink, &mu)
			done := make(chan error, 1)
			go func() { _, err := writer.WriteContext(operation, []byte("frame")); done <- err }()
			bound, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			select {
			case <-blocked.entered:
			case <-bound.Done():
				t.Fatal("frame did not reach native readiness wait")
			}
			if mu.TryLock() {
				mu.Unlock()
				t.Fatal("frame lock released before cancellation")
			}
			if tc.cancelOwner {
				stopOwner()
			} else {
				stopOperation()
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatal("write did not report cancellation:", err)
				}
			case <-bound.Done():
				t.Fatal("cancellation did not stop output readiness wait")
			}
			if !mu.TryLock() {
				t.Fatal("cancelled frame retained the terminal mutex")
			}
			mu.Unlock()
		})
	}
}

type interruptedFrameWriter struct {
	*os.File
	first   bool
	waiting chan struct{}
	release chan struct{}
}

func (w *interruptedFrameWriter) Write(data []byte) (int, error) {
	if w.first {
		w.first = false
		n, err := w.File.Write(data[:1])
		if err != nil {
			return n, err
		}
		return n, syscall.EAGAIN
	}
	return w.File.Write(data)
}

func (w *interruptedFrameWriter) SyscallConn() (syscall.RawConn, error) {
	close(w.waiting)
	<-w.release
	return w.File.SyscallConn()
}

func TestLockedWriterHoldsFrameLockThroughBackpressure(t *testing.T) {
	reader, file, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = file.Close() })
	writer := &interruptedFrameWriter{File: file, first: true, waiting: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	resume := func() { release.Do(func() { close(writer.release) }) }
	t.Cleanup(resume)
	var mu sync.Mutex
	locked := NewLockedWriter(t.Context(), writer, &mu)
	const first = "\x1b[31mFIRST wall\x1b[0m"
	const second = "\x1b[32mSECOND wall\x1b[0m"
	done := make(chan error, 2)
	go func() { _, err := io.WriteString(locked, first); done <- err }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	select {
	case <-writer.waiting:
	case <-ctx.Done():
		t.Fatal("partial frame did not wait for descriptor readiness")
	}
	if mu.TryLock() {
		mu.Unlock()
		t.Fatal("terminal lock was released before the frame was complete")
	}
	go func() { _, err := io.WriteString(locked, second); done <- err }()
	resume()
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("frame did not finish after readiness")
		}
	}
	got := make([]byte, len(first)+len(second))
	deadline, _ := ctx.Deadline()
	if err := reader.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(reader, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != first+second {
		t.Fatalf("frame bytes interleaved across backpressure: %q", got)
	}
}

type frameWriterFunc func([]byte) (int, error)

func (fn frameWriterFunc) Write(data []byte) (int, error) { return fn(data) }

func TestLockedWriterHandlesInterruptedAndFailedFrames(t *testing.T) {
	t.Run("interrupted", func(t *testing.T) {
		calls := 0
		var output strings.Builder
		writer := NewLockedWriter(t.Context(), frameWriterFunc(func(data []byte) (int, error) {
			calls++
			if calls == 1 {
				return 0, syscall.EINTR
			}
			return output.Write(data)
		}), nil)
		if n, err := io.WriteString(writer, "complete frame"); err != nil || n != len("complete frame") || output.String() != "complete frame" {
			t.Fatalf("interrupted frame: n=%d err=%v output=%q", n, err, output.String())
		}
	})
	for _, tc := range []struct {
		name string
		n    int
		err  error
		want error
	}{{"no progress", 0, nil, io.ErrNoProgress}, {"fatal partial write", 1, io.ErrClosedPipe, io.ErrClosedPipe}, {"backpressure without descriptor", 0, syscall.EAGAIN, syscall.EAGAIN}} {
		t.Run(tc.name, func(t *testing.T) {
			writer := NewLockedWriter(t.Context(), frameWriterFunc(func([]byte) (int, error) { return tc.n, tc.err }), nil)
			if n, err := io.WriteString(writer, "frame"); n != tc.n || !errors.Is(err, tc.want) {
				t.Fatalf("n=%d err=%v; want n=%d err=%v", n, err, tc.n, tc.want)
			}
		})
	}
}

func (w *interleavingWriter) Write(p []byte) (int, error) {
	w.active.Add(1)
	defer w.active.Add(-1)
	for i := 0; i < 2048 && w.active.Load() < 2; i++ {
		runtime.Gosched()
	}
	for _, b := range p {
		w.mu.Lock()
		_ = w.buf.WriteByte(b)
		w.mu.Unlock()
		runtime.Gosched()
	}
	return len(p), nil
}

func (w *interleavingWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func assertWholeChunkOrder(t *testing.T, got string, chunks ...string) {
	t.Helper()
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if got == chunks[0]+chunks[1] || got == chunks[1]+chunks[0] {
		return
	}
	t.Fatalf("output interleaved or corrupted:\n%q", got)
}

func TestNewLockedWriterSerializesConcurrentControlStreamWrites(t *testing.T) {
	payloadA := "\x1bPtmux;\x1b[31mattach-wall-connect\x1b\\\x1b[0m"
	payloadB := "\x1b]10;rgb:dddd/0000/0000\a[server exited unexpectedly]"
	writer := &interleavingWriter{}
	locked := NewLockedWriter(t.Context(), writer, nil)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.WriteString(locked, payloadA)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.WriteString(locked, payloadB)
	}()
	wg.Wait()

	assertWholeChunkOrder(t, writer.String(), payloadA, payloadB)
}

func TestNewLockedWriterSharesExternalTerminalMutex(t *testing.T) {
	payloadA := "\x1b[?1049h\x1b[H\x1b[2Jconnected to https://127.0.0.1:43245/v1"
	payloadB := "\x1b]11;rgb:0000/0000/0000\a[server exited unexpectedly]"
	writer := &interleavingWriter{}
	var stdoutMu sync.Mutex
	locked := NewLockedWriter(t.Context(), writer, &stdoutMu)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.WriteString(locked, payloadA)
	}()
	go func() {
		defer wg.Done()
		stdoutMu.Lock()
		defer stdoutMu.Unlock()
		_, _ = io.WriteString(writer, payloadB)
	}()
	wg.Wait()

	assertWholeChunkOrder(t, writer.String(), payloadA, payloadB)
}
