// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whoever has the DNS of their domain elsewhere has to change it themselves, some time before
// the old server is switched off. They get a letter with what is and what it shall be (ADR-0064,
// decision 22). One whose domain has the old server's name servers reads which ones to enter.

// What a letter is about first.
const (
	letterRecords     = "records"
	letterNameServers = "name_servers"
)

const (
	// secondLetterAfter is when somebody is told again.
	secondLetterAfter = 7 * 24 * time.Hour
	maxLetter         = 20_000
	maxLetterSubject  = 200
)

type letterWords struct {
	subject, again                     string
	moved, movedBy, works, againBefore string
	change, what, now, new, gone, rest string
	servers, noServers                 string
	hours, ask, host                   string
}

var letters = map[string]letterWords{
	"en": {
		subject: "Your project %s has moved: please change your DNS", again: "Your project %s: your DNS still leads to the old server",
		moved: "your project %s has moved to a new server.", movedBy: "%s has moved your project %s to a new server.",
		works:       "Your websites and mailboxes work there already. Nobody has to wait for you: the old server passes visitors and mail on. But it will be switched off some time, and whatever still leads to it then no longer works.",
		againBefore: "We wrote to you on %s about this. Something still leads to the old server.",
		change:      "The DNS of %s is with somebody else, so we cannot change it. Please sign in where you manage it, and change these records:",
		what:        "%s record of %s", now: "now:  %s", new: "then: %s", gone: "(delete it)", rest: "Leave all others as they are.",
		servers: "%s still uses the name servers of the old server. Please enter these where the domain is registered, in place of all that are there:", noServers: "%s still uses the name servers of the old server. Please ask us which ones to enter instead.",
		hours: "It can take some hours until everybody notices a change. Your websites work all the while.", ask: "If you are not sure, write to us at %s, and we help.", host: "Your host",
	},
	"de": {
		subject: "Ihr Projekt %s ist umgezogen: Bitte ändern Sie Ihre DNS-Einträge", again: "Ihr Projekt %s: Ihre DNS-Einträge führen noch zum alten Server",
		moved: "Ihr Projekt %s ist auf einen neuen Server umgezogen.", movedBy: "%s ist mit Ihrem Projekt %s auf einen neuen Server umgezogen.",
		works:       "Ihre Websites und Postfächer laufen dort bereits. Niemand muss auf Sie warten: Der alte Server leitet Besucher und E-Mails weiter. Irgendwann wird er aber abgeschaltet, und was dann noch zu ihm führt, geht nicht mehr.",
		againBefore: "Wir haben Ihnen am %s deswegen geschrieben. Etwas führt noch immer zum alten Server.",
		change:      "Die DNS-Einträge von %s liegen bei einem anderen Anbieter, wir können sie nicht ändern. Bitte melden Sie sich dort an, wo Sie sie verwalten, und ändern Sie diese Einträge:",
		what:        "%s-Eintrag von %s", now: "jetzt:   %s", new: "künftig: %s", gone: "(löschen)", rest: "Alle anderen lassen Sie bitte, wie sie sind.",
		servers: "%s benutzt noch die Nameserver des alten Servers. Bitte tragen Sie dort, wo die Domain registriert ist, stattdessen diese ein:", noServers: "%s benutzt noch die Nameserver des alten Servers. Bitte fragen Sie uns, welche Sie stattdessen eintragen sollen.",
		hours: "Bis alle eine Änderung bemerken, können einige Stunden vergehen. Ihre Websites laufen die ganze Zeit.", ask: "Wenn Sie unsicher sind, schreiben Sie uns an %s, wir helfen Ihnen.", host: "Ihr Anbieter",
	},
}

// letter is one to a customer.
type letter struct {
	project string
	host    suspend.Host
	// changes are to be made in the DNS of domains, leaves are those that need other name
	// servers, and those for which it can be ours, as their zone is here.
	changes       map[string][]oldserver.Change
	leaves, comes []string
	servers       []string
	// before is when the first one was sent; nil for that one.
	before *time.Time
}

