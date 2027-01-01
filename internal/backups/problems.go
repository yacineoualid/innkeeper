// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What is wrong with the projects' backups, for the panel, the console, and
// emails to those who run the installation (ADR-0028, decision 10).

const (
	// missingAfter is how long a project may have no good backup: a day, and
	// time for a night that begins later or is longer.
	missingAfter = 26 * time.Hour
	// quietUntil is the hour until which nobody is written to, from firstHour
	// on: by then the night's backups are over, those that are tried again too,
	// and one email has all that is wrong.
	quietUntil = 8
	// tellEvery is how often an email says that something is wrong. It is less
	// than a day, so that one of the evening does not hold up the next
	// morning's by a day.
	tellEvery = 20 * time.Hour
	// maxTold is how many problems an email has.
	maxTold = 50
	// maxDetail is how much of the server's words it has of each, in characters.
	maxDetail = 500
)

const topicBackups = "backups"

// guideGone is what to do when backups are gone.
const guideGone = "https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/backups.md#when-backups-are-gone"

// standings is what there is besides the problems.
type standings struct {
	// nightly is how many projects are backed up every night, and
	// customersNightly how many of these are customers'.
	nightly          uint32
	customersNightly int
	// customers has who hears of a project, by its ID; the staff hear of the
	// others.
	customers map[string]uuid.UUID
}

// problems returns what is wrong with a project's backups, or with those of
// all and of Innkeeper itself.
func (s *Service) problems(ctx context.Context, q *db.Queries, p *place, account uuid.UUID) ([]*backupv1.BackupProblem, standings, error) {
	of := standings{customers: map[string]uuid.UUID{}}
	if p == nil {
		return nil, of, nil
	}
	params := db.BackupStandingsParams{ID: account, GoneSince: s.cfg.Now().Add(-goneTold)}
	if p.row != nil {
		params.PlaceID = p.row.ID
	}
	rows, err := q.BackupStandings(ctx, params)
	if err != nil {
		return nil, of, err
	}
	for _, r := range rows {
		if r.NightlyBackups {
			of.nightly++
		}
		if r.CustomerID != nil {
			of.customers[r.ID.String()] = *r.CustomerID
			if r.NightlyBackups {
				of.customersNightly++
			}
		}
	}
	if account == uuid.Nil && s.cfg.DumpDatabase != nil {
		own, err := s.ownStanding(ctx, q, p)
		if err != nil {
			return nil, of, err
		}
		rows = append([]db.BackupStandingsRow{own}, rows...)
	}
	var out []*backupv1.BackupProblem
	for _, r := range rows {
		id := r.ID.String()
		if r.ID == uuid.Nil {
			id = ""
		}
		add := func(kind backupv1.BackupProblemKind, detail string, at time.Time) {
			out = append(out, &backupv1.BackupProblem{AccountId: id, Project: r.Name, Kind: kind, Detail: detail, At: stamp(at), GoodAt: stamp(r.GoodAt)})
		}
		if r.NightlyBackups {
			switch r.LastState {
			case stateFailed:
				add(backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_FAILED, r.LastProblem, r.LastAt)
			case stateIncomplete:
				add(backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_INCOMPLETE, r.LastProblem, r.LastAt)
			}
			if s.cfg.Now().Sub(dueSince(r)) > missingAfter {
				why := ""
				if s.cfg.Now().Sub(r.SeenAt) >= nodes.OnlineWindow {
					why = "Its server, " + r.Server + ", is not connected."
				}
				add(backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_MISSING, why, time.Time{})
			}
		}
		if r.Gone > 0 {
			what := "One backup that should be there is not, and we did not delete it."
			if r.Gone > 1 {
				what = fmt.Sprintf("%d backups that should be there are not, and we did not delete them.", r.Gone)
			}
			add(backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_GONE, what, r.GoneAt)
		}
		if r.Damage != "" {
			add(backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_DAMAGED, r.Damage, r.CheckedAt)
		}
	}
	return out, of, nil
}

// dueSince is from when on a project should have had a good backup within a
// day: its last good one. If the next was not even tried for longer than that,
// be it that nightly backups were off, that there was no place, or that the
// control plane did not run, it is that try; and for a new project the project.
func dueSince(r db.BackupStandingsRow) time.Time {
	switch {
	case !isSet(r.TriedAt) && !isSet(r.GoodAt):
		return r.CreatedAt
	case isSet(r.TriedAt) && (!isSet(r.GoodAt) || r.TriedAt.Sub(r.GoodAt) > missingAfter):
		return r.TriedAt
	}
	return r.GoodAt
}

// isSet reports whether a time of BackupStandings is there.
func isSet(t time.Time) bool { return t.Unix() > 0 }

