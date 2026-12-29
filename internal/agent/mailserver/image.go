// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"syscall"
	"time"
)

// Mail of another server comes into a mailbox (ADR-0061, decisions 13 to 16). Dovecot
// makes an image of the old mailbox in a folder beside this one, and what stands here
// takes from it. As long as nobody has used the mailbox, it becomes what the image is.
// After that, only what is new is added.
//
// The image was made from what a stranger's server said, by a program that may have
// been taken over. So everything in it is looked at as such: only files with the names
// of messages count, no link is followed, and all of it happens below the project's
// folder, as with mail of a backup.

const (
	// fetched begins the names of the folders with images. The mailbox's ID follows.
	fetched = ".fetch-"
	// imageDir is what the sandbox sees of it, and imageState what we remember.
	imageDir, imageState = "image", "brought"
	// imageFor is how long an image stays after the last fetch.
	imageFor = 30 * 24 * time.Hour
	// numbersApart is how far on the numbers of new messages begin. The old server goes
	// on numbering, and a number means one message for a mail program that has seen both.
	numbersApart = 10_000
)

// Image is what a mailbox has on another server.
type Image struct {
	*Return
	dir string
}

// Image opens the image of a mailbox, and makes it if there is none. The caller closes
// it.
func (s *Server) Image(box Mailbox) (*Image, error) {
	r, err := s.Return(box, "")
	if err != nil {
		return nil, err
	}
	i := &Image{Return: r, dir: fetched + box.ID}
	r.gather = path.Join(i.dir, "next")
	if err := errors.Join(r.folder(path.Join(i.dir, imageDir)), r.root.RemoveAll(r.gather)); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return i, nil
}

// Folder is where Dovecot makes the image.
func (i *Image) Folder() string { return filepath.Join(i.root.Name(), i.dir, imageDir) }

// From says of which mailbox the image is to be. If it is one of another, it begins
// anew, and the mailbox here gets both: an image of the second is no reason to take the
// mail of the first away.
func (i *Image) From(source string) error {
	m, err := i.remember(i.dir)
	if err != nil || m.From == source {
		return err
	}
	if m.From != "" {
		left := m.Left
		if len(m.Brought) > 0 {
			left = "" // what came from there stays
		}
		if err := errors.Join(i.Forget(), i.folder(path.Join(i.dir, imageDir))); err != nil {
			return err
		}
		m = remembered{Left: left}
	}
	m.From = source
	return i.keep(i.dir, m)
}

// remembered is what we know from one time to the next.
type remembered struct {
	// Hashes are those of messages, by the names of their files, which never change
	// what is in them.
	Hashes map[string]string `json:"hashes"`
	// Brought are the messages that came from there, each as its folder and its hash.
	// They do not come again, also if somebody deletes them here.
	Brought map[string]bool `json:"brought"`
	// Left says how the mailbox was left. If it is still so, nobody has used it.
	Left string `json:"left,omitempty"`
	// From is the mailbox on the other server.
	From string `json:"from,omitempty"`
}

func (r *Return) remember(dir string) (remembered, error) {
	var m remembered
	b, err := r.root.ReadFile(path.Join(dir, imageState))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if m.Hashes == nil {
		m.Hashes = map[string]string{}
	}
	if m.Brought == nil {
		m.Brought = map[string]bool{}
	}
	return m, err
}

func (r *Return) keep(dir string, m remembered) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	next := path.Join(dir, imageState+".next")
	if err := errors.Join(r.folder(dir), r.root.WriteFile(next, b, 0o600), r.own(next)); err != nil {
		return err
	}
	return r.root.Rename(next, path.Join(dir, imageState))
}

// Left remembers how the mailbox is left, once it was filled from an archive. If it is
// still so when its mail is fetched, it becomes what the old one is by then.
func (r *Return) Left() error {
	dir := fetched + r.box.ID
	m, err := r.remember(dir)
	if err != nil {
		return err
	}
	list, err := r.list(path.Join(r.box.ID, maildir))
	if err != nil {
		return err
	}
	m.Left = list.print()
	return r.keep(dir, m)
}

// messages are those of a mailbox.
type messages []Message

