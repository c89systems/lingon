package terminal

import (
	"context"
	"errors"
	"io"
	"sync"
	"syscall"
)

// ContextWriter supports cancellation of individual serialized output operations.
type ContextWriter interface {
	io.Writer
	WriteContext(context.Context, []byte) (int, error)
}

// NewLockedWriter returns a writer that serializes writes to w until ctx ends.
//
// When mu is non-nil, the returned writer shares that lock with other callers.
// This is required when multiple renderers write escape-sequence frames to the
// same terminal device through different call paths.
// Temporary descriptor backpressure is retried while holding the lock so a
// frame's escape sequences cannot interleave with another frame.
func NewLockedWriter(ctx context.Context, w io.Writer, mu *sync.Mutex) ContextWriter {
	if w == nil {
		return nil
	}
	if mu == nil {
		mu = &sync.Mutex{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &lockedWriter{ctx: ctx, w: w, mu: mu}
}

type lockedWriter struct {
	ctx context.Context
	w   io.Writer
	mu  *sync.Mutex
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	return w.WriteContext(w.ctx, p)
}

func (w *lockedWriter) WriteContext(ctx context.Context, p []byte) (int, error) {
	if ctx == nil {
		ctx = w.ctx
	}
	// A shared window can outlive a tab's render operation. Either cancellation
	// must stop native readiness waits without releasing the frame lock early.
	if ctx.Done() != w.ctx.Done() {
		operation, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(w.ctx, cancel)
		defer stop()
		defer cancel()
		ctx = operation
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	written := 0
	for written < len(p) {
		if err := w.ctx.Err(); err != nil {
			return written, err
		}
		if err := ctx.Err(); err != nil {
			return written, err
		}
		var n int
		var err error
		if contextual, ok := w.w.(ContextWriter); ok {
			n, err = contextual.WriteContext(ctx, p[written:])
		} else {
			n, err = w.w.Write(p[written:])
		}
		written += n
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
			if conn, ok := w.w.(syscall.Conn); ok {
				if err := WaitWritable(ctx, conn); err != nil {
					return written, err
				}
				continue
			}
		}
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrNoProgress
		}
	}
	return written, nil
}
