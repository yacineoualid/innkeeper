// SPDX-License-Identifier: AGPL-3.0-only

// Package keeper keeps the list of known holes in WordPress up to date (ADR-0089). Every three hours the control plane
// loads the whole list, if it has changed. So nobody learns what the sites here have: that is compared here.
package keeper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/updates/release"
)

const (
	// lookEvery is how often the list is asked for, and againAfter how long after an answer that could not be used.
	lookEvery  = 3 * time.Hour
	againAfter = 30 * time.Minute
	// tick is how often it is seen whether it is time.
	tick = 5 * time.Minute
	// OldAfter is when a list is too old to go without a word.
	OldAfter = 3 * 24 * time.Hour
	// ahead is by how much the clocks of two machines may differ.
	ahead = 24 * time.Hour

	// Address is where the list is.
	Address = "https://raw.githubusercontent.com/" + release.Repository + "/lists"
	// Checker is the program that checks signatures, as it alone has the library for it.
	Checker = "/usr/libexec/innkeeper/ik-update"
)

// Config configures the keeper.
type Config struct {
	// Address is a folder with the list and its signature; empty for Innkeeper's.
	Address string
	// Dir is a folder of the control plane's own, where they lie while they are checked.
	Dir string
	// Check returns nil if the files in a folder, by their names in package holes, are signed by those who make the
	// list; nil for Signed.
	Check func(ctx context.Context, dir string) error
	// Client asks; nil means one with a limit of its own.
	Client *http.Client
	// Now is the clock.
	Now func() time.Time
	// Changed is called after there is another list.
	Changed func()
}

// Keeper keeps the list.
type Keeper struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger

	// looking is held by whoever asks for the list.
	looking sync.Mutex

	mu   sync.Mutex
	list *holes.List
}

// New returns a keeper.
func New(st *store.Store, cfg Config, log *slog.Logger) *Keeper {
	if cfg.Address == "" {
		cfg.Address = Address
	}
	if cfg.Check == nil {
		cfg.Check = Signed
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 5 * time.Minute}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Keeper{store: st, cfg: cfg, log: log}
}

func (k *Keeper) now() time.Time { return k.cfg.Now().UTC().Truncate(time.Microsecond) }

// Run asks for the list again and again, until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	// Not all installations at once.
	wait := time.Minute + rand.N(9*time.Minute) //nolint:gosec // no secret
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = tick
		if err := k.Turn(ctx); err != nil && ctx.Err() == nil {
			k.log.ErrorContext(ctx, "look for known holes", "error", err)
		}
	}
}

// Turn asks for the list if it is time to. Who does not want this control plane to ask for releases does not want it
// to ask for this either.
func (k *Keeper) Turn(ctx context.Context) error {
	u, err := k.store.Queries().GetUpdates(ctx)
	if err != nil || !u.Daily {
		return err
	}
	h, err := k.store.Queries().GetKnownHoles(ctx)
	if err != nil {
		return err
	}
	every := lookEvery
	if h.Problem != "" {
		every = againAfter
	}
	if h.AskedAt != nil && k.now().Sub(*h.AskedAt).Abs() < every {
		return nil
	}
	return k.Look(ctx)
}

// problem is why there is no list that can be used, in words for people.
type problem struct {
	text  string
	cause error
}

func (p *problem) Error() string { return p.text }
func (p *problem) Unwrap() error { return p.cause }

// Look asks for the list now, and writes down what came of it.
func (k *Keeper) Look(ctx context.Context) error {
	k.looking.Lock()
	defer k.looking.Unlock()
	h, err := k.store.Queries().GetKnownHoles(ctx)
	if err != nil {
		return err
	}
	l, packed, etag, err := k.load(ctx, h)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var why *problem
	switch {
	case errors.As(err, &why):
		k.log.WarnContext(ctx, "could not get the list of known holes", "problem", why.text, "error", why.cause)
		return k.store.Queries().SetKnownHolesFailed(ctx, db.SetKnownHolesFailedParams{Now: k.now(), Problem: why.text})
	case err != nil:
		return err
	case l == nil:
		return k.store.Queries().SetKnownHolesLooked(ctx, k.now())
	}
	n, err := k.store.Queries().SetKnownHoles(ctx, db.SetKnownHolesParams{Now: k.now(), Etag: etag, MadeAt: l.Made, List: packed})
	if err != nil || n == 0 {
		return err
	}
	k.mu.Lock()
	k.list = l
	k.mu.Unlock()
	k.log.InfoContext(ctx, "there is a new list of known holes", "made", l.Made, "holes", l.Count())
	if k.cfg.Changed != nil {
		k.cfg.Changed()
	}
	return nil
}

