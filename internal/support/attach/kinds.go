// SPDX-License-Identifier: AGPL-3.0-only

// Package attach looks at the files that people send to the support (ADR-0054, decisions 19 to 21):
// which are not taken, and what of a picture can be shown.
package attach

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"unicode"
)

const (
	// deepest is how many archives in archives are opened, and mostFiles and mostBytes what is
	// looked at in all of them.
	deepest   = 3
	mostFiles = 10_000
	mostBytes = 64 << 20
	// aHead is how much of a file says what it is, and aLook how much says whether it is a page.
	aHead = 0x8001 + 8
	// maxName is how long the name of a file can be.
	maxName = 150
	aLook   = 4 << 10
)

// Why is why a file is not taken, for whoever sent it and for the staff.
type Why string

// The reasons.
const (
	Program Why = "a program or a script"
	Page    Why = "a web page"
	Disk    Why = "an image of a disk"
	Macros  Why = "an Office file with macros"
	Closed  Why = "an archive that nobody can look into"
	Large   Why = "too much in one archive"
	Broken  Why = "an archive that cannot be read"
)

// byName are the endings that a computer opens in a way that can do harm, whatever is in the file.
var byName = map[string]Why{}

func init() {
	for why, all := range map[Why]string{
		// What Windows, macOS and Linux run, install, or take settings from.
		Program: "exe com scr pif bat cmd ps1 psm1 psd1 vbs vbe js jse mjs cjs ws wsf wsh wsc sct hta msi msp mst msix msixbundle appx appxbundle appinstaller application appref-ms cpl dll sys drv ocx gadget msc jar jnlp lnk url website webloc inetloc fileloc reg inf rdp scf diagcab settingcontent-ms library-ms search-ms searchconnector-ms theme themepack chm hlp " +
			"app command terminal pkg mpkg scpt scptd applescript workflow action mobileconfig sh bash zsh csh ksh fish run bin elf out so dylib desktop deb rpm apk xapk ipa flatpakref snap appimage crx xpi " +
			"one onepkg iqy oqy rqy slk xll wll library",
		Page:   "html htm xhtml xht shtml shtm mht mhtml svg svgz xsl xslt swf",
		Disk:   "iso img dmg vhd vhdx vmdk vdi qcow2 wim udf toast",
		Macros: "docm dotm xlsm xltm xlsb xlam pptm potm ppam ppsm sldm xla",
		Closed: "rar r00 7z ace arj cab lzh lha z zst xz lzma bz2 tbz tbz2 txz tzst cpio uue xxe",
	} {
		for _, e := range strings.Fields(all) {
			byName[e] = why
		}
	}
}

// starts are the first bytes of files, whatever they are called.
var starts = []struct {
	at    int
	bytes string
	why   Why
}{
	{0, "MZ", Program},
	{0, "\x7fELF", Program},
	{0, "\xfe\xed\xfa\xce", Program},
	{0, "\xfe\xed\xfa\xcf", Program},
	{0, "\xce\xfa\xed\xfe", Program},
	{0, "\xcf\xfa\xed\xfe", Program},
	{0, "\xca\xfe\xba\xbe", Program},
	{0, "#!", Program},
	{0, "L\x00\x00\x00\x01\x14\x02\x00", Program},    // a shortcut of Windows
	{0, "!<arch>\n", Program},                        // a package of Debian
	{0, "\xed\xab\xee\xdb", Program},                 // one of Red Hat
	{0, "ITSF", Program},                             // help of Windows
	{0, "\xe4\x52\x5c\x7b\x8c\xd8\xa7\x4d", Program}, // OneNote, which carries programs
	{0x8001, "CD001", Disk},
	{0, "conectix", Disk},
	{0, "vhdxfile", Disk},
	{0, "KDMV", Disk},
	{0, "MSWIM\x00\x00\x00", Disk},
	{0, "Rar!\x1a\x07", Closed},
	{0, "7z\xbc\xaf\x27\x1c", Closed},
	{0, "MSCF", Closed},
	{0, "\xfd7zXZ\x00", Closed},
	{0, "BZh", Closed},
	{0, "\x28\xb5\x2f\xfd", Closed},
}

// Refuse says why a file is not taken. It is empty for one that is.
func Refuse(name string, content []byte) Why {
	l := &look{files: mostFiles, bytes: mostBytes}
	return l.file(name, content, 0)
}

// look is one through a file, with what is left to look at.
type look struct {
	files int
	bytes int64
}

// file looks at one that is there as a whole.
func (l *look) file(name string, content []byte, depth int) Why {
	if why := l.begins(name, content); why != "" {
		return why
	}
	switch formOf(content) {
	case formZip:
		return l.zip(content, depth)
	case formGzip:
		return l.gzip(name, content, depth)
	case formTar:
		return l.tar(bytes.NewReader(content), depth)
	case formOffice:
		return office(content)
	}
	return ""
}

// begins looks at a file's name and its first bytes.
func (l *look) begins(name string, head []byte) Why {
	if l.files--; l.files < 0 {
		return Large
	}
	if why := Ending(name); why != "" {
		return why
	}
	for _, s := range starts {
		if len(head) >= s.at+len(s.bytes) && string(head[s.at:s.at+len(s.bytes)]) == s.bytes {
			return s.why
		}
	}
	if formOf(head) == 0 && page(head) {
		return Page
	}
	return ""
}

type form int

const (
	formZip form = iota + 1
	formGzip
	formTar
	formOffice
)

// formOf is the form of a file that has others in it. It is 0 for all else.
func formOf(head []byte) form {
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")), bytes.HasPrefix(head, []byte("PK\x05\x06")), bytes.HasPrefix(head, []byte("PK\x07\x08")):
		return formZip
	case bytes.HasPrefix(head, []byte("\x1f\x8b")):
		return formGzip
	case len(head) > 262 && string(head[257:262]) == "ustar":
		return formTar
	case bytes.HasPrefix(head, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")):
		return formOffice
	}
	return 0
}

