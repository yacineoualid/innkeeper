// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Where the service's sandbox has things (innkeeper-scan@.service).
const (
	insideFiles     = "/files"
	insideOriginals = "/originals"
	insideTask      = "/task"
	insideOut       = "/out"
)

// The files that the agent and the service leave each other.
const (
	// TaskFile has a Step in it, and FoundFile what StepFind found.
	TaskFile   = "step"
	FoundFile  = "found.json"
	ReportFile = "report.json"
	// SeenFile is the service's own.
	SeenFile = "seen"
	// ListFile names the files that ClamAV should look at, as its sandbox has them, one on
	// each line. KnownFile has what it knew, and LogFile what it said.
	ListFile  = "list"
	KnownFile = "viruses.json"
	LogFile   = "clamav.log"
)

// The steps.
const (
	StepFind = "find"
	StepLook = "look"
	// StepLookNew also lists the new files for ClamAV, and StepLookAll all of them.
	StepLookNew = "look-new"
	StepLookAll = "look-all"
	// StepViruses adds what ClamAV said to the report.
	StepViruses = "viruses"
)

const (
	// lookFor is how long one project is looked at.
	lookFor = 30 * time.Minute
	// maxAnswer is how much the agent reads of what the service wrote.
	maxAnswer = 16 << 20
)

// Main is `innkeeperd scan`: one step of a look through a project's files, in a sandbox.
func Main(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: innkeeperd scan (systemd starts it, as innkeeper-scan@.service)")
	}
	return step(ctx, insideFiles, insideOriginals, insideTask, insideOut)
}

func step(ctx context.Context, files, originals, task, out string) error {
	what, err := os.ReadFile(task) //nolint:gosec // the unit names it
	if err != nil {
		return err
	}
	home, err := OpenHome(files)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	to, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer func() { _ = to.Close() }()
	switch string(what) {
	case StepFind:
		return writeJSON(to, FoundFile, Find(home))
	case StepLook, StepLookNew, StepLookAll:
	case StepViruses:
		return viruses(home, to)
	default:
		return fmt.Errorf("there is no step %q", what)
	}

	o := Options{Originals: map[string]*Original{}, Seen: &Seen{}, Now: time.Now}
	for _, i := range Items(Find(home)) {
		if o.Originals[i.Key()], err = readOriginal(originals, i); err != nil {
			delete(o.Originals, i.Key())
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("read the list of %s: %w", i.Label(), err)
			}
		}
	}
	if f, err := to.Open(SeenFile); err == nil {
		// Without it, or with a broken one, all files are read again.
		if seen, err := ReadSeen(f); err == nil {
			o.Seen = seen
		}
		_ = f.Close()
	}
	if string(what) != StepLook {
		o.All, o.Viruses = string(what) == StepLookAll, map[string]Known{}
		// Without what it knew, all files are looked at as if they were new.
		if readJSON(to, KnownFile, &o.Viruses) != nil {
			o.All = true
		}
	}
	ctx, cancel := context.WithTimeout(ctx, lookFor)
	defer cancel()
	var report *Report
	look := func(io.Writer) (err error) {
		report, err = Look(ctx, home, o)
		return err
	}
	if string(what) == StepLook {
		err = look(nil)
	} else {
		err = write(to, ListFile, func(w io.Writer) error {
			list := bufio.NewWriter(w)
			o.Listed = func(name string) {
				// clamscan reads a list by lines.
				if !strings.ContainsAny(name, "\r\n") {
					_, _ = list.WriteString(insideFiles + "/" + name + "\n")
				}
			}
			return errors.Join(look(w), list.Flush())
		})
	}
	if err != nil {
		return err
	}
	if err := write(to, SeenFile, o.Seen.Write); err != nil {
		return err
	}
	return writeJSON(to, ReportFile, report)
}

// Known is a file that ClamAV knew.
type Known struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	// Stamp is the file as it was then.
	Stamp uint64 `json:"stamp"`
}

