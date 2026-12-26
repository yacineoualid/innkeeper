// SPDX-License-Identifier: AGPL-3.0-only

// Package filecheck is the agent's half of looking for harmful files (ADR-0041): it gets the
// makers' lists, has the service look, and keeps what was set aside.
package filecheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/scan"
)

const (
	// Dir has a folder for each project, and originalsDir the makers' lists.
	Dir          = "var/lib/innkeeper/scan"
	originalsDir = ".originals"
	// User is the service's.
	User = "innkeeper-scan"

	// listsFor is how long a list is kept that nobody needs, and unknownFor how long it is
	// believed that the makers do not know something.
	listsFor   = 60 * 24 * time.Hour
	unknownFor = 7 * 24 * time.Hour
	// newestFor is how long a newest version is believed.
	newestFor = 20 * time.Hour
	// maxAsked is how many lists are asked for in one look: a project could make up
	// thousands of plugins.
	maxAsked = 300
	maxList  = 32 << 20
	// maxArchive is how large an archive may be.
	maxArchive = 300 << 20
)

// Host does this on a server.
type Host struct {
	// Root is where the file system starts: "/" on a server.
	Root string
	// Start runs the service once for an account, and returns when it is done.
	Start func(ctx context.Context, acct string) error
	// StartClamAV runs ClamAV's in the same way.
	StartClamAV func(ctx context.Context, acct string) error
	// Owner is the service's user, and Chown gives it a folder.
	Owner func() (uid, gid int, err error)
	Chown func(name string, uid, gid int) error
	HTTP  *http.Client
	Now   func() time.Time

	mu sync.Mutex
	// newest is what the makers said of the newest versions, by kind and slug.
	newest map[string]Newest
}

// Newest is what the makers have now.
type Newest struct {
	Version string `json:"version,omitempty"`
	// Gone says that they took it away, and Unsafe that it was for a hole in it.
	Gone   bool      `json:"gone,omitempty"`
	Unsafe bool      `json:"unsafe,omitempty"`
	At     time.Time `json:"at"`
}

func (h *Host) dir(names ...string) string {
	return filepath.Join(append([]string{h.Root, Dir}, names...)...)
}

// prepare makes the folders of an account.
func (h *Host) prepare(acct string) error {
	uid, gid, err := h.Owner()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.dir(originalsDir), 0o755); err != nil { //nolint:gosec // the makers' lists are no secret, and the service reads them
		return err
	}
	if err := os.MkdirAll(h.dir(acct), 0o711); err != nil { //nolint:gosec // the service goes through it to its own folder
		return err
	}
	out := h.dir(acct, "out")
	if err := os.Mkdir(out, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return h.Chown(out, uid, gid)
}

func (h *Host) step(ctx context.Context, acct, what string) error {
	if err := writeFile(h.dir(acct, scan.TaskFile), []byte(what), 0o644); err != nil {
		return err
	}
	return h.Start(ctx, acct)
}

// Viruses says what ClamAV is to look at.
type Viruses int

// The choices.
const (
	NoViruses Viruses = iota
	// NewFiles are those that were not there the last time, and AllFiles all of them.
	NewFiles
	AllFiles
)

// Look has the service look through an account's files, and ClamAV if somebody wants that.
// Problems are what went wrong on the way without ending it.
func (h *Host) Look(ctx context.Context, acct string, viruses Viruses) (report *scan.Report, problems []error, err error) {
	if err := h.prepare(acct); err != nil {
		return nil, nil, err
	}
	if err := h.step(ctx, acct, scan.StepFind); err != nil {
		return nil, nil, err
	}
	var found []scan.WordPress
	if err := scan.ReadAnswer(h.dir(acct, "out"), scan.FoundFile, &found); err != nil {
		return nil, nil, err
	}
	problems = h.lists(ctx, scan.Items(found))
	// What it left the last time is no answer for this one.
	if err := removeIn(h.dir(acct, "out"), scan.ReportFile); err != nil {
		return nil, nil, err
	}
	look := map[Viruses]string{NoViruses: scan.StepLook, NewFiles: scan.StepLookNew, AllFiles: scan.StepLookAll}[viruses]
	if err := h.step(ctx, acct, look); err != nil {
		return nil, nil, err
	}
	if viruses != NoViruses {
		// What the service found stands, whatever becomes of ClamAV.
		if err := h.clamAV(ctx, acct); err != nil {
			problems = append(problems, fmt.Errorf("ClamAV: %w", err), errNoViruses)
		}
	}
	report = &scan.Report{}
	if err := scan.ReadAnswer(h.dir(acct, "out"), scan.ReportFile, report); err != nil {
		return nil, nil, err
	}
	if report.Unread {
		problems = append(problems, errors.New("ClamAV could read none of the files"), errNoViruses)
	}
	return report, problems, nil
}

