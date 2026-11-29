package testutil

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Xvfb is a test-owned X11 server and its authorization file.
type Xvfb struct {
	Display   string
	Authority string
	stop      func()
}

// Close stops and reaps the server.
func (s *Xvfb) Close() { s.stop() }

// StartXvfb starts an isolated server without using the test runner's display.
func StartXvfb(ctx context.Context, t *testing.T) *Xvfb {
	t.Helper()
	executable := os.Getenv("LINGON_TEST_XVFB")
	if executable == "" {
		var err error
		executable, err = exec.LookPath("Xvfb")
		if err != nil {
			t.Skip("Xvfb is required for X11 interoperability verification")
		}
	}
	authority := filepath.Join(t.TempDir(), "Xauthority")
	cookie := bytes.Repeat([]byte{42}, 16)
	data := []byte{255, 255}
	for _, field := range [][]byte{nil, nil, []byte("MIT-MAGIC-COOKIE-1"), cookie} {
		data = binary.BigEndian.AppendUint16(data, uint16(len(field)))
		data = append(data, field...)
	}
	if err := os.WriteFile(authority, data, 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	cmd := exec.CommandContext(ctx, executable, "-displayfd", "3", "-screen", "0", "320x240x24", "-nolisten", "tcp", "-auth", authority, "-noreset")
	cmd.ExtraFiles = []*os.File{writer}
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	stop := sync.OnceFunc(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(stop)
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		stop()
		t.Fatalf("Xvfb readiness: %v\n%s", err, stderr.String())
	}
	return &Xvfb{Display: ":" + strings.TrimSpace(line), Authority: authority, stop: stop}
}
