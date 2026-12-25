// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The watchdog outside the installation (ADR-0029, decision 8).

// maxWatchdog is the longest address.
const maxWatchdog = 500

// cleanWatchdog checks the watchdog's address; empty is none.
func cleanWatchdog(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.Fragment != "" || len(s) > maxWatchdog {
		return "", fieldError("watchdog_url", "enter the whole address that the watchdog gave you, such as https://hc-ping.com/…")
	}
	return s, nil
}

// WatchdogURL returns the watchdog's address from the stored answers, or empty.
func WatchdogURL(ctx context.Context, q *db.Queries) (string, error) {
	row, err := q.GetInstallation(ctx)
	if err != nil {
		return "", fmt.Errorf("read the setup answers: %w", err)
	}
	a, err := readAnswers(row.Answers)
	if err != nil {
		return "", fmt.Errorf("read the setup answers: %w", err)
	}
	return a.GetWatchdogUrl(), nil
}

// tryWatchdog calls the watchdog in new answers once, if it is another one: a
// wrong address would only be noticed on the day that it is needed.
func (s *Service) tryWatchdog(ctx context.Context, a *setupv1.SetupAnswers) error {
	if s.cfg.TryWatchdog == nil || a.GetWatchdogUrl() == "" {
		return nil
	}
	old, err := WatchdogURL(ctx, s.store.Queries())
	if err != nil || old == a.GetWatchdogUrl() {
		return err
	}
	if problem := s.cfg.TryWatchdog(ctx, a.GetWatchdogUrl()); problem != "" {
		return fieldError("watchdog_url", "the watchdog could not be called: %s", problem)
	}
	return nil
}