func stamp(t time.Time) *timestamppb.Timestamp {
	if !isSet(t) {
		return nil
	}
	return timestamppb.New(t)
}

// ListBackupProblems returns what is wrong with the projects' backups.
func (s *Service) ListBackupProblems(ctx context.Context, _ *backupv1.ListBackupProblemsRequest) (*backupv1.ListBackupProblemsResponse, error) {
	q := s.store.Queries()
	p, err := currentPlace(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the place for backups", err)
	}
	list, of, err := s.problems(ctx, q, p, uuid.Nil)
	if err != nil {
		return nil, s.fail(ctx, "look for problems with backups", err)
	}
	return &backupv1.ListBackupProblemsResponse{Problems: list, HasPlace: p != nil, Projects: of.nightly}, nil
}

// Unsafe returns the projects without a good backup of the last day, and those whose backups are gone or
// damaged, with Innkeeper itself. A single night that failed is not among them: it is tried again.
func (s *Service) Unsafe(ctx context.Context) ([]*backupv1.BackupProblem, error) {
	q := s.store.Queries()
	p, err := currentPlace(ctx, q)
	if err != nil {
		return nil, err
	}
	list, _, err := s.problems(ctx, q, p, uuid.Nil)
	return slices.DeleteFunc(list, func(b *backupv1.BackupProblem) bool {
		switch b.GetKind() {
		case backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_FAILED, backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_INCOMPLETE:
			return true
		}
		return false
	}), err
}

// tell writes to people when backups have problems: at most once a day while
// that lasts, and once more when all is well again. It is quiet while the
// night's backups are made. Customers hear about their own projects, and the
// staff about the host's, and about what the staff alone can mend (ADR-0034,
// decision 20).
func (s *Service) tell(ctx context.Context) error {
	now := s.cfg.Now()
	if hour := now.In(s.cfg.Location).Hour(); s.cfg.Notify == nil || hour >= firstHour && hour < quietUntil {
		return nil
	}
	// With very many projects this takes a moment, which is too long for every
	// two seconds.
	if now.Sub(s.judged) < lookEvery {
		return nil
	}
	s.judged = now
	q := s.store.Queries()
	p, err := currentPlace(ctx, q)
	if err != nil {
		return err
	}
	list, of, err := s.problems(ctx, q, p, uuid.Nil)
	if err != nil {
		return err
	}
	staffs, theirs, few := forWhom(list, of)
	errs := []error{s.tellThem(ctx, p != nil, nil, staffs, few)}
	// Those who were told, and have none any longer, hear of that.
	told, err := q.CustomersToldOf(ctx, topicBackups)
	if err != nil {
		return err
	}
	for _, c := range told {
		if _, ok := theirs[c]; !ok {
			theirs[c] = nil
		}
	}
	for c, list := range theirs {
		errs = append(errs, s.tellThem(ctx, p != nil, &c, list, 0))
	}
	return errors.Join(errs...)
}

// manyProjects is how many customers' projects with failed backups are many,
// and manyShare is what part of them all is, if there are few.
const (
	manyProjects = 3
	manyShare    = 4
)

// forWhom says who hears of which problems: the staff, and customers. The staff
// hear of customers' projects if these are many, as the cause is likely the
// server or the place, and of backups that are gone or damaged always. few is
// how many of them have problems of which the staff do not hear.
func forWhom(list []*backupv1.BackupProblem, of standings) (staffs []*backupv1.BackupProblem, theirs map[uuid.UUID][]*backupv1.BackupProblem, few int) {
	theirs = map[uuid.UUID][]*backupv1.BackupProblem{}
	failing := map[string]bool{}
	hostsOwn := func(p *backupv1.BackupProblem) bool {
		return p.GetKind() == backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_GONE || p.GetKind() == backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_DAMAGED
	}
	for _, p := range list {
		if c, ok := of.customers[p.GetAccountId()]; ok && !hostsOwn(p) {
			theirs[c] = append(theirs[c], p)
			failing[p.GetAccountId()] = true
		}
	}
	many := len(failing) >= manyProjects || len(failing)*manyShare >= of.customersNightly
	for _, p := range list {
		if _, ok := of.customers[p.GetAccountId()]; !ok || many || hostsOwn(p) {
			staffs = append(staffs, p)
		}
	}
	if !many {
		few = len(failing)
	}
	return staffs, theirs, few
}

