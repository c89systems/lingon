package session

import (
	"bytes"
	"strings"
)

// oscEchoMatcher strips the printable line-discipline echoes of color replies
// actually sent to this PTY. A possible prefix is retained between reads.
type oscEchoMatcher struct {
	pending map[string]int
	prefix  []byte
}

func (m *oscEchoMatcher) expectReply(reply []byte) {
	if len(reply) < 3 || !bytes.HasPrefix(reply, []byte("\x1b]")) || reply[len(reply)-1] != '\x07' {
		return
	}
	if m.pending == nil {
		m.pending = make(map[string]int)
	}
	echo := "^[" + string(reply[1:len(reply)-1]) + "^G"
	m.pending[echo]++
}

func (m *oscEchoMatcher) filter(data []byte) []byte {
	if len(m.pending) == 0 || len(m.prefix) == 0 && bytes.IndexByte(data, '^') < 0 {
		return data
	}
	out := make([]byte, 0, len(m.prefix)+len(data))
	for i, b := range data {
		if len(m.pending) == 0 {
			return append(out, data[i:]...)
		}
		if len(m.prefix) == 0 && b != '^' {
			out = append(out, b)
			continue
		}
		m.prefix = append(m.prefix, b)
		// Emit disproven bytes, keeping any suffix that could start a reply.
		// A literal caret can sit immediately before the echoed ESC.
		for len(m.prefix) > 0 && !m.acceptPrefix() {
			out = append(out, m.prefix[0])
			m.prefix = m.prefix[1:]
		}
	}
	return out
}

func (m *oscEchoMatcher) acceptPrefix() bool {
	prefix := string(m.prefix)
	if count := m.pending[prefix]; count != 0 {
		if count == 1 {
			delete(m.pending, prefix)
		} else {
			m.pending[prefix] = count - 1
		}
		m.prefix = m.prefix[:0]
		return true
	}
	for echo := range m.pending {
		if strings.HasPrefix(echo, prefix) {
			return true
		}
	}
	return false
}
