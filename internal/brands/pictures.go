// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"

	"connectrpc.com/connect/v2"
	"golang.org/x/image/draw"
)

// The kinds of pictures, as the database has them.
const (
	kindLogo     = "logo"
	kindLogoDark = "logo_dark"
	kindIcon     = "icon"
)

const (
	// maxPictureBytes is how large a file may be, and maxPixels how much it may unfold to: a small
	// file can say that it is a picture of a square kilometre.
	maxPictureBytes = 1 << 20
	maxPixels       = 20_000_000
	// A logo is shown 36 pixels high, on screens with up to three for each.
	logoHeight, logoWidth = 160, 960
	iconSide              = 512
	leastIcon             = 48
)

var (
	errNoPicture  = connect.NewError(connect.CodeInvalidArgument, "choose a picture in PNG or JPEG")
	errBigPicture = connect.NewError(connect.CodeInvalidArgument, "this picture is too large: 1 MB, and 20 million pixels, are the most")
	errNotSquare  = connect.NewError(connect.CodeInvalidArgument, "an icon has to be a square of at least 48 pixels")
	errFlat       = connect.NewError(connect.CodeInvalidArgument, "this picture is only a few pixels: choose one that is at least 24 high")
)

// written reads a picture that somebody has chosen, and writes it anew at the size that is needed. All
// that the browser of a customer ever gets is what this writes.
func written(kind string, content []byte) (out []byte, width, height int, err error) {
	if len(content) > maxPictureBytes {
		return nil, 0, 0, errBigPicture
	}
	// Not image.Decode: that reads whatever some other package has taught it.
	config, decode := png.DecodeConfig, png.Decode
	switch {
	case bytes.HasPrefix(content, []byte("\x89PNG\r\n\x1a\n")):
	case bytes.HasPrefix(content, []byte("\xff\xd8\xff")):
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	default:
		return nil, 0, 0, errNoPicture
	}
	c, err := config(bytes.NewReader(content))
	if err != nil || c.Width < 1 || c.Height < 1 {
		return nil, 0, 0, errNoPicture
	}
	if c.Width > maxPixels/c.Height {
		return nil, 0, 0, errBigPicture
	}
	w, h := c.Width, c.Height
	if kind == kindIcon {
		if w != h || w < leastIcon {
			return nil, 0, 0, errNotSquare
		}
		w = min(w, iconSide)
		h = w
	} else {
		if h < 24 {
			return nil, 0, 0, errFlat
		}
		if h > logoHeight {
			w, h = max(1, w*logoHeight/h), logoHeight
		}
		if w > logoWidth {
			w, h = logoWidth, max(1, h*logoWidth/w)
		}
	}
	src, err := decode(bytes.NewReader(content))
	if err != nil {
		return nil, 0, 0, errNoPicture
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, dst); err != nil {
		return nil, 0, 0, err
	}
	return b.Bytes(), w, h, nil
}
