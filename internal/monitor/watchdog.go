// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// callEvery is how often the watchdog is called.
const callEvery = time.Minute

// callWatchdog calls the address of the watchdog in the settings, if there is
// one (ADR-0029, decision 8). It is called only after the rules were looked at,
// so the calls stop when the database does, too.
func (s *Service) callWatchdog(ctx context.Context) error {
	q := s.store.Queries()
	address, err := setup.WatchdogURL(ctx, q)
	if err != nil || address == "" {
		return err
	}
	problem := CallWatchdog(ctx, address)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if problem == "" {
		return q.SetWatchdogCalled(ctx, s.cfg.Now())
	}
	s.log.WarnContext(ctx, "the watchdog could not be called", "problem", problem)
	return q.SetWatchdogFailed(ctx, problem)
}

// CallWatchdog calls a watchdog once, and returns what went wrong, for people.
// What it answers is not read.
func CallWatchdog(ctx context.Context, address string) string {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "the address cannot be used"
	}
	req.Header.Set("User-Agent", "Innkeeper/"+version.Version)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address, which is a secret of a kind
		}
		var ne net.Error
		var dns *net.DNSError
		switch {
		case errors.As(err, &dns):
			return "its name could not be looked up"
		case errors.As(err, &ne) && ne.Timeout():
			return "it did not answer within 15 seconds"
		}
		return "it could not be reached: " + plain(err.Error())
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return ""
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Sprintf("it sends its callers to another address (%d): enter that one", resp.StatusCode)
	}
	return fmt.Sprintf("it answered %d", resp.StatusCode)
}
