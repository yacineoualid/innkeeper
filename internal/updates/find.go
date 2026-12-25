// SPDX-License-Identifier: AGPL-3.0-only

package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/updates/release"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// maxList is more than a list of releases has.
const maxList = 8 << 20

// problem is why there was no answer, in words for people.
type problem struct {
	text  string
	cause error
}

func (p *problem) Error() string { return p.text }
func (p *problem) Unwrap() error { return p.cause }

// listed is a release as GitHub lists it.
type listed struct {
	Tag       string    `json:"tag_name"`
	Draft     bool      `json:"draft"`
	Published time.Time `json:"published_at"`
}

// find returns the newest release that this installation should hear of; nil if
// it has the newest. A pre-release hears of pre-releases, and a stable version
// does not (ADR-0033, decision 2).
func (s *Service) find(ctx context.Context) (*release.Release, error) {
	body, err := s.get(ctx, s.cfg.API, maxList)
	if err != nil {
		return nil, err
	}
	var all []listed
	if err := json.Unmarshal(body, &all); err != nil {
		return nil, &problem{"GitHub's answer could not be read", err}
	}
	best, at := "", time.Time{}
	for _, l := range all {
		v, ok := strings.CutPrefix(l.Tag, "v")
		if !ok || l.Draft || !version.Valid(v) || version.PreRelease(v) && !version.PreRelease(s.cfg.Version) {
			continue
		}
		if newerThan(v, s.cfg.Version) && (best == "" || newerThan(v, best)) {
			best, at = v, l.Published
		}
	}
	if best == "" {
		return nil, nil
	}
	body, err = s.get(ctx, s.cfg.Downloads+"/v"+best+"/"+release.File, release.MaxBytes+1)
	if errors.Is(err, errNotThere) {
		// The first releases do not have it.
		r := &release.Release{Version: best}
		if !at.IsZero() {
			r.Date = at.UTC().Format(time.DateOnly)
		}
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := release.Parse(body, best)
	if err != nil {
		return nil, &problem{"what the release " + best + " says of itself could not be read", err}
	}
	return &r, nil
}

var errNotThere = errors.New("not there")

// get loads something small.
func (s *Service) get(ctx context.Context, address string, most int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, &problem{"the address for releases cannot be used", err}
	}
	// GitHub wants a name of the program, and gets no more than that.
	req.Header.Set("User-Agent", "Innkeeper")
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return nil, &problem{notReached(req.URL.Hostname(), err), err}
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, &problem{"GitHub does not have " + req.URL.Path, errNotThere}
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-Ratelimit-Remaining") == "0":
		return nil, &problem{"GitHub takes no more questions from this server's address for now", errors.New(resp.Status)}
	case resp.StatusCode != http.StatusOK:
		return nil, &problem{fmt.Sprintf("GitHub answered %d", resp.StatusCode), errors.New(resp.Status)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, most))
	if err != nil {
		return nil, &problem{notReached(req.URL.Hostname(), err), err}
	}
	return body, nil
}

// notReached says why a server gave no answer.
func notReached(host string, err error) string {
	var ne net.Error
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns):
		return "the name " + host + " could not be looked up"
	case errors.As(err, &ne) && ne.Timeout():
		return host + " did not answer in time"
	}
	return host + " could not be reached"
}
