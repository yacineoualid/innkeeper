// SPDX-License-Identifier: AGPL-3.0-only

package unpack

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
)

const newPage = "<h1>This site is ready.</h1>"

// house is a new site, as the agent makes it.
type house struct {
	*testing.T
	dir string
	to  To
}

func newHouse(t *testing.T) *house {
	t.Helper()
	h := &house{T: t, dir: t.TempDir()}
	h.to = To{Root: filepath.Join(h.dir, "site", "public"), Beside: filepath.Join(h.dir, "site")}
	sum := sha256.Sum256([]byte(newPage))
	h.to.Empty = hex.EncodeToString(sum[:])
	h.ok(os.MkdirAll(h.to.Root, 0o750))
	h.ok(os.WriteFile(filepath.Join(h.to.Root, "index.html"), []byte(newPage), 0o600))
	h.ok(os.WriteFile(filepath.Join(h.dir, "secret"), []byte("of somebody else"), 0o600))
	return h
}

func (h *house) ok(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

// entry is something in a ZIP file: a folder if its name ends with a slash.
type entry struct {
	name, text string
	mode       fs.FileMode
	raw        func(*zip.FileHeader)
}

func files(names ...string) []entry {
	var out []entry
	for _, n := range names {
		out = append(out, entry{name: n, text: "this is " + n})
	}
	return out
}

func (h *house) zip(all ...entry) string {
	h.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, e := range all {
		f := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Date(2020, 5, 4, 3, 2, 0, 0, time.UTC)}
		if e.mode != 0 {
			f.SetMode(e.mode)
		}
		if e.raw != nil {
			e.raw(f)
		}
		w, err := z.CreateHeader(f)
		h.ok(err)
		if !strings.HasSuffix(e.name, "/") {
			_, err = w.Write([]byte(e.text))
			h.ok(err)
		}
	}
	h.ok(z.Close())
	return h.file(b.Bytes())
}

func (h *house) file(b []byte) string {
	h.Helper()
	name := filepath.Join(h.dir, uploaded+"1.zip")
	h.ok(os.WriteFile(name, b, 0o600))
	return name
}

// there is all that the site's folder has, but for the folders themselves.
func (h *house) there() []string {
	h.Helper()
	var out []string
	h.ok(filepath.WalkDir(h.to.Beside, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(h.to.Beside, p)
			out = append(out, rel)
		}
		return err
	}))
	slices.Sort(out)
	return out
}

func (h *house) unpack(file string) Progress {
	h.Helper()
	p, err := File(file, h.to, func(Progress) {})
	if err != nil {
		return Progress{Problem: says(err)}
	}
	return p
}

// TestWhereItGoes brings what people have on their computers.
func TestWhereItGoes(t *testing.T) {
	for name, c := range map[string]struct {
		in          []entry
		want        []string
		first       string
		left        []string
		besideNames []string
	}{
		"pages at the top": {files("index.html", "about.html", "img/a.png"), []string{"public/about.html", "public/img/a.png", "public/index.html"}, "index.html", nil, nil},
		"one folder with all": {
			files("my site/", "my site/index.htm", "my site/style.css"),
			[]string{"public/index.htm", "public/style.css"},
			"index.htm", nil, nil,
		},
		"a note beside the folder": {files("site/index.html", "read me.txt"), []string{"public/index.html", "read me.txt"}, "index.html", nil, []string{"read me.txt"}},
		"a Laravel": {
			files("shop/artisan", "shop/.env", "shop/vendor/autoload.php", "shop/vendor/x/index.php", "shop/public/index.php", "shop/public/css/a.css"),
			[]string{".env", "artisan", "public/css/a.css", "public/index.php", "vendor/autoload.php", "vendor/x/index.php"},
			"index.php",
			nil,
			[]string{".env", "artisan", "vendor"},
		},
		"what a tool built": {
			files("app/package.json", "app/src/main.ts", "app/dist/index.html", "app/dist/a.js", "app/docs/index.html"),
			[]string{"docs/index.html", "package.json", "public/a.js", "public/index.html", "src/main.ts"},
			"index.html", nil,
			[]string{"docs", "package.json", "src"},
		},
		"another folder called public": {
			files("htdocs/index.html", "public/secret.txt"),
			[]string{"public/index.html"},
			"index.html",
			[]string{"public/secret.txt"},
			nil,
		},
		"far above the pages": {
			files("a/b/www/index.html", "a/b/conf.ini", "a/notes.txt"),
			[]string{"conf.ini", "public/index.html"},
			"index.html",
			[]string{"a/notes.txt"},
			[]string{"conf.ini"},
		},
		"no first page":                      {files("photos/1.jpg", "photos/2.jpg"), []string{"public/1.jpg", "public/2.jpg"}, "", nil, nil},
		"no first page, and several folders": {files("a/1.jpg", "b/2.jpg"), []string{"public/a/1.jpg", "public/b/2.jpg"}, "", nil, nil},
		"what a Mac adds":                    {files("s/index.html", "s/.DS_Store", "__MACOSX/s/._index.html", "Thumbs.db"), []string{"public/index.html"}, "index.html", nil, nil},
		"paths as Windows writes them":       {files(`s\index.html`, `s\img\a.png`), []string{"public/img/a.png", "public/index.html"}, "index.html", nil, nil},
		"what is ours":                       {files("s/public/index.html", "s/.innkeeper-new/x", "s/.innkeeper/y"), []string{"public/index.html"}, "index.html", []string{"s/.innkeeper-new/x", "s/.innkeeper/y"}, nil},
		"its history":                        {files("s/index.html", "s/.git/HEAD", "s/.git/objects/a", "s/.gitignore", "s/sub/.svn/x"), []string{"public/.gitignore", "public/index.html"}, "index.html", []string{"s/.git", "s/sub/.svn"}, nil},
		"empty folders":                      {files("s/index.html", "s/cache/"), []string{"public/index.html"}, "index.html", nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHouse(t)
			p := h.unpack(h.zip(c.in...))
			if !p.Done || p.Problem != "" || p.FirstPage != c.first || p.Files != p.AllFiles || p.Files != len(c.want) || p.Bytes != p.AllBytes {
				t.Errorf("it says %+v", p)
			}
			if got := h.there(); !slices.Equal(got, c.want) {
				t.Errorf("there is %q, want %q", got, c.want)
			}
			if !slices.Equal(p.LeftOut, c.left) || p.Left != len(c.left) || !slices.Equal(p.Beside, c.besideNames) {
				t.Errorf("left out: %q, beside: %q", p.LeftOut, p.Beside)
			}
		})
	}
}

