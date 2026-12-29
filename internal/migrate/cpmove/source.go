// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
)

// Source gives the entries of an archive one after the other, as a
// tar.Reader does: Next moves on to an entry, and Read reads its content.
type Source interface {
	Next() (*tar.Header, error)
	io.Reader
}

// Archive is an opened archive.
type Archive struct {
	Source
	// Kind says how it is stored.
	Kind Kind
	// Parts is the number of files that it was split into, or 0.
	Parts int
	// Size is that of its files together; 0 for a folder.
	Size  int64
	count *atomic.Int64
	close func()
	apart *Apart
}

// Apart is an account's home that is not in its archive (ADR-0063).
type Apart struct {
	// Small is a tar archive with the files of the home that an import reads, with their
	// paths from there; nil for none. It is closed with the archive.
	Small io.ReadCloser
	// Home is what there is in all, without mail, and Mail what each mailbox has.
	Home Home
	Mail map[string]MailCount
}

// MailCount is what a mailbox has.
type MailCount struct{ Files, Messages, Bytes int64 }

// Add counts a file, by its path in the mailbox.
func (m *MailCount) Add(in string, size int64) {
	m.Files++
	m.Bytes += size
	m.Messages += isMessage(strings.Split(in, "/"))
}

// Beside has the archive read as if the home were in it.
func (a *Archive) Beside(h Apart) {
	a.apart = &h
	before := a.close
	a.close = func() {
		if before != nil {
			before()
		}
		if h.Small != nil {
			_ = h.Small.Close()
		}
	}
}

// besides adds the home that is not in the archive to what was read.
func (s *scanner) besides(h *Apart) error {
	s.item("homedir")
	if h.Small != nil {
		if err := s.all(tar.NewReader(h.Small), strings.TrimPrefix(s.top+"/homedir/", "/")); err != nil {
			return err
		}
	}
	s.m.Home = h.Home
	s.items["homedir"].Bytes = h.Home.Bytes
	for name, n := range h.Mail {
		if name == OwnMailbox {
			s.m.Mail.DefaultMailboxBytes += n.Bytes
			s.m.Mail.DefaultMessages += n.Messages
			continue
		}
		s.mailboxes[name] = &mailbox{bytes: n.Bytes, files: n.Files, messages: n.Messages}
	}
	return nil
}

// Position is how much of the archive's files was read, or of the files in a
// folder. It may be asked for while the archive is read.
func (a *Archive) Position() int64 {
	if a.count == nil {
		return 0
	}
	return a.count.Load()
}

// counted counts what is read.
type counted struct {
	r io.Reader
	n *atomic.Int64
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// Close closes the files of the archive.
func (a *Archive) Close() {
	if a.close != nil {
		a.close()
	}
}

// From returns an archive whose entries come from src, as a program of its own reads its
// files. size is that of its files, count is how much of them was read, and end closes it.
func From(src Source, size int64, count *atomic.Int64, end func()) *Archive {
	return &Archive{Source: src, Size: size, count: count, close: end}
}

// Files are the files that an archive at name consists of, in their order: itself, or all
// its parts. For a folder, there are none.
func Files(name string) ([]string, error) {
	st, err := os.Stat(name)
	if err != nil || st.IsDir() {
		return nil, err
	}
	if PartOf(name) != "" {
		return parts(name)
	}
	return []string{name}, nil
}

// Kind says how an archive is stored.
type Kind string

// Kinds of archives.
const (
	KindGzip   Kind = "gzip"
	KindPlain  Kind = "plain"
	KindFolder Kind = "folder" // as WHM's incremental backups are
)

// Open opens the archive at name: a file, the first of the files that
// pkgacct --split wrote, or a folder with the items of one account. Whoever
// called it closes it.
func Open(name string) (*Archive, error) {
	st, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		src, err := newFolder(name)
		if err != nil {
			return nil, err
		}
		return &Archive{Source: src, Kind: KindFolder, count: &src.count, close: src.close}, nil
	}
	names, err := Files(name)
	if err != nil {
		return nil, err
	}
	files := make([]*os.File, 0, len(names))
	closeAll := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	readers := make([]io.Reader, 0, len(names))
	size, read := int64(0), &atomic.Int64{}
	for _, n := range names {
		f, err := os.Open(n) //nolint:gosec // the path is the caller's own
		if err != nil {
			closeAll()
			return nil, err
		}
		files = append(files, f)
		readers = append(readers, counted{f, read})
		if st, err := f.Stat(); err == nil {
			size += st.Size()
		}
	}
	a, err := Stream(io.MultiReader(readers...))
	if err != nil {
		closeAll()
		return nil, err
	}
	a.close, a.Size, a.count = closeAll, size, read
	if PartOf(name) != "" {
		a.Parts = len(names)
	}
	return a, nil
}

// Stream reads an archive from r, compressed with gzip or not.
func Stream(r io.Reader) (*Archive, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	head, _ := br.Peek(512)
	for _, o := range []struct {
		magic   []byte
		program string
	}{
		{[]byte{0x28, 0xb5, 0x2f, 0xfd}, "zstd"},
		{[]byte{0xfd, '7', 'z', 'X', 'Z', 0}, "xz"},
		{[]byte("BZh"), "bzip2"},
	} {
		if bytes.HasPrefix(head, o.magic) {
			return nil, fmt.Errorf("%w: compressed with %[2]s; only gzip is supported. Unpack it on the way: %[2]s -dc FILE | ik cpmove inspect -", ErrFormat, o.program)
		}
	}
	if !bytes.HasPrefix(head, []byte{0x1f, 0x8b}) {
		return &Archive{Source: tar.NewReader(br), Kind: KindPlain}, nil
	}
	gz, err := gzip.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	return &Archive{Source: tar.NewReader(gz), Kind: KindGzip}, nil
}

