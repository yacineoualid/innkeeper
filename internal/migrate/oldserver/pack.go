// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import (
	"bytes"
	"context"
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
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// Packing is an account on its way here. First comes everything but its home, as an
// archive, and what has to be known of the home. The home's files come by rsync, later.
//
// These are all commands that run there for it:
//
//   - getent passwd, for where the home is
//   - df of the folder with the home, as pkgacct writes to it
//   - mktemp -d, find and rm -rf of a folder of our own beside the home. Only root can
//     look into it
//   - pkgacct --skiphomedir, and cat of the one file that it makes
//   - as the account's own user: find through the home, which only reads names and sizes,
//     and tar of its folder etc, its answers to mail, and its SSH keys
//
// Then, for the home and each mailbox: rsync that sends, as the account's own user (see
// Sender). A customer could have made a folder a link to somebody else's: root would
// follow it.
type Packing struct {
	User string
	// Server is the old server's ID here. It is in the name of the folder over there.
	Server string
	// Busy reports whether such a folder is of another account that is being packed. The
	// rest is of an agent that was cut short.
	Busy func(folder string) bool
	// Folders is for the server: all who pack its accounts have the same one.
	Folders sync.Locker
	// To is an empty folder here.
	To string
	// At is told what goes on, and how many bytes came.
	At func(stage string, bytes int64)
}

// Stages of a packing.
const (
	StagePacking  = "packing"
	StageFetching = "fetching"
)

// Files that a packing leaves in its folder here.
const (
	archivePacked = "account.tar.gz"
	archivePlain  = "account.tar"
	homeSmall     = "home.tar"
	homeFacts     = "home.json"
)

// Home is what is known of an account's home on the old server.
type Home struct {
	Path string
	// Without its mail.
	Files, Folders, Links, Bytes int64
	Largest                      string `json:",omitempty"`
	LargestBytes                 int64  `json:",omitempty"`
	// Others are neither files, nor folders, nor links, such as sockets. Odd has some.
	Others int64    `json:",omitempty"`
	Odd    []string `json:",omitempty"`
	// Top are the names directly in it.
	Top []string
	// Closed are paths that its own user cannot read. They do not come along. There are
	// ClosedMore of them, for which there is no room here.
	Closed     []string `json:",omitempty"`
	ClosedMore int64    `json:",omitempty"`
	// Mail is what each mailbox has, by its name as cpmove.InMail has them.
	Mail map[string]cpmove.MailCount `json:",omitempty"`
	// Notes are what else went wrong.
	Notes []string `json:",omitempty"`

	// Small are the files that Pack brought along.
	Small     []string `json:",omitempty"`
	smallSize int64
}

const (
	maxClosed  = 1000
	maxOdd     = 5
	maxTop     = 5000
	maxSmall   = 64 << 20
	maxPassed  = 4 << 10
	maxMailbox = 20000
	// leastFree is what stays free on the old server, whatever we do there: its sites have
	// to go on.
	leastFree    = 1 << 30
	lookAtSpace  = 20 * time.Second
	cleanTimeout = 5 * time.Minute
)

// ErrFull means that the old server has too little space to pack an account.
var ErrFull = errors.New("the old server has too little space where the homes are to pack anything there: make 2 GB free, and try again")

// ours is a folder that mktemp made for us.
var ours = regexp.MustCompile(`^innkeeper-[0-9a-f]{8}-[A-Za-z0-9]{8}$`)

func shortID(server string) string { return strings.ReplaceAll(server, "-", "")[:8] }

// Pack implements Panel.
func (p CPanel) Pack(ctx context.Context, c Runner, k Packing) error {
	if err := CheckAccount(k.User); err != nil {
		return err
	}
	home, err := homeOf(ctx, c, k.User)
	if err != nil {
		return err
	}
	k.At(StagePacking, 0)
	facts, err := look(ctx, c, k.User, home)
	if err != nil {
		return fmt.Errorf("look into the account's home: %w", err)
	}
	if err := p.pack(ctx, c, k, path.Dir(home), facts); err != nil {
		return err
	}
	if err := small(ctx, c, k, facts); err != nil {
		return err
	}
	b, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(k.To, homeFacts), b, 0o600)
}