// TestHostile has files that want to write elsewhere, or to be something else than files. What is good in them comes
// all the same, and nothing of the rest.
func TestHostile(t *testing.T) {
	h := newHouse(t)
	link := func(name, to string) entry { return entry{name: name, text: to, mode: fs.ModeSymlink | 0o777} }
	p := h.unpack(h.zip(append(files("index.html", "../secret", "../../etc/passwd", "a/../../secret", "/etc/passwd", `..\secret`, `C:\Windows\x`, "a//b", "a/./b", "x\x00y", "line\nbreak",
		strings.Repeat("d/", maxDepth+1)+"deep", strings.Repeat("n", 256)),
		link("out", "../../secret"), link("public", "/etc"), entry{name: "dir", text: "../..", mode: fs.ModeSymlink | 0o777}, entry{name: "dir/secret", text: "through a link"},
		entry{name: "pipe", mode: fs.ModeNamedPipe | 0o600}, entry{name: "disk", mode: fs.ModeDevice | 0o600}, entry{name: "run.sh", text: "#!/bin/sh", mode: 0o4755})...))
	if got, want := h.there(), []string{"public/dir/secret", "public/index.html", "public/run.sh"}; !slices.Equal(got, want) || !p.Done {
		t.Errorf("there is %q, want %q; it says %+v", got, want, p)
	}
	if p.Left != 17 {
		t.Errorf("%d were left out: %q", p.Left, p.LeftOut)
	}
	if b, err := os.ReadFile(filepath.Join(h.dir, "secret")); err != nil || string(b) != "of somebody else" {
		t.Errorf("what lies outside is %q, %v", b, err)
	}
	fi, err := os.Lstat(filepath.Join(h.to.Root, "run.sh"))
	h.ok(err)
	if m := fi.Mode(); m&(fs.ModeSetuid|fs.ModeSetgid) != 0 || m&0o100 == 0 || m&0o027 != 0 {
		t.Errorf("a program has the mode %v", m)
	}
	if !fi.ModTime().Equal(time.Date(2020, 5, 4, 3, 2, 0, 0, time.UTC)) {
		t.Errorf("it is from %v", fi.ModTime())
	}
}

// TestLinksThatAreThere: the project's own programs may have put a link where something is to go.
func TestLinksThatAreThere(t *testing.T) {
	h := newHouse(t)
	h.ok(os.Remove(filepath.Join(h.to.Root, "index.html")))
	h.ok(os.Symlink(h.dir, filepath.Join(h.to.Root, "img")))
	if p := h.unpack(h.zip(files("index.html", "img/secret")...)); !strings.HasPrefix(p.Problem, "The site has files already.") {
		t.Errorf("it says %+v", p)
	}
	h = newHouse(t)
	h.ok(os.Symlink(h.dir, filepath.Join(h.to.Beside, "conf")))
	if p := h.unpack(h.zip(files("www/index.html", "conf/secret")...)); !strings.HasPrefix(p.Problem, "The site's folder has something named conf already.") {
		t.Errorf("it says %+v", p)
	}
	if b, _ := os.ReadFile(filepath.Join(h.dir, "secret")); string(b) != "of somebody else" {
		t.Errorf("what lies outside is %q", b)
	}
}