var partName = regexp.MustCompile(`^(.+)\.part([0-9]{1,9})$`)

// PartOf returns the name of the archive that the file is a part of, or ""
// if it is none.
func PartOf(file string) string {
	if m := partName.FindStringSubmatch(file); m != nil {
		return m[1]
	}
	return ""
}

// parts returns the files of a split archive in their order, given the name
// of any of them. The count begins with 0 or 1, and none may be missing.
// Whether the last one is there shows only when the archive is read.
func parts(name string) ([]string, error) {
	whole := PartOf(name)
	entries, err := os.ReadDir(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	type part struct {
		name string
		n    int
	}
	var ps []part
	for _, e := range entries {
		m := partName.FindStringSubmatch(e.Name())
		if m == nil || m[1] != filepath.Base(whole) {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		ps = append(ps, part{filepath.Join(filepath.Dir(name), e.Name()), n})
	}
	slices.SortFunc(ps, func(a, b part) int { return a.n - b.n })
	out := make([]string, 0, len(ps))
	for i, p := range ps {
		if p.n != ps[0].n+i || ps[0].n > 1 {
			missing := ps[0].n + i
			if ps[0].n > 1 {
				missing = 1
			}
			return nil, fmt.Errorf("%w: part %d of %s is missing", ErrFormat, missing, filepath.Base(whole))
		}
		out = append(out, p.name)
	}
	return out, nil
}

// folder reads a folder that holds the items of one account as files, in
// the order of their names. It never follows a link: what is in the folder
// was written by the account's owner.
type folder struct {
	top   string // stands before every name, as in a tar archive
	todo  []step // what comes next, the last one first
	roots []*os.Root
	file  *os.File
	count atomic.Int64
}

// step is something still to be done: an entry of a folder, or, with no
// entry, closing the folder.
type step struct {
	root  *os.Root
	dir   string // below the account's folder
	entry fs.DirEntry
}

func newFolder(name string) (*folder, error) {
	root, err := os.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	// The name before the items must not be that of an item.
	f := &folder{top: "account-" + filepath.Base(filepath.Clean(name)), roots: []*os.Root{root}}
	if err := f.push(root, ""); err != nil {
		f.close()
		return nil, err
	}
	return f, nil
}

func (f *folder) push(root *os.Root, dir string) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return bytes.Compare([]byte(b.Name()), []byte(a.Name())) })
	f.todo = append(f.todo, step{root: root, dir: dir})
	for _, e := range entries {
		f.todo = append(f.todo, step{root: root, dir: dir, entry: e})
	}
	return nil
}

func (f *folder) close() {
	if f.file != nil {
		_ = f.file.Close()
	}
	for _, r := range f.roots {
		_ = r.Close()
	}
	f.todo, f.roots, f.file = nil, nil, nil
}

func (f *folder) Read(p []byte) (int, error) {
	if f.file == nil {
		return 0, io.EOF
	}
	n, err := f.file.Read(p)
	f.count.Add(int64(n))
	return n, err
}

func (f *folder) Next() (*tar.Header, error) {
	if f.file != nil {
		_ = f.file.Close()
		f.file = nil
	}
	for {
		if len(f.todo) == 0 {
			return nil, io.EOF
		}
		s := f.todo[len(f.todo)-1]
		f.todo = f.todo[:len(f.todo)-1]
		if s.entry == nil {
			_ = s.root.Close()
			f.roots = f.roots[:len(f.roots)-1]
			continue
		}
		name := s.entry.Name()
		st, err := s.root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue // gone since the folder was read
		}
		if err != nil {
			return nil, err
		}
		rel := path.Join(s.dir, name)
		h := &tar.Header{Name: path.Join(f.top, rel), Mode: int64(st.Mode().Perm()), ModTime: st.ModTime()}
		if st.Mode()&fs.ModeSetuid != 0 {
			h.Mode |= 0o4000
		}
		if st.Mode()&fs.ModeSetgid != 0 {
			h.Mode |= 0o2000
		}
		switch t := st.Mode().Type(); t {
		case fs.ModeDir:
			h.Typeflag = tar.TypeDir
			below, err := s.root.OpenRoot(name)
			if err != nil {
				return nil, err
			}
			if in, err := below.Stat("."); err != nil || !os.SameFile(st, in) {
				_ = below.Close()
				return nil, fmt.Errorf("%w: %s changed while it was read", ErrUnsafe, rel)
			}
			f.roots = append(f.roots, below)
			if err := f.push(below, rel); err != nil {
				return nil, err
			}
		case fs.ModeSymlink:
			h.Typeflag = tar.TypeSymlink
			if h.Linkname, err = s.root.Readlink(name); err != nil {
				return nil, err
			}
		case 0:
			h.Typeflag, h.Size = tar.TypeReg, st.Size()
			// A pipe that took the file's place must not block, nor a link lead away.
			o, err := s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return nil, err
			}
			if in, err := o.Stat(); err != nil || !os.SameFile(st, in) {
				_ = o.Close()
				return nil, fmt.Errorf("%w: %s changed while it was read", ErrUnsafe, rel)
			}
			f.file = o
		case fs.ModeNamedPipe:
			h.Typeflag = tar.TypeFifo
		case fs.ModeDevice:
			h.Typeflag = tar.TypeBlock
		case fs.ModeDevice | fs.ModeCharDevice:
			h.Typeflag = tar.TypeChar
		default: // a socket, which tar archives do not have
			continue
		}
		return h, nil
	}
}
