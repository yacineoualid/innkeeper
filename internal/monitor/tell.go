// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/notices"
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

// kinds are what people choose to hear about; all else is about servers.
var kinds = map[string]notices.Kind{kindSite: notices.Sites, kindCertificate: notices.Sites, kindProject: notices.Space, kindLimit: notices.Limits, kindDNSSEC: notices.Sites, kindMail: notices.Mail, kindFiles: notices.Sites, kindBusy: notices.Limits}

func kindOf(a db.AlertsToTellRow) notices.Kind {
	if k, ok := kinds[a.Kind]; ok {
		return k
	}
	return notices.Servers
}

// news is what an email about alerts has.
type news struct{ begun, still, over []db.AlertsToTellRow }

// of returns the news that somebody wants, and what they are about.
func (n news) of(p notices.Person) (news, []notices.Kind) {
	var about []notices.Kind
	wanted := func(list []db.AlertsToTellRow) (out []db.AlertsToTellRow) {
		for _, a := range list {
			k := kindOf(a)
			if !p.Wants(k) {
				continue
			}
			out = append(out, a)
			if !slices.Contains(about, k) {
				about = append(about, k)
			}
		}
		return out
	}
	return news{begun: wanted(n.begun), still: wanted(n.still), over: wanted(n.over)}, about
}

// tell writes to people about what began, got worse, or is over, and once a day
// about what lasts (ADR-0029, decision 7): to the staff about servers and the
// host's own projects, and to each customer about theirs (ADR-0034,
// decision 20).
func (s *Service) tell(ctx context.Context) error {
	if s.cfg.Post == nil {
		return nil
	}
	audiences, err := s.store.Queries().AlertAudiences(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, customer := range audiences {
		errs = append(errs, s.tellThem(ctx, customer))
	}
	return errors.Join(errs...)
}

// tellThem writes to the staff, or to a customer.
func (s *Service) tellThem(ctx context.Context, customer *uuid.UUID) error {
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.AddNotice(ctx, db.AddNoticeParams{Topic: topicAlerts, CustomerID: customer}); err != nil {
			return err
		}
		n, err := q.LockNotice(ctx, db.LockNoticeParams{Topic: topicAlerts, CustomerID: customer})
		if err != nil {
			return err
		}
		if n.ToldAt != nil && now.Sub(*n.ToldAt) < tellEvery {
			return nil
		}
		rows, err := q.AlertsToTell(ctx, db.AlertsToTellParams{Since: now.Add(-24 * time.Hour), CustomerID: customer})
		if err != nil {
			return err
		}
		all, quiet := news{}, []uuid.UUID(nil)
		due := func(a db.AlertsToTellRow) bool { return now.Sub(*a.ToldAt) >= remindEvery }
		for _, a := range rows {
			switch {
			case a.EndedAt != nil && a.Kind == kindLimit:
				// That a limit did no harm for a day is no news.
				quiet = append(quiet, a.ID)
			case a.EndedAt != nil:
				if now.Sub(*a.EndedAt) >= settle {
					all.over = append(all.over, a)
				}
			case a.ToldAt == nil && a.Lately >= maxLately && now.Sub(a.BeganAt) < lastingLong:
			case a.ToldAt == nil || a.Grave && !a.ToldGrave:
				if now.Sub(a.BeganAt) >= settle {
					all.begun = append(all.begun, a)
				}
			case a.Kind == kindLimit && !due(a):
				// It happened, and does not last like the others.
			default:
				// Whoever reads one email knows all that is wrong.
				all.still = append(all.still, a)
			}
		}
		if len(quiet) > 0 {
			if err := q.SetAlertsTold(ctx, db.SetAlertsToldParams{Ids: quiet, Now: now}); err != nil {
				return err
			}
		}
		if len(all.begun) == 0 && len(all.over) == 0 && !slices.ContainsFunc(all.still, due) {
			return nil
		}
		people, err := s.cfg.Post.People(ctx, q, customer)
		if err != nil || len(people) == 0 && !slices.ContainsFunc(all.begun, forStaff) {
			return err // without a relay, it is told once there is one
		}
		status := ""
		if customer != nil && s.cfg.StatusURL != nil {
			if status, err = s.cfg.StatusURL(ctx, q); err != nil {
				return err
			}
		}
		told := map[uuid.UUID]bool{}
		if customer != nil {
			if err := s.tellStaff(ctx, tx, q, all.begun, told); err != nil {
				return err
			}
		}
		for _, p := range people {
			theirs, about := all.of(p)
			remind := slices.ContainsFunc(theirs.still, due)
			if len(theirs.begun) == 0 && len(theirs.over) == 0 && !remind {
				continue
			}
			subject, text := s.write(theirs, customer != nil, status)
			if err := s.cfg.Post.Write(ctx, tx, p, notices.Notice{Subject: subject, Text: text, Kinds: about}); err != nil {
				return err
			}
			for _, a := range theirs.begun {
				told[a.ID] = true
			}
			if remind {
				for _, a := range theirs.still {
					told[a.ID] = true
				}
			}
		}
		// What is over is no news for anybody who comes later. What is wrong
		// and nobody wants to hear of is, once somebody does.
		for _, a := range all.over {
			told[a.ID] = true
		}
		if len(told) == 0 {
			return nil
		}
		if err := q.SetAlertsTold(ctx, db.SetAlertsToldParams{Ids: slices.Collect(maps.Keys(told)), Now: now}); err != nil {
			return err
		}
		return q.SetNotice(ctx, db.SetNoticeParams{Topic: topicAlerts, CustomerID: customer, Open: len(all.begun)+len(all.still) > 0, ToldAt: &now})
	})
}

