// SPDX-License-Identifier: AGPL-3.0-only

// Package unpack puts what is in a ZIP file into a new site (ADR-0081). The agent runs it as the
// project, in its cage: whatever the file is made to do, it can do no more than a program of the
// project's own. It writes beside what is there, and moves it into place once all of it is
// unpacked, so that visitors get either the old page or the whole site.
package unpack

import (
	"archive/zip"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Verb is what innkeeperd is called with to unpack.
const Verb = "unpack"

const (
	// maxFiles and maxBytes are how much one file may have in it. The project's own limits hold besides.
	maxFiles = 50_000
	maxBytes = 20 << 30
	// maxName is the longest name of a part of a path, and maxDepth how many parts it has.
	maxName, maxDepth = 255, 40
	// maxTold is how many names are told of those that were left out, or lie beside.
	maxTold = 20
	// tellEvery is how often it says how far it is.
	tellEvery = 300 * time.Millisecond

	// work is where it unpacks, before it moves things into place.
	work = ".innkeeper-unpack-"
	// uploaded begins the names that the panel gives to files which it uploads only for this. Nobody else wants
	// them: they go also if they are no good, and those of which nobody heard again after a day.
	uploaded     = ".innkeeper-upload-"
	uploadedKept = 24 * time.Hour
	// ours begins the names of what Innkeeper keeps in a project's folders. No file brings its own.
	ours = ".innkeeper"
)

// Progress is what it says, a line of JSON for each.
type Progress struct {
	Files    int   `json:"files"`
	AllFiles int   `json:"all_files"`
	Bytes    int64 `json:"bytes"`
	AllBytes int64 `json:"all_bytes"`
	Done     bool  `json:"done,omitempty"`
	// Problem is why nothing of it is in the site, as a sentence.
	Problem string `json:"problem,omitempty"`
	// FirstPage is what visitors get first; empty if there is nothing of the kind.
	FirstPage string `json:"first_page,omitempty"`
	// LeftOut are the first names of what is not in the site, and Left how many there are.
	LeftOut []string `json:"left_out,omitempty"`
	Left    int      `json:"left,omitempty"`
	// Beside is what lies beside the folder that visitors see.
	Beside []string `json:"beside,omitempty"`
}

// To is where it goes.
type To struct {
	// Root is the folder that visitors see.
	Root string
	// Beside is the site's own folder, which has Root in it, for what belongs to the site and is
	// nobody's business, such as the parts of a Laravel. Empty if the site has none.
	Beside string
	// Empty is the SHA-256 of the page that the agent put into the new site.
	Empty string
}

// problem is something that whoever brought the file can understand.
type problem string

func (p problem) Error() string { return string(p) }

// Main unpacks as the arguments say, and tells out how far it is. Whatever is wrong with the file is told
// there, and is no error.
func Main(args []string, out io.Writer) error {
	flags := flag.NewFlagSet(Verb, flag.ContinueOnError)
	var to To
	file := flags.String("file", "", "the ZIP file")
	flags.StringVar(&to.Root, "root", "", "the folder that visitors see")
	flags.StringVar(&to.Beside, "beside", "", "the site's folder, with that in it")
	flags.StringVar(&to.Empty, "empty", "", "the SHA-256 of a new site's page")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *file == "" || to.Root == "" || flags.NArg() > 0 {
		return errors.New("say which file, and into which folder")
	}
	// The web server reads through the group that the folder gives to what is made in it.
	syscall.Umask(0o027)
	enc := json.NewEncoder(out)
	last, err := File(*file, to, func(p Progress) { _ = enc.Encode(p) })
	if err != nil {
		last = Progress{Problem: says(err)}
	}
	if last.Done || strings.HasPrefix(filepath.Base(*file), uploaded) {
		_ = os.Remove(*file)
	}
	sweep(filepath.Dir(*file))
	return enc.Encode(last)
}

// sweep takes away what the panel uploaded for this, and what then nobody unpacked, as somebody closed the page.
func sweep(dir string) {
	all, _ := os.ReadDir(dir)
	for _, e := range all {
		if fi, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), uploaded) && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > uploadedKept {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// says is an error for whoever brought the file.
func says(err error) string {
	var p problem
	switch {
	case errors.As(err, &p):
		return string(p)
	case errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT):
		return "The project has no room for it: make some, or take a bigger plan."
	case errors.Is(err, zip.ErrFormat):
		return "This is no ZIP file, or it did not come whole. Try again, or pack it anew."
	case errors.Is(err, zip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF):
		return "The file is damaged. Pack it anew, and try again."
	case errors.Is(err, fs.ErrPermission):
		return "The project may not write into this site's folder."
	}
	return fmt.Sprintf("It could not be unpacked: %.200s.", err)
}

// part is a file or folder of the ZIP file, and where it goes.
type part struct {
	f *zip.File
	// name is its cleaned path in the file.
	name string
	// to is its path in the folder that visitors see, or beside that.
	to     string
	beside bool
}

// File unpacks a ZIP file into a new site, and returns what came of it.
func File(file string, to To, tell func(Progress)) (Progress, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return Progress{}, err
	}
	defer func() { _ = z.Close() }()
	parts, left, err := read(z.File)
	if err != nil {
		return Progress{}, err
	}
	parts, more, first := place(parts, to.Beside != "", filepath.Base(to.Root))
	left = append(left, more...)
	p := Progress{FirstPage: first}
	for _, x := range parts {
		if !x.f.FileInfo().IsDir() {
			p.AllFiles++
			p.AllBytes += int64(x.f.UncompressedSize64) //nolint:gosec // bounded in read
		}
	}
	if p.AllFiles == 0 {
		return Progress{}, problem("There is no file in it that a site could use.")
	}
	p.Left = len(left)
	for _, n := range left[:min(len(left), maxTold)] {
		p.LeftOut = append(p.LeftOut, shown(n))
	}
	w, err := begin(to, parts)
	if err != nil {
		return Progress{}, err
	}
	defer w.clean()
	told := time.Time{}
	for _, x := range parts {
		n, err := w.write(x)
		if err != nil {
			return Progress{}, err
		}
		if !x.f.FileInfo().IsDir() {
			p.Files++
			p.Bytes += n
		}
		if time.Since(told) > tellEvery {
			tell(p)
			told = time.Now()
		}
	}
	if p.Beside, err = w.settle(); err != nil {
		return Progress{}, err
	}
	p.Done = true
	return p, nil
}

