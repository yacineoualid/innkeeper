// SPDX-License-Identifier: AGPL-3.0-only

// Package landing says what comes along of an account of another server, and
// what changes on the way (ADR-0060). It writes nothing to a disk: the agent
// has what comes out of here unpacked by the project itself.
package landing

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/mysqlpass"
)

// Home sorts the files of an account's home, and writes those that come along as
// a tar archive, with paths from the home and without owners.
type Home struct {
	// Out gets the archive. The caller closes it.
	Out *tar.Writer
	// Old is where the home was, such as /home2/anna, and New where it is here.
	Old, New string
	// Settings is told of files that may have a site's settings, if it is set, and returns
	// what they have here.
	Settings func(name string, content []byte) []byte

	// Rewritten counts the .htaccess files with other paths than before.
	Rewritten int
	left      []Left
}

// Left is what does not come along for one reason.
type Left struct {
	Reason   string
	Count    uint64
	Examples []string
}

const maxExamples = 5

// Left returns what did not come along, in the order in which it was found.
func (h *Home) Left() []Left { return h.left }

func (h *Home) leave(reason, name string) {
	for i := range h.left {
		if l := &h.left[i]; l.Reason == reason {
			l.Count++
			if len(l.Examples) < maxExamples {
				l.Examples = append(l.Examples, printable(name))
			}
			return
		}
	}
	h.left = append(h.left, Left{Reason: reason, Count: 1, Examples: []string{printable(name)}})
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '\u202e' {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// Reasons why something in a home does not come along.
const (
	ReasonPanel  = "It is cPanel's own, and nothing here reads it."
	ReasonMail   = "It belongs to mail: the list says what comes along of that."
	ReasonKeys   = "SSH keys are in the project's settings here."
	ReasonOurs   = "The server has files of its own there."
	ReasonDevice = "It is a device or a pipe, and no file."
	ReasonSocket = "It is of a kind that no website needs."
)

// notHere are names in a home that do not come along. Whatever is not named here
// does: it may be the customer's.
var notHere = map[string]string{
	"mail": ReasonMail, "etc": ReasonMail, ".autorespond": ReasonMail, ".spamassassin": ReasonMail, ".sqmaildata": ReasonMail, ".cphorde": ReasonMail,
	".cpanel": ReasonPanel, "ssl": ReasonPanel, "logs": ReasonPanel, "access-logs": ReasonPanel, "tmp": ReasonPanel, ".trash": ReasonPanel,
	".cagefs": ReasonPanel, ".cl.selector": ReasonPanel, ".cpaddons": ReasonPanel, ".softaculous": ReasonPanel, ".contactemail": ReasonPanel,
	".dns": ReasonPanel, ".lastlogin": ReasonPanel, ".subaccounts": ReasonPanel, ".nvdata": ReasonPanel, ".cpan": ReasonPanel, ".htpasswd_cache": ReasonPanel,
	"cpbackup-exclude.conf": ReasonPanel, "public_ftp": ReasonPanel, ".imunify_patch_id": ReasonPanel, ".razor": ReasonPanel, ".pyzor": ReasonPanel,
	".php": ReasonOurs,
}

// Reason says why a name does not come along, by its path from the home; empty if it
// does.
func Reason(name string) string {
	top, _, _ := strings.Cut(name, "/")
	switch {
	case strings.HasPrefix(top, ".innkeeper"):
		return ReasonOurs
	case slices.Contains(keys, name):
		return ReasonKeys
	}
	return notHere[top]
}

var keys = []string{".ssh/authorized_keys", ".ssh/authorized_keys2"}

// Excluded are all names for which Reason has one, with paths from the home. One that ends
// with * stands for all that begin so.
func Excluded() []string {
	return append(append(slices.Sorted(maps.Keys(notHere)), ".innkeeper*"), keys...)
}

// maxRead bounds a file that is read as a whole.
const maxRead = 1 << 20

// Entry takes an entry of the home, by its path from there. A hard link names
// its target in the same way.
func (h *Home) Entry(name string, in *tar.Header, r io.Reader) error {
	top, _, _ := strings.Cut(name, "/")
	if reason := Reason(name); reason != "" {
		// A folder with all that is in it is one thing.
		if name == top || !h.has(reason, top) {
			h.leave(reason, map[bool]string{true: name, false: top}[strings.HasPrefix(name, ".ssh/")])
		}
		return nil
	}
	out := &tar.Header{
		Typeflag: in.Typeflag, Name: name, Mode: in.Mode & 0o777, ModTime: in.ModTime.Truncate(time.Second),
		Gid: 1, // another than the user, so that nobody takes them for the project's own
	}
	switch in.Typeflag {
	case tar.TypeDir:
		out.Name += "/"
	case tar.TypeSymlink:
		out.Linkname = h.target(in.Linkname)
	case tar.TypeLink:
		out.Linkname = in.Linkname
	case tar.TypeReg, tar.TypeGNUSparse, 0:
		out.Typeflag, out.Size = tar.TypeReg, in.Size
		return h.file(name, out, r)
	case tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
		h.leave(ReasonDevice, name)
		return nil
	default:
		h.leave(ReasonSocket, name)
		return nil
	}
	return h.Out.WriteHeader(out)
}

// has reports whether something was left out for a reason, by the name of an
// example.
func (h *Home) has(reason, name string) bool {
	for _, l := range h.left {
		if l.Reason != reason {
			continue
		}
		for _, e := range l.Examples {
			if e == name {
				return true
			}
		}
		return len(l.Examples) == maxExamples
	}
	return false
}

func (h *Home) file(name string, out *tar.Header, r io.Reader) error {
	base := path.Base(name)
	access := base == ".htaccess" && h.moved()
	if !access && (h.Settings == nil || !mysqlpass.Settings(name)) || out.Size > maxRead {
		if err := h.Out.WriteHeader(out); err != nil {
			return err
		}
		return h.fill(name, r, out.Size)
	}
	content, err := io.ReadAll(io.LimitReader(r, out.Size))
	if err == nil && int64(len(content)) != out.Size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", printable(name), err)
	}
	if access {
		// Apache reads it, and not the project's PHP: it does not see the home at
		// its old place. Passwords of folders and pages that a plugin keeps are
		// named by whole paths in it.
		if with := Repath(content, h.Old, h.New); !bytes.Equal(with, content) {
			h.Rewritten++
			content = with
		}
	} else {
		content = h.Settings(name, content)
	}
	out.Size = int64(len(content))
	if err := h.Out.WriteHeader(out); err != nil {
		return err
	}
	_, err = h.Out.Write(content)
	return err
}

// fill copies a file's content. One that is shorter than its header says would
// break all that comes after it.
func (h *Home) fill(name string, r io.Reader, size int64) error {
	n, err := io.CopyN(h.Out, r, size)
	if errors.Is(err, io.EOF) && n < size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return fmt.Errorf("copy %s: %w", printable(name), err)
	}
	return nil
}