func forStaff(a db.AlertsToTellRow) bool { return a.Staff == staffToo }

// tellStaff writes to the staff about what a customer's project does to others: the server's
// good name is theirs (ADR-0038, decision 11; ADR-0052, decision 12).
func (s *Service) tellStaff(ctx context.Context, tx pgx.Tx, q *db.Queries, begun []db.AlertsToTellRow, told map[uuid.UUID]bool) error {
	all := news{}
	for _, a := range begun {
		if forStaff(a) {
			all.begun = append(all.begun, a)
		}
	}
	if len(all.begun) == 0 {
		return nil
	}
	staff, err := s.cfg.Post.People(ctx, q, nil)
	if err != nil {
		return err
	}
	for _, p := range staff {
		theirs, about := all.of(p)
		if len(theirs.begun) == 0 {
			continue
		}
		subject, text := s.write(theirs, false, "")
		if err := s.cfg.Post.Write(ctx, tx, p, notices.Notice{Subject: subject, Text: text, Kinds: about}); err != nil {
			return err
		}
		for _, a := range theirs.begun {
			told[a.ID] = true
		}
	}
	return nil
}

// write writes an email, to the staff or to a customer, who hears where the status page is if there is one.
func (s *Service) write(n news, customer bool, status string) (subject, text string) {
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
	if slices.ContainsFunc(slices.Concat(n.begun, n.still), func(a db.AlertsToTellRow) bool { return a.Kind == kindLimit }) {
		b.WriteString("What helps against a limit: the page cache of a site that is busy, a look at what the project's programs do, or a larger plan. " +
			"The project's overview shows what it uses.\n\n")
	}
	if slices.ContainsFunc(slices.Concat(n.begun, n.still), func(a db.AlertsToTellRow) bool { return a.Kind == kindDNSSEC }) {
		b.WriteString("What helps with a key (DNSSEC) that does not fit: the domain's page shows the DS record that the registrar should have. " +
			"Enter it there in place of the old one, or have the old one removed.\n\n")
	}
	if slices.ContainsFunc(slices.Concat(n.begun, n.still), func(a db.AlertsToTellRow) bool { return a.Kind == kindMail }) {
		b.WriteString("What helps when mail is stopped: the project's page Email says what was seen, with examples. Look for what sends it, such as a site that " +
			"somebody broke into, a form that robots fill in, or an old list of addresses. Give a mailbox new passwords. Then let it send again there. " +
			"Mail to it still arrives.\n\n")
	}
	if slices.ContainsFunc(slices.Concat(n.begun, n.still), func(a db.AlertsToTellRow) bool { return a.Kind == kindFiles }) {
		b.WriteString("What helps with files that look harmful: the project's page Security has them, with a button that sets each aside. A file that is gone closes " +
			"no hole, though. Update WordPress and all plugins, change the passwords, and look for administrators that nobody knows.\n\n")
	}
	if slices.ContainsFunc(slices.Concat(n.begun, n.still), func(a db.AlertsToTellRow) bool { return a.Kind == kindBusy }) {
		b.WriteString("What to look for when a new customer's project is so busy: open its page, and see what runs, and what is in its files. A site with many visitors " +
			"has them in its numbers. If somebody digs for coins, suspend the project. The customer does not hear of this alert.\n\n")
	}
	if slices.ContainsFunc(slices.Concat(n.begun, n.still), func(a db.AlertsToTellRow) bool { return a.Kind == kindMailList }) {
		b.WriteString("What helps when an address is on a list: first find out what sent the spam, or it is back on it soon. Then have the address taken off:")
		for _, l := range post.SenderLists {
			fmt.Fprintf(&b, "\n- %s: %s", l.Name, l.Link)
		}
		b.WriteString("\n\n")
	}
	if customer {
		if status != "" && len(n.begun)+len(n.still) > 0 {
			b.WriteString("Whether something is wrong with the server: " + status + "\n\n")
		}
		b.WriteString("If you do not know what to do, ask your host.")
	} else {
		b.WriteString("What to do: " + guide)
	}
	b.WriteString("\n\nWhile something lasts, you get one email a day, and another one when it is over.\n")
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
	case kindProject, kindLimit, kindFiles, kindBusy:
		name = "the project " + a.Subject
	case kindMailList:
		name = "the address " + a.Subject + " of " + a.Server
	}
	if len(list) > 1 {
		name = fmt.Sprintf("%s and %d more", name, len(list)-1)
	}
	return name
}

func (s *Service) link(a db.AlertsToTellRow) string {
	if a.ProjectID != nil {
		link := s.cfg.PublicURL + "/panel/projects/" + a.ProjectID.String()
		switch {
		case a.SiteID != nil:
			link += "/sites"
			if a.Site != nil {
				link += "/" + *a.Site
			}
		case a.Kind == kindDNSSEC:
			link += "/domains"
		case a.Kind == kindMail:
			link += "/email"
		case a.Kind == kindFiles:
			link += "/security"
		}
		return link
	}
	return s.cfg.PublicURL + "/console/servers/" + a.NodeID.String()
}