func (r *Return) list(dir string) (messages, error) {
	var out messages
	err := r.each(dir, func(m Message) error {
		out = append(out, m)
		return nil
	})
	return out, err
}

// print is something that is another one as soon as a message comes, goes, moves, or is
// marked. That Dovecot has shown a new message to somebody does not count.
func (l messages) print() string {
	all := make([]string, len(l))
	for n, m := range l {
		_, flags, _ := strings.Cut(m.Name, ":2,")
		all[n] = m.Folder + "/" + m.unique() + " " + flags
	}
	slices.Sort(all)
	h := sha256.New()
	for _, s := range all {
		_, _ = io.WriteString(h, s+"\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// open opens a file that may be anything.
func (r *Return) open(name string) (*os.File, fs.FileInfo, error) {
	f, err := r.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s is no file", path.Base(name))
	}
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return f, fi, nil
}

// hash is what a message is known by, wherever it is: what is in it. One server ends
// its lines with CR and LF, and the other with LF alone.
func (r *Return) hash(name string) (string, error) {
	f, _, err := r.open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	in, b := bufio.NewReader(f), make([]byte, 64<<10)
	for {
		n, err := in.Read(b)
		_, _ = h.Write(bytes.ReplaceAll(b[:n], []byte("\r"), nil))
		if errors.Is(err, io.EOF) {
			return hex.EncodeToString(h.Sum(nil)[:16]), nil
		}
		if err != nil {
			return "", err
		}
	}
}

// Brought is what came of a fetch.
type Brought struct {
	// Messages is how many came into the mailbox, and Bytes how large they are.
	Messages, Bytes uint64
	// There is how many the old mailbox has.
	There uint64
	// Same says that the mailbox is what the old one is. Otherwise somebody has used it,
	// and what is new was added.
	Same bool
}

// SmallError says that the mailbox has no room for what is to come.
type SmallError struct{ Has, Needs uint64 }

func (e SmallError) Error() string {
	return fmt.Sprintf("the mailbox has room for %d MB, and needs %d MB: make it larger, and fetch again", e.Has>>20, (e.Needs+1<<20-1)>>20)
}

// Bring takes what is new in the image into the mailbox, which may have size bytes.
func (i *Image) Bring(ctx context.Context, size uint64) (Brought, error) {
	from, to := path.Join(i.dir, imageDir, maildir), path.Join(i.box.ID, maildir)
	var out Brought
	known, err := i.remember(i.dir)
	if err != nil {
		return out, err
	}
	if err := i.plain(from); err != nil {
		return out, err
	}
	there, err := i.list(from)
	if err != nil {
		return out, err
	}
	here, err := i.list(to)
	if err != nil {
		return out, err
	}
	out.There = uint64(len(there))
	if len(there) == 0 {
		// Perhaps the old server has lost it, or it is another one by now. Nothing here
		// goes because of that.
		return out, i.keep(i.dir, known)
	}
	out.Same = len(here) == 0 || known.Left != "" && known.Left == here.print()

	// What each message is, and how large. Hashes of files that are gone are forgotten.
	before := known.Hashes
	known.Hashes = make(map[string]string, len(there)+len(here))
	hashOf := func(dir string, m Message) (string, error) {
		h := before[m.unique()]
		if h == "" {
			var err error
			if h, err = i.hash(path.Join(dir, m.path())); err != nil {
				return "", err
			}
		}
		known.Hashes[m.unique()] = h
		return h, nil
	}
	has, used := map[string]bool{}, uint64(0)
	for _, m := range here {
		h, err := hashOf(to, m)
		if errors.Is(err, fs.ErrNotExist) {
			continue // somebody has just moved it
		}
		if err != nil {
			return out, err
		}
		n, err := i.size(to, m)
		if err != nil {
			continue
		}
		has[h] = true
		used += n
	}
	var want messages
	needs, whole, keys := uint64(0), uint64(0), make([]string, 0, len(there))
	for _, m := range there {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		h, err := hashOf(from, m)
		if err != nil {
			return out, err
		}
		n, err := i.size(from, m)
		if err != nil {
			return out, err
		}
		whole += n
		key := m.Folder + "/" + h
		if !known.Brought[key] && !has[h] {
			want = append(want, m)
			needs += n
		}
		keys = append(keys, key)
	}
	if !out.Same {
		whole = used + needs
	}
	if size > 0 && needs > 0 && whole > size {
		// What was read once has not to be read again.
		return out, errors.Join(SmallError{Has: size, Needs: whole}, i.keep(i.dir, known))
	}
	for _, k := range keys {
		known.Brought[k] = true
	}
	out.Messages, out.Bytes = uint64(len(want)), needs
	known.Left = ""
	if out.Same {
		if err := i.become(ctx, from, to, there, here); err != nil {
			return out, err
		}
		now, err := i.list(to)
		if err != nil {
			return out, err
		}
		known.Left = now.print()
	} else if err := i.add(ctx, from, to, want); err != nil {
		return out, err
	}
	return out, i.keep(i.dir, known)
}

// plain reports an error if an image has anything but folders and files. A link could
// lead to another mailbox of the project. Nobody changes the image any more by now.
func (i *Image) plain(from string) error {
	odd := func(p string) error {
		return fmt.Errorf("what was fetched has something that is no message, %q: it is not used", path.Base(p))
	}
	fi, err := i.root.Lstat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !fi.IsDir(): // which the walk would follow
		return odd(from)
	}
	return fs.WalkDir(i.root.FS(), from, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !d.Type().IsRegular() {
			err = odd(p)
		}
		return err
	})
}