// errNoViruses says that ClamAV did not look.
var errNoViruses = errors.New("nobody looked for viruses")

// Missed says that ClamAV did not look at what it should.
func Missed(problems []error) bool { return slices.Contains(problems, errNoViruses) }

func (h *Host) clamAV(ctx context.Context, acct string) error {
	out := h.dir(acct, "out")
	if err := removeIn(out, scan.LogFile); err != nil {
		return err
	}
	if fi, err := os.Lstat(filepath.Join(out, scan.ListFile)); err != nil {
		return err
	} else if fi.Size() == 0 {
		return nil // nothing is new
	}
	if err := h.StartClamAV(ctx, acct); err != nil {
		return err
	}
	return h.step(ctx, acct, scan.StepViruses)
}

// removeIn removes a file in a folder that is not root's.
func removeIn(dir, name string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Has says whether there is a list of an item.
func (h *Host) Has(i scan.Item) bool {
	_, err := os.Stat(h.listFile(i))
	return i.Valid() && err == nil
}

func (h *Host) listFile(i scan.Item) string { return h.dir(originalsDir, i.Key()+".json") }

// lists gets the makers' lists that are not there yet. Without one, an item is not compared.
func (h *Host) lists(ctx context.Context, items []scan.Item) []error {
	var problems []error
	asked := map[string]bool{}
	for _, i := range items {
		k := i.Key()
		if asked[k] || k == "" {
			continue
		}
		now := h.Now()
		file := h.listFile(i)
		if h.Has(i) {
			_ = os.Chtimes(file, now, now) // it is still needed
			continue
		}
		if fi, err := os.Stat(file + ".unknown"); err == nil && now.Sub(fi.ModTime()) < unknownFor {
			continue
		}
		if len(asked) >= maxAsked {
			problems = append(problems, errors.New("there are too many plugins and themes to ask for all of them at once"))
			break
		}
		asked[k] = true
		o, err := h.get(ctx, i)
		switch {
		case errors.Is(err, scan.ErrUnknown):
			if err := writeFile(file+".unknown", nil, 0o644); err != nil {
				problems = append(problems, err)
			}
		case err != nil:
			problems = append(problems, fmt.Errorf("the makers' list of %s: %w", i.Label(), err))
			if ctx.Err() != nil {
				return problems
			}
		default:
			b, err := json.Marshal(o)
			if err == nil {
				err = writeFile(file, b, 0o644)
			}
			if err != nil {
				problems = append(problems, err)
			}
		}
	}
	return problems
}

// get asks the makers for a list.
func (h *Host) get(ctx context.Context, i scan.Item) (*scan.Original, error) {
	switch i.Kind {
	case scan.Core:
		q := url.Values{"version": {i.Version}, "locale": {i.Locale}}
		b, err := h.fetch(ctx, "https://api.wordpress.org/core/checksums/1.0/?"+q.Encode(), maxList)
		if err != nil {
			return nil, err
		}
		return scan.CoreList(bytes.NewReader(b))
	case scan.Plugin:
		b, err := h.fetch(ctx, "https://downloads.wordpress.org/plugin-checksums/"+url.PathEscape(i.Slug)+"/"+url.PathEscape(i.Version)+".json", maxList)
		if err != nil {
			return nil, err
		}
		return scan.PluginList(bytes.NewReader(b))
	}
	b, err := h.fetch(ctx, archiveURL(i), maxArchive)
	if err != nil {
		return nil, err
	}
	return scan.ArchiveList(bytes.NewReader(b), int64(len(b)))
}

func archiveURL(i scan.Item) string {
	const base = "https://downloads.wordpress.org/"
	switch {
	case i.Kind == scan.Core && i.Locale == "en_US":
		return base + "release/wordpress-" + url.PathEscape(i.Version) + ".zip"
	case i.Kind == scan.Core:
		return base + "release/" + url.PathEscape(i.Locale) + "/wordpress-" + url.PathEscape(i.Version) + ".zip"
	}
	return base + string(i.Kind) + "/" + url.PathEscape(i.Slug) + "." + url.PathEscape(i.Version) + ".zip"
}

// fetch downloads something from WordPress.org. With ErrUnknown, it returns what it said.
func (h *Host) fetch(ctx context.Context, from string, most int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Innkeeper")
	resp, err := h.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return nil, fmt.Errorf("%s answered %s", resp.Request.URL.Host, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	switch {
	case err != nil:
		return nil, err
	case int64(len(b)) > most:
		return nil, errors.New("the answer is too large")
	case resp.StatusCode == http.StatusNotFound:
		return b, scan.ErrUnknown // it may say more
	}
	return b, nil
}

// Newest says what the makers have now of an item. The answer is kept for a day, for all
// projects.
func (h *Host) Newest(ctx context.Context, i scan.Item) (Newest, error) {
	if !i.Valid() {
		return Newest{}, scan.ErrUnknown
	}
	k := string(i.Kind) + "@" + i.Slug
	h.mu.Lock()
	n, ok := h.newest[k]
	h.mu.Unlock()
	if ok && h.Now().Sub(n.At) < newestFor {
		return n, nil
	}
	n, err := h.askNewest(ctx, i)
	if err != nil {
		return Newest{}, err
	}
	n.At = h.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.newest == nil || len(h.newest) > 20_000 {
		h.newest = map[string]Newest{}
	}
	h.newest[k] = n
	return n, nil
}

func (h *Host) askNewest(ctx context.Context, i scan.Item) (Newest, error) {
	if i.Kind == scan.Core {
		b, err := h.fetch(ctx, "https://api.wordpress.org/core/version-check/1.7/", 1<<20)
		if err != nil {
			return Newest{}, err
		}
		var in struct {
			Offers []struct {
				Current string `json:"current"`
			} `json:"offers"`
		}
		if err := json.Unmarshal(b, &in); err != nil || len(in.Offers) == 0 {
			return Newest{}, errors.New("WordPress.org names no newest WordPress")
		}
		return newestOf(in.Offers[0].Current), nil
	}
	q := url.Values{"action": {string(i.Kind) + "_information"}, "request[slug]": {i.Slug}, "request[fields][sections]": {"0"}, "request[fields][versions]": {"0"}, "request[fields][ratings]": {"0"}}
	b, err := h.fetch(ctx, "https://api.wordpress.org/"+string(i.Kind)+"s/info/1.2/?"+q.Encode(), 1<<20)
	if err != nil && !errors.Is(err, scan.ErrUnknown) {
		return Newest{}, err
	}
	var in struct {
		Version any    `json:"version"`
		Closed  bool   `json:"closed"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return Newest{}, err
	}
	if in.Closed {
		return Newest{Gone: true, Unsafe: in.Reason == "security-issue"}, nil
	}
	version, _ := in.Version.(string)
	return newestOf(version), nil
}

func newestOf(version string) Newest {
	if !(scan.Item{Kind: scan.Plugin, Slug: "x", Version: version}).Valid() {
		return Newest{}
	}
	return Newest{Version: version}
}

// Original gets one file of a WordPress as its makers published it, and checks it against
// their list. What came with WordPress may be in its own archive alone.
func (h *Host) Original(ctx context.Context, all []scan.WordPress, file string) (scan.Item, []byte, error) {
	i, name, ok := scan.Locate(all, file)
	if !ok {
		return i, nil, scan.ErrUnknown
	}
	from := i
	if !h.Has(i) {
		if from, name, ok = scan.LocateCore(all, file); !ok || !h.Has(from) {
			return i, nil, scan.ErrUnknown
		}
	}
	b, err := h.original(ctx, from, name)
	return i, b, err
}

func (h *Host) original(ctx context.Context, i scan.Item, name string) ([]byte, error) {
	f, err := os.Open(h.listFile(i))
	if err != nil {
		return nil, err
	}
	list, err := scan.ReadOriginal(f)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	b, err := h.fetch(ctx, archiveURL(i), maxArchive)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := scan.FromArchive(&out, bytes.NewReader(b), int64(len(b)), name, maxList); err != nil {
		return nil, err
	}
	if !list.Is(name, out.Bytes()) {
		return nil, errors.New("the makers' archive has another file than their list")
	}
	return out.Bytes(), nil
}

// Tidy deletes the lists that nobody needed for long.
func (h *Host) Tidy() error {
	files, err := os.ReadDir(h.dir(originalsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range files {
		keep := listsFor
		if strings.HasSuffix(f.Name(), ".unknown") {
			keep = unknownFor
		}
		if fi, err := f.Info(); err == nil && h.Now().Sub(fi.ModTime()) > keep {
			errs = append(errs, os.Remove(h.dir(originalsDir, f.Name())))
		}
	}
	return errors.Join(errs...)
}

func writeFile(name string, b []byte, mode fs.FileMode) error {
	if err := os.WriteFile(name+".new", b, mode); err != nil {
		return err
	}
	if err := os.Chmod(name+".new", mode); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}