// Ending says whether files with the ending of a name are not taken. Windows leaves dots and blanks at
// the end of a name out.
func Ending(name string) Why {
	name = strings.TrimRight(strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/"))), ". \u00a0")
	return byName[strings.TrimPrefix(path.Ext(name), ".")]
}

// page says whether a browser would take it for a page: also one with something in front of it, or with
// another ending, and pictures that are pages, too.
func page(content []byte) bool {
	head := content[:min(len(content), aLook)]
	if strings.HasPrefix(http.DetectContentType(head), "text/html") {
		return true
	}
	// UTF-16 has a zero in each letter. Behind the marks for that, letters are made small.
	low := bytes.ReplaceAll(head, []byte{0}, nil)
	for _, mark := range []string{"\xef\xbb\xbf", "\xff\xfe", "\xfe\xff"} {
		low = bytes.TrimPrefix(low, []byte(mark))
	}
	low = bytes.ToLower(bytes.TrimSpace(low))
	if !bytes.HasPrefix(low, []byte("<")) {
		return false
	}
	if bytes.HasPrefix(low, []byte("<?php")) {
		return false // people send what does not work, and no computer of theirs runs it
	}
	for _, tag := range []string{"<html", "<svg", "<script", "<!doctype html", "<body", "<iframe", "<xsl:", "http://www.w3.org/1999/xhtml"} {
		if bytes.Contains(low, []byte(tag)) {
			return true
		}
	}
	return false
}

// office looks for macros in the older files of Office, which are little file systems: their names are
// in UTF-16. An installer of Windows is one, too.
func office(content []byte) Why {
	wide := func(s string) []byte {
		out := make([]byte, 0, 2*len(s))
		for _, c := range []byte(s) {
			out = append(out, c, 0)
		}
		return out
	}
	for _, name := range []string{"_VBA_PROJECT", "Macros", "VBA"} {
		if bytes.Contains(content, wide(name)) {
			return Macros
		}
	}
	for _, name := range []string{"WordDocument", "Workbook", "Book", "PowerPoint Document", "__properties_version1.0"} {
		if bytes.Contains(content, wide(name)) {
			return ""
		}
	}
	return Program
}

func (l *look) zip(content []byte, depth int) Why {
	z, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return Broken
	}
	for _, f := range z.File {
		name := strings.ToLower(f.Name)
		if strings.HasSuffix(name, "/") {
			continue
		}
		if path.Base(name) == "vbaproject.bin" {
			return Macros
		}
		if f.Flags&1 != 0 {
			return Closed // with a password, nobody sees what is in it
		}
		r, err := f.Open()
		if err != nil {
			return Closed
		}
		why := l.inside(f.Name, r, depth)
		_ = r.Close()
		if why != "" {
			return why
		}
	}
	return ""
}

func (l *look) gzip(name string, content []byte, depth int) Why {
	z, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		return Broken
	}
	low := strings.ToLower(name)
	inner := strings.TrimSuffix(strings.TrimSuffix(low, ".gz"), ".tgz")
	return l.inside(inner, z, depth)
}

func (l *look) tar(in io.Reader, depth int) Why {
	t := tar.NewReader(in)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return ""
		}
		if errors.Is(err, errLarge) {
			return Large
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return Broken
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if why := l.inside(h.Name, t, depth); why != "" {
			return why
		}
	}
}

var errLarge = errors.New("too much in one archive")

// counted takes what is unpacked off what may be.
type counted struct {
	in io.Reader
	l  *look
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.in.Read(p)
	if c.l.bytes -= int64(n); c.l.bytes < 0 {
		return 0, errLarge
	}
	return n, err
}

// inside looks at a file in an archive. Of one that has no others in it, only the beginning is unpacked.
func (l *look) inside(name string, in io.Reader, depth int) Why {
	failed := func(err error) Why {
		if errors.Is(err, errLarge) {
			return Large
		}
		return Broken
	}
	in = counted{in, l}
	head := make([]byte, aHead)
	n, err := io.ReadFull(in, head)
	if head = head[:n]; err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return failed(err)
	}
	if why := l.begins(name, head); why != "" {
		return why
	}
	whole := io.MultiReader(bytes.NewReader(head), in)
	f := formOf(head)
	if f == 0 {
		return ""
	}
	if depth+1 >= deepest && f != formOffice {
		return Large
	}
	if f == formTar {
		return l.tar(whole, depth+1)
	}
	content, err := io.ReadAll(whole)
	if err != nil {
		return failed(err)
	}
	l.files++ // it was counted above
	return l.file(name, content, depth+1)
}

func (w Why) String() string { return string(w) }

// Note is how a file is named that was not taken.
func Note(name string, w Why) string { return fmt.Sprintf("%s (%s)", name, w) }

// Name makes a name of what somebody calls a file: without folders, and without what cannot be seen or
// would turn the direction of writing.
func Name(raw string) string {
	raw = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`<>:"|?*`, r):
			return '_'
		case r == 0x200D || unicode.IsPrint(r):
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, strings.ToValidUTF8(path.Base(strings.ReplaceAll(raw, `\`, "/")), ""))
	name := strings.TrimLeft(strings.Join(strings.Fields(raw), " "), ". ")
	if r := []rune(name); len(r) > maxName {
		// The ending says what it is.
		end := []rune(path.Ext(name))
		if len(end) > 20 {
			end = nil
		}
		name = string(r[:maxName-len(end)]) + string(end)
	}
	if name == "/" {
		return ""
	}
	return name
}
