// SPDX-License-Identifier: AGPL-3.0-only

// Package ownfiles looks through a project's files (ADR-0082): it finds some by their name, packs a folder,
// and says which folder has the name of a database in its settings. The agent runs it as the project, in its
// cage: it reads what a program of the project's own could read, and changes nothing.
package ownfiles

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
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
	"unicode/utf8"
)

// Verb is what innkeeperd is called with to look through files.
const Verb = "own-files"

const (
	// MaxFound is how many files are named, of maxLooked that would fit.
	MaxFound  = 200
	maxLooked = 5_000
	// lookLimit is for how long it looks for files, or for databases.
	lookLimit = 20 * time.Second

	// MaxPacked and MaxPackedFiles are how much a folder may have in it that somebody downloads at once.
	MaxPacked      = 4 << 30
	MaxPackedFiles = 100_000

	// settingsDepth is how deep below a site's folder its settings can be, and maxSettings how large a file
	// with settings is.
	settingsDepth = 4
	maxSettings   = 256 << 10
	maxDatabases  = 500
)

// Found is a file or folder whose name fits. Of a link, it says that it is one, and does not follow it.
type Found struct {
	// Path is from the folder in which it looked.
	Path     string    `json:"path"`
	Type     string    `json:"type"`
	Size     int64     `json:"size"`
	Mode     uint32    `json:"mode"`
	Modified time.Time `json:"modified"`
}

// Finds is what it says of a search.
type Finds struct {
	Files []Found `json:"files"`
	// More says that there are more than these, or that it did not get to the end.
	More bool `json:"more,omitempty"`
}

// Packing is what it says before it packs: a line, and then the file.
type Packing struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// Problem is why it is not packed, as a sentence.
	Problem string `json:"problem,omitempty"`
}

// Site is one whose settings are looked at: its name, and its folder.
type Site struct {
	Name string `json:"name"`
	Root string `json:"root"`
}

// Question is which of these sites have which of these databases in their settings.
type Question struct {
	Sites     []Site   `json:"sites"`
	Databases []string `json:"databases"`
}

// Use is that a site has a database in its settings, in the file In, from the site's folder on.
type Use struct {
	Site     string `json:"site"`
	Database string `json:"database"`
	In       string `json:"in"`
}

// Main does what the arguments say: find, pack or uses.
func Main(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("say what to do: find, pack or uses")
	}
	flags := flag.NewFlagSet(Verb+" "+args[0], flag.ContinueOnError)
	dir, name := flags.String("dir", "", "the folder"), flags.String("name", "", "a part of a name")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errors.New("there is more than it knows")
	}
	look, cancel := context.WithTimeout(ctx, lookLimit)
	defer cancel()
	switch args[0] {
	case "find":
		if *dir == "" || *name == "" {
			return errors.New("say in which folder, and what")
		}
		finds, err := Find(look, *dir, *name)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(finds)
	case "pack":
		if *dir == "" {
			return errors.New("say which folder")
		}
		return Pack(ctx, *dir, out)
	case "uses":
		var q Question
		if err := json.NewDecoder(io.LimitReader(in, 1<<20)).Decode(&q); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(Uses(look, q))
	}
	return fmt.Errorf("it cannot %q", args[0])
}

// Find returns the files and folders below a folder whose names have the words in them, whatever is capital. What
// fits best is first: the name itself, then what begins with it, then what is less deep.
func Find(ctx context.Context, dir, name string) (Finds, error) {
	words := strings.Fields(strings.ToLower(name))
	if len(words) == 0 {
		return Finds{}, errors.New("say what to look for")
	}
	whole := strings.Join(words, " ")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return Finds{}, cmp.Or(err, error(&fs.PathError{Op: "look in", Path: dir, Err: errors.New("this is no folder")}))
	}
	type fit struct {
		Found
		rank, depth int
	}
	var fits []fit
	var out Finds
	err := walk(ctx, dir, func(rel string, d fs.DirEntry) error {
		low := strings.ToLower(d.Name())
		for _, w := range words {
			if !strings.Contains(low, w) {
				return nil
			}
		}
		fi, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // it went away
		}
		f := fit{Found: Found{Path: rel, Type: kindOf(fi.Mode()), Size: fi.Size(), Mode: uint32(fi.Mode().Perm()), Modified: fi.ModTime()}, rank: 2, depth: strings.Count(rel, "/")}
		switch {
		case low == whole:
			f.rank = 0
		case strings.HasPrefix(low, whole):
			f.rank = 1
		}
		if fits = append(fits, f); len(fits) >= maxLooked {
			return errEnough
		}
		return nil
	})
	if err != nil && !errors.Is(err, errEnough) && !errors.Is(err, context.DeadlineExceeded) {
		return Finds{}, err
	}
	out.More = err != nil
	slices.SortFunc(fits, func(a, b fit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.depth, b.depth), cmp.Compare(a.Path, b.Path))
	})
	if len(fits) > MaxFound {
		fits, out.More = fits[:MaxFound], true
	}
	for _, f := range fits {
		out.Files = append(out.Files, f.Found)
	}
	return out, nil
}

var errEnough = errors.New("that is enough")

// walk visits all that is below a folder, but for the folder itself, and follows no links. What cannot be read is
// left out, and so are names that are no text.
func walk(ctx context.Context, dir string, visit func(rel string, d fs.DirEntry) error) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == "." {
			return err
		}
		if !utf8.ValidString(rel) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		return visit(filepath.ToSlash(rel), d)
	})
}

func kindOf(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "link"
	case m.IsDir():
		return "directory"
	case m.IsRegular():
		return "file"
	}
	return "other"
}

