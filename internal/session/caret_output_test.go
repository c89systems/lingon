package session

import "testing"

func TestFilterOSCOutputPreservesLiteralCaretsImmediately(t *testing.T) {
	for _, text := range []string{"^", "^^", "^a", "^[", "^[]10;literal^G", "^[]11;literal^G", "^[]12;literal^G"} {
		t.Run(text, func(t *testing.T) {
			for size := 1; size <= len(text); size++ {
				session := &localSession{}
				for offset := 0; offset < len(text); offset += size {
					chunk := text[offset:min(offset+size, len(text))]
					if got := string(session.filterOSCOutput([]byte(chunk))); got != chunk {
						t.Fatalf("chunk %q became %q at offset %d (read size %d)", chunk, got, offset, size)
					}
				}
			}
		})
	}
}

func TestFilterOSCEchoEndsAfterExpectedReply(t *testing.T) {
	const echo = "^[]10;rgb:ffff/ffff/ffff^G"
	for size := 1; size <= len(echo); size++ {
		session := &localSession{}
		captureTerminalReplies(t, session, func() {
			session.filterOSCOutput([]byte("\x1b]10;?\x07"))
			for offset := 0; offset < len(echo); offset += size {
				chunk := echo[offset:min(offset+size, len(echo))]
				want := ""
				if offset == 0 {
					want = "PROMPT>"
					chunk = want + chunk
				}
				if got := string(session.filterOSCOutput([]byte(chunk))); got != want {
					t.Fatalf("output for %q = %q, want %q (read size %d)", chunk, got, want, size)
				}
			}
			if got := string(session.filterOSCOutput([]byte("^"))); got != "^" {
				t.Fatalf("caret after reply echo became %q", got)
			}
		})
	}
}

func TestFilterOSCEchoConsumesOneExpectationPerReply(t *testing.T) {
	const query = "\x1b]10;?\x07"
	const echo = "^[]10;rgb:ffff/ffff/ffff^G"
	session := &localSession{}
	captureTerminalReplies(t, session, func() {
		session.filterOSCOutput([]byte(query + query))
		if got := string(session.filterOSCOutput([]byte(echo + "first"))); got != "first" {
			t.Fatalf("first echo became %q", got)
		}
		if got := string(session.filterOSCOutput([]byte(echo + "second"))); got != "second" {
			t.Fatalf("second echo became %q", got)
		}
		if got := string(session.filterOSCOutput([]byte(echo))); got != echo {
			t.Fatalf("literal after both replies became %q", got)
		}
	})
}

func TestFilterOSCOutputKeepsOldEchoAndNewQueryInReadOrder(t *testing.T) {
	const foreground = "^[]10;rgb:ffff/ffff/ffff^G"
	const background = "^[]11;rgb:0000/0000/0000^G"
	session := &localSession{}
	got := captureTerminalReplies(t, session, func() {
		for _, tc := range []struct{ chunk, want string }{
			{"PREFIX>\x1b]10;?\x07", "PREFIX>"},
			{foreground[:3], ""},
			{foreground[3:] + "NEXT>\x1b]11;?\x07^", "NEXT>^"},
			{background + "^", "^"},
		} {
			if got := string(session.filterOSCOutput([]byte(tc.chunk))); got != tc.want {
				t.Fatalf("output for %q = %q, want %q", tc.chunk, got, tc.want)
			}
		}
	})
	if want := "\x1b]10;rgb:ffff/ffff/ffff\x07\x1b]11;rgb:0000/0000/0000\x07"; got != want {
		t.Fatalf("terminal replies = %q, want %q", got, want)
	}
}