// tellThem writes to the staff, or to a customer, about the problems of which
// they hear. few is how many projects of customers have others.
func (s *Service) tellThem(ctx context.Context, hasPlace bool, customer *uuid.UUID, list []*backupv1.BackupProblem, few int) error {
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.AddNotice(ctx, db.AddNoticeParams{Topic: topicBackups, CustomerID: customer}); err != nil {
			return err
		}
		n, err := q.LockNotice(ctx, db.LockNoticeParams{Topic: topicBackups, CustomerID: customer})
		if err != nil {
			return err
		}
		subject, text := "", ""
		switch {
		case !hasPlace && n.Open: // nothing is backed up: neither well nor ill
			return q.SetNotice(ctx, db.SetNoticeParams{Topic: topicBackups, CustomerID: customer, ToldAt: n.ToldAt})
		case len(list) == 0 && n.Open:
			subject, text = "Backups: all is well again", "There is nothing wrong with the backups any longer.\n"
			if few > 0 {
				text = fmt.Sprintf("There is nothing wrong with the backups any longer, but for a few projects of customers, who know of it (%d now): %s/console\n", few, s.cfg.PublicURL)
			}
		case len(list) > 0 && (n.ToldAt == nil || now.Sub(*n.ToldAt) >= tellEvery):
			subject, text = s.describe(list, customer != nil)
			n.ToldAt = &now
		default:
			return nil
		}
		sent, err := s.cfg.Notify(ctx, tx, q, customer, subject, text)
		if err != nil || !sent {
			return err // without a relay, it is told once there is one
		}
		return q.SetNotice(ctx, db.SetNoticeParams{Topic: topicBackups, CustomerID: customer, Open: len(list) > 0, ToldAt: n.ToldAt})
	})
}

// describe writes problems as an email, to the staff or to a customer.
func (s *Service) describe(list []*backupv1.BackupProblem, customer bool) (subject, text string) {
	var b strings.Builder
	projects := map[string]bool{}
	for _, p := range list {
		projects[p.GetProject()] = true
	}
	subject = "Backups: " + list[0].GetProject() + " needs attention"
	if n := len(projects) - 1; n > 0 {
		subject = fmt.Sprintf("Backups: %s and %d more need attention", list[0].GetProject(), n)
	}
	b.WriteString("Something is wrong with these backups:\n")
	last := ""
	for i, p := range list {
		if i == maxTold {
			more := ", on the console's first page: " + s.cfg.PublicURL + "/console"
			if customer {
				more = ""
			}
			fmt.Fprintf(&b, "\nand %d more%s\n", len(list)-i, more)
			break
		}
		if p.GetProject() != last {
			last = p.GetProject()
			at := "/panel/projects/" + p.GetAccountId() + "/backups"
			if p.GetAccountId() == "" {
				at = "/console/settings#backups"
			}
			fmt.Fprintf(&b, "\n%s: %s\n", last, s.cfg.PublicURL+at)
		}
		b.WriteString("- " + s.sentenceOf(p, customer) + "\n")
	}
	if customer {
		b.WriteString("\nBackups made by hand, on the project's page, may work already. If they do not, ask your host, who sees why.\n")
	}
	b.WriteString("\nWhile this lasts, you get one email a day, and another one when all is well again.\n")
	return subject, b.String()
}

// sentenceOf says what a problem is. A customer hears what is missing in a
// backup, which is theirs, but nothing of the server or of where backups go.
func (s *Service) sentenceOf(p *backupv1.BackupProblem, customer bool) string {
	at := func(t *timestamppb.Timestamp) string {
		return t.AsTime().In(s.cfg.Location).Format("2 January 2006 at 15:04 MST")
	}
	out := ""
	switch p.GetKind() {
	case backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_FAILED:
		out = "The backup of " + at(p.GetAt()) + " failed."
	case backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_INCOMPLETE:
		out = "The backup of " + at(p.GetAt()) + " is incomplete."
	case backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_DAMAGED:
		out = "The backups may be damaged, as a look at them on " + at(p.GetAt()) + " found. A new backup stores again what is missing."
	case backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_GONE:
		return "Earlier backups are gone, as was found on " + at(p.GetAt()) + ". " + plain(p.GetDetail()) +
			" If nobody did so by hand, somebody else has the key to the place where they are: " + guideGone
	default:
		out = "It has had no good backup yet."
		if p.GetGoodAt() != nil {
			out = "It has had no good backup since " + at(p.GetGoodAt()) + "."
		}
	}
	if customer && p.GetKind() != backupv1.BackupProblemKind_BACKUP_PROBLEM_KIND_INCOMPLETE {
		return out
	}
	return strings.TrimSpace(out + " " + plain(p.GetDetail()))
}

// plain makes the server's words fit into a line of an email. They may have the
// names of a project's files, with which the project could make up lines of the
// email, or turn the direction of its text.
func plain(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) || r == ' ' }), " ")
	if r := []rune(s); len(r) > maxDetail {
		s = string(r[:maxDetail]) + "…"
	}
	return s
}
