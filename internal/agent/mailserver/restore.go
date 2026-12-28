// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// Mail of a backup goes back into a mailbox (ADR-0037, decision 22): the messages
// that it does not have are added, and nothing that is there changes. They are
// gathered next to the project's mailboxes, in a folder that Dovecot does not look
// at, and then take their places one by one.
//
// All of it works below the project's folder and never leaves it, wherever a link
// may lead: that folder belongs to the user that Dovecot has for the project.

// Inbox is the name of the folder that every mailbox has.
const Inbox = "INBOX"

// FolderName is a folder's name for people, from that of its directory in Maildir,
// such as ".Archive.2025"; that of the inbox is empty.
func FolderName(dir string) string {
	if dir == "" {
		return Inbox
	}
	return fromUTF7(strings.ReplaceAll(strings.TrimPrefix(dir, "."), ".", "/"))
}

// fromUTF7 reads the form in which mail programs and Dovecot write names that have
// more than ASCII (RFC 3501, section 5.1.3). What is not of that form stays.
func fromUTF7(s string) string {
	var out strings.Builder
	for rest := s; ; {
		before, after, found := strings.Cut(rest, "&")
		out.WriteString(before)
		if !found {
			return out.String()
		}
		code, next, closed := strings.Cut(after, "-")
		if !closed {
			return s
		}
		rest = next
		if code == "" {
			out.WriteByte('&')
			continue
		}
		b, err := base64.RawStdEncoding.DecodeString(strings.ReplaceAll(code, ",", "/"))
		if err != nil || len(b)%2 != 0 {
			return s
		}
		units := make([]uint16, len(b)/2)
		for i := range units {
			units[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		}
		out.WriteString(string(utf16.Decode(units)))
	}
}

// Message is a message's file in Maildir.
type Message struct {
	// Folder is the directory of its folder, empty for the inbox, and Part "cur" or
	// "new" in it.
	Folder, Part, Name string
}

// ParseMessage reads a file's path from Maildir; ok is false for one that is none of a
// message.
func ParseMessage(p string) (m Message, ok bool) {
	dir, name := path.Split(p)
	folder, part := path.Split(strings.TrimSuffix(dir, "/"))
	m = Message{Folder: strings.TrimSuffix(folder, "/"), Part: part, Name: name}
	return m, (part == "cur" || part == "new") && name != "" && !strings.HasPrefix(name, ".") && isFolder(m.Folder)
}

// isFolder reports whether a directory in Maildir is a folder of the mailbox.
func isFolder(dir string) bool {
	return dir == "" || strings.HasPrefix(dir, ".") && dir != "." && !strings.Contains(dir, "/") && !strings.Contains(dir, "..")
}

// unique is what a message is known by, whatever its flags are now and wherever in the
// mailbox it is.
func (m Message) unique() string {
	if i := strings.IndexAny(m.Name, ",:"); i > 0 {
		return m.Name[:i]
	}
	return m.Name
}

// FileName is what a message is called outside of a mail server: when it came, as a number, and
// at the end S if it was read, R if it was answered, and so on, as Maildir has it.
func (m Message) FileName() string {
	name := m.unique()
	if _, flags, ok := strings.Cut(m.Name, ":2,"); ok && flags != "" {
		name += "-" + flags
	}
	return name + ".eml"
}

func (m Message) path() string { return path.Join(m.Folder, m.Part, m.Name) }

// Mailbox is one that gets messages.
type Mailbox struct {
	Project string
	UID     uint32
	// ID is the name of its folder.
	ID string
	// Address is what Dovecot knows it by.
	Address string
}

// Return is mail on its way back into a mailbox.
type Return struct {
	s     *Server
	box   Mailbox
	root  *os.Root
	owner int
	// gather is the folder that it is gathered in.
	gather string
}

const (
	// returning begins the names of folders in which mail is gathered.
	returning = ".restore-"
	maildir   = "Maildir"
	// replaced is where in such a folder a Maildir without messages goes, and gathered
	// what comes in its place.
	replaced, gathered = "before", "mail"
)

// Return opens a mailbox for mail from a backup. The caller closes it.
func (s *Server) Return(box Mailbox, id string) (*Return, error) {
	owner, err := post.UserID(box.UID)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.path(Folder(box.Project)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("the project has no mail on this server yet")
	}
	if err != nil {
		return nil, err
	}
	return &Return{s: s, box: box, root: root, owner: int(owner), gather: returning + id}, nil
}

// Close ends the work.
func (r *Return) Close() error { return r.root.Close() }

// Folder is where the project's mail is.
func (r *Return) Folder() string { return r.root.Name() }

// Remove takes away what was gathered.
func (r *Return) Remove() error { return r.root.RemoveAll(r.gather) }

// Known reports why Dovecot does not know the mailbox: it does not run yet, or has not
// read its settings again. Its folder may be there before.
func (r *Return) Known(ctx context.Context) error {
	return r.s.Run.Run(ctx, nil, "doveadm", "user", r.box.Address)
}

// Clear empties the mailbox, for mail that is to take its place. Only the mailbox of a
// project that is held may be cleared, as nobody has used it.
func (r *Return) Clear() error {
	return errors.Join(r.root.RemoveAll(path.Join(r.box.ID, maildir)), r.root.RemoveAll(path.Join(r.box.ID, ownRules)), r.root.RemoveAll(path.Join(r.box.ID, rulesUsed)))
}

// Has returns by what the messages of a mailbox are known, and in how many bytes.
func (r *Return) Has() (map[string]bool, uint64, error) {
	out, size := map[string]bool{}, uint64(0)
	err := r.each(path.Join(r.box.ID, maildir), func(m Message) error {
		out[m.unique()] = true
		n, _ := sizeOf(m.Name)
		size += n
		return nil
	})
	return out, size, err
}

// Lacks reports whether none of those that Has returned is this message.
func (m Message) Lacks(has map[string]bool) bool { return !has[m.unique()] }

// each calls f for all messages below a Maildir.
func (r *Return) each(dir string, f func(Message) error) error {
	list, err := r.names(dir)
	if err != nil {
		return err
	}
	for _, folder := range append([]string{""}, slices.DeleteFunc(list, func(n string) bool { return n == "" || n[0] != '.' || !isFolder(n) })...) {
		for _, part := range []string{"cur", "new"} {
			names, err := r.names(path.Join(dir, folder, part))
			if err != nil {
				return err
			}
			for _, n := range names {
				if strings.HasPrefix(n, ".") {
					continue
				}
				if err := f(Message{folder, part, n}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// names lists a directory; none if it is not there.
func (r *Return) names(dir string) ([]string, error) {
	f, err := r.root.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	list, err := f.Readdirnames(-1)
	slices.Sort(list)
	return list, err
}

// folder makes a directory, and those above it, for Dovecot.
func (r *Return) folder(dir string) error {
	if dir == "." || dir == "" {
		return nil
	}
	err := r.root.Mkdir(dir, 0o700)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		if err = r.folder(path.Dir(dir)); err == nil {
			err = r.root.Mkdir(dir, 0o700)
		}
	}
	if err != nil {
		return err
	}
	return r.own(dir)
}

func (r *Return) own(name string) error {
	if r.s.Chown != nil { // a test, which is not root
		return nil
	}
	return r.root.Lchown(name, r.owner, r.owner)
}

// Take gathers a file: a message, or one that Dovecot keeps beside them.
func (r *Return) Take(name string, at time.Time, from io.Reader) error {
	to := path.Join(r.gather, gathered, name)
	if err := r.folder(path.Dir(to)); err != nil {
		return err
	}
	f, err := r.root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	// When it came is the file's time, which mail programs show.
	return errors.Join(r.own(to), r.root.Chtimes(to, at, at))
}

// TakeSame gathers a message that is the same file as one that was gathered already,
// for this mailbox or for another of the project.
func (r *Return) TakeSame(name string, of *Return, as string) error {
	to := path.Join(r.gather, gathered, name)
	if err := r.folder(path.Dir(to)); err != nil {
		return err
	}
	return r.root.Link(path.Join(of.gather, gathered, as), to)
}

// Kept reports whether a file beside the messages is worth keeping: which numbers
// they have, so that mail programs know them again, their labels, and which folders
// are shown.
func Kept(name string) bool {
	dir, base := path.Split(name)
	switch base {
	case "subscriptions":
		return dir == ""
	case "dovecot-uidlist", "dovecot-uidvalidity", "dovecot-keywords", "maildirfolder":
		return isFolder(strings.TrimSuffix(dir, "/"))
	}
	return strings.HasPrefix(base, "dovecot-uidvalidity.") && dir == ""
}

// Put gives the mailbox what was gathered. all says that it is the whole mailbox of
// the backup: if there is no message in the mailbox, that takes its place, so that
// mail programs know the messages again. It can be done again after it was cut short.
func (r *Return) Put(ctx context.Context, all bool) error {
	from, before, to := path.Join(r.gather, gathered), path.Join(r.gather, replaced), path.Join(r.box.ID, maildir)
	if _, err := r.root.Lstat(from); errors.Is(err, fs.ErrNotExist) {
		// It took the mailbox's place already, or there is nothing.
		from, all = before, false
	} else if err != nil {
		return err
	}
	if err := r.folder(r.box.ID); err != nil {
		return err
	}
	has, _, err := r.Has()
	if err != nil {
		return err
	}
	touched := map[string]bool{}
	if all && len(has) == 0 {
		// What Dovecot may have made of an empty one goes first. A message that came
		// just now is in it, and is added below.
		if err := r.root.Rename(to, before); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := r.whole(from); err != nil {
			return err
		}
		if err := r.root.Rename(from, to); err != nil {
			return err
		}
		if err := r.each(to, func(m Message) error { touched[m.Folder] = true; return nil }); err != nil {
			return err
		}
		from = before
	}
	made := map[string]bool{}
	if err := r.each(from, func(m Message) error {
		if !m.Lacks(has) {
			return nil
		}
		touched[m.Folder] = true
		folder := path.Join(to, m.Folder)
		if _, err := r.root.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
			made[m.Folder] = true
			if err := r.whole(folder); err != nil {
				return err
			}
		}
		if err := r.folder(path.Join(folder, m.Part)); err != nil {
			return err
		}
		n := m
		n.Name = withoutLabels(m.Name)
		return r.root.Rename(path.Join(from, m.path()), path.Join(to, n.path()))
	}); err != nil {
		return err
	}
	if err := r.show(from, to, made); err != nil {
		return err
	}
	return r.look(ctx, touched)
}

// whole makes the directories that a folder of a mailbox has.
func (r *Return) whole(dir string) error {
	for _, part := range []string{"cur", "new", "tmp"} {
		if err := r.folder(path.Join(dir, part)); err != nil {
			return err
		}
	}
	if !strings.HasPrefix(path.Base(dir), ".") {
		return nil
	}
	f, err := r.root.OpenFile(path.Join(dir, "maildirfolder"), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), r.own(path.Join(dir, "maildirfolder")))
}

// withoutLabels takes the labels out of a file's name, which are letters that mean
// something else in every folder. Whether it was read, and such, stays.
func withoutLabels(name string) string {
	base, flags, ok := strings.Cut(name, ":2,")
	if !ok {
		return name
	}
	return base + ":2," + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return -1
		}
		return r
	}, flags)
}

