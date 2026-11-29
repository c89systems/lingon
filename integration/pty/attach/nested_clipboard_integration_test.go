//go:build integration

package integrationptyattach_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"pkt.systems/lingon"
	"pkt.systems/lingon/internal/clipboard"
	"pkt.systems/lingon/internal/clock"
	"pkt.systems/lingon/internal/headless"
	"pkt.systems/lingon/internal/protocolpb"
	"pkt.systems/lingon/internal/ptytest"
	"pkt.systems/lingon/internal/testutil"
)

// Runs exclusively inside a lingonx-owned child PTY, never the runner terminal.
func TestNestedClipboardApplication(t *testing.T) {
	if os.Getenv("LINGON_NESTED_CLIPBOARD_APP") != "1" {
		return
	}
	kind := "external"
	if display, authority := os.Getenv("DISPLAY"), os.Getenv("XAUTHORITY"); display != "" && authority != "" &&
		display == os.Getenv("__LINGON__CLIPBOARD_DISPLAY") && authority == os.Getenv("__LINGON__CLIPBOARD_AUTHORITY") {
		kind = "private"
	}
	fmt.Printf("\r\nNESTED_APP_READY %s\r\n", kind)
	var key [1]byte
	for {
		if _, err := io.ReadFull(os.Stdin, key[:]); err != nil {
			os.Exit(0)
		}
		if key[0] == 'l' && os.Getenv("LINGON_NESTED_CLIPBOARD_LAUNCH") != "" {
			var args []string
			if err := json.Unmarshal([]byte(os.Getenv("LINGON_NESTED_CLIPBOARD_LAUNCH")), &args); err != nil {
				panic(err)
			}
			cmd := exec.Command(args[0], args[1:]...)
			if output, err := cmd.CombinedOutput(); err != nil {
				fmt.Printf("LAUNCH_ERROR:%v %s\r\n", err, output)
			} else {
				fmt.Print("LAUNCH_OK\r\n")
			}
			continue
		}
		if key[0] != 0x16 {
			fmt.Printf("KEY:%02x\r\n", key[0])
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		img, err := clipboard.NewX11(os.Getenv("DISPLAY"), os.Getenv("XAUTHORITY")).Read(ctx)
		cancel()
		if err != nil {
			fmt.Printf("CLIPBOARD_ERROR:%v\r\n", err)
		} else {
			fmt.Printf("IMAGE:%x %s\r\n", sha256.Sum256(img.Data), img.MIME)
		}
	}
}

func TestNestedLingonxClipboardLocalAndRelayCLI(t *testing.T) {
	for _, transport := range []string{"local", "relay"} {
		t.Run(transport, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			recorder := ptytest.NewWSRecorder()
			h := newHarness(t, ptytest.WithWSRecorder(recorder), ptytest.WithClock(clock.New()))
			home := shortHomeDir(t)
			// The launcher has a stale external display. The parent and child
			// must still each get their own clipboard before the shell starts.
			t.Setenv("DISPLAY", filepath.Join(home, "missing-x11")+":0")
			t.Setenv("XAUTHORITY", "")
			t.Setenv("__LINGON__CLIPBOARD_DISPLAY", "")
			t.Setenv("__LINGON__CLIPBOARD_AUTHORITY", "")
			cfg := filepath.Join(home, lingon.DefaultConfigDirName)
			cleanupManagedTerminals(t, cfg)
			alias := lingonXAliasPath(t)
			args := func(id, shell string) []string {
				args := []string{alias, "-s", id, "--shell", shell, "-g", "100x24", "--disable-desktop-notifications"}
				if transport == "local" {
					return append(args, "--offline")
				}
				return append(args, "--endpoint", h.Endpoint(), "--token", h.AccessToken(), "--insecure")
			}
			childArgs := args("nested-child", clipboardCLIShell(t, ""))
			launch, err := json.Marshal(childArgs)
			if err != nil {
				t.Fatal(err)
			}
			parentArgs := args("nested-parent", clipboardCLIShell(t, string(launch)))
			cmd := exec.CommandContext(ctx, parentArgs[0], parentArgs[1:]...)
			cmd.Env = testAttachCLIEnv(home)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("start parent: %v %s", err, out)
			}
			source, err := clipboard.NewEndpoint(ctx, "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			// Only attach processes inherit this source display. The parent
			// was already started; its real shell launches the child.
			t.Setenv("DISPLAY", source.Display)
			t.Setenv("XAUTHORITY", source.Authority)
			start := func(id string) *ptytest.PTYSession {
				if transport == "local" {
					return startLingonAttachHeadlessCLI(t, home, id, 100, 24)
				}
				waitClipboardRelaySession(t, ctx, recorder, id)
				return startLingonAttachCLI(t, h, id, 100, 24)
			}
			wait := func(viewer *ptytest.PTYSession, expected string) {
				t.Helper()
				waitClipboardCLIScreen(t, ctx, viewer, expected)
			}
			paste := func(viewer *ptytest.PTYSession, mime string, seed uint8) {
				t.Helper()
				want := clipboardCLIImage(t, mime, seed)
				if err := source.Set(ctx, want); err != nil {
					t.Fatal(err)
				}
				if mime == "image/jpeg" {
					// This source also offers a PNG representation. Attach
					// prefers that target when both formats are available.
					preferred, err := clipboard.NewX11(source.Display, source.Authority).Read(ctx)
					if err != nil || preferred.MIME != "image/png" {
						t.Fatalf("read preferred clipboard image: MIME %q, error %v", preferred.MIME, err)
					}
					want = preferred
				}
				viewer.SendBytes([]byte{0x16})
				wait(viewer, fmt.Sprintf("IMAGE:%x %s", sha256.Sum256(want.Data), want.MIME))
			}
			parent := start("nested-parent")
			defer parent.Cancel()
			wait(parent, "NESTED_APP_READY")
			if !parent.Screen().Contains("NESTED_APP_READY private") {
				t.Fatalf("headless parent retained the stale display:\n%s", parent.Screen())
			}
			parent.Send("l") // Real lingonx -s nested-child from inside the parent PTY.
			wait(parent, "LAUNCH_OK")
			child := start("nested-child")
			defer child.Cancel()
			wait(child, "NESTED_APP_READY")
			if !child.Screen().Contains("NESTED_APP_READY private") {
				t.Fatalf("headless child did not create a private clipboard:\n%s", child.Screen())
			}
			paste(child, "image/png", 30)
			paste(child, "image/jpeg", 60)
			paste(parent, "image/png", 90)
			parent.Cancel()
			if exited, err := parent.WaitErr(3 * time.Second); !exited || err != nil {
				t.Fatalf("detach parent viewer: exited=%t err=%v", exited, err)
			}
			if err := headless.DetachSession(ctx, cfg, "nested-parent"); err != nil {
				t.Fatal(err)
			}
			paste(child, "image/png", 120)
			child.Send("z")
			wait(child, "KEY:7a")
		})
	}
}

