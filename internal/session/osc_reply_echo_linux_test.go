//go:build linux

package session

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	childpty "github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"pkt.systems/lingon/internal/pty"
	"pkt.systems/lingon/internal/terminal/emu"
	"pkt.systems/pslog"
)

const (
	oscTestQuery = "\x1b]10;?\x07"
	oscTestReply = "\x1b]10;rgb:ffff/ffff/ffff\x07"
	oscTestEcho  = "^[]10;rgb:ffff/ffff/ffff^G"
	oscTestCols  = 80
)

type oscEchoPTY struct {
	t       *testing.T
	ctx     context.Context
	master  *os.File
	slave   *os.File
	session *localSession
}

func newOSCEchoPTY(t *testing.T, kernelEcho bool) *oscEchoPTY {
	t.Helper()
	master, slave, err := childpty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	t.Cleanup(func() { _ = slave.Close() })
	state, err := term.MakeRaw(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Restore(int(slave.Fd()), state) })
	if kernelEcho {
		if err := withTTYDescriptor(slave, func(fd int) error {
			settings, err := unix.IoctlGetTermios(fd, unix.TCGETS)
			if err != nil {
				return err
			}
			settings.Lflag |= unix.ECHO | unix.ECHOCTL
			return unix.IoctlSetTermios(fd, unix.TCSETS, settings)
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Force the termios fallback while still sending replies through the
	// isolated PTY with its configured kernel-echo behavior.
	termiosPipe, pipeWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = termiosPipe.Close() })
	t.Cleanup(func() { _ = pipeWriter.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	t.Cleanup(cancel)
	s := &localSession{
		ctx: ctx, pty: master, tty: termiosPipe,
		emulator: emu.New(oscTestCols, 12), logger: pslog.NoopLogger(),
		allowRemoteResize: true,
	}
	return &oscEchoPTY{t: t, ctx: ctx, master: master, slave: slave, session: s}
}

func (f *oscEchoPTY) read(file *os.File, want string) []byte {
	f.t.Helper()
	buf := make([]byte, len(want))
	for offset := 0; offset < len(buf); {
		n, err := pty.Read(f.ctx, file, buf[offset:])
		if err != nil {
			f.t.Fatalf("read %q: %v (got %q)", want, err, buf[:offset])
		}
		offset += n
	}
	if string(buf) != want {
		f.t.Fatalf("PTY read = %q, want %q", buf, want)
	}
	return buf
}

func (f *oscEchoPTY) write(data string) {
	f.t.Helper()
	if _, err := f.slave.WriteString(data); err != nil {
		f.t.Fatal(err)
	}
}

func (f *oscEchoPTY) output(want string) {
	f.t.Helper()
	if err := f.session.processPTYOutput(f.read(f.master, want)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *oscEchoPTY) input(data string) {
	f.t.Helper()
	if _, err := f.session.writePTY([]byte(data)); err != nil {
		f.t.Fatal(err)
	}
	f.read(f.slave, data)
}

func (f *oscEchoPTY) assertLine(row int, want string) {
	f.t.Helper()
	var line strings.Builder
	for _, r := range f.session.Snapshot().GetRunes()[row*oscTestCols : (row+1)*oscTestCols] {
		line.WriteRune(rune(r))
	}
	if got := strings.TrimRight(line.String(), " \x00"); got != want {
		f.t.Fatalf("child PTY viewport row %d = %q, want %q", row, got, want)
	}
}

func TestPrefixedOSCQueryReplyEchoStaysOutOfChildPTYViewport(t *testing.T) {
	f := newOSCEchoPTY(t, true)
	f.input("q")
	f.output("q")
	const query = "\r\nPREFIX>" + oscTestQuery + "^"
	f.write(query)
	// Deliver the prompt, query and literal caret as one production read.
	f.output(query)
	f.read(f.slave, oscTestReply)
	f.output(oscTestEcho)
	f.assertLine(1, "PREFIX>^")
	f.write("^")
	f.output("^")
	f.assertLine(1, "PREFIX>^^")
}

func TestOSCInputBoundaryPreservesBufferedChildPTYOutput(t *testing.T) {
	f := newOSCEchoPTY(t, false)
	f.write(oscTestQuery)
	f.output(oscTestQuery)
	f.read(f.slave, oscTestReply)
	f.write("^")
	f.output("^")
	f.input("x")
	f.write("Z")
	f.output("Z")
	f.assertLine(0, "^Z")
}

func TestOSCEchoRemainsPendingAcrossChildPTYOutput(t *testing.T) {
	f := newOSCEchoPTY(t, true)
	// Queue application output before sending the reply. Consume one piece
	// per production read so neither the prompt nor an echoed prefix can be
	// mistaken for the end of the reply exchange.
	f.write(oscTestQuery + "PROMPT>")
	f.output(oscTestQuery)
	f.read(f.slave, oscTestReply)
	f.output("PROMPT>")
	f.assertLine(0, "PROMPT>")
	f.output(oscTestEcho[:3])
	f.output(oscTestEcho[3:])
	f.assertLine(0, "PROMPT>")
}

func TestOSCEchoRemainsPendingAcrossChildPTYInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		read int
	}{
		{name: "unread"},
		{name: "caret-prefix", read: 1},
		{name: "fragmented", read: len(oscTestEcho) / 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOSCEchoPTY(t, true)
			f.write(oscTestQuery)
			f.output(oscTestQuery)
			f.read(f.slave, oscTestReply)
			if tc.read != 0 {
				f.output(oscTestEcho[:tc.read])
			}
			f.input("^")
			f.output(oscTestEcho[tc.read:] + "^")
			f.assertLine(0, "^")
		})
	}
}

func TestOSCEchoPassesLiteralLookalikeAndAdjacentCaret(t *testing.T) {
	f := newOSCEchoPTY(t, true)
	const literal = "^[]10;literal^G^"
	f.write(oscTestQuery + literal)
	f.output(oscTestQuery)
	f.read(f.slave, oscTestReply)
	f.output(literal)
	f.output(oscTestEcho)
	f.assertLine(0, literal)
}

func TestOSCEchoDisabledChildPTYDisplaysSingleCaretImmediately(t *testing.T) {
	f := newOSCEchoPTY(t, false)
	f.session.tty = f.slave
	f.write(oscTestQuery)
	f.output(oscTestQuery)
	f.read(f.slave, oscTestReply)
	f.input("^")
	f.write("^")
	f.output("^")
	f.assertLine(0, "^")
}