// viruses adds what ClamAV said to the report, and keeps it for the next time: a file that
// did not change is not looked at again.
func viruses(home *Home, out *os.Root) error {
	var report Report
	if err := readJSON(out, ReportFile, &report); err != nil {
		return err
	}
	log, err := out.Open(LogFile)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	l := &looker{home: home, report: &report}
	lines := bufio.NewScanner(io.LimitReader(log, maxAnswer))
	lines.Buffer(nil, 64<<10)
	read := false
	for lines.Scan() {
		if n, ok := strings.CutPrefix(lines.Text(), "Scanned files: "); ok {
			read = n != "0"
		}
		name, virus, ok := knownIn(lines.Text())
		if !ok {
			continue
		}
		if i := slices.IndexFunc(report.Findings, func(f Finding) bool { return f.Path == name }); i >= 0 {
			report.Findings[i].Name = virus
			continue
		}
		if f, ok := l.sum(name); ok {
			f.Kind, f.Name = Virus, virus
			l.found(f)
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	if report.Unread = false; !read {
		// It says nothing else about files that it may not read, and ends as if all were well.
		if report.Unread, err = anyThere(home, out); err != nil {
			return err
		}
	}
	known := map[string]Known{}
	for _, f := range report.Findings {
		if f.Kind != Virus {
			continue
		}
		if fi, err := fs.Stat(home, f.Path); err == nil {
			at, inode := changed(fi)
			known[f.Path] = Known{Name: f.Name, SHA256: f.SHA256, Stamp: stamp(f.Path, inode, at, fi.Size())}
		}
	}
	slices.SortFunc(report.Findings, func(a, b Finding) int { return strings.Compare(a.Path, b.Path) })
	return errors.Join(writeJSON(out, KnownFile, known), writeJSON(out, ReportFile, report))
}

// Infected reads what ClamAV said about files that are in no project: what it found, by the file's name,
// and how many it read.
func Infected(log io.Reader) (found map[string]string, read int, err error) {
	found = map[string]string{}
	lines := bufio.NewScanner(io.LimitReader(log, maxAnswer))
	lines.Buffer(nil, 64<<10)
	for lines.Scan() {
		if n, ok := strings.CutPrefix(lines.Text(), "Scanned files: "); ok {
			if read, err = strconv.Atoi(n); err != nil {
				return nil, 0, err
			}
		}
		if name, virus, ok := knownIn(lines.Text()); ok {
			found[name] = virus
		}
	}
	return found, read, lines.Err()
}

// anyThere says whether any file is there that ClamAV should have read.
func anyThere(home *Home, out *os.Root) (bool, error) {
	list, err := out.Open(ListFile)
	if err != nil {
		return false, err
	}
	defer func() { _ = list.Close() }()
	lines := bufio.NewScanner(list)
	lines.Buffer(nil, 64<<10)
	for lines.Scan() {
		if name, ok := strings.CutPrefix(lines.Text(), insideFiles+"/"); ok && fs.ValidPath(name) {
			if fi, err := fs.Stat(home, name); err == nil && fi.Mode().IsRegular() {
				return true, nil
			}
		}
	}
	return false, lines.Err()
}

// knownIn reads a line such as "/files/a.exe: Win.Trojan.X-1 FOUND".
func knownIn(line string) (name, virus string, ok bool) {
	line, ok = strings.CutSuffix(line, " FOUND")
	if !ok {
		return "", "", false
	}
	i := strings.LastIndex(line, ": ")
	if i < 0 {
		return "", "", false
	}
	name, ok = strings.CutPrefix(line[:i], insideFiles+"/")
	return name, plain(line[i+2:], 100), ok && fs.ValidPath(name)
}

// sum reads a file for a finding.
func (l *looker) sum(name string) (Finding, bool) {
	f, err := l.home.Open(name)
	if err != nil {
		return Finding{}, false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return Finding{}, false
	}
	s := sha256.New()
	if _, err := io.Copy(s, io.LimitReader(f, fi.Size())); err != nil {
		return Finding{}, false
	}
	at, _ := changed(fi)
	return Finding{Path: name, SHA256: hex.EncodeToString(s.Sum(nil)), Size: fi.Size(), ChangedAt: at}, true
}

// Items are the WordPresses with their plugins and themes, of which one can ask the makers.
func Items(all []WordPress) []Item {
	var out []Item
	for _, w := range all {
		for _, i := range append(append([]Item{w.Core}, w.Plugins...), w.Themes...) {
			if i.Valid() {
				out = append(out, i)
			}
		}
	}
	return out
}

func readOriginal(dir string, i Item) (*Original, error) {
	f, err := os.Open(filepath.Join(dir, i.Key()+".json")) //nolint:gosec // a key has no slashes
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return ReadOriginal(f)
}

// write puts a file in place at once.
func write(dir *os.Root, name string, fill func(io.Writer) error) error {
	f, err := dir.OpenFile(name+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(fill(f), f.Close()); err != nil {
		return err
	}
	return dir.Rename(name+".new", name)
}

func writeJSON(dir *os.Root, name string, v any) error {
	return write(dir, name, func(w io.Writer) error { return json.NewEncoder(w).Encode(v) })
}

func readJSON(dir *os.Root, name string, v any) error {
	f, err := dir.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return json.NewDecoder(io.LimitReader(f, maxAnswer)).Decode(v)
}

// ReadAnswer reads what the service wrote into its folder. It took hostile files apart, so
// neither its files nor what is in them are trusted.
func ReadAnswer(out, name string, v any) error {
	dir, err := os.OpenRoot(out)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if fi, err := dir.Lstat(name); err != nil {
		return err
	} else if !fi.Mode().IsRegular() || fi.Size() > maxAnswer {
		return fmt.Errorf("%s is not what it should be", name)
	}
	return readJSON(dir, name, v)
}