func TestHeadlessClipboardExternalOptInAndPrivateLifetimeCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	external := testutil.StartXvfb(ctx, t)
	t.Setenv("DISPLAY", external.Display)
	t.Setenv("XAUTHORITY", external.Authority)
	t.Setenv("__LINGON__CLIPBOARD_DISPLAY", "")
	t.Setenv("__LINGON__CLIPBOARD_AUTHORITY", "")
	recorder := ptytest.NewWSRecorder()
	h := newHarness(t, ptytest.WithWSRecorder(recorder), ptytest.WithClock(clock.New()))
	home := shortHomeDir(t)
	cleanupManagedTerminals(t, filepath.Join(home, lingon.DefaultConfigDirName))
	shell := clipboardCLIShell(t, "")
	start := func(bin, id string, prefix ...string) {
		t.Helper()
		args := append(prefix, "-s", id, "--shell", shell, "-g", "100x24", "--disable-desktop-notifications",
			"--endpoint", h.Endpoint(), "--token", h.AccessToken(), "--insecure")
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = testAttachCLIEnv(home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("start %s: %v %s", id, err, out)
		}
		waitClipboardRelaySession(t, ctx, recorder, id)
	}
	// Both hosts start while the real X11 server is listening. Only the
	// explicit opt-in should tie its clipboard to that server's lifetime.
	start(lingonXAliasPath(t), "external-clipboard", "--external-clipboard")
	start(buildLingonAttachBinary(t), "private-clipboard", "-x")

	source, err := clipboard.NewEndpoint(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	t.Setenv("DISPLAY", source.Display)
	t.Setenv("XAUTHORITY", source.Authority)
	paste := func(viewer *ptytest.PTYSession, img clipboard.Image) {
		t.Helper()
		if err := source.Set(ctx, img); err != nil {
			t.Fatal(err)
		}
		viewer.SendBytes([]byte{0x16})
		waitClipboardCLIScreen(t, ctx, viewer, fmt.Sprintf("IMAGE:%x image/png", sha256.Sum256(img.Data)))
	}

	externalView := startLingonAttachCLI(t, h, "external-clipboard", 100, 24)
	defer externalView.Cancel()
	waitClipboardCLIScreen(t, ctx, externalView, "NESTED_APP_READY external")
	first := clipboardCLIImage(t, "image/png", 35)
	paste(externalView, first)
	got, err := clipboard.NewX11(external.Display, external.Authority).Read(ctx)
	if err != nil || !bytes.Equal(got.Data, first.Data) {
		t.Fatalf("opt-in did not publish on the inherited X11 server: %v", err)
	}

	privateView := startLingonAttachCLI(t, h, "private-clipboard", 100, 24)
	defer privateView.Cancel()
	waitClipboardCLIScreen(t, ctx, privateView, "NESTED_APP_READY private")
	external.Close()
	paste(privateView, clipboardCLIImage(t, "image/png", 82))
	privateView.Send("z")
	waitClipboardCLIScreen(t, ctx, privateView, "KEY:7a")
}

