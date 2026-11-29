package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"

	"pkt.systems/lingon/internal/clipboard"
)

func TestImageProbeReportsOriginalEncodedImage(t *testing.T) {
	for _, mime := range []string{"image/png", "image/jpeg"} {
		t.Run(mime, func(t *testing.T) {
			var encoded bytes.Buffer
			bitmap := image.NewRGBA(image.Rect(0, 0, 2, 2))
			var err error
			if mime == "image/png" {
				err = png.Encode(&encoded, bitmap)
			} else {
				err = jpeg.Encode(&encoded, bitmap, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			data := encoded.Bytes()
			summary, err := imageProbeSummary(clipboard.Image{MIME: mime, Data: data})
			if want := fmt.Sprintf("%x %s %d", sha256.Sum256(data), mime, len(data)); err != nil || summary != want {
				t.Fatalf("summary=%q err=%v; want %q", summary, err, want)
			}
		})
	}
	if _, err := imageProbeSummary(clipboard.Image{}); err == nil {
		t.Fatal("empty selection reported as a pasted image")
	}
}

func TestImageProbeScriptKeepsTerminalOwnershipAndQuotesExecutable(t *testing.T) {
	path, err := writeImageProbeScript(t.TempDir(), "image-test", "/path with a ' quote/harness")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"LINGON_HOST_ECHO_OWNED_PTY=1", "LINGON_HOST_ECHO_IMAGE_PROBE=1", "'/path with a '\\'' quote/harness'", "-host-id 'image-test'"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("script missing %q: %s", want, data)
		}
	}
}

func TestImageProbeRefusesInheritedDisplayOrMissingOptIn(t *testing.T) {
	for _, env := range []struct{ enabled, display string }{{"", ""}, {"1", ":12345"}} {
		t.Setenv("LINGON_ANDROID_IMAGE_PROBE", env.enabled)
		t.Setenv("DISPLAY", env.display)
		dir := t.TempDir()
		h := &harness{ctx: t.Context(), baseDir: dir}
		if _, err := h.startHostWithID(harnessHostOptions{ID: "image", ImageProbe: true}); err == nil {
			t.Fatal("unsafe image probe accepted")
		}
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 0 {
			t.Fatalf("rejected probe created files: %v, %v", files, err)
		}
	}
}
