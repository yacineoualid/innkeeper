// SPDX-License-Identifier: AGPL-3.0-only

package mailreport

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Dir is where ik-mail keeps reports: a folder for each domain, and a file for each
// report.
const Dir = "/var/lib/innkeeper-mail/reports"

const (
	// Kept is for how long.
	Kept = 30 * 24 * time.Hour
	// maxReports is how many a domain may have, and maxFile how large the file of one
	// may be.
	maxReports = 600
	maxFile    = 256 << 10
)

// Full says that a domain has as many reports as are kept.
var Full = errors.New("the domain has as many reports as are kept") //nolint:revive,staticcheck // it reads better as mailreport.Full

// Save keeps a report. One that is there already is written once more. The caller
// made sure that the domain is one of the server's.
func Save(dir string, r *Report, now time.Time) error {
	if r.Domain == "" || strings.ContainsAny(r.Domain, "/\x00") || strings.HasPrefix(r.Domain, ".") {
		return fmt.Errorf("%q is no domain", r.Domain)
	}
	if r.End.Before(now.Add(-Kept)) || r.Begin.After(now.Add(24*time.Hour)) {
		return errors.New("it is about another time")
	}
	own := filepath.Join(dir, r.Domain)
	for _, d := range []string{dir, own} {
		if err := folder(d); err != nil {
			return err
		}
	}
	kept, err := clean(own, now)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(r.From + "\x00" + r.ID + "\x00" + r.Begin.Format(time.RFC3339)))
	name := hex.EncodeToString(sum[:16]) + ".json"
	if kept >= maxReports && !exists(filepath.Join(own, name)) {
		return Full
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(b) > maxFile {
		return errors.New("it is too long")
	}
	f, err := os.CreateTemp(own, ".new-")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), filepath.Join(own, name))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// folder makes a folder, whatever the process's umask is: ik-mail's is for sockets.
func folder(path string) error {
	err := os.Mkdir(path, 0o750)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Chmod(path, 0o750)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// clean removes what is too old, and says how many reports are left.
func clean(own string, now time.Time) (int, error) {
	list, err := os.ReadDir(own)
	if err != nil {
		return 0, err
	}
	left := 0
	for _, e := range list {
		if i, err := e.Info(); err == nil && now.Sub(i.ModTime()) > Kept {
			_ = os.Remove(filepath.Join(own, e.Name()))
		} else if strings.HasSuffix(e.Name(), ".json") {
			left++
		}
	}
	return left, nil
}

// Forget removes a domain's reports.
func Forget(dir, domain string) error {
	if domain == "" || strings.ContainsAny(domain, "/\x00") || strings.HasPrefix(domain, ".") {
		return fmt.Errorf("%q is no domain", domain)
	}
	return os.RemoveAll(filepath.Join(dir, domain))
}

// Summary is what the reports about a domain say together.
type Summary struct {
	// Since and Until are zero if there is none.
	Since, Until time.Time
	Reporters    []string
	Rows         []Row
	Connections  uint64
	Failed       uint64
	Failures     []string
}

const (
	maxSources   = 100
	maxReporters = 20
)

// Load sums a domain's reports up. The files are another user's, so that nothing in
// them is taken for granted.
func Load(dir, domain string, now time.Time) (Summary, error) {
	var s Summary
	root, err := os.OpenRoot(filepath.Join(dir, domain))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer func() { _ = root.Close() }()
	list, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return s, err
	}
	var rows []Row
	from, why := map[string]int{}, map[string]int{}
	for _, e := range list[:min(len(list), 2*maxReports)] {
		i, err := e.Info()
		if err != nil || !i.Mode().IsRegular() || i.Size() > maxFile || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, err := root.ReadFile(e.Name())
		if err != nil {
			continue
		}
		var r Report
		if json.Unmarshal(b, &r) != nil || r.Domain != domain || r.End.Before(now.Add(-Kept)) {
			continue
		}
		if s.Since.IsZero() || r.Begin.Before(s.Since) {
			s.Since = r.Begin
		}
		if r.End.After(s.Until) {
			s.Until = r.End
		}
		from[word(r.From)]++
		rows = append(rows, r.Rows[:min(len(r.Rows), maxRows)]...)
		s.Connections += r.Connections
		s.Failed += r.Failed
		for _, f := range r.Failures {
			why[word(f)]++
		}
	}
	s.Rows = sum(slices.DeleteFunc(rows, func(r Row) bool { return r.Address == netip.Addr{} }), maxSources)
	s.Reporters, s.Failures = often(from, maxReporters), often(why, maxFailures)
	return s, nil
}

// often returns what there is, the most frequent first.
func often(n map[string]int, most int) []string {
	var out []string
	for k := range n {
		if k != "" {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(n[b]-n[a], strings.Compare(a, b)) })
	return out[:min(len(out), most)]
}
