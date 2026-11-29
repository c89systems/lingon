package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pkt.systems/lingon/internal/clipboard"
)

func writeImageProbeScript(baseDir, id, executable string) (string, error) {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	path := filepath.Join(baseDir, "image-probe-"+id+".sh")
	data := "#!/bin/sh\nexport LINGON_HOST_ECHO_OWNED_PTY=1\nexport LINGON_HOST_ECHO_IMAGE_PROBE=1\nexec " + quote(executable) + " -host-echo -host-id " + quote(id) + "\n"
	return path, os.WriteFile(path, []byte(data), 0700)
}

func imageProbeSummary(image clipboard.Image) (string, error) {
	if len(image.Data) == 0 {
		return "", fmt.Errorf("no PNG/JPEG in session clipboard")
	}
	return fmt.Sprintf("%x %s %d", sha256.Sum256(image.Data), image.MIME, len(image.Data)), nil
}

func probeHostClipboard(ctx context.Context, output *hostEchoOutput, id string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// This child runs only in a test-owned PTY, with the session's private X11
	// endpoint. The harness refuses image probes with an inherited DISPLAY.
	if os.Getenv("DISPLAY") == "" {
		output.printf("IMAGE_ERROR_%s missing session display\r\n", id)
		return
	}
	reader := &clipboard.X11{Display: os.Getenv("DISPLAY"), Authority: os.Getenv("XAUTHORITY")}
	image, err := reader.ReadTarget(ctx, "image/jpeg")
	if err != nil {
		output.printf("IMAGE_ERROR_%s %s\r\n", id, err)
		return
	}
	// Request PNG explicitly, as a PNG-only client would, while retaining the
	// JPEG target for the original-byte assertion.
	pngImage, err := reader.ReadTarget(ctx, "image/png")
	if err != nil {
		output.printf("IMAGE_ERROR_%s %s\r\n", id, err)
		return
	}
	if len(image.Data) == 0 {
		image = pngImage
	} else if len(pngImage.Data) != 0 {
		cfg, err := png.DecodeConfig(bytes.NewReader(pngImage.Data))
		if err != nil {
			output.printf("IMAGE_ERROR_%s %s\r\n", id, err)
			return
		}
		output.printf("IMAGE_PNG_%s %dx%d\r\n", id, cfg.Width, cfg.Height)
	}
	summary, err := imageProbeSummary(image)
	if err != nil {
		output.printf("IMAGE_ERROR_%s %s\r\n", id, err)
		return
	}
	output.printf("IMAGE_%s %s\r\n", id, summary)
}