// read looks through what the file says that it has, before anything of it is written.
func read(files []*zip.File) (parts []part, left []string, err error) {
	if len(files) > maxFiles {
		return nil, nil, problem(fmt.Sprintf("There are more than %d files in it. Bring it with a program, over SFTP.", maxFiles))
	}
	seen, sum := map[string]bool{}, uint64(0)
	for _, f := range files {
		name, ok := clean(f)
		if of := history(name); ok && of != "" {
			if !seen[of] {
				seen[of] = true
				left = append(left, of)
			}
			continue
		}
		switch {
		case !ok:
			left = append(left, f.Name)
			continue
		case name == "" || clutter(name):
			continue
		case f.Flags&1 != 0:
			return nil, nil, problem("The file has a password. Pack it without one.")
		case f.Method != zip.Store && f.Method != zip.Deflate:
			return nil, nil, problem("The file is packed in a way that is not known here. Pack it as a usual ZIP file.")
		case f.Mode()&fs.ModeType != 0 && !f.FileInfo().IsDir():
			left = append(left, name) // a link, or something that is no file
			continue
		case seen[name]:
			if !f.FileInfo().IsDir() {
				left = append(left, name)
			}
			continue
		}
		seen[name] = true
		if sum += f.UncompressedSize64; f.UncompressedSize64 > maxBytes || sum > maxBytes {
			return nil, nil, problem(fmt.Sprintf("Unpacked, it would have more than %d GB. Bring it with a program, over SFTP.", maxBytes>>30))
		}
		parts = append(parts, part{f: f, name: name})
	}
	return parts, left, nil
}

// clean is the path of something in the file, as it is used here: without what could lead elsewhere. It is
// empty for the top itself.
func clean(f *zip.File) (string, bool) {
	name := f.Name
	if !utf8.ValidString(name) {
		// Windows packs names so, and does not say it.
		s, err := charmap.CodePage437.NewDecoder().String(name)
		if err != nil {
			return "", false
		}
		name = s
	}
	// Some programs of Windows write paths as Windows does.
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(name, "/") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", false
	}
	name = strings.TrimSuffix(name, "/")
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}
	if name == "" || name == "." {
		return "", true
	}
	all := strings.Split(name, "/")
	if len(all) > maxDepth {
		return "", false
	}
	for i, p := range all {
		if p == "" || p == "." || p == ".." || len(p) > maxName || i == 0 && len(p) > 1 && p[1] == ':' {
			return "", false
		}
	}
	return name, true
}

// clutter are things that systems put into each folder and file, and that nobody misses.
func clutter(name string) bool {
	if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
		return true
	}
	switch path.Base(name) {
	case ".DS_Store", "Thumbs.db", "desktop.ini":
		return true
	}
	return false
}

// history is the folder, if a name is of one, in which a program keeps all that ever was in a project: whoever could
// open that on a website would have its source, and each password that was ever in it.
func history(name string) string {
	for at := 0; at < len(name); {
		part, _, _ := strings.Cut(name[at:], "/")
		if end := at + len(part); part == ".git" || part == ".hg" || part == ".svn" {
			return name[:end]
		}
		at += len(part) + 1
	}
	return ""
}