// CheckAccount checks an account's name.
func CheckAccount(name string) error {
	if !accountName.MatchString(name) || name == user {
		return errors.New("the account's name is not valid")
	}
	return nil
}

// homeOf asks where an account's home is.
func homeOf(ctx context.Context, c Runner, name string) (string, error) {
	b, err := output(ctx, c, maxPassed, "getent", "passwd", name)
	var failed *FailedError
	if errors.As(err, &failed) {
		return "", fmt.Errorf("the old server has no account %s any more", name)
	}
	if err != nil {
		return "", err
	}
	f := strings.Split(strings.TrimSpace(string(b)), ":")
	if len(f) != 7 || f[0] != name {
		return "", errors.New("the old server's list of users cannot be read")
	}
	if id, err := strconv.ParseUint(f[2], 10, 32); err != nil || id < 100 {
		return "", fmt.Errorf("%s is no account of a customer's", name)
	}
	home := path.Clean(f[5])
	if !folder.MatchString(home) || path.Dir(home) == "/" {
		return "", fmt.Errorf("the home of %s is at a place where Innkeeper does not look: %s", name, printable(f[5], 100))
	}
	return home, nil
}

// folder makes a folder of our own, and clears those away that nobody works in. Both are one step: a folder that was
// just made would look like one that was left behind.
func (p CPanel) folder(ctx context.Context, c Runner, k Packing, beside string) (string, error) {
	k.Folders.Lock()
	defer k.Folders.Unlock()
	if err := p.sweep(ctx, c, k, beside); err != nil {
		return "", err
	}
	if free, err := freeAt(ctx, c, beside, false); err != nil {
		return "", err
	} else if free < 2*leastFree {
		return "", ErrFull
	}
	b, err := output(ctx, c, maxPassed, "mktemp", "-d", beside+"/innkeeper-"+shortID(k.Server)+"-XXXXXXXX")
	if err != nil {
		return "", err
	}
	there := strings.TrimSpace(string(b))
	if path.Dir(there) != beside || !ours.MatchString(path.Base(there)) {
		return "", errors.New("the old server makes no folder for us")
	}
	k.Busy(there) // from now on
	return there, nil
}

// pack has pkgacct pack everything but the home, and fetches what it makes.
func (p CPanel) pack(ctx context.Context, c Runner, k Packing, beside string, facts *Home) error {
	there, err := p.folder(ctx, c, k, beside)
	if err != nil {
		return err
	}
	defer func() {
		// Also if we are told to stop: the folder has the account's databases.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanTimeout)
		defer cancel()
		_ = c.Run(ctx, Command{Argv: []string{"rm", "-rf", "--", there}}, nil, io.Discard)
	}()
	if err := p.pkgacct(ctx, c, k.User, there, beside, facts); err != nil {
		return err
	}
	b, err := output(ctx, c, maxPassed, "find", there, "-mindepth", "1", "-maxdepth", "1", "-type", "f", "-size", "+0", "-printf", `%s %f\0`)
	if err != nil {
		return err
	}
	name, to := "", ""
	for f := range strings.SplitSeq(strings.TrimRight(string(b), "\x00"), "\x00") {
		_, n, _ := strings.Cut(f, " ")
		switch {
		case !strings.HasPrefix(n, "cpmove-") || strings.ContainsAny(n, "/\n"):
			continue
		case strings.HasSuffix(n, ".tar.gz"):
			to = archivePacked
		case strings.HasSuffix(n, ".tar"):
			to = archivePlain
		default:
			continue
		}
		if name != "" {
			return errors.New("pkgacct made more than one archive")
		}
		name = n
	}
	if name == "" {
		return errors.New("pkgacct made no archive")
	}
	k.At(StageFetching, 0)
	f, err := os.OpenFile(filepath.Join(k.To, to), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the caller's folder
	if err != nil {
		return err
	}
	err = c.Run(ctx, Command{Argv: []string{"cat", there + "/" + name}}, nil, &told{w: f, at: func(n int64) { k.At(StageFetching, n) }})
	return errors.Join(err, f.Close())
}

// told tells how much was written.
type told struct {
	w  io.Writer
	n  int64
	at func(int64)
}

func (t *told) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	t.n += int64(n)
	t.at(t.n)
	return n, err
}

