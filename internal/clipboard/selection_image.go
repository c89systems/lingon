package clipboard

import (
	"bytes"
	"context"
	"errors"
	"image/png"
)

// selectionImage retains the native upload and can also answer PNG-only readers.
type selectionImage struct {
	Image
	png []byte
}

func prepareSelectionImage(ctx context.Context, img Image) (selectionImage, error) {
	if err := ctx.Err(); err != nil {
		return selectionImage{}, err
	}
	decoded, err := img.decode()
	if err != nil {
		return selectionImage{}, err
	}
	out := selectionImage{Image: Image{MIME: img.MIME, Data: bytes.Clone(img.Data)}}
	if img.MIME == "image/jpeg" {
		buf := selectionPNGBuffer{ctx: ctx}
		err := png.Encode(&buf, decoded)
		if err != nil && !errors.Is(err, errSelectionPNGTooLarge) {
			return selectionImage{}, err
		}
		if err == nil {
			out.png = buf.Bytes()
		}
	}
	return out, ctx.Err()
}

func (s selectionImage) targets(atoms map[string]uint32) []uint32 {
	targets := []uint32{atoms["TARGETS"]}
	if len(s.Data) != 0 {
		targets = append(targets, atoms[s.MIME])
	}
	if len(s.png) != 0 {
		targets = append(targets, atoms["image/png"])
	}
	return targets
}

func (s selectionImage) dataFor(target uint32, atoms map[string]uint32) []byte {
	if target == atoms[s.MIME] {
		return s.Data
	}
	if target == atoms["image/png"] {
		return s.png
	}
	return nil
}

var errSelectionPNGTooLarge = errors.New("clipboard PNG representation exceeds the size limit")

type selectionPNGBuffer struct {
	bytes.Buffer
	ctx context.Context
}

func (b *selectionPNGBuffer) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > MaxBytes-b.Len() {
		return 0, errSelectionPNGTooLarge
	}
	return b.Buffer.Write(p)
}
