// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/tried"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What people hear in the morning of the updates that were tried while they slept (ADR-0088, decision 8).

// tellOfNight writes one email to those who look after a customer's sites, about all of them.
func (s *Service) tellOfNight(ctx context.Context) error {
	now := s.cfg.Now()
	if h := now.In(s.location()).Hour(); s.cfg.News == nil || h < morning {
		return nil
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		rows, err := q.TriesToTell(ctx, false)
		if err != nil {
			return err
		}
		var told []uuid.UUID
		for i := 0; i < len(rows); {
			j := i
			for j < len(rows) && sameID(rows[i].CustomerID, rows[j].CustomerID) {
				told = append(told, rows[j].ID)
				j++
			}
			if subject, text := s.nightNews(rows[i:j]); text != "" {
				// If nobody wants to hear of it, it is told all the same: the site's page has it.
				if _, err := s.cfg.News(ctx, tx, q, rows[i].CustomerID, subject, text); err != nil {
					return err
				}
			}
			i = j
		}
		if len(told) == 0 {
			return nil
		}
		return q.SetTriesTold(ctx, db.SetTriesToldParams{Ids: told, Now: now})
	})
}

func sameID(a, b *uuid.UUID) bool { return a == b || a != nil && b != nil && *a == *b }

// nightNews is the email about some tries.
func (s *Service) nightNews(rows []db.TriesToTellRow) (subject, text string) {
	var b strings.Builder
	done, waits := 0, 0
	for _, t := range rows {
		said := tryNews(t.Outcome, t.Message, tried.Of(t.Tried))
		if said == "" {
			continue
		}
		switch {
		case t.Outcome != tryUpdated:
			waits++
		default:
			done++
		}
		fmt.Fprintf(&b, "%s (%s)\n%s%s/panel/projects/%s/sites/%s\n\n", t.SiteName, t.ProjectName, said, s.cfg.PanelURL, t.ProjectID, t.SiteName)
	}
	if b.Len() == 0 {
		return "", ""
	}
	switch {
	case done > 0 && waits > 0:
		subject = fmt.Sprintf("WordPress updates last night: %s updated, %s not", sitesText(done), sitesText(waits))
	case done > 0:
		subject = "WordPress updates last night: " + sitesText(done) + " updated"
	default:
		subject = "WordPress updates last night: " + sitesText(waits) + " stayed as it was"
		if waits > 1 {
			subject = "WordPress updates last night: " + sitesText(waits) + " stayed as they were"
		}
	}
	return subject, "Updates of these sites were tried on a copy first, and made where nothing was worse.\n\n" + b.String() +
		"You turned this on for these sites. The page of each site has the details, and the way back for seven days."
}

func sitesText(n int) string {
	if n == 1 {
		return "one site"
	}
	return fmt.Sprintf("%d sites", n)
}

// tryNews says in some lines what came of a try; "" if that is no news.
func tryNews(outcome, message string, all *agentv1.WordPressTried) string {
	var made, out []string
	for _, u := range all.GetUpdates() {
		name := cmp.Or(u.GetTitle(), u.GetName())
		switch u.GetState() {
		case tried.Good:
			made = append(made, name+" "+u.GetFrom()+" to "+u.GetTo())
		case tried.IsWorse:
			out = append(out, "Not made: "+name+" "+u.GetTo()+". With it, "+tried.Worse(u)+".\n")
		case tried.Failed:
			out = append(out, "Not made: "+name+" "+u.GetTo()+". "+cmp.Or(u.GetProblem(), "It could not be updated.")+"\n")
		}
	}
	switch outcome {
	case tryUpdated:
		return "Updated: " + strings.Join(made, ", ") + "\n" + strings.Join(out, "")
	case tryHeld:
		return strings.Join(out, "")
	case tryPutBack:
		return "All was well on the copy, but not on the site, so it is back as it was. " + message + "\n"
	case tryFailed:
		return "The updates could not be tried. " + message + "\n"
	}
	return ""
}