func TestHeadlessExternalClipboardOptInRequiresDisplayCLI(t *testing.T) {
	t.Setenv("DISPLAY", "")
	home := shortHomeDir(t)
	cleanupManagedTerminals(t, filepath.Join(home, lingon.DefaultConfigDirName))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, lingonXAliasPath(t), "--offline", "--external-clipboard", "-s", "missing-display")
	cmd.Env = testAttachCLIEnv(home)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "external clipboard requires DISPLAY") {
		t.Fatalf("external clipboard with no DISPLAY: %v\n%s", err, out)
	}
}

func clipboardCLIShell(t *testing.T, launch string) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "clipboard-shell")
	data := "#!/bin/sh\nstty -icanon -echo\nexport LINGON_NESTED_CLIPBOARD_APP=1\nexport LINGON_NESTED_CLIPBOARD_LAUNCH=" + shellQuote(launch) + "\nexec " + shellQuote(executable) + " -test.run='^TestNestedClipboardApplication$'\n"
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func clipboardCLIImage(t *testing.T, mime string, seed uint8) clipboard.Image {
	t.Helper()
	bitmap := image.NewRGBA(image.Rect(0, 0, 3, 3))
	bitmap.Set(1, 1, color.RGBA{R: seed, G: 80, B: 160, A: 255})
	var data bytes.Buffer
	var err error
	if mime == "image/png" {
		err = png.Encode(&data, bitmap)
	} else {
		err = jpeg.Encode(&data, bitmap, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return clipboard.Image{MIME: mime, Data: data.Bytes()}
}

func waitClipboardRelaySession(t *testing.T, ctx context.Context, recorder *ptytest.WSRecorder, id string) {
	t.Helper()
	if err := recorder.WaitForFrame(ctx, func(rec ptytest.FrameRecord) bool {
		if rec.Role != "host" || rec.Direction != ptytest.DirServerToClient {
			return false
		}
		var frame protocolpb.Frame
		if proto.Unmarshal(rec.Raw, &frame) != nil {
			return false
		}
		for _, session := range frame.GetSessions().GetSessions() {
			if session.Id == id && session.Status == "active" {
				return true
			}
		}
		return false
	}); err != nil {
		t.Fatalf("waiting for relay registration for %q: %v", id, err)
	}
}

func waitClipboardCLIScreen(t *testing.T, ctx context.Context, viewer *ptytest.PTYSession, expected string) {
	t.Helper()
	if err := viewer.WaitForScreen(ctx, func(s ptytest.Screen) bool {
		return s.Contains(expected) || s.Contains("CLIPBOARD_ERROR:") || s.Contains("Image paste:") || s.Contains("LAUNCH_ERROR:")
	}); err != nil || !viewer.Screen().Contains(expected) {
		t.Fatalf("waiting for %q: %v\n%s", expected, err, viewer.Screen().String())
	}
}