// show adds folders that were made to those that mail programs show, if they were
// among them in the backup.
func (r *Return) show(from, to string, made map[string]bool) error {
	if len(made) == 0 {
		return nil
	}
	name := path.Join(to, "subscriptions")
	was, err := r.root.ReadFile(path.Join(from, "subscriptions"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	now, err := r.root.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		now = []byte("V\t2\n\n")
	} else if err != nil {
		return err
	}
	text, lines := string(now), strings.Split(string(now), "\n")
	for l := range strings.SplitSeq(string(was), "\n") {
		if l != "" && !slices.Contains(lines, l) && made["."+strings.ReplaceAll(l, "\t", ".")] {
			text += l + "\n"
		}
	}
	if text == string(now) {
		return nil
	}
	next := path.Join(r.gather, "subscriptions")
	if err := errors.Join(r.root.WriteFile(next, []byte(text), 0o600), r.own(next)); err != nil {
		return err
	}
	return r.root.Rename(next, name)
}

// look has Dovecot see what is new in folders, and count how much there is.
func (r *Return) look(ctx context.Context, folders map[string]bool) error {
	for _, f := range slices.Sorted(maps.Keys(folders)) {
		if err := r.s.Run.Run(ctx, nil, "doveadm", "mailbox", "status", "-u", r.box.Address, "messages vsize", FolderName(f)); err != nil {
			return fmt.Errorf("the messages are there, but Dovecot does not count them: %w", err)
		}
	}
	return nil
}
