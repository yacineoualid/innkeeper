// SPDX-License-Identifier: AGPL-3.0-only

package attach

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif" // its first picture
	"image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // as phones and browsers save them
)

const (
	// mostPixels bounds what is drawn: 160 MB while that lasts.
	mostPixels = 40_000_000
	// widest is how wide and high a picture is shown at most.
	widest = 2000
	// largePNG is from which size on a picture without transparency becomes a JPEG.
	largePNG = 1 << 20
)

// Picture draws a picture anew, in a size for reading. What was hidden in the file is gone, such as where
// a photo was taken. ok is false for what is no picture that can be shown.
func Picture(content []byte) (out []byte, kind string, ok bool) {
	c, format, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > mostPixels/c.Height {
		return nil, "", false
	}
	in, _, err := image.Decode(bytes.NewReader(content))
	if err != nil {
		return nil, "", false
	}
	w, h := in.Bounds().Dx(), in.Bounds().Dy()
	if most := max(w, h); most > widest {
		w, h = max(1, w*widest/most), max(1, h*widest/most)
	}
	drawn := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(drawn, drawn.Bounds(), in, in.Bounds(), draw.Src, nil)
	if format == "jpeg" {
		drawn = turn(drawn, orientation(content))
	}
	var b bytes.Buffer
	if format != "jpeg" {
		if err := png.Encode(&b, drawn); err != nil {
			return nil, "", false
		}
		if b.Len() <= largePNG || !drawn.Opaque() {
			return b.Bytes(), "image/png", true
		}
		b.Reset()
	}
	if err := jpeg.Encode(&b, drawn, &jpeg.Options{Quality: 85}); err != nil {
		return nil, "", false
	}
	return b.Bytes(), "image/jpeg", true
}

// orientation reads how a camera was held, from 1 to 8 (Exif, tag 0x0112). 1 is upright.
func orientation(content []byte) int {
	for i := 2; i+4 <= len(content) && content[i] == 0xFF; {
		marker, size := content[i+1], int(binary.BigEndian.Uint16(content[i+2:]))
		if marker == 0xDA || size < 2 || i+2+size > len(content) {
			return 1
		}
		part := content[i+4 : i+2+size]
		i += 2 + size
		if marker != 0xE1 || !bytes.HasPrefix(part, []byte("Exif\x00\x00")) {
			continue
		}
		tiff := part[6:]
		if len(tiff) < 8 {
			return 1
		}
		var order binary.ByteOrder = binary.BigEndian
		if tiff[0] == 'I' {
			order = binary.LittleEndian
		}
		at := order.Uint32(tiff[4:])
		if uint64(at)+2 > uint64(len(tiff)) {
			return 1
		}
		entries := tiff[at+2:]
		for n := int(order.Uint16(tiff[at:])); n > 0 && len(entries) >= 12; n, entries = n-1, entries[12:] {
			if order.Uint16(entries) == 0x0112 {
				if o := int(order.Uint16(entries[8:])); o >= 1 && o <= 8 {
					return o
				}
				return 1
			}
		}
		return 1
	}
	return 1
}

// turn turns a picture as the camera was held.
func turn(in *image.NRGBA, orientation int) *image.NRGBA {
	if orientation == 1 {
		return in
	}
	w, h := in.Bounds().Dx(), in.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if orientation >= 5 {
		out = image.NewNRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			var tx, ty int
			switch orientation {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			out.SetNRGBA(tx, ty, in.NRGBAAt(x, y))
		}
	}
	return out
}