// firstPages are the names of what a web server answers with for a folder.
var firstPages = []string{"index.html", "index.htm", "index.php"}

// roots are what people and their tools call the folder that visitors are to see.
var roots = []string{"public", "public_html", "htdocs", "httpdocs", "www", "web", "dist", "build", "out", "_site"}

// place says where each part goes. The folder with the first page is what visitors see, however deep it is
// in the file. What is in the folder above that belongs to the site as well, such as the parts of a Laravel:
// it goes beside, where no visitor gets it. root is the name of the folder that visitors see.
func place(parts []part, beside bool, root string) (in []part, left []string, first string) {
	from, first := top(parts)
	above := path.Dir(from)
	under := func(name, dir string) (string, bool) {
		if dir == "." {
			return name, true
		}
		return strings.CutPrefix(name, dir+"/")
	}
	for _, x := range parts {
		if x.name == from {
			continue
		}
		if rel, ok := under(x.name, from); ok {
			x.to = rel
			in = append(in, x)
			continue
		}
		rel, ok := under(x.name, above)
		name, _, _ := strings.Cut(rel, "/")
		if !ok || !beside || from == "." || name == root || strings.HasPrefix(name, ours) {
			// Folders come with what is in them.
			if !x.f.FileInfo().IsDir() {
				left = append(left, x.name)
			}
			continue
		}
		x.to, x.beside = rel, true
		in = append(in, x)
	}
	return in, left, first
}

// top is the folder of the first page, "." for the top of the file, and the page's name. Without such a page
// it is the one folder in which everything lies, or else the top.
func top(parts []part) (dir, first string) {
	type found struct {
		dir, page string
		depth     int
		known     int
	}
	var all []found
	for _, x := range parts {
		d, base := path.Split(x.name)
		page := slices.Index(firstPages, base)
		if page < 0 || x.f.FileInfo().IsDir() {
			continue
		}
		d = path.Clean(d)
		depth := 0
		if d != "." {
			depth = strings.Count(d, "/") + 1
		}
		known := slices.Index(roots, path.Base(d))
		if known < 0 {
			known = len(roots)
		}
		all = append(all, found{d, base, depth, known*len(firstPages) + page})
	}
	if len(all) > 0 {
		f := slices.MinFunc(all, func(a, b found) int {
			return cmp.Or(cmp.Compare(a.depth, b.depth), cmp.Compare(a.known, b.known), cmp.Compare(a.dir, b.dir))
		})
		return f.dir, f.page
	}
	dir = "."
	for {
		one := ""
		for _, x := range parts {
			rel, ok := x.name, true
			if dir != "." {
				rel, ok = strings.CutPrefix(x.name, dir+"/")
			}
			if !ok {
				continue // the folder itself, or one above it
			}
			name, _, deeper := strings.Cut(rel, "/")
			if one != "" && one != name || !deeper && !x.f.FileInfo().IsDir() {
				return dir, ""
			}
			one = name
		}
		if one == "" {
			return dir, ""
		}
		dir = path.Join(dir, one)
	}
}

// writer unpacks into folders of its own.
type writer struct {
	to       To
	root     *os.Root // the folder that visitors see
	beside   *os.Root // the site's own; nil without anything for it
	tmp      string
	written  int64
	allBytes int64
}

// begin sees that the site is new, and makes the folders to unpack into. The one for visitors is made in
// theirs, which hands its group on to it.
func begin(to To, parts []part) (*writer, error) {
	root, err := os.OpenRoot(to.Root)
	if err != nil {
		return nil, err
	}
	w := &writer{to: to, root: root, tmp: work + strings.ToLower(rand.Text())}
	for _, x := range parts {
		w.allBytes += int64(x.f.UncompressedSize64) //nolint:gosec // bounded in read
	}
	if err := w.isNew(); err != nil {
		return nil, errors.Join(err, w.close())
	}
	if slices.ContainsFunc(parts, func(x part) bool { return x.beside }) {
		if w.beside, err = os.OpenRoot(to.Beside); err != nil {
			return nil, errors.Join(err, w.close())
		}
		for _, x := range parts {
			name, _, _ := strings.Cut(x.to, "/")
			if !x.beside {
				continue
			}
			if _, err := w.beside.Lstat(name); err == nil {
				return nil, errors.Join(problem(fmt.Sprintf("The site's folder has something named %s already. Move it away, and try again.", shown(name))), w.close())
			}
		}
		if err := w.beside.Mkdir(w.tmp, 0o750); err != nil {
			return nil, errors.Join(err, w.close())
		}
	}
	if err := w.root.Mkdir(w.tmp, 0o750); err != nil {
		w.clean()
		return nil, err
	}
	return w, nil
}