// sweep removes what an agent left that was cut short.
func (CPanel) sweep(ctx context.Context, c Runner, k Packing, beside string) error {
	out := &bounded{left: 64 << 10}
	err := c.Run(ctx, Command{Argv: []string{"find", beside, "-mindepth", "1", "-maxdepth", "1", "-type", "d", "-name", "innkeeper-" + shortID(k.Server) + "-????????", "-printf", `%f\0`}}, nil, out)
	// With 1, something went while it looked, such as the folder of an account that was
	// packed at the same time. What it says of the others holds.
	var failed *FailedError
	if err != nil && (!errors.As(err, &failed) || failed.Status != 1) {
		return err
	}
	for n := range strings.SplitSeq(strings.TrimRight(out.b.String(), "\x00"), "\x00") {
		if there := beside + "/" + n; ours.MatchString(n) && !k.Busy(there) {
			if err := c.Run(ctx, Command{Argv: []string{"rm", "-rf", "--", there}}, nil, io.Discard); err != nil {
				return err
			}
		}
	}
	return nil
}

func freeAt(ctx context.Context, c Runner, folder string, quiet bool) (int64, error) {
	out := &bounded{left: maxPassed}
	if err := c.Run(ctx, Command{Argv: []string{"df", "-Pk", "--", folder}, Quiet: quiet}, nil, out); err != nil {
		return 0, err
	}
	all, err := spaces(out.b.String(), []string{folder})
	if err != nil {
		return 0, err
	}
	return all[0].Free, nil
}

const pkgacctPath = "/usr/local/cpanel/scripts/pkgacct"

// pkgacct runs it, and ends it if the old server gets full.
func (CPanel) pkgacct(ctx context.Context, c Runner, name, to, beside string, facts *Home) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		t := time.NewTicker(lookAtSpace)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if free, err := freeAt(ctx, c, beside, true); err == nil && free < leastFree {
				cancel(ErrFull)
			}
		}
	}()
	said := &limited{left: 1 << 20}
	// Its log, and what it counted of the traffic, are of no use here.
	err := c.Run(ctx, Command{Argv: []string{pkgacctPath, "--skiphomedir", "--skiplogs", "--skipbwdata", name, to}}, nil, said)
	if errors.Is(context.Cause(ctx), ErrFull) {
		return ErrFull
	}
	var failed *FailedError
	if errors.As(err, &failed) {
		if failed.Status == 2 {
			facts.Notes = append(facts.Notes, "cPanel says that it could not copy all of the databases.")
			return nil
		}
		if failed.Said == "" {
			failed.Said = printable(lastLine(said.b.String()), 500)
		}
	}
	return err
}

// asUser runs a program as the account's own user.
func asUser(name string, argv ...string) []string {
	return append([]string{"runuser", "-u", name, "--"}, argv...)
}

// look looks through a home, as its own user.
func look(ctx context.Context, c Runner, name, home string) (*Home, error) {
	h := &Home{Path: home, Mail: map[string]cpmove.MailCount{}}
	r := &records{left: 1 << 40, one: h.see}
	// x is for what cannot be read, and - for the rest. What a link leads to does not
	// matter.
	err := c.Run(ctx, Command{Argv: asUser(name, "find", home, "-mindepth", "1", "(", "!", "-type", "l", "!", "-readable", "-printf", `x%y %s %P\0`, ")", "-o", "-printf", `-%y %s %P\0`)}, nil, r)
	var failed *FailedError
	if errors.As(err, &failed) && failed.Status == 1 {
		err = nil // a folder that cannot be read, or something that went meanwhile
	}
	if err == nil && len(r.rest) > 0 {
		err = io.ErrUnexpectedEOF
	}
	slices.Sort(h.Top)
	return h, err
}

