// SPDX-License-Identifier: AGPL-3.0-only

package attach

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

type file struct {
	name    string
	content []byte
}

func zipped(t *testing.T, files ...file) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		w, err := z.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gzipped(t *testing.T, content []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func tarred(t *testing.T, files ...file) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, f := range files {
		if err := w.WriteHeader(&tar.Header{Name: f.name, Size: int64(len(f.content)), Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// wide is a text in UTF-16, as Windows writes it.
func wide(s string) []byte {
	var out []byte
	for _, u := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func TestRefuse(t *testing.T) {
	text := []byte("Only words.")
	ole := []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")
	closed := zipped(t, file{"a.txt", text})
	closed[6] |= 1 // says that it has a password, there and in the list at the end
	closed[bytes.Index(closed, []byte("PK\x01\x02"))+8] |= 1
	deep := zipped(t, file{"a.txt", text})
	for range deepest {
		deep = zipped(t, file{"a.zip", deep})
	}
	disk := make([]byte, 0x8001+5)
	copy(disk[0x8001:], "CD001")
	many := make([]file, mostFiles+1)
	for i := range many {
		many[i] = file{strings.Repeat("a", i%50+1) + ".txt", nil}
	}
	for _, c := range []struct {
		what, name string
		content    []byte
		want       Why
	}{
		{"words", "notes.txt", text, ""},
		{"a log", "access.log", text, ""},
		{"a PDF", "bill.pdf", []byte("%PDF-1.7"), ""},
		{"PHP", "functions.php", []byte("<?php echo '<html>';"), ""},
		{"XML", "sitemap.xml", []byte("<?xml version='1.0'?><urlset/>"), ""},
		{"an email", "a.eml", []byte("From: a@b\r\n\r\n<html>"), ""},
		{"a new document", "a.docx", zipped(t, file{"word/document.xml", text}), ""},
		{"an old document", "a.doc", slices.Concat(ole, wide("Root Entry"), wide("WordDocument")), ""},
		{"an archive", "a.zip", zipped(t, file{"a/", nil}, file{"a/b.txt", text}, file{"a/c.zip", zipped(t, file{"d.txt", text})}), ""},
		{"a packed log", "access.log.gz", gzipped(t, text), ""},
		{"a packed folder", "a.tar.gz", gzipped(t, tarred(t, file{"a/b.txt", text})), ""},
		{"nothing", "empty.txt", nil, ""},

		{"a program", "setup.exe", text, Program},
		{"in capitals", "SETUP.EXE", text, Program},
		{"with a dot behind", "setup.exe. .", text, Program},
		{"with two endings", "bill.pdf.js", text, Program},
		{"in a folder of Windows", `C:\x\a.lnk`, text, Program},
		{"a program with another name", "bill.pdf", []byte("MZ\x90\x00"), Program},
		{"a program of Linux", "tool", []byte("\x7fELF\x02"), Program},
		{"a script without an ending", "tool", []byte("#!/bin/sh"), Program},
		{"a page", "a.html", text, Page},
		{"a page with another name", "bill.txt", []byte("  <!DOCTYPE HTML><p>"), Page},
		{"a page behind a remark", "bill.xml", []byte("<?xml version='1.0'?><!-- x --><html xmlns='http://www.w3.org/1999/xhtml'>"), Page},
		{"a page in UTF-16", "bill.txt", append([]byte("\xff\xfe"), wide("<x><script>")...), Page},
		{"a drawing that is a page", "logo.xml", []byte("<svg onload='alert(1)'>"), Page},
		{"a drawing", "logo.svg", text, Page},
		{"a disk", "a.iso", text, Disk},
		{"a disk with another name", "a.bin.dat", disk, Disk},
		{"macros by name", "a.docm", text, Macros},
		{"macros in a new one", "a.docx", zipped(t, file{"word/document.xml", text}, file{"word/vbaProject.bin", text}), Macros},
		{"macros in an old one", "a.xls", slices.Concat(ole, wide("Workbook"), wide("_VBA_PROJECT")), Macros},
		{"an installer with another name", "a.doc", slices.Concat(ole, wide("Root Entry")), Program},
		{"a program in an archive", "a.zip", zipped(t, file{"b.txt", text}, file{"x/run.js", text}), Program},
		{"a program two archives deep", "a.zip", zipped(t, file{"b.zip", zipped(t, file{"c.txt", []byte("MZ")})}), Program},
		{"a program in a packed folder", "a.tgz", gzipped(t, tarred(t, file{"a/b.sh", text})), Program},
		{"a packed program", "a.exe.gz", gzipped(t, text), Program},
		{"a packed page", "a.gz", gzipped(t, []byte("<html>")), Page},
		{"an archive with a password", "a.zip", closed, Closed},
		{"another archive", "a.dat", []byte("Rar!\x1a\x07\x01\x00"), Closed},
		{"archives without an end", "a.zip", deep, Large},
		{"very many files", "a.zip", zipped(t, many...), Large},
		{"a large log", "a.log.gz", gzipped(t, make([]byte, mostBytes+1)), ""},
		{"a bomb", "a.gz", gzipped(t, gzipped(t, append([]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), make([]byte, mostBytes)...))), Large},
		{"a bomb in a folder", "a.tgz", gzipped(t, tarred(t, file{"a", make([]byte, mostBytes)}, file{"b", nil})), Large},
		{"a broken archive", "a.zip", []byte("PK\x03\x04 and no more"), Broken},
	} {
		if got := Refuse(c.name, c.content); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
	if got := Note("a.exe", Program); got != "a.exe (a program or a script)" {
		t.Error(got)
	}
}

// photo is a red picture with a blue corner at the top left.
func photo(w, h int) *image.NRGBA {
	p := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{R: 255, A: 255}
			if x < w/2 && y < h/2 {
				c = color.NRGBA{B: 255, A: 255}
			}
			p.SetNRGBA(x, y, c)
		}
	}
	return p
}

// held puts a note into a JPEG that says how the camera was held, and a secret.
func held(t *testing.T, content []byte, orientation uint16, order binary.AppendByteOrder) []byte {
	t.Helper()
	mark := "MM\x00\x2a"
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		mark = "II\x2a\x00"
	}
	tiff := order.AppendUint32([]byte(mark), 8)
	tiff = order.AppendUint16(tiff, 2)
	tiff = append(tiff, "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3)
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, orientation)
	tiff = append(tiff, "\x00\x00 at home, 52.5 N"...)
	part := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, binary.BigEndian.AppendUint16(nil, uint16(len(part)+2))...) //nolint:gosec // small
	return slices.Concat(out, part, content[2:])
}

func encoded(t *testing.T, kind string, p image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	var err error
	switch kind {
	case "jpeg":
		err = jpeg.Encode(&b, p, &jpeg.Options{Quality: 95})
	case "png":
		err = png.Encode(&b, p)
	case "gif":
		err = gif.Encode(&b, p, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPicture(t *testing.T) {
	is := func(what string, content []byte, kind string, w, h int) image.Image {
		t.Helper()
		out, got, ok := Picture(content)
		if !ok || got != kind {
			t.Fatalf("%s: %v, %s", what, ok, got)
		}
		p, _, err := image.Decode(bytes.NewReader(out))
		if err != nil || p.Bounds().Dx() != w || p.Bounds().Dy() != h {
			t.Fatalf("%s: %v, %v", what, p.Bounds(), err)
		}
		return p
	}
	blue := func(p image.Image, x, y int) bool {
		r, _, b, _ := p.At(x, y).RGBA()
		return b > r
	}
	is("a JPEG", encoded(t, "jpeg", photo(80, 40)), "image/jpeg", 80, 40)
	is("a PNG", encoded(t, "png", photo(80, 40)), "image/png", 80, 40)
	is("a GIF", encoded(t, "gif", photo(80, 40)), "image/png", 80, 40)
	webp, err := base64.StdEncoding.DecodeString("UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA=")
	if err != nil {
		t.Fatal(err)
	}
	is("a WebP", webp, "image/png", 1, 1)
	is("a large one", encoded(t, "png", photo(2600, 1300)), "image/png", widest, widest/2)
	is("a very wide one", encoded(t, "png", photo(4000, 2)), "image/png", widest, 1)

	// However the camera was held, the corner is where it belongs, and where that was is gone.
	for o, corner := range map[uint16][2]int{1: {0, 0}, 2: {1, 0}, 3: {1, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 1}, 8: {0, 1}} {
		for _, order := range []binary.AppendByteOrder{binary.BigEndian, binary.LittleEndian} {
			in := held(t, encoded(t, "jpeg", photo(80, 40)), o, order)
			w, h := 80, 40
			if o >= 5 {
				w, h = h, w
			}
			p := is("a photo", in, "image/jpeg", w, h)
			if !blue(p, w/4+corner[0]*w/2, h/4+corner[1]*h/2) {
				t.Errorf("held as %d, the corner is elsewhere", o)
			}
			if out, _, _ := Picture(in); bytes.Contains(out, []byte("at home")) {
				t.Error("the note is there still")
			}
		}
	}

	// Noise makes a PNG large: then it becomes a JPEG, if nothing shows through.
	noise := photo(800, 800)
	n := uint32(1)
	for i := range noise.Pix {
		if n = n*1664525 + 1013904223; i%4 != 3 {
			noise.Pix[i] = byte(n >> 24)
		}
	}
	is("noise", encoded(t, "png", noise), "image/jpeg", 800, 800)
	noise.Pix[3] = 0
	is("noise with a hole", encoded(t, "png", noise), "image/png", 800, 800)

	// A small file can be a picture that needs hundreds of megabytes once it is read.
	huge := image.NewPaletted(image.Rect(0, 0, 8000, 8000), color.Palette{color.White, color.Black})
	if _, _, ok := Picture(encoded(t, "png", huge)); ok {
		t.Error("a huge one is drawn")
	}
	for what, content := range map[string][]byte{"words": []byte("no picture"), "nothing": nil, "half of one": encoded(t, "png", photo(80, 40))[:60]} {
		if _, _, ok := Picture(content); ok {
			t.Errorf("%s is a picture", what)
		}
	}
}

func FuzzRefuse(f *testing.F) {
	f.Add("a.zip", []byte("PK\x03\x04"))
	f.Add("a.tar", make([]byte, 600))
	f.Fuzz(func(_ *testing.T, name string, content []byte) {
		_ = Refuse(name, content)
		if len(content) < 1<<16 {
			_ = orientation(content)
		}
	})
}