// load gets the list and checks it; nil if it has not changed.
func (k *Keeper) load(ctx context.Context, h db.GetKnownHolesRow) (*holes.List, []byte, string, error) {
	etag := h.Etag
	if h.MadeAt == nil {
		etag = ""
	}
	packed, now, err := k.get(ctx, holes.File, etag, holes.MaxPacked)
	if err != nil || packed == nil {
		return nil, nil, "", err
	}
	bundle, _, err := k.get(ctx, holes.Signature, "", 1<<20)
	if err != nil {
		return nil, nil, "", err
	}
	if err := k.check(ctx, packed, bundle); err != nil {
		return nil, nil, "", err
	}
	// Only now is anything in it looked at.
	l, err := holes.Read(packed)
	switch {
	case errors.Is(err, holes.ErrFormat):
		return nil, nil, "", &problem{"The list of known holes is in a form that this version does not know. Update Innkeeper", err}
	case err != nil:
		return nil, nil, "", &problem{"The list of known holes cannot be read", err}
	case l.Made.After(k.now().Add(ahead)):
		return nil, nil, "", &problem{"The list of known holes says that it was made in the future. Is this server's clock right?", nil}
	case h.MadeAt != nil && l.Made.Before(*h.MadeAt):
		return nil, nil, "", &problem{"The list of known holes that is given out is older than the one that is here", nil}
	}
	return l, packed, now, nil
}

// check has the signature checked, in files of the control plane's own.
func (k *Keeper) check(ctx context.Context, packed, bundle []byte) error {
	dir := filepath.Join(k.cfg.Dir, "holes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for name, b := range map[string][]byte{holes.File: packed, holes.Signature: bundle} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			return err
		}
		defer func() { _ = os.Remove(filepath.Join(dir, name)) }()
	}
	if err := k.cfg.Check(ctx, dir); err != nil {
		return &problem{"The list of known holes has no signature of those who make it, and is not used", err}
	}
	return nil
}

// Signed asks ik-update whether the list in a folder is signed.
func Signed(ctx context.Context, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, Checker, "verify-holes", dir).CombinedOutput() //nolint:gosec // our own program and folder
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out[:min(len(out), 2000)])))
	}
	return nil
}

// get loads one of the two; nil if it is the one of an etag.
func (k *Keeper) get(ctx context.Context, name, etag string, most int64) (body []byte, now string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(k.cfg.Address, "/")+"/"+name, nil)
	if err != nil {
		return nil, "", &problem{"The address for the list of known holes cannot be used", err}
	}
	// Nothing is in the question about the installation.
	req.Header.Set("User-Agent", "Innkeeper")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	host := req.URL.Hostname()
	resp, err := k.cfg.Client.Do(req)
	if err != nil {
		return nil, "", &problem{notReached(host, err), err}
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotModified && etag != "":
		return nil, etag, nil
	case resp.StatusCode == http.StatusNotFound:
		return nil, "", &problem{"There is no list of known holes yet", errors.New(resp.Status)}
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, "", &problem{host + " takes no more questions from this server's address for now", errors.New(resp.Status)}
	case resp.StatusCode != http.StatusOK:
		return nil, "", &problem{fmt.Sprintf("%s answered %d to the question for the list of known holes", host, resp.StatusCode), errors.New(resp.Status)}
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, "", &problem{notReached(host, err), err}
	}
	if int64(len(body)) > most {
		return nil, "", &problem{"The list of known holes is too large", nil}
	}
	return body, resp.Header.Get("ETag"), nil
}

// notReached says why a server gave no answer.
func notReached(host string, err error) string {
	var ne net.Error
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns):
		return "The name " + host + " could not be looked up"
	case errors.As(err, &ne) && ne.Timeout():
		return host + " did not answer in time"
	}
	return host + " could not be reached"
}

// List returns the newest list; nil if there never was one.
func (k *Keeper) List(ctx context.Context) (*holes.List, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.list != nil {
		return k.list, nil
	}
	row, err := k.store.Queries().GetKnownHolesList(ctx)
	if err != nil || row.MadeAt == nil {
		return nil, err
	}
	l, err := holes.Read(row.List)
	if errors.Is(err, holes.ErrFormat) {
		return nil, nil // of a newer version, before somebody went back to this one
	}
	if err != nil {
		return nil, err
	}
	k.list = l
	return l, nil
}

// State is how the list is.
type State struct {
	// Made is when it was made; zero if there is none.
	Made time.Time
	// Problem is why there is no newer one; empty if nothing is wrong.
	Problem string
	// Old says that it is so old that holes may be missing.
	Old bool
}

// State returns how the list is.
func (k *Keeper) State(ctx context.Context) (State, error) {
	h, err := k.store.Queries().GetKnownHoles(ctx)
	if err != nil {
		return State{}, err
	}
	s := State{Problem: h.Problem}
	if h.MadeAt != nil {
		s.Made, s.Old = *h.MadeAt, k.now().Sub(*h.MadeAt) > OldAfter
	}
	return s, nil
}