// records are what a program writes with a zero byte behind each.
type records struct {
	rest []byte
	left int64
	one  func(string) error
}

func (r *records) Write(p []byte) (int, error) {
	n := len(p)
	if r.left -= int64(n); r.left < 0 {
		return 0, errors.New("the old server says more than anybody would read")
	}
	for {
		i := bytes.IndexByte(p, 0)
		if i < 0 {
			if len(r.rest)+len(p) > 64<<10 {
				return 0, errors.New("the old server's list cannot be read")
			}
			r.rest = append(r.rest, p...)
			return n, nil
		}
		if err := r.one(string(r.rest) + string(p[:i])); err != nil {
			return 0, err
		}
		r.rest, p = r.rest[:0], p[i+1:]
	}
}

// see takes what find says of one name.
func (h *Home) see(s string) error {
	what, rest, _ := strings.Cut(s, " ")
	size, name, ok := strings.Cut(rest, " ")
	n, err := strconv.ParseInt(size, 10, 64)
	if !ok || err != nil || n < 0 || len(what) != 2 || name == "" {
		return errors.New("the old server's list cannot be read")
	}
	if !strings.Contains(name, "/") {
		if len(h.Top) == maxTop {
			return fmt.Errorf("the account's home has more than %d names in it", maxTop)
		}
		h.Top = append(h.Top, name)
	}
	if what[0] == 'x' {
		if len(h.Closed) < maxClosed {
			h.Closed = append(h.Closed, name)
		} else {
			h.ClosedMore++
		}
		return nil
	}
	if what[1] == 'f' && isSmall(name) && h.smallSize+n <= maxSmall {
		h.Small = append(h.Small, name)
		h.smallSize += n
	}
	if in, ok := strings.CutPrefix(name, "mail/"); ok {
		if what[1] == 'f' {
			box, as := cpmove.InMail(in)
			m, known := h.Mail[box]
			if !known && len(h.Mail) == maxMailbox {
				return nil
			}
			m.Add(as, n)
			h.Mail[box] = m
		}
		return nil
	}
	switch what[1] {
	case 'd':
		h.Folders++
	case 'l':
		h.Links++
	case 'f':
		h.Files++
		h.Bytes += n
		if n > h.LargestBytes {
			h.Largest, h.LargestBytes = name, n
		}
	default:
		h.Others++
		if len(h.Odd) < maxOdd {
			h.Odd = append(h.Odd, name)
		}
	}
	return nil
}

// isSmall reports whether a file of the home says something of the account: passwords
// and sizes of mailboxes, answers to mail while somebody is away, and SSH keys.
func isSmall(name string) bool {
	parts := strings.Split(name, "/")
	switch {
	case name == ".ssh/authorized_keys", parts[0] == ".autorespond" && len(parts) == 2:
		return true
	case parts[0] == "etc" && len(parts) == 3:
		return parts[2] == "passwd" || parts[2] == "shadow" || parts[2] == "quota"
	}
	return false
}

