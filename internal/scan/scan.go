// SPDX-License-Identifier: AGPL-3.0-only

// Package scan finds harmful files in a project's home (ADR-0041). It reads what intruders
// may have written, so it runs as a program of its own that sees nothing else, and trusts
// neither names nor contents.
package scan

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // WordPress.org publishes no other sums of WordPress's own files
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Kind is what is wrong with a file.
type Kind string

// The kinds.
const (
	// Changed: a file is not as its makers published it.
	Changed Kind = "changed"
	// Added: a program is among a maker's files that they did not put there.
	Added Kind = "added"
	// OutOfPlace: a program is among the uploads.
	OutOfPlace Kind = "out_of_place"
	// Harmful: a file has a sign.
	Harmful Kind = "harmful"
	// Virus: ClamAV knows it.
	Virus Kind = "virus"
)

// Finding is a file that should be looked at.
type Finding struct {
	// Path is below the home.
	Path string `json:"path"`
	Kind Kind   `json:"kind"`
	// Signs are there for any kind.
	Signs []Sign `json:"signs,omitempty"`
	// Of is whose file it is or lies among, such as "WordPress 7.1" or "Akismet 5.6".
	Of string `json:"of,omitempty"`
	// Name is what ClamAV calls it.
	Name   string `json:"name,omitempty"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// ChangedAt is when the kernel last saw it change, which no program of the project can
	// set.
	ChangedAt time.Time `json:"changed_at"`
	// Original says that the makers' list has it, so that theirs can be put back.
	Original bool `json:"original,omitempty"`
}

// Report is what a look through a home found.
type Report struct {
	// Findings are at most MaxFindings; More is how many there are besides.
	Findings []Finding `json:"findings"`
	More     int       `json:"more,omitempty"`
	// Files are all that were there, and Read those that were read.
	Files int `json:"files"`
	Read  int `json:"read"`
	// Partial says that there was no time for all of them.
	Partial    bool        `json:"partial,omitempty"`
	WordPress  []WordPress `json:"wordpress,omitempty"`
	StartedAt  time.Time   `json:"started_at"`
	FinishedAt time.Time   `json:"finished_at"`
	// Unread is set if ClamAV read none of the files that it was given.
	Unread bool `json:"unread,omitempty"`
}

const (
	// MaxFindings is how many files a report names.
	MaxFindings = 200
	// maxFiles is after how many files a look ends.
	maxFiles = 2_000_000
	// maxPHP is up to which size a file is taken apart. A larger one is only compared.
	maxPHP = 4 << 20
	// deepest is how many folders in each other are looked at.
	deepest = 60
	// maxPath is the longest path that a report has.
	maxPath = 1024
	// rules goes up whenever the signs change, so that files are read again.
	rules = 1
)

// skipped are folders that hold no site: other programs' stores, which have their own ways
// to check what is in them.
var skipped = set("node_modules", ".cache", ".npm", ".composer", ".local", ".git", ".svn", ".trash", ".cargo", ".rustup")

// Options are for Look.
type Options struct {
	// Originals are the makers' lists, by Item.Key.
	Originals map[string]*Original
	// Seen are the files that were harmless the last time; it is brought up to date.
	Seen *Seen
	Now  func() time.Time
	// Listed is told of each file that ClamAV should look at: those that were not there the
	// last time, as they are now, or with All every one. Nil without ClamAV.
	Listed func(name string)
	All    bool
	// Viruses are the files that ClamAV knew the last time, by path.
	Viruses map[string]Known
}

// Look looks through a home.
func Look(ctx context.Context, home fs.FS, o Options) (*Report, error) {
	l := &looker{home: home, Options: o, report: &Report{StartedAt: o.Now()}}
	if l.Seen == nil {
		l.Seen = &Seen{}
	}
	l.report.WordPress = Find(home)
	err := l.folder(ctx, ".", place{})
	if errors.Is(err, errEnough) || errors.Is(err, context.DeadlineExceeded) {
		l.report.Partial, err = true, nil
	}
	if err != nil {
		return nil, err
	}
	if !l.report.Partial {
		l.Seen.turn()
	}
	slices.SortFunc(l.report.Findings, func(a, b Finding) int { return strings.Compare(a.Path, b.Path) })
	l.report.FinishedAt = o.Now()
	return l.report, nil
}

var errEnough = errors.New("too many files")

type looker struct {
	Options
	home   fs.FS
	report *Report
}

// place is what is known of a folder.
type place struct {
	// item is whose files are in it, from root on, with their list.
	item *Item
	root string
	list *Original
	// uploads says that only pictures and documents belong there.
	uploads bool
}

func (l *looker) folder(ctx context.Context, dir string, in place) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.Count(dir, "/") > deepest {
		return nil
	}
	// What a project does not let itself read, or takes away meanwhile, is not there.
	entries, err := fs.ReadDir(l.home, dir)
	if err != nil {
		return nil //nolint:nilerr // see above
	}
	in = l.enter(dir, in)
	for _, e := range entries {
		name := path.Join(dir, e.Name())
		switch {
		case e.IsDir():
			if skipped[e.Name()] {
				continue
			}
			if err := l.folder(ctx, name, in); err != nil {
				return err
			}
		case e.Type().IsRegular():
			if l.report.Files++; l.report.Files > maxFiles {
				return errEnough
			}
			if err := l.file(name, in); err != nil {
				return err
			}
		}
	}
	return nil
}

// enter says whose files are in a folder.
func (l *looker) enter(dir string, in place) place {
	for i := range l.report.WordPress {
		w := &l.report.WordPress[i]
		switch dir {
		case w.Root:
			w.Core.Compared = l.Originals[w.Core.Key()] != nil
			return place{item: &w.Core, root: dir, list: l.Originals[w.Core.Key()]}
		case path.Join(w.Root, "wp-content/uploads"):
			return place{uploads: true}
		}
		for _, items := range [][]Item{w.Plugins, w.Themes} {
			for j := range items {
				if dir == items[j].Folder {
					list := l.list(w, items[j])
					items[j].Compared = list != nil
					return place{item: &items[j], root: dir, list: list}
				}
			}
		}
	}
	// Of the folders in a WordPress, two are its own.
	if in.item != nil && in.item.Kind == Core && path.Dir(dir) == in.root && path.Base(dir) != "wp-admin" && path.Base(dir) != "wp-includes" {
		return place{}
	}
	return in
}

// list is an item's list. Those that come with WordPress may be in no list but its own,
// which holds for one that is still in the version that came with it: its first file, which
// has the version in it, tells.
func (l *looker) list(w *WordPress, i Item) *Original {
	if own := l.Originals[i.Key()]; own != nil {
		return own
	}
	with := l.Originals[w.Core.Key()].Bundled(i)
	if with == nil {
		return nil
	}
	for name := range with.Files {
		if strings.Contains(name, "/") || i.Kind == Theme && name != "style.css" || i.Kind == Plugin && path.Ext(name) != ".php" {
			continue
		}
		head := beginning(l.home, path.Join(i.Folder, name))
		field := map[ItemKind]string{Theme: "theme name", Plugin: "plugin name"}[i.Kind]
		if title, _ := header(head, field); title == "" {
			continue
		}
		f, err := l.home.Open(path.Join(i.Folder, name))
		if err != nil {
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(f, maxPHP))
		if _ = f.Close(); err == nil && with.Is(name, b) {
			return with
		}
	}
	return nil
}

// file looks at one file.
func (l *looker) file(name string, in place) error {
	var want []string
	known := false
	if in.list != nil {
		want, known = in.list.Files[strings.TrimPrefix(name, in.root+"/")]
	}
	// Beside WordPress's own files are its owner's, but not in its folders.
	compared := in.list != nil && (known || in.item.Kind != Core || path.Dir(name) != in.root)
	looked := Looked(name) || known
	if !looked && l.Listed == nil && len(l.Viruses) == 0 {
		return nil
	}
	f, err := l.home.Open(name)
	if err != nil {
		return nil //nolint:nilerr // it is gone, or the project cannot read it either
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil //nolint:nilerr // see above
	}
	changedAt, inode := changed(fi)
	mark := note(name, inode, changedAt, fi.Size(), in, compared)
	finding := Finding{Path: name, Size: fi.Size(), ChangedAt: changedAt}
	if in.item != nil {
		finding.Of = in.item.Label()
	}
	seen := l.Seen.has(mark)
	if v, ok := l.Viruses[name]; ok && !l.All && v.Stamp == stamp(name, inode, changedAt, fi.Size()) {
		finding.Kind, finding.Name, finding.SHA256 = Virus, v.Name, v.SHA256
		l.found(finding)
		return nil
	}
	if l.Listed != nil && (l.All || !seen) {
		l.Listed(name)
	}
	if seen {
		return nil
	}
	if !looked {
		l.Seen.add(mark)
		return nil
	}
	l.report.Read++
	sum := sha256.New()
	var content bytes.Buffer
	var into io.Writer = sum
	old := md5.New() //nolint:gosec // as above
	if known {
		into = io.MultiWriter(into, old)
	}
	if fi.Size() <= maxPHP && Looked(name) {
		into = io.MultiWriter(into, &content)
	}
	if _, err := io.Copy(into, io.LimitReader(f, fi.Size())); err != nil {
		return nil //nolint:nilerr // it will be read the next time
	}
	finding.SHA256 = hex.EncodeToString(sum.Sum(nil))
	if known && (slices.Contains(want, finding.SHA256) || slices.Contains(want, hex.EncodeToString(old.Sum(nil)))) {
		l.Seen.add(mark)
		return nil
	}
	finding.Signs = Signs(name, content.Bytes())
	switch {
	case known && !harmless(name):
		finding.Kind, finding.Original = Changed, true
	case len(finding.Signs) > 0:
		finding.Kind = Harmful
	case compared && !known && runnable(name) && !Empty(content.Bytes()):
		finding.Kind = Added
	case in.uploads && runnable(name) && !Empty(content.Bytes()):
		finding.Kind = OutOfPlace
	default:
		l.Seen.add(mark)
		return nil
	}
	l.found(finding)
	return nil
}

// harmless says whether nobody minds that a file is not as its makers published it: texts
// that installers and people change, and which nothing runs.
func harmless(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".md", ".html", ".pot", ".po", ".mo", ".css", ".map", ".json", ".xml", ".rst", ".scss", ".less", ".yml":
		return true
	}
	return false
}

func (l *looker) found(f Finding) {
	if len(f.Path) > maxPath || !utf8.ValidString(f.Path) || strings.ContainsFunc(f.Path, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		// Nobody could do anything about it in the panel by this name.
		f.Path = strings.ToValidUTF8(strings.Map(func(r rune) rune {
			if r < ' ' || r == 0x7f || r == utf8.RuneError {
				return '?'
			}
			return r
		}, f.Path), "?")
		f.Path, f.Original = f.Path[:min(len(f.Path), maxPath)], false
		f.Path = strings.ToValidUTF8(f.Path, "")
	}
	if len(l.report.Findings) >= MaxFindings {
		// Those with a sign come first.
		i := slices.IndexFunc(l.report.Findings, func(o Finding) bool { return len(o.Signs) == 0 })
		if len(f.Signs) == 0 || i < 0 {
			l.report.More++
			return
		}
		l.report.Findings = slices.Delete(l.report.Findings, i, i+1)
		l.report.More++
	}
	l.report.Findings = append(l.report.Findings, f)
}

// changed is when the kernel last saw a file change, and the file's number.
func changed(fi fs.FileInfo) (time.Time, uint64) {
	switch st := fi.Sys().(type) {
	case *syscall.Stat_t:
		return time.Unix(st.Ctim.Unix()), st.Ino
	case *unix.Stat_t:
		return time.Unix(st.Ctim.Unix()), st.Ino
	}
	return fi.ModTime(), 0
}

// stamp names a file as it is now.
func stamp(name string, inode uint64, at time.Time, size int64) uint64 {
	h := fnv.New64a()
	_, _ = io.WriteString(h, name)
	var b [24]byte
	binary.LittleEndian.PutUint64(b[0:], inode)
	binary.LittleEndian.PutUint64(b[8:], uint64(at.UnixNano())) //nolint:gosec // any bits do
	binary.LittleEndian.PutUint64(b[16:], uint64(size))         //nolint:gosec // any bits do
	_, _ = h.Write(b[:])
	return h.Sum64()
}

// note is stamp with what the file was compared with.
func note(name string, inode uint64, at time.Time, size int64, in place, compared bool) uint64 {
	h := fnv.New64a()
	var b [18]byte
	binary.LittleEndian.PutUint64(b[0:], stamp(name, inode, at, size))
	b[8] = rules
	if in.uploads {
		b[9] = 1
	}
	if compared {
		binary.LittleEndian.PutUint64(b[10:], in.list.id)
	}
	_, _ = h.Write(b[:])
	return h.Sum64()
}
