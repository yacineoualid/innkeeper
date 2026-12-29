// SPDX-License-Identifier: AGPL-3.0-only

package archives

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

func account() cpmovetest.Account {
	return cpmovetest.Account{
		User: "anna", Domain: "example.com", Subs: []string{"shop"}, PHP: "ea-php82", Contact: "anna@example.org", Since: time.Unix(1600000000, 0),
		Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 2}}, Databases: []cpmovetest.Database{{Name: "shop", Password: "secret", Rows: 3}},
		Files: map[string]string{"homedir/public_html/big.bin": strings.Repeat("0123456789abcdef", 60<<10), "homedir/public_html/empty": "", "homedir/public_html/caf\xe9.html": "Latin-1"},
	}
}

func write1(t *testing.T, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func packed(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := account().Write(&b, "cpmove-anna", true); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// all is what a walk tells, as text.
func all(t *testing.T, a *cpmove.Archive) []string {
	t.Helper()
	var out []string
	if err := a.Walk(cpmove.Limits{}, func(rel string, h *tar.Header, r io.Reader) error {
		content := ""
		if r != nil {
			b, err := io.ReadAll(r)
			if err != nil {
				return err
			}
			content = string(b)
		}
		out = append(out, fmt.Sprintf("%q %c %o %d %d %q %q", rel, h.Typeflag, h.Mode, h.Size, h.ModTime.Unix(), h.Linkname, content))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSame: by way of the program, an archive is what it is without it, however it is stored.
func TestSame(t *testing.T) {
	whole := packed(t)
	dir := t.TempDir()
	third := len(whole) / 3
	for i, part := range [][]byte{whole[:third], whole[third : 2*third], whole[2*third:]} {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("back up: 1.tar.gz.part%05d", i+1)), part, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	folder := t.TempDir()
	unpack(t, whole, folder)
	for what, p := range map[string]string{
		"a file": write1(t, "cpmove-anna.tar.gz", whole), "its parts": filepath.Join(dir, "back up: 1.tar.gz.part00001"), "a folder": filepath.Join(folder, "cpmove-anna"),
	} {
		t.Run(what, func(t *testing.T) {
			open := func() *cpmove.Archive {
				a, err := cpmove.Open(p)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(a.Close)
				return a
			}
			r := &Reader{Run: Here}
			got, err := r.Entries(t.Context(), Place{Path: p}, cpmove.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			defer got.Close()
			if got, want := all(t, got.Archive), all(t, open()); !slices.Equal(got, want) || len(got) < 20 {
				t.Errorf("the entries are\n%.3000s\nand not\n%.3000s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if what != "a folder" && (got.Size != int64(len(whole)) || got.Position() != got.Size) {
				t.Errorf("%d of %d bytes were read, of %d", got.Position(), got.Size, len(whole))
			}
			look, err := r.Look(t.Context(), Place{Path: p}, cpmove.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			defer look.Close()
			m, c, err := look.All()
			if err != nil {
				t.Fatal(err)
			}
			wantM, wantC, err := open().ReadAll(cpmove.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if m.TopDir = wantM.TopDir; !reflect.DeepEqual(c, wantC) || m.Account.User != "anna" || m.Parts != wantM.Parts || m.Compressed != wantM.Compressed || fmt.Sprint(m) != fmt.Sprint(wantM) {
				t.Errorf("the list is\n%+v\nand not\n%+v", m, wantM)
			}
		})
	}
}

func unpack(t *testing.T, archive []byte, to string) {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(to, h.Name) //nolint:gosec // our own archive
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(p, 0o750)
		case tar.TypeSymlink:
			err = os.Symlink(h.Linkname, p)
		case tar.TypeReg:
			var b []byte
			if b, err = io.ReadAll(r); err == nil {
				err = errors.Join(os.WriteFile(p, b, 0o600), os.Chtimes(p, h.ModTime, h.ModTime))
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestLeftUnread: whoever leaves content unread gets the next entry whole.
func TestLeftUnread(t *testing.T) {
	r := &Reader{Run: Here}
	a, err := r.Entries(t.Context(), Place{Path: write1(t, "a.tar.gz", packed(t))}, cpmove.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	n, shop := 0, ""
	if err := a.Walk(cpmove.Limits{}, func(rel string, _ *tar.Header, in io.Reader) error {
		n++
		switch {
		case in == nil:
		case rel == "mysql/anna_shop.sql":
			b, err := io.ReadAll(in)
			shop = string(b)
			return err
		case n%3 == 0:
			_, _ = io.ReadFull(in, make([]byte, 7))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shop, "Dump completed") {
		t.Errorf("the dump is %.200q", shop)
	}
}

// TestProblems: what is wrong with an archive comes with its kind.
func TestProblems(t *testing.T) {
	evil := func(h tar.Header) []byte {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		if err := errors.Join(w.WriteHeader(&tar.Header{Name: "cpmove-x/", Typeflag: tar.TypeDir}), w.WriteHeader(&h), w.Close()); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	whole := packed(t)
	for what, c := range map[string]struct {
		archive []byte
		lim     cpmove.Limits
		is      error
		says    string
	}{
		"no archive":      {[]byte("hello"), cpmove.Limits{}, cpmove.ErrFormat, "not a cPanel account archive"},
		"cut off":         {whole[:len(whole)-3000], cpmove.Limits{}, cpmove.ErrFormat, "unexpected EOF"},
		"beside the home": {evil(tar.Header{Name: "cpmove-x/homedir/../../etc/passwd", Typeflag: tar.TypeReg}), cpmove.Limits{}, cpmove.ErrUnsafe, "etc/passwd"},
		"too many":        {whole, cpmove.Limits{MaxEntries: 5}, cpmove.ErrLimit, "more than 5 entries"},
		"too many links":  {evil(tar.Header{Name: "cpmove-x/homedir/a-link", Linkname: "x", Typeflag: tar.TypeSymlink}), cpmove.Limits{MaxMetaTotal: 10}, cpmove.ErrLimit, "symbolic links"},
		"zstd":            {[]byte{0x28, 0xb5, 0x2f, 0xfd, 0, 0}, cpmove.Limits{}, cpmove.ErrFormat, "zstd"},
	} {
		t.Run(what, func(t *testing.T) {
			r, p := &Reader{Run: Here}, Place{Path: write1(t, "a.tar", c.archive)}
			for _, mode := range []string{ModeLook, ModeEntries} {
				a, err := r.open(t.Context(), mode, p, c.lim)
				if err != nil {
					t.Fatal(err)
				}
				if mode == ModeLook {
					_, _, err = a.All()
				} else {
					err = a.Walk(cpmove.Limits{}, func(string, *tar.Header, io.Reader) error { return nil })
				}
				a.Close()
				if !errors.Is(err, c.is) || !strings.Contains(err.Error(), c.says) {
					t.Errorf("%s: %v", mode, err)
				}
			}
		})
	}
}

// TestBrokeOff: a program that is ended says nothing. That is no end of the archive.
func TestBrokeOff(t *testing.T) {
	p := Place{Path: write1(t, "a.tar.gz", packed(t))}
	var rows bytes.Buffer
	a, err := cpmove.Open(p.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := write(&rows, ModeEntries, a, cpmove.Limits{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ends error
		says string
	}{{nil, "more memory or time"}, {errors.New("it was in the way"), "it was in the way"}} {
		for _, n := range []int{0, 3, 200, rows.Len() - 5} {
			r := &Reader{Run: func(_ context.Context, _ []View, _ []string, out *os.File) error {
				_, err := out.Write(rows.Bytes()[:n])
				return errors.Join(err, c.ends)
			}}
			got, err := r.Entries(t.Context(), p, cpmove.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			err = got.Walk(cpmove.Limits{}, func(string, *tar.Header, io.Reader) error { return nil })
			got.Close()
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("after %d bytes: %v", n, err)
			}
		}
	}
	// Closing ends the program, and somebody who gives up is told so.
	ctx, cancel := context.WithCancel(t.Context())
	r := &Reader{Run: func(ctx context.Context, _ []View, _ []string, _ *os.File) error {
		<-ctx.Done()
		return errors.New("it was stopped")
	}}
	got, err := r.Look(ctx, p, cpmove.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, _, err := got.All(); !errors.Is(err, context.Canceled) {
		t.Errorf("given up: %v", err)
	}
	got.Close()
	if got, err = r.Look(t.Context(), p, cpmove.Limits{}); err != nil {
		t.Fatal(err)
	}
	got.Close()
}

// TestRowsMakeNoSense: whoever took the program over can write what they like. The agent
// takes it for an archive with that in it, or refuses it.
func TestRowsMakeNoSense(t *testing.T) {
	row := func(kind byte, b ...byte) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(b))), b...)
	}
	entry := func(h tar.Header, name, link string) []byte { return row(rowEntry, entryRow(&h, name, link)...) }
	file := tar.Header{Typeflag: tar.TypeReg, Size: 4}
	top := entry(tar.Header{Typeflag: tar.TypeDir}, place, "")
	long := entryRow(&file, "x", "")
	binary.BigEndian.PutUint32(long[21:], 1<<31)
	for what, rows := range map[string][]byte{
		"too long":              {rowEntry, 0xff, 0xff, 0xff, 0xff},
		"an unknown kind":       row('?', 1, 2),
		"content first":         row(rowData, 1, 2),
		"a short entry":         row(rowEntry, 1, 2),
		"a name past its end":   row(rowEntry, long...),
		"a negative size":       entry(tar.Header{Typeflag: tar.TypeReg, Size: -1}, place+"/x", ""),
		"an unknown type":       entry(tar.Header{Typeflag: 'S'}, place+"/x", ""),
		"too much content":      slices.Concat(top, entry(file, place+"/x", ""), row(rowData, 1, 2, 3, 4, 5)),
		"too little content":    slices.Concat(top, entry(file, place+"/x", ""), row(rowData, 1, 2), row(rowEnd)),
		"nothing as content":    slices.Concat(top, entry(file, place+"/x", ""), row(rowData), row(rowData, 1, 2, 3, 4), row(rowEnd)),
		"out of the account":    slices.Concat(top, entry(file, "elsewhere/x", "")),
		"up":                    slices.Concat(top, entry(file, place+"/homedir/../../x", "")),
		"beneath a link":        slices.Concat(top, entry(tar.Header{Typeflag: tar.TypeSymlink}, place+"/homedir/l", "/etc"), entry(file, place+"/homedir/l/passwd", "")),
		"a hard link elsewhere": slices.Concat(top, entry(tar.Header{Typeflag: tar.TypeLink}, place+"/homedir/l", "/etc/passwd")),
		"a list":                slices.Concat(top, row(rowManifest, '{', '}'), row(rowEnd)),
		"a strange place":       row(rowAt, 1),
		"an empty problem":      row(rowProblem),
	} {
		at := &atomic.Int64{}
		a := cpmove.From(newReading(bytes.NewReader(rows), at), 0, at, func() {})
		if err := a.Walk(cpmove.Limits{}, func(_ string, _ *tar.Header, r io.Reader) error {
			if r != nil {
				_, err := io.Copy(io.Discard, r)
				return err
			}
			return nil
		}); err == nil {
			t.Errorf("%s: it was taken", what)
		}
	}
	for what, rows := range map[string][]byte{
		"an entry": slices.Concat(top, row(rowEnd)), "no JSON": slices.Concat(row(rowManifest, 'x'), row(rowContents, '{', '}'), row(rowEnd)), "nothing": row(rowEnd),
	} {
		if _, _, err := (&Archive{rows: newReading(bytes.NewReader(rows), &atomic.Int64{})}).All(); !errors.Is(err, errRows) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func FuzzRows(f *testing.F) {
	f.Add(slices.Concat([]byte{rowEntry, 0, 0, 0, 25}, entryRow(&tar.Header{Typeflag: tar.TypeReg, Size: 1}, "", ""), []byte{rowData, 0, 0, 0, 1, 'x', rowEnd, 0, 0, 0, 0}))
	f.Fuzz(func(_ *testing.T, rows []byte) {
		at := &atomic.Int64{}
		_ = cpmove.From(newReading(bytes.NewReader(rows), at), 0, at, func() {}).Walk(cpmove.Limits{}, func(_ string, _ *tar.Header, r io.Reader) error {
			if r != nil {
				_, _ = io.CopyN(io.Discard, r, 3)
			}
			return nil
		})
		_, _, _ = (&Archive{rows: newReading(bytes.NewReader(rows), at)}).All()
	})
}

// TestClosed: the program does not begin where it sees the server.
func TestClosed(t *testing.T) {
	root := t.TempDir()
	if err := errors.Join(os.MkdirAll(filepath.Join(root, "etc"), 0o700), os.MkdirAll(filepath.Join(root, "var/tmp"), 0o700), os.MkdirAll(filepath.Join(root, "usr/bin"), 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := closed(root); err != nil {
		t.Errorf("in its view: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := closed(root); err == nil {
		t.Error("it reads where it sees homes")
	}
	var out bytes.Buffer
	if err := Main([]string{ModeLook, "{}"}, &out); err == nil || !strings.Contains(err.Error(), "other files of the server") || out.Len() != 0 {
		t.Errorf("on this computer: %v", err)
	}
}

// TestProperties: the sandbox is that of the look for harmful files, and has none of the
// server's files.
func TestProperties(t *testing.T) {
	unit, err := os.ReadFile("../../../packaging/systemd/innkeeper-scan@.service")
	if err != nil {
		t.Fatal(err)
	}
	got := properties("/run/innkeeper/archives/x", []View{{"/var/lib/a b:c", "file"}})
	// These are other here, for reasons.
	other := []string{"TemporaryFileSystem=", "User=", "Group=", "Type=", "ExecStart=", "Timeout", "SyslogIdentifier=", "Bind", "Nice=", "CPUSchedulingPolicy=", "IOSchedulingClass=", "MemoryHigh=", "MemoryMax=", "SELinuxContext="}
	n := 0
	_, service, _ := strings.Cut(string(unit), "[Service]")
	for l := range strings.SplitSeq(service, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || slices.ContainsFunc(other, func(p string) bool { return strings.HasPrefix(l, p) }) {
			continue
		}
		if n++; !slices.Contains(got, l) {
			t.Errorf("it has no %s", l)
		}
	}
	if n < 20 {
		t.Errorf("only %d settings were compared", n)
	}
	// With DynamicUser, an empty file system over the root is left out without a word.
	if !slices.Contains(got, "RootDirectory=/run/innkeeper/archives/x/root") || slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, "TemporaryFileSystem=/:") }) {
		t.Errorf("the root is not a folder of ours: %q", got)
	}
	for _, p := range got {
		if strings.HasPrefix(p, "Bind") && p != "BindReadOnlyPaths=/usr/bin/innkeeperd" && p != "BindReadOnlyPaths=/run/innkeeper/archives/x/links/file:/archive/file:norbind" {
			t.Errorf("it sees %s", p)
		}
	}
	// With its privilege, a call that opens files by their number would lead out of the view.
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("there is no systemd-analyze to ask about the calls")
	}
	calls, err := exec.CommandContext(t.Context(), "systemd-analyze", "syscall-filter", "@system-service").CombinedOutput()
	if err != nil {
		t.Skipf("systemd-analyze: %v", err)
	}
	if !bytes.Contains(calls, []byte("name_to_handle_at")) || bytes.Contains(calls, []byte("open_by_handle_at")) {
		t.Error("the filter lets a file be opened by its number")
	}
}