// small fetches the few files of the home that say something of the account.
func small(ctx context.Context, c Runner, k Packing, facts *Home) error {
	if len(facts.Small) == 0 {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(k.To, homeSmall), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	argv := asUser(k.User, "tar", "-C", facts.Path, "--no-recursion", "--null", "--files-from=-", "-cf", "-")
	err = c.Run(ctx, Command{Argv: argv}, strings.NewReader(strings.Join(facts.Small, "\x00")+"\x00"), &most{w: f, left: 2 * maxSmall})
	var failed *FailedError
	if errors.As(err, &failed) && failed.Status <= 2 {
		err = nil // one went meanwhile; the others are there
	}
	return errors.Join(err, f.Close())
}

// most passes on so much, and no more.
type most struct {
	w    io.Writer
	left int64
}

func (m *most) Write(p []byte) (int, error) {
	if m.left -= int64(len(p)); m.left < 0 {
		return 0, errors.New("the old server sends more than it said")
	}
	return m.w.Write(p)
}

// Archives are the names that the archive has in a folder that Pack filled: one of them.
var Archives = []string{archivePacked, archivePlain}

// ReadHome returns what Pack found out about the account's home.
func ReadHome(dir string) (*Home, error) {
	b, err := os.ReadFile(filepath.Join(dir, homeFacts)) //nolint:gosec // the caller's folder
	if err != nil {
		return nil, err
	}
	h := &Home{}
	return h, json.Unmarshal(b, h)
}

// Open opens what Pack left in a folder, as an archive of the account. The caller closes
// it.
func Open(dir string) (*cpmove.Archive, *Home, error) {
	h, err := ReadHome(dir)
	if err != nil {
		return nil, nil, err
	}
	a, err := cpmove.Open(filepath.Join(dir, archivePacked))
	if errors.Is(err, fs.ErrNotExist) {
		a, err = cpmove.Open(filepath.Join(dir, archivePlain))
	}
	if err != nil {
		return nil, nil, err
	}
	apart := cpmove.Apart{Mail: h.Mail, Home: cpmove.Home{
		Files: h.Files, Dirs: h.Folders, Symlinks: h.Links, Bytes: h.Bytes, Special: h.Others, Largest: h.Largest, LargestBytes: h.LargestBytes,
	}}
	f, err := os.Open(filepath.Join(dir, homeSmall)) //nolint:gosec // as above
	switch {
	case err == nil:
		apart.Small = f
	case !errors.Is(err, fs.ErrNotExist):
		a.Close()
		return nil, nil, err
	}
	a.Beside(apart)
	return a, h, nil
}

// flags are those that rsync's receiving side asks of the sending one, all in one word:
// links, hard links, times, permissions, and folders with what is in them. Behind the e
// is what both sides can do.
var flags = regexp.MustCompile(`^-[lHtpr]+e\.?[0-9]*\.?[A-Za-z]{0,30}$`)

// Sender returns the command that sends a folder of an account's home by rsync, as the
// account's own user. word is what rsync here asks for: nothing else of what it says is
// used, as it runs where the account's owner may be.
func Sender(name, from, word string) (Command, error) {
	if err := CheckAccount(name); err != nil {
		return Command{}, err
	}
	if !path.IsAbs(from) || path.Clean(from) != from || strings.ContainsAny(from, "\x00\n") {
		return Command{}, errors.New("the folder is not valid")
	}
	if !flags.MatchString(word) {
		return Command{}, errors.New("rsync asks for something else than it should")
	}
	return Command{Argv: asUser(name, "rsync", "--server", "--sender", word, "--timeout="+strconv.Itoa(SenderTimeout), ".", from+"/")}, nil
}

// SenderTimeout is for how many seconds nothing may come.
const SenderTimeout = 900

// MailHome implements Panel.
func (p CPanel) MailHome(ctx context.Context, c Runner, name string) (*Home, error) {
	home, err := homeOf(ctx, c, name)
	if err != nil {
		return nil, err
	}
	counted, err := p.CountMail(ctx, c, name)
	if err != nil {
		return nil, err
	}
	out := &Home{Path: home, Mail: map[string]cpmove.MailCount{}}
	for box, n := range counted {
		out.Mail[box] = cpmove.MailCount{Messages: n}
	}
	return out, nil
}

// CountMail implements Panel. It is find, as the account's own user.
func (CPanel) CountMail(ctx context.Context, c Runner, name string) (map[string]int64, error) {
	home, err := homeOf(ctx, c, name)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	r := &records{left: 1 << 40, one: func(s string) error {
		box, in := cpmove.InMail(s)
		if _, ok := out[box]; !ok && len(out) == maxMailbox {
			return nil
		}
		var m cpmove.MailCount
		m.Add(in, 0)
		out[box] += m.Messages
		return nil
	}}
	err = c.Run(ctx, Command{Argv: asUser(name, "find", home+"/mail", "-type", "f", "(", "-path", "*/cur/*", "-o", "-path", "*/new/*", ")", "-printf", `%P\0`)}, nil, r)
	var failed *FailedError
	if errors.As(err, &failed) && failed.Status == 1 {
		err = nil // there is no mail, or something went meanwhile
	}
	return out, err
}