// Pack writes a line with what is in a folder, and then the folder as a ZIP file. Links are left out: what
// they lead to can be anywhere. So is what the project itself cannot read.
func Pack(ctx context.Context, dir string, out io.Writer) error {
	p, err := count(ctx, dir)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(p); err != nil || p.Problem != "" {
		return err
	}
	// It is for a browser that saves it. Most of what takes room, such as pictures, is packed already.
	w := bufio.NewWriterSize(out, 64<<10)
	z := zip.NewWriter(w)
	base := filepath.Base(dir)
	var files int
	var written int64
	err = walk(ctx, dir, func(rel string, d fs.DirEntry) error {
		fi, err := d.Info()
		if err != nil || !d.IsDir() && !fi.Mode().IsRegular() {
			return nil
		}
		h, err := zip.FileInfoHeader(fi)
		if err != nil {
			return err
		}
		h.Name, h.Method = path.Join(base, rel), zip.Deflate
		if d.IsDir() {
			h.Name, h.Method = h.Name+"/", zip.Store
			_, err := z.CreateHeader(h)
			return err
		}
		f, err := open(filepath.Join(dir, rel))
		if err != nil {
			return nil
		}
		defer f.Close() //nolint:errcheck // it was only read
		if now, err := f.Stat(); err != nil || !now.Mode().IsRegular() {
			return nil
		}
		if packed(rel) {
			h.Method = zip.Store
		}
		// It may have more in it by now than when it was counted.
		if files++; files > MaxPackedFiles {
			return errGrew
		}
		to, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		n, err := io.Copy(to, io.LimitReader(f, MaxPacked-written+1))
		if written += n; written > MaxPacked {
			return errGrew
		}
		return err
	})
	return errors.Join(err, z.Close(), w.Flush())
}

// open opens a file and waits for nothing: another one can have its place by now, such as a pipe.
func open(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // it runs as the project, which may read it
}

var errGrew = errors.New("the folder grew too large while it was packed")

// count is how much is in a folder, and whether that is too much.
func count(ctx context.Context, dir string) (Packing, error) {
	var p Packing
	fi, err := os.Lstat(dir)
	if err != nil {
		return p, err
	}
	if !fi.IsDir() {
		return Packing{Problem: "This is no folder."}, nil
	}
	if f, err := os.Open(dir); err != nil { //nolint:gosec // it runs as the project, which may read it
		return p, err
	} else if err := f.Close(); err != nil {
		return p, err
	}
	err = walk(ctx, dir, func(_ string, d fs.DirEntry) error {
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			p.Files++
			p.Bytes += fi.Size()
		}
		if p.Files > MaxPackedFiles || p.Bytes > MaxPacked {
			return errEnough
		}
		return nil
	})
	if errors.Is(err, errEnough) {
		return Packing{Problem: "There is too much in it for one download: more than 4 GiB, or than 100,000 files. Take its folders one by one, or all of it with a program, over SFTP."}, nil
	}
	return p, err
}

// packed reports whether a file is one that does not get smaller.
func packed(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".mp4", ".mov", ".webm", ".mp3", ".ogg", ".zip", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".7z", ".rar", ".woff", ".woff2", ".docx", ".xlsx", ".pptx", ".pdf":
		return true
	}
	return false
}

// Uses looks into the settings of sites for the names of databases. A program reads its database's name from
// a file of its own, such as wp-config.php or .env; and names of databases begin with the project's, so no other
// word is taken for one.
func Uses(ctx context.Context, q Question) []Use {
	names := map[string]bool{}
	for _, d := range q.Databases[:min(len(q.Databases), maxDatabases)] {
		names[d] = true
	}
	uses := []Use{}
	for _, s := range q.Sites {
		has := map[string]bool{}
		_ = walk(ctx, s.Root, func(rel string, d fs.DirEntry) error {
			if d.IsDir() {
				if strings.Count(rel, "/") >= settingsDepth-1 || foreign[d.Name()] {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !settings(d.Name()) {
				return nil
			}
			if fi, err := d.Info(); err != nil || fi.Size() > maxSettings {
				return nil //nolint:nilerr // what cannot be read says nothing
			}
			f, err := open(filepath.Join(s.Root, rel))
			if err != nil {
				return nil //nolint:nilerr // the same
			}
			text, _ := io.ReadAll(io.LimitReader(f, maxSettings))
			_ = f.Close()
			for _, w := range bytes.FieldsFunc(text, notInName) {
				if n := string(w); names[n] && !has[n] {
					has[n] = true
					uses = append(uses, Use{Site: s.Name, Database: n, In: rel})
				}
			}
			return nil
		})
	}
	return uses
}

// notInName reports whether a letter ends a database's name: these have small letters, digits and _.
func notInName(r rune) bool {
	return r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
}

// foreign are folders in which nobody has the settings of a site.
var foreign = map[string]bool{
	"node_modules": true, "vendor": true, "wp-content": true, "wp-includes": true, "wp-admin": true, ".git": true, "cache": true, "storage": true, "uploads": true, "tmp": true, "logs": true,
}

// settings reports whether a file may have those of a site, by its name.
func settings(name string) bool {
	low := strings.ToLower(name)
	if low == ".env" || strings.HasPrefix(low, ".env.") {
		return !strings.HasSuffix(low, ".example")
	}
	switch path.Ext(low) {
	case ".php", ".ini", ".json", ".yml", ".yaml", ".toml", ".inc", ".neon":
		for _, part := range []string{"config", "setting", "database", "param", "env", "local", "conn", "db"} {
			if strings.Contains(low, part) {
				return true
			}
		}
	}
	return false
}