// isNew reports with a problem that the site has something already.
func (w *writer) isNew() error {
	all, err := fs.ReadDir(w.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range all {
		if e.Name() == "index.html" && w.to.Empty != "" {
			f, err := w.root.Open(e.Name())
			if err != nil {
				return err
			}
			sum := sha256.New()
			_, err = io.Copy(sum, io.LimitReader(f, 64<<10))
			if err := errors.Join(err, f.Close()); err != nil {
				return err
			}
			if hex.EncodeToString(sum.Sum(nil)) == w.to.Empty {
				continue
			}
		}
		if strings.HasPrefix(e.Name(), work) {
			// One that was cut short. Only one goes on at a time.
			if err := w.root.RemoveAll(e.Name()); err != nil {
				return err
			}
			continue
		}
		return problem("The site has files already. Open its files to add more, or make another site.")
	}
	return nil
}

func (w *writer) write(x part) (int64, error) {
	r := w.root
	if x.beside {
		r = w.beside
	}
	to := path.Join(w.tmp, x.to)
	if x.f.FileInfo().IsDir() {
		return 0, clash(r.MkdirAll(to, 0o750))
	}
	if err := r.MkdirAll(path.Dir(to), 0o750); err != nil {
		return 0, clash(err)
	}
	mode := fs.FileMode(0o640)
	if x.f.Mode()&0o100 != 0 {
		mode |= 0o100
	}
	in, err := x.f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	out, err := r.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, clash(err)
	}
	// It says how much there is, and what comes may be more.
	room := w.allBytes - w.written
	n, err := io.Copy(out, io.LimitReader(in, room+1))
	if w.written += n; err == nil && n > room {
		err = problem("The file has more in it than it says. Pack it anew.")
	}
	if err := errors.Join(err, out.Close()); err != nil {
		return n, err
	}
	if t := x.f.Modified; !t.IsZero() && t.Before(time.Now()) {
		_ = r.Chtimes(to, t, t)
	}
	return n, nil
}

// clash turns what comes of a name that is both a file and a folder into something to understand.
func clash(err error) error {
	if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EISDIR) {
		return problem("The file has something in it that is a file and a folder at once. Pack it anew.")
	}
	return err
}

// settle moves what was unpacked into its place, and the first page last, as until then visitors get that of
// the new site. If something does not go, what went before is taken back. It returns what lies beside.
func (w *writer) settle() (beside []string, err error) {
	type moved struct {
		in   *os.Root
		name string
	}
	var done []moved
	defer func() {
		if err != nil {
			for _, m := range done {
				_ = m.in.RemoveAll(m.name)
			}
		}
	}()
	if w.beside != nil {
		all, err := fs.ReadDir(w.beside.FS(), w.tmp)
		if err != nil {
			return nil, err
		}
		for _, e := range all {
			if err := w.beside.Rename(path.Join(w.tmp, e.Name()), e.Name()); err != nil {
				return nil, err
			}
			done = append(done, moved{w.beside, e.Name()})
			if len(beside) < maxTold {
				beside = append(beside, shown(e.Name()))
			}
		}
	}
	all, err := fs.ReadDir(w.root.FS(), w.tmp)
	if err != nil {
		return nil, err
	}
	const page = "index.html"
	hasPage := false
	for _, e := range all {
		if e.Name() == page && !e.IsDir() {
			hasPage = true
			continue
		}
		if e.Name() == page {
			// A folder, of all things, cannot take the place of a page.
			if err := w.root.Remove(page); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		if err := w.root.Rename(path.Join(w.tmp, e.Name()), e.Name()); err != nil {
			return nil, err
		}
		done = append(done, moved{w.root, e.Name()})
	}
	if hasPage {
		return beside, w.root.Rename(path.Join(w.tmp, page), page)
	}
	if !slices.ContainsFunc(done, func(m moved) bool { return m.in == w.root && m.name == page }) {
		if err := w.root.Remove(page); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return beside, nil
}

// clean takes away what is left of the folders to unpack into.
func (w *writer) clean() {
	for _, r := range []*os.Root{w.root, w.beside} {
		if r != nil {
			_ = r.RemoveAll(w.tmp)
		}
	}
	_ = w.close()
}

func (w *writer) close() error {
	var err error
	for _, r := range []*os.Root{w.root, w.beside} {
		if r != nil {
			err = errors.Join(err, r.Close())
		}
	}
	return err
}

// shown is a name for people to read.
func shown(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, strings.ToValidUTF8(name, "?"))
	if r := []rune(name); len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return name
}