// moved reports whether the home is at another place now.
func (h *Home) moved() bool { return h.Old != "" && h.Old != h.New }

func (h *Home) target(to string) string { return Target(to, h.Old, h.New) }

// Target is where a symbolic link leads here. One into the old home by its
// whole path leads into the new one: web servers follow it too, who do not see
// the old place.
func Target(to, from, here string) string {
	if from == "" || from == here {
		return to
	}
	if to == from {
		return here
	}
	if rest, ok := strings.CutPrefix(to, from+"/"); ok {
		return here + "/" + rest
	}
	return to
}

// Repath replaces a path at its beginning, wherever it is a whole path: neither
// /home/anna2 nor /mnt/home/anna are in /home/anna.
func Repath(content []byte, from, to string) []byte {
	if from == "" || from == to {
		return content
	}
	var out []byte
	rest, before := content, byte(0)
	for {
		i := bytes.Index(rest, []byte(from))
		if i < 0 {
			break
		}
		if i > 0 {
			before = rest[i-1]
		}
		end := i + len(from)
		whole := (end == len(rest) || !inName(rest[end])) && !inName(before) && before != '/'
		out = append(out, rest[:i]...)
		if whole {
			out = append(out, to...)
		} else {
			out = append(out, from...)
		}
		rest, before = rest[end:], from[len(from)-1]
	}
	if out == nil {
		return content
	}
	return append(out, rest...)
}

func inName(b byte) bool {
	return b == '_' || b == '-' || b == '.' || b >= 0x80 || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}