// size is how large a message is. The name says it, if Dovecot wrote it here.
func (r *Return) size(dir string, m Message) (uint64, error) {
	if n, ok := sizeOf(m.Name); ok {
		return n, nil
	}
	f, fi, err := r.open(path.Join(dir, m.path()))
	if err != nil {
		return 0, err
	}
	return uint64(max(fi.Size(), 0)), f.Close() //nolint:gosec // not negative
}

// become makes the mailbox what the image is.
func (i *Image) become(ctx context.Context, from, to string, there, here messages) error {
	next, before := path.Join(i.gather, gathered), path.Join(i.gather, replaced)
	if err := errors.Join(i.root.RemoveAll(i.gather), i.whole(next)); err != nil {
		return err
	}
	folders, touched := []string{""}, map[string]bool{"": true}
	list, err := i.names(from)
	if err != nil {
		return err
	}
	for _, n := range list {
		if strings.HasPrefix(n, ".") && isFolder(n) {
			folders = append(folders, n)
			if err := i.whole(path.Join(next, n)); err != nil {
				return err
			}
			touched[n] = true
		}
	}
	for _, m := range there {
		if err := i.root.Link(path.Join(from, m.path()), path.Join(next, m.path())); err != nil {
			return err
		}
	}
	for _, dir := range folders {
		names, err := i.names(path.Join(from, dir))
		if err != nil {
			return err
		}
		for _, n := range names {
			if name := path.Join(dir, n); Kept(name) && n != "maildirfolder" {
				if err := i.copyBeside(path.Join(from, name), path.Join(next, name)); err != nil {
					return err
				}
			}
		}
	}
	if err := i.folder(i.box.ID); err != nil {
		return err
	}
	if err := i.root.Rename(to, before); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := i.root.Rename(next, to); err != nil {
		return errors.Join(err, i.root.Rename(before, to))
	}
	// What came in the moment before does not go with the old one.
	was := map[string]bool{}
	for _, m := range here {
		was[m.unique()] = true
	}
	if err := i.each(before, func(m Message) error {
		if was[m.unique()] {
			return nil
		}
		if err := i.whole(path.Join(to, m.Folder)); err != nil {
			return err
		}
		touched[m.Folder] = true
		return i.root.Rename(path.Join(before, m.path()), path.Join(to, m.Folder, m.Part, withoutLabels(m.Name)))
	}); err != nil {
		return err
	}
	return errors.Join(i.root.RemoveAll(i.gather), i.look(ctx, touched))
}

// maxBeside is for a file that Dovecot keeps beside messages: about 100 bytes for each
// of a million.
const maxBeside = 128 << 20

// copyBeside copies a file that Dovecot keeps beside the messages, and goes on writing
// to.
func (i *Image) copyBeside(from, to string) error {
	f, _, err := i.open(from)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	out, err := i.root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	in := io.LimitReader(f, maxBeside)
	if path.Base(from) == uidList {
		in = FurtherOn(in)
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close(), i.own(to))
}

