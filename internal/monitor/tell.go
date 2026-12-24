// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	topicAlerts = "alerts"
	// settle is how long to wait after something began or ended, so that what
	// happens together is told together.
	settle = 30 * time.Second
	// tellEvery is the least time between two emails, and remindEvery is how
	// often one says again what lasts. That is a little less than a day, so that
	// it does not move on by an hour each day.
	tellEvery   = 5 * time.Minute
	remindEvery = 23 * time.Hour
	// Something that comes and goes is told maxLately times a day. After that,
	// it has to last for lastingLong. A project could keep people busy with a
	// site that breaks every few minutes.
	maxLately   = 3
	lastingLong = time.Hour
	// maxTold is how many alerts an email has of each kind of news.
	maxTold = 50
)

// news is what an email about alerts has.
type news struct{ begun, still, over []db.AlertsToTellRow }

// tell writes to those who run the installation about what began, got worse, or
// is over, and once a day about what lasts (ADR-0029, decision 7).
func (s *Service) tell(ctx context.Context) error {
	if s.cfg.Notify == nil {
		return nil
	}
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.LockNotice(ctx, topicAlerts)
		if err != nil {
			return err
		}
		if n.ToldAt != nil && now.Sub(*n.ToldAt) < tellEvery {
			return nil
		}
		rows, err := q.AlertsToTell(ctx, now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		all, lasting, ids := news{}, []db.AlertsToTellRow{}, []uuid.UUID{}
		remind := false
		for _, a := range rows {
			switch {
			case a.EndedAt != nil:
				if now.Sub(*a.EndedAt) >= settle {
					all.over = append(all.over, a)
				}
			case a.ToldAt == nil && a.Lately >= maxLately && now.Sub(a.BeganAt) < lastingLong:
			case a.ToldAt == nil || a.Grave && !a.ToldGrave:
				if now.Sub(a.BeganAt) >= settle {
					all.begun = append(all.begun, a)
				}
			default:
				lasting = append(lasting, a)
				remind = remind || now.Sub(*a.ToldAt) >= remindEvery
			}
		}
		if len(all.begun) == 0 && len(all.over) == 0 && !remind {
			return nil
		}
		// Whoever reads one email knows all that is wrong.
		all.still = lasting
		for _, list := range [][]db.AlertsToTellRow{all.begun, all.over} {
			for _, a := range list {
				ids = append(ids, a.ID)
			}
		}
		if remind {
			for _, a := range lasting {
				ids = append(ids, a.ID)
			}
		}
		subject, text := s.write(all)
		sent, err := s.cfg.Notify(ctx, tx, q, subject, text)
		if err != nil || !sent {
			return err // without a relay, it is told once there is one
		}
		if err := q.SetAlertsTold(ctx, db.SetAlertsToldParams{Ids: ids, Now: now}); err != nil {
			return err
		}
		return q.SetNotice(ctx, db.SetNoticeParams{Topic: topicAlerts, Open: len(all.begun)+len(all.still) > 0, ToldAt: &now})
	})
}

// write writes an email.
func (s *Service) write(n news) (subject, text string) {
	first := func(list []db.AlertsToTellRow, more string) string {
		line := sentence(list[0].Summary)
		line = strings.TrimSuffix(line, ".")
		if len(list) > 1 {
			line = fmt.Sprintf("%s, and %d more %s", line, len(list)-1, more)
		}
		return line
	}
	switch {
	case len(n.begun) > 0:
		subject = first(n.begun, "problems")
	case len(n.over) > 0 && len(n.still) == 0:
		subject = "All is well again: " + short(n.over)
	case len(n.over) > 0:
		subject = "Over: " + short(n.over)
	default:
		subject = "Still: " + first(n.still, "problems")
	}
	var b strings.Builder
	section := func(title string, list []db.AlertsToTellRow, end bool) {
		if len(list) == 0 {
			return
		}
		b.WriteString(title + "\n\n")
		for i, a := range list {
			if i == maxTold {
				fmt.Fprintf(&b, "- and %d more\n", len(list)-i)
				break
			}
			b.WriteString("- " + sentence(a.Summary))
			if end {
				fmt.Fprintf(&b, " This was so from %s to %s.", s.when(a.BeganAt), s.when(*a.EndedAt))
			} else {
				fmt.Fprintf(&b, " Since %s.", s.when(a.BeganAt))
			}
			b.WriteString("\n  " + s.link(a) + "\n")
		}
		b.WriteString("\n")
	}
	section("Something is wrong:", n.begun, false)
	section("Over:", n.over, true)
	section("Still wrong:", n.still, false)
	b.WriteString("What to do: " + guide + "\n\nWhile something lasts, you get one email a day, and another one when it is over.\n" +
		"You get this email as an owner or a system administrator of Innkeeper at " + s.cfg.PublicURL + ".\n")
	return subject, b.String()
}

// guide says what each alert means, and what to do.
const guide = "https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/monitoring.md#alerts"

// short names what a list of alerts is about, for a subject.
func short(list []db.AlertsToTellRow) string {
	a := list[0]
	name := a.Subject
	switch a.Kind {
	case kindDisk:
		name = "the disk " + a.Subject + " of " + a.Server
	case kindService, kindServer:
		name = a.Server
	case kindProject:
		name = "the project " + a.Subject
	}
	if len(list) > 1 {
		name = fmt.Sprintf("%s and %d more", name, len(list)-1)
	}
	return name
}

func (s *Service) link(a db.AlertsToTellRow) string {
	if a.ProjectID != nil {
		link := s.cfg.PublicURL + "/panel/projects/" + a.ProjectID.String()
		if a.SiteID != nil {
			link += "/sites"
		}
		return link
	}
	return s.cfg.PublicURL + "/console/servers/" + a.NodeID.String()
}
