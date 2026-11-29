package clipboard

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"testing"
)

func TestClipboardJPEGProvidesPNGTarget(t *testing.T) {
	for _, server := range []string{"private", "Xvfb"} {
		t.Run(server, func(t *testing.T) {
			ctx := t.Context()
			var display, authority string
			if server == "Xvfb" {
				display, authority = startClipboardXvfb(ctx, t)
			}
			endpoint, err := NewEndpoint(ctx, display, authority)
			if err != nil {
				t.Fatal(err)
			}
			defer endpoint.Close()
			// This fixture exercises both the private property path and X11 INCR.
			jpeg := testImage(t, "image/jpeg", true)
			if err := endpoint.Set(ctx, jpeg); err != nil {
				t.Fatal(err)
			}
			reader := &X11{Display: endpoint.Display, Authority: endpoint.Authority}
			original, err := reader.ReadTarget(ctx, "image/jpeg")
			if err != nil || !bytes.Equal(original.Data, jpeg.Data) {
				t.Fatalf("JPEG target changed the uploaded bytes: %v", err)
			}
			png, err := reader.ReadTarget(ctx, "image/png")
			if err != nil || png.MIME != "image/png" {
				t.Fatalf("PNG-only request could not read the JPEG image: MIME %q, error %v", png.MIME, err)
			}
			want, _, err := image.Decode(bytes.NewReader(jpeg.Data))
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := image.Decode(bytes.NewReader(png.Data))
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds() != want.Bounds() {
				t.Fatalf("PNG dimensions = %v, want %v", got.Bounds(), want.Bounds())
			}
			for y := got.Bounds().Min.Y; y < got.Bounds().Max.Y; y++ {
				for x := got.Bounds().Min.X; x < got.Bounds().Max.X; x++ {
					if color.NRGBAModel.Convert(got.At(x, y)) != color.NRGBAModel.Convert(want.At(x, y)) {
						t.Fatalf("PNG pixel at (%d, %d) differs from decoded JPEG", x, y)
					}
				}
			}
		})
	}
}

func TestClipboardJPEGRemainsAvailableWhenPNGExceedsLimit(t *testing.T) {
	ctx := t.Context()
	endpoint, err := NewEndpoint(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer endpoint.Close()
	// A valid high-entropy photo can fit the JPEG limit but exceed it as PNG.
	source := image.NewYCbCr(image.Rect(0, 0, 4096, 4096), image.YCbCrSubsampleRatio420)
	random := rand.NewChaCha8([32]byte{7})
	for _, plane := range [][]byte{source.Y, source.Cb, source.Cr} {
		_, _ = random.Read(plane)
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, source, &jpeg.Options{Quality: 96}); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.Set(ctx, Image{MIME: "image/jpeg", Data: encoded.Bytes()}); err != nil {
		t.Fatal(err)
	}
	reader := &X11{Display: endpoint.Display, Authority: endpoint.Authority}
	tooLarge, err := reader.ReadTarget(ctx, "image/png")
	if err != nil || len(tooLarge.Data) != 0 {
		t.Fatalf("oversized PNG offered to reader: size %d, error %v", len(tooLarge.Data), err)
	}
	got, err := reader.Read(ctx)
	if err != nil || got.MIME != "image/jpeg" || !bytes.Equal(got.Data, encoded.Bytes()) {
		t.Fatalf("missing original JPEG after PNG exceeded limit: MIME %q, error %v", got.MIME, err)
	}
}
