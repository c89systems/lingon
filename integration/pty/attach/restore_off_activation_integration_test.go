//go:build integration

package integrationptyattach_test

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"pkt.systems/lingon"
	"pkt.systems/lingon/internal/protocolpb"
	"pkt.systems/lingon/internal/ptytest"
)

func TestRestoreOffCLIResizesReactivatedHeadlessSession(t *testing.T) {
	recorder := ptytest.NewWSRecorder()
	h := newHarness(t, ptytest.WithWSRecorder(recorder))
	const sourceID, targetID = "restore-source", "restore-target"
	source := h.StartHost(ptytest.HostOptions{SessionID: sourceID, Cols: 100, Rows: 30, Shell: fixedPromptEmitRowsBash(t)})
	t.Cleanup(source.Cancel)
	readyCtx, cancelReady := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelReady()
	if err := recorder.WaitForFrame(readyCtx, func(r ptytest.FrameRecord) bool {
		if r.Role != "host" || r.Direction != ptytest.DirServerToClient {
			return false
		}
		var frame protocolpb.Frame
		if proto.Unmarshal(r.Raw, &frame) != nil {
			return false
		}
		for _, session := range frame.GetSessions().GetSessions() {
			if session.Id == sourceID {
				return true
			}
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	home := shortHomeDir(t)
	viewer := startGeometryCLI(t, home, "attach", sourceID, "-r", "--endpoint", h.Endpoint(), "--access-token", h.AccessToken(), "--insecure", "--request-control", "--disable-desktop-notifications")
	t.Cleanup(viewer.Cancel)
	wait := func(check func(ptytest.Screen) bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if err := viewer.WaitForScreen(ctx, check); err != nil {
			t.Fatalf("%v\n%s", err, viewer.Screen().String())
		}
	}
	windowRequest := func(cols, rows string) {
		t.Helper()
		var raw string
		wait(func(ptytest.Screen) bool {
			raw += viewer.DrainRaw()
			return strings.Contains(raw, "\x1b[8;"+rows+";"+cols+"t")
		})
	}
	windowRequest("100", "30")
	viewer.Resize(100, 30)
	viewer.Send("printf 'SOURCE_%s\\n' READY\r")
	wait(func(s ptytest.Screen) bool { return s.Contains("SOURCE_READY") })
	stopTarget := startHeadlessDaemon(t, headlessDaemonSpec{ConfigDir: filepath.Join(home, lingon.DefaultConfigDirName), SessionID: targetID,
		Publish: true, Endpoint: h.Endpoint(), Token: h.AccessToken(), Shell: fixedPromptEmitRowsBash(t)})
	t.Cleanup(stopTarget)
	// Observe discovery in this CLI before issuing a session-search key sequence.
	wait(func(s ptytest.Screen) bool { return strings.Contains(s.Row(0), targetID) })
	viewer.DrainRaw()
	viewer.Send("\x0c/" + targetID + "\r")
	windowRequest("80", "24")
	viewer.Resize(80, 24)
	viewer.Send("printf 'TARGET_%s:%s\\n' READY \"$(stty size)\"\r")
	wait(func(s ptytest.Screen) bool { return s.Contains("TARGET_READY:24 80") })
	viewer.DrainRaw()
	viewer.Send("\x0c/" + sourceID + "\r")
	windowRequest("100", "30")
	viewer.Resize(100, 30)
	viewer.Send("printf 'SOURCE_%s\\n' AGAIN\r")
	wait(func(s ptytest.Screen) bool { return s.Contains("SOURCE_AGAIN") })
	viewer.Send("\x0c!")
	wait(func(s ptytest.Screen) bool { return s.Contains("Restore off") })
	viewer.DrainRaw()
	viewer.Send("\x0cn")
	resizeCtx, cancelResize := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelResize()
	if err := recorder.WaitForFrame(resizeCtx, func(r ptytest.FrameRecord) bool {
		if r.Role != "host" || r.Direction != ptytest.DirClientToServer || r.SessionID != targetID {
			return false
		}
		var frame protocolpb.Frame
		return proto.Unmarshal(r.Raw, &frame) == nil && frame.GetSnapshot().GetCols() == 100 && frame.GetSnapshot().GetRows() == 30
	}); err != nil {
		t.Fatalf("tab activation did not resize the remote headless PTY: %v", err)
	}
	viewer.Send("printf 'AFTER_%s:%s\\n' SWITCH \"$(stty size)\"\r")
	wait(func(s ptytest.Screen) bool { return s.Contains("AFTER_SWITCH:30 100") })
	if cols, rows := viewer.TTYSize(); cols != 100 || rows != 30 {
		t.Fatalf("outer terminal changed to %dx%d", cols, rows)
	}
	if raw := viewer.DrainRaw(); regexp.MustCompile("\x1b\\[8;[0-9]+;[0-9]+t").MatchString(raw) {
		t.Fatalf("restore-off switch requested an outer window resize: %q", raw)
	}
}