// uidList is the file with the messages' numbers. Its first line has the next one, or 1
// if Dovecot has that in its index, and each further line begins with a number.
const uidList = "dovecot-uidlist"

var nextNumber = regexp.MustCompile(`^(3 (?:\S+ )*N)([0-9]{1,10})( .*)?$`)

// FurtherOn reads a file with messages' numbers, and has those of new messages begin
// further on.
func FurtherOn(in io.Reader) io.Reader {
	b, err := io.ReadAll(in)
	if err != nil {
		return io.MultiReader(bytes.NewReader(b), failing{err})
	}
	first, rest, _ := bytes.Cut(b, []byte("\n"))
	f := nextNumber.FindSubmatch(first)
	if f == nil {
		return bytes.NewReader(b)
	}
	next, _ := strconv.ParseUint(string(f[2]), 10, 64)
	for l := range bytes.SplitSeq(rest, []byte("\n")) {
		number, _, _ := bytes.Cut(l, []byte(" "))
		if n, err := strconv.ParseUint(string(number), 10, 32); err == nil {
			next = max(next, n+1)
		}
	}
	if next > 4_000_000_000 {
		return bytes.NewReader(b) // there are no more than 2^32
	}
	return io.MultiReader(bytes.NewReader(f[1]), strings.NewReader(strconv.FormatUint(next+numbersApart, 10)), bytes.NewReader(f[3]), strings.NewReader("\n"), bytes.NewReader(rest))
}

// failing is what cannot be read.
type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// add takes messages into a mailbox that somebody uses.
func (i *Image) add(ctx context.Context, from, to string, want messages) error {
	if len(want) == 0 {
		return nil
	}
	made, touched := map[string]bool{}, map[string]bool{}
	if err := i.folder(i.box.ID); err != nil {
		return err
	}
	for _, m := range want {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !touched[m.Folder] {
			folder := path.Join(to, m.Folder)
			if _, err := i.root.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
				made[m.Folder] = true
			}
			if err := i.whole(folder); err != nil {
				return err
			}
			touched[m.Folder] = true
		}
		n := m
		n.Name = withoutLabels(m.Name)
		err := i.root.Link(path.Join(from, m.path()), path.Join(to, n.path()))
		if errors.Is(err, fs.ErrExist) {
			// Another message has the name. It says nothing, as long as it is the only one.
			n.Name = m.unique() + "." + strings.ToLower(rand.Text()[:8]) + n.Name[len(m.unique()):]
			err = i.root.Link(path.Join(from, m.path()), path.Join(to, n.path()))
		}
		if err != nil {
			return err
		}
	}
	// Folders are shown here if they were there.
	if err := errors.Join(i.folder(i.gather), i.show(from, to, made)); err != nil {
		return err
	}
	return errors.Join(i.root.RemoveAll(i.gather), i.look(ctx, touched))
}

// Forget removes the image, and what we remember. What came stays.
func (i *Image) Forget() error { return i.root.RemoveAll(i.dir) }

// ForgetImages removes the images that nobody needs any more: of mailboxes that are not
// among boxes, by their projects, and 30 days after the last fetch. busy reports whether
// one goes on.
func (s *Server) ForgetImages(boxes map[string]map[string]bool, busy func(box string) bool) error {
	list, err := filepath.Glob(filepath.Join(s.path(StoreDir), "*", fetched+"*"))
	if err != nil {
		return err
	}
	var errs []error
	for _, dir := range list {
		box, project := strings.TrimPrefix(filepath.Base(dir), fetched), filepath.Base(filepath.Dir(dir))
		if busy(box) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(dir, imageState))
		old := err == nil && s.now().Sub(fi.ModTime()) > imageFor
		if errors.Is(err, fs.ErrNotExist) {
			// It never came to anything.
			fi, err = os.Lstat(dir)
			old = err == nil && s.now().Sub(fi.ModTime()) > 24*time.Hour
		}
		if old || !boxes[project][box] {
			errs = append(errs, os.RemoveAll(dir))
		}
	}
	return errors.Join(errs...)
}