// TestNothingHalf: whatever goes wrong, the new site is as it was.
func TestNothingHalf(t *testing.T) {
	good := func(h *house) []byte {
		b, err := os.ReadFile(h.zip(files("index.html", "a.txt", "b/c.txt")...))
		h.ok(err)
		return b
	}
	for name, c := range map[string]struct {
		file func(h *house) string
		want string
	}{
		"no ZIP file":         {func(h *house) string { return h.file([]byte("Rar!" + strings.Repeat("x", 500))) }, "This is no ZIP file"},
		"half of it":          {func(h *house) string { b := good(h); return h.file(b[:len(b)/2]) }, "This is no ZIP file"},
		"nothing at all":      {func(h *house) string { return h.file(nil) }, "This is no ZIP file"},
		"an empty ZIP file":   {func(h *house) string { return h.zip() }, "There is no file in it"},
		"only what is no use": {func(h *house) string { return h.zip(files("__MACOSX/a", "../b")...) }, "There is no file in it"},
		// Random files showed that this kept it busy for ever.
		"only folders": {func(h *house) string { return h.zip(files("a/", "a/b/", "../c")...) }, "There is no file in it"},
		"a damaged one": {func(h *house) string {
			b := good(h)
			b[bytes.Index(b, []byte("PK\x07\x08"))-3] ^= 0xff // in what the first one has
			return h.file(b)
		}, "The file is damaged."},
		"with a password": {func(h *house) string {
			return h.zip(entry{name: "index.html", text: "x", raw: func(f *zip.FileHeader) { f.Flags |= 1 }})
		}, "The file has a password."},
		"both a file and a folder": {func(h *house) string { return h.zip(files("index.html", "a", "a/b")...) }, "The file has something in it that is a file and a folder at once."},
		"more than it says": {func(h *house) string {
			b := good(h)
			// The list at the end says that each has one byte.
			for i := bytes.Index(b, []byte("PK\x01\x02")); i >= 0; {
				binary.LittleEndian.PutUint32(b[i+24:], 1)
				next := bytes.Index(b[i+4:], []byte("PK\x01\x02"))
				if next < 0 {
					break
				}
				i += 4 + next
			}
			return h.file(b)
		}, "Th"}, // Go sees that something is wrong with it, and says what in its own way
		"far too much": {func(h *house) string {
			b := good(h)
			i := bytes.Index(b, []byte("PK\x01\x02"))
			binary.LittleEndian.PutUint32(b[i+24:], 0xfffffff0)
			for n, j := 0, i; n < 2; n++ {
				j += 4 + bytes.Index(b[j+4:], []byte("PK\x01\x02"))
				binary.LittleEndian.PutUint32(b[j+24:], 0xfffffff0)
			}
			return h.file(b)
		}, "The file"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHouse(t)
			p := h.unpack(c.file(h))
			if p.Done || !strings.HasPrefix(p.Problem, c.want) {
				t.Errorf("it says %+v, want %q", p, c.want)
			}
			if got := h.there(); !slices.Equal(got, []string{"public/index.html"}) {
				t.Errorf("there is %q", got)
			}
			if all, _ := os.ReadDir(h.to.Root); len(all) != 1 {
				t.Errorf("folders are left: %v", all)
			}
			if b, _ := os.ReadFile(filepath.Join(h.to.Root, "index.html")); string(b) != newPage {
				t.Errorf("the page says %q", b)
			}
		})
	}
}

// TestLimits reads what a file says of itself, before anything of it is unpacked.
func TestLimits(t *testing.T) {
	big := &zip.File{FileHeader: zip.FileHeader{Name: "a", UncompressedSize64: maxBytes/2 + 1}}
	other := &zip.File{FileHeader: zip.FileHeader{Name: "b", UncompressedSize64: maxBytes/2 + 1}}
	huge := &zip.File{FileHeader: zip.FileHeader{Name: "c", UncompressedSize64: 1<<64 - 1}}
	for _, c := range [][]*zip.File{{big, other}, {huge}, {big, huge}} {
		if _, _, err := read(c); err == nil || !strings.HasPrefix(says(err), "Unpacked, it would have more than 20 GB.") {
			t.Errorf("%d of them: %v", len(c), err)
		}
	}
	if _, _, err := read(make([]*zip.File, maxFiles+1)); err == nil || !strings.HasPrefix(says(err), "There are more than 50000 files in it.") {
		t.Errorf("too many: %v", err)
	}
}