func (l letter) needed() bool { return len(l.changes)+len(l.leaves)+len(l.comes) > 0 }

func listed(names []string) string { return strings.Join(names, ", ") }

func (l letter) write() (subject, text string) {
	w, ok := letters[l.host.Language]
	if !ok {
		w = letters["en"]
	}
	subject = fmt.Sprintf(w.subject, l.project)
	first := fmt.Sprintf(w.moved, l.project)
	if l.host.Name != "" {
		first = fmt.Sprintf(w.movedBy, l.host.Name, l.project)
	}
	first = strings.ToUpper(first[:1]) + first[1:]
	parts := []string{first + " " + w.works}
	if l.before != nil {
		subject = fmt.Sprintf(w.again, l.project)
		parts = append([]string{fmt.Sprintf(w.againBefore, l.before.Format("2006-01-02"))}, parts...)
	}
	for _, d := range slices.Sorted(maps.Keys(l.changes)) {
		var b strings.Builder
		b.WriteString(fmt.Sprintf(w.change, d) + "\n")
		for _, c := range l.changes[d] {
			r, now, then := c.After, "-", w.gone
			if c.Before != nil {
				r, now = c.Before, dataOf(c.Before)
			}
			if c.After != nil {
				then = dataOf(c.After)
			}
			fmt.Fprintf(&b, "\n%s\n    %s\n    %s\n", fmt.Sprintf(w.what, r.Type, r.Name), fmt.Sprintf(w.now, now), fmt.Sprintf(w.new, then))
		}
		parts = append(parts, b.String()+"\n"+w.rest)
	}
	if len(l.comes) > 0 {
		parts = append(parts, fmt.Sprintf(w.servers, listed(l.comes))+"\n\n    "+strings.Join(l.servers, "\n    "))
	}
	if len(l.leaves) > 0 {
		parts = append(parts, fmt.Sprintf(w.noServers, listed(l.leaves)))
	}
	parts = append(parts, w.hours)
	if l.host.Email != "" {
		parts = append(parts, fmt.Sprintf(w.ask, l.host.Email))
	}
	name := l.host.Name
	if name == "" {
		name = w.host
	}
	return subject, strings.Join(append(parts, name), "\n\n") + "\n"
}

// letterOf writes the letter for an account, by what was found the last time.
func (s *Service) letterOf(ctx context.Context, q *db.Queries, r db.GetMoveRow, sw db.Switch) (letter, error) {
	l := letter{project: r.ProjectName, before: sw.LetterAt}
	looks, err := readLooks(sw.Domains)
	if err != nil {
		return l, err
	}
	z, err := readZones(sw.Zones)
	if err != nil {
		return l, err
	}
	f, err := s.facts(ctx, q, r.Move)
	if err != nil {
		return l, err
	}
	if l.changes, l.leaves = elsewhere(f, z, looks); len(l.leaves) > 0 {
		if l.servers, err = hosting.NameServersOf(ctx, q, *r.Move.AccountID); err != nil {
			return l, err
		}
	}
	if len(l.servers) > 0 {
		// Only a domain whose zone is here can have our name servers.
		if l.comes, err = q.ZonesHere(ctx, db.ZonesHereParams{AccountID: *r.Move.AccountID, Names: l.leaves}); err != nil {
			return l, err
		}
		slices.Sort(l.comes)
		l.leaves = slices.DeleteFunc(l.leaves, func(d string) bool { return slices.Contains(l.comes, d) })
	}
	a, err := q.GetHostingAccount(ctx, *r.Move.AccountID)
	if err != nil {
		return l, err
	}
	whose := uuid.Nil
	if a.CustomerID != nil {
		whose = *a.CustomerID
	}
	if s.cfg.Host != nil {
		l.host, err = s.cfg.Host(ctx, q, whose)
	}
	return l, err
}

