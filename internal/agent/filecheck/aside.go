// SPDX-License-Identifier: AGPL-3.0-only

package filecheck

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// asideDir is where files are that were set aside: root's, outside of the homes and of
	// what the service sees.
	asideDir = "var/lib/innkeeper/aside"
	// AsideFor is how long they are kept.
	AsideFor = 90 * 24 * time.Hour
	// MaxAside is how many a project may have, and MaxAsideSize how large one may be.
	MaxAside     = 1000
	MaxAsideSize = 256 << 20
)

// Aside is a file that was set aside.
type Aside struct {
	ID string `json:"id"`
	// Path is below the home.
	Path   string      `json:"path"`
	SHA256 string      `json:"sha256"`
	Size   int64       `json:"size"`
	Mode   fs.FileMode `json:"mode"`
	At     time.Time   `json:"at"`
}

// ErrFull says that a project has as many files aside as it may.
var ErrFull = fmt.Errorf("the project has %d files set aside already", MaxAside)

var accounts = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

func (h *Host) aside(acct string, names ...string) string {
	return filepath.Join(append([]string{h.Root, asideDir, acct}, names...)...)
}

// Asides are the files of an account that were set aside, newest first.
func (h *Host) Asides(acct string) ([]Aside, error) {
	if !accounts.MatchString(acct) {
		return nil, errors.New("the account's name is not valid")
	}
	files, err := os.ReadDir(h.aside(acct))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Aside
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok {
			continue
		}
		a, err := h.readAside(acct, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Aside) int { return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Path, b.Path)) })
	return out, nil
}

func (h *Host) readAside(acct, id string) (Aside, error) {
	var a Aside
	b, err := os.ReadFile(h.aside(acct, id+".json"))
	if err == nil {
		err = json.Unmarshal(b, &a)
	}
	if err != nil {
		return Aside{}, fmt.Errorf("read what was set aside: %w", err)
	}
	return a, nil
}

// Keep keeps a file, which read writes. It is not in the project's reach any more, and
// belongs to root without any right to run it.
func (h *Host) Keep(acct string, a Aside, read func(io.Writer) error) (Aside, error) {
	have, err := h.Asides(acct)
	if err != nil {
		return Aside{}, err
	}
	if len(have) >= MaxAside {
		return Aside{}, ErrFull
	}
	if err := os.MkdirAll(h.aside(acct), 0o700); err != nil {
		return Aside{}, err
	}
	a.ID, a.At = uuid.NewString(), h.Now().UTC().Truncate(time.Second)
	name := h.aside(acct, a.ID)
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // an account and an ID that were checked
	if err != nil {
		return Aside{}, err
	}
	err = errors.Join(read(f), f.Sync(), f.Close())
	if err == nil {
		var b []byte
		if b, err = json.Marshal(a); err == nil {
			err = writeFile(name+".json", b, 0o600)
		}
	}
	if err != nil {
		_ = os.Remove(name)
		return Aside{}, err
	}
	return a, nil
}

// Kept opens a file that was set aside.
func (h *Host) Kept(acct, id string) (Aside, *os.File, error) {
	if u, err := uuid.Parse(id); err != nil || u.String() != id || !accounts.MatchString(acct) {
		return Aside{}, nil, fs.ErrNotExist
	}
	a, err := h.readAside(acct, id)
	if err != nil {
		return Aside{}, nil, err
	}
	f, err := os.Open(h.aside(acct, id))
	return a, f, err
}

// Drop deletes one that was set aside.
func (h *Host) Drop(acct, id string) error {
	return errors.Join(os.Remove(h.aside(acct, id+".json")), os.Remove(h.aside(acct, id)))
}

// TidyAside deletes the files that were kept long enough.
func (h *Host) TidyAside(acct string) error {
	all, err := h.Asides(acct)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range all {
		if h.Now().Sub(a.At) >= AsideFor {
			errs = append(errs, h.Drop(acct, a.ID))
		}
	}
	return errors.Join(errs...)
}

// Forget deletes all that is kept about an account.
func (h *Host) Forget(acct string) error {
	if !accounts.MatchString(acct) {
		return errors.New("the account's name is not valid")
	}
	return errors.Join(os.RemoveAll(h.aside(acct)), os.RemoveAll(h.dir(acct)))
}