// TestOldNames has a name as Windows packs it, which does not say in which letters it is.
func TestOldNames(t *testing.T) {
	h := newHouse(t)
	name, err := charmap.CodePage437.NewEncoder().String("über uns.html")
	h.ok(err)
	h.unpack(h.zip(append(files("index.html"), entry{name: name, text: "x", raw: func(f *zip.FileHeader) { f.NonUTF8 = true }})...))
	if got := h.there(); !slices.Equal(got, []string{"public/index.html", "public/über uns.html"}) {
		t.Errorf("there is %q", got)
	}
}

// TestFolderOfTheirOwn: beside a folder that somebody chose may be anything, so nothing goes there.
func TestFolderOfTheirOwn(t *testing.T) {
	h := newHouse(t)
	h.to.Beside = ""
	p, err := File(h.zip(files("shop/artisan", "shop/public/index.php")...), h.to, func(Progress) {})
	if err != nil || !p.Done || !slices.Equal(p.LeftOut, []string{"shop/artisan"}) || len(p.Beside) > 0 {
		t.Errorf("it says %+v, %v", p, err)
	}
	h.to.Beside = filepath.Dir(h.to.Root)
	if got := h.there(); !slices.Equal(got, []string{"public/index.php"}) {
		t.Errorf("there is %q", got)
	}
}

// TestMain has it say how far it is, and tidy up behind itself.
func TestMainSays(t *testing.T) {
	h := newHouse(t)
	h.ok(os.Mkdir(filepath.Join(h.to.Root, work+"cut short"), 0o700))
	args := func(file string) []string {
		return []string{"-file", file, "-root", h.to.Root, "-beside", h.to.Beside, "-empty", h.to.Empty}
	}
	last := func(b *bytes.Buffer) (p Progress) {
		lines := strings.Split(strings.TrimSpace(b.String()), "\n")
		h.ok(json.Unmarshal([]byte(lines[len(lines)-1]), &p))
		return p
	}
	var out bytes.Buffer
	old, fresh, other := filepath.Join(h.dir, uploaded+"old.zip"), filepath.Join(h.dir, uploaded+"fresh.zip"), filepath.Join(h.dir, ".innkeeper-other")
	for _, f := range []string{old, fresh, other} {
		h.ok(os.WriteFile(f, nil, 0o600))
	}
	for _, f := range []string{old, other} {
		h.ok(os.Chtimes(f, time.Now(), time.Now().Add(-25*time.Hour)))
	}
	bad := h.file([]byte("no"))
	h.ok(Main(args(bad), &out))
	if p := last(&out); p.Done || p.Problem == "" {
		t.Errorf("it says %+v", p)
	}
	if _, err := os.Stat(bad); err == nil {
		t.Error("a file of the panel's stayed after it failed")
	}
	for f, stays := range map[string]bool{old: false, fresh: true, other: true} {
		if _, err := os.Stat(f); (err == nil) != stays {
			t.Errorf("%s: %v", f, err)
		}
	}
	theirs := filepath.Join(h.dir, "mine.zip")
	h.ok(os.Rename(h.file([]byte("no")), theirs))
	h.ok(Main(args(theirs), &out))
	if _, err := os.Stat(theirs); err != nil {
		t.Error("a file of their own went, though it failed")
	}
	h.ok(os.Rename(h.zip(files("index.html", "a.css")...), theirs))
	h.ok(Main(args(theirs), &out))
	if p := last(&out); !p.Done || p.Files != 2 {
		t.Errorf("it says %+v", p)
	}
	if _, err := os.Stat(theirs); err == nil {
		t.Error("the file stayed")
	}
	if all, _ := os.ReadDir(h.to.Root); len(all) != 2 {
		t.Errorf("there is %v", all)
	}
	for _, bad := range [][]string{nil, {"-file", "x"}, {"-root", "x"}, {"-what"}} {
		if Main(bad, &out) == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

// FuzzUnpack: whatever a file has in it, nothing is written outside the site, and either all of it is there or nothing.
func FuzzUnpack(f *testing.F) {
	seed := func(all ...entry) {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for _, e := range all {
			w, err := z.Create(e.name)
			if err != nil {
				f.Fatal(err)
			}
			_, _ = w.Write([]byte(e.text))
		}
		_ = z.Close()
		f.Add(b.Bytes())
	}
	seed(files("index.html", "a/b.css")...)
	seed(files("s/public/index.php", "s/vendor/a.php", "../x")...)
	f.Fuzz(func(t *testing.T, b []byte) {
		h := newHouse(t)
		p := h.unpack(h.file(b))
		all, err := os.ReadDir(h.dir)
		h.ok(err)
		if names := fmt.Sprint(all); len(all) != 3 {
			t.Fatalf("outside there is %s", names)
		}
		if there := h.there(); !p.Done && !slices.Equal(there, []string{"public/index.html"}) {
			t.Fatalf("it failed with %q, and there is %q", p.Problem, there)
		}
	})
}