// addressee is the customer that a letter goes to, and why it cannot be sent.
func (s *Service) addressee(ctx context.Context, q *db.Queries, project uuid.UUID) (customer *uuid.UUID, name, whyNot string, err error) {
	a, err := q.GetHostingAccount(ctx, project)
	if err != nil {
		return nil, "", "", err
	}
	if a.CustomerID == nil {
		return nil, "", "The project has no customer. You can copy the letter, and send it yourself.", nil
	}
	if name, err = q.OrganizationName(ctx, *a.CustomerID); err != nil {
		return nil, "", "", err
	}
	if a.SuspendedAt != nil {
		// The letter says that all of it works here already.
		return a.CustomerID, name, "The project is suspended. Write to them once it goes on.", nil
	}
	if s.cfg.Emails == nil {
		return a.CustomerID, name, "Innkeeper cannot send emails yet.", nil
	}
	ok, err := s.cfg.Emails(ctx, q)
	if err == nil && !ok {
		whyNot = "Innkeeper cannot send emails yet: enter a mail relay in Settings."
	}
	return a.CustomerID, name, whyNot, err
}

// here returns an account that was switched over.
func (s switches) here(ctx context.Context, raw string) (db.GetMoveRow, db.Switch, error) {
	r, err := s.row(ctx, raw)
	if err != nil {
		return r, db.Switch{}, err
	}
	sw, err := s.store.Queries().GetSwitch(ctx, r.Move.ID)
	if store.IsNotFound(err) || err == nil && (!sw.Here || r.Move.AccountID == nil || r.ProjectRemoved) {
		err = precondition("the account was not switched over")
	}
	return r, sw, err
}

// GetLetter implements movesv1connect.SwitchServiceHandler.
func (s switches) GetLetter(ctx context.Context, req *movesv1.GetLetterRequest) (*movesv1.GetLetterResponse, error) {
	r, sw, err := s.here(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "read a switch", err)
	}
	q := s.store.Queries()
	l, err := s.letterOf(ctx, q, r, sw)
	if err != nil {
		return nil, s.fail(ctx, "write a letter about the DNS", err)
	}
	out := &movesv1.GetLetterResponse{Needed: l.needed()}
	if !out.GetNeeded() {
		return out, nil
	}
	out.Subject, out.Text = l.write()
	if _, out.CustomerName, out.WhyNot, err = s.addressee(ctx, q, *r.Move.AccountID); err != nil {
		return nil, s.fail(ctx, "read whom a letter goes to", err)
	}
	return out, nil
}

// SendLetters implements movesv1connect.SwitchServiceHandler.
func (s switches) SendLetters(ctx context.Context, req *movesv1.SendLettersRequest) (*movesv1.SendLettersResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ids, err := moveIDs(req.GetIds())
	if err != nil {
		return nil, err
	}
	subject, text := strings.TrimSpace(req.GetSubject()), strings.TrimSpace(req.GetText())
	if own := subject != "" || text != ""; own && (len(ids) > 1 || subject == "" || text == "" || len(subject) > maxLetterSubject || len(text) > maxLetter || strings.ContainsAny(subject, "\r\n") || !utf8.ValidString(subject+text)) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a letter of your own is for one account, and has a subject of one line and a text")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	out := &movesv1.SendLettersResponse{}
	hold := func(id uuid.UUID, why string) {
		out.Held = append(out.Held, &movesv1.SwitchHeld{Id: id.String(), Why: why})
	}
	for _, id := range ids {
		r, sw, err := s.here(ctx, id.String())
		if ce := (*connect.Error)(nil); errors.As(err, &ce) && ce.Code() == connect.CodeFailedPrecondition {
			hold(id, sentence(ce.Message()))
			continue
		}
		if err != nil {
			return nil, s.fail(ctx, "read a switch", err)
		}
		sent, why, err := s.sendLetter(ctx, r, sw, subject, text, func(q *db.Queries) error {
			_, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionSwitchLetterSent, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "move", TargetID: id.String(), Details: map[string]string{"account": r.Move.AccountName}})
			return errors.Join(err, q.SwitchLetterSent(ctx, db.SwitchLetterSentParams{MoveID: id, Now: now}))
		})
		if err != nil {
			return nil, s.fail(ctx, "send a letter about the DNS", err)
		}
		if !sent {
			hold(id, why)
			continue
		}
		out.Ids = append(out.Ids, id.String())
	}
	return out, nil
}

// sendLetter sends one, with a subject and a text or as it is, and notes it in the same
// transaction. It returns why it was not sent.
func (s *Service) sendLetter(ctx context.Context, r db.GetMoveRow, sw db.Switch, subject, text string, note func(q *db.Queries) error) (sent bool, why string, err error) {
	q := s.store.Queries()
	l, err := s.letterOf(ctx, q, r, sw)
	if err != nil {
		return false, "", err
	}
	if !l.needed() {
		return false, "Nothing has to be changed in the DNS by anybody else.", nil
	}
	customer, _, why, err := s.addressee(ctx, q, *r.Move.AccountID)
	if err != nil || why != "" {
		return false, why, err
	}
	if text == "" {
		subject, text = l.write()
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if sent, err = s.cfg.Tell(ctx, tx, q, *customer, subject, text+"\n"); err != nil || !sent {
			return err
		}
		return note(q)
	})
	if err == nil && !sent {
		why = "The customer has no owner who could read it."
	}
	return sent && err == nil, why, err
}

// secondLetters writes again to those for whom something still leads to the old server after a
// week. If nothing does any more, there is no need.
func (s *Service) secondLetters(ctx context.Context) error {
	q, now := s.store.Queries(), s.cfg.Now()
	ids, err := q.SecondSwitchLetters(ctx, now.Add(-secondLetterAfter))
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		r, sw, err := switches{s}.here(ctx, id.String())
		note := func(q *db.Queries) error {
			return q.SecondSwitchLetterSent(ctx, db.SecondSwitchLetterSentParams{MoveID: id, Now: now})
		}
		sent := false
		if err == nil {
			sent, _, err = s.sendLetter(ctx, r, sw, "", "", note)
		}
		if err == nil && !sent {
			err = note(q) // it is not looked at every minute
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// tellOfBatch writes to whoever had accounts switched over at a time of their choice, once the
// last of them is over, or the others wait for a person.
func (s *Service) tellOfBatch(ctx context.Context, tx pgx.Tx, q *db.Queries, sw db.Switch, held bool) error {
	if s.cfg.TellStaff == nil || sw.PlannedAt == nil || sw.WantedBy == nil {
		return nil
	}
	all, err := q.BatchOfSwitch(ctx, db.BatchOfSwitchParams{WantedBy: sw.WantedBy, WantedAt: sw.WantedAt})
	if err != nil {
		return err
	}
	var failed []string
	over, waiting := 0, 0
	for _, r := range all {
		switch {
		case r.State == switchWaiting:
			waiting++
		case r.State == switchRunning:
			return nil
		case r.State == switchFailed:
			failed = append(failed, "- "+r.AccountName+": "+r.Problem)
		case !r.Cancelled:
			over++
		}
	}
	if waiting > 0 && !held {
		return nil
	}
	n := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	subject := n(over, "account was", "accounts were") + " switched over"
	if len(failed) > 0 {
		subject += ", and " + n(len(failed), "was not", "were not")
	}
	parts := []string{"At " + s.when(*sw.PlannedAt) + ", accounts were to be switched over to their projects here. " + sentence(n(over, "account was", "accounts were")+" switched over")}
	if len(failed) > 0 {
		parts = append(parts, "These did not work as they should:\n\n"+strings.Join(failed, "\n"))
	}
	if held {
		parts = append(parts, "Three in a row did not work, so "+n(waiting, "other waits", "others wait")+" for you: look what is wrong, and let them go on.")
	}
	parts = append(parts, s.cfg.PublicURL+"/console/moves/from/"+sw.OldServerID.String())
	_, err = s.cfg.TellStaff(ctx, tx, q, *sw.WantedBy, subject, strings.Join(parts, "\n\n")+"\n")
	return err
}
