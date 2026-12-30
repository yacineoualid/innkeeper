// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"regexp"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/migrate/said"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// SaveOldServerReport implements movesv1connect.OldServerServiceHandler.
func (s oldServers) SaveOldServerReport(ctx context.Context, req *movesv1.SaveOldServerReportRequest) (*movesv1.SaveOldServerReportResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "read an old server", err)
	}
	l, err := readList(r.OldServer)
	if err != nil {
		return nil, s.fail(ctx, "read what an old server has", err)
	}
	id := r.OldServer.ID
	rows, err := s.store.Queries().OldServerReport(ctx, &id)
	if err != nil {
		return nil, s.fail(ctx, "read what became of an old server's accounts", err)
	}
	now := s.cfg.Now()
	text, err := reportOf(l, rows, now)
	if err != nil {
		return nil, s.fail(ctx, "write a report without names", err)
	}
	return &movesv1.SaveOldServerReportResponse{FileName: "moved-from-cpanel-" + now.UTC().Format(time.DateOnly) + ".md", Text: text}, nil
}

// sentences are what we say about moves.
var sentences = sync.OnceValues(func() (*said.Book, error) { return said.Read(source, plan.Source, oldserver.Source, cpmove.Said) })

// What an old server says of itself could be anything.
var (
	panelVersion = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,4}){1,3}$`)
	systemKnown  = regexp.MustCompile(`^(AlmaLinux|Rocky Linux|CloudLinux|CentOS Linux|CentOS Stream|Red Hat Enterprise Linux|Ubuntu)( Server)? [0-9]{1,2}(\.[0-9]{1,2}){0,2}\b`)
	phpKnown     = regexp.MustCompile(`^[0-9]\.[0-9]{1,2}$`)
)

// reportOf writes how the accounts of an old server came here. Whatever is not a word of ours, a number or a time stays
// out of it, and names of versions are looked at first.
func reportOf(l *oldserver.List, rows []db.OldServerReportRow, now time.Time) (string, error) {
	book, err := sentences()
	if err != nil {
		return "", err
	}
	r := said.NewReport("How the accounts of an old server came here", version.Version, now)
	r.Part("The old server")
	serverPart(r, l)
	t := &tally{became: map[string]int{}, word: map[string]int{}, pages: map[string]int{}, parts: map[string]int{}, odd: map[string]int{}}
	for i := range rows {
		if err := t.add(&rows[i]); err != nil {
			return "", err
		}
	}
	r.Part("What became of its accounts")
	t.became["not brought here"] = max(len(l.Accounts)-len(rows), 0)
	r.Counts(t.became)
	r.Times("Bringing one", t.brings)
	if len(t.problems) > 0 {
		r.Part("Why some are not here")
		r.Said(book, t.problems)
	}
	r.Part("The old sites and those here, compared")
	r.Counts(t.word)
	r.Counts(t.pages)
	r.Part("What the lists said, but for what comes as it was")
	r.Counts(t.parts)
	r.Part("In which words")
	r.Said(book, t.said)
	r.Part("What did not come as it should")
	r.Counts(t.odd)
	r.Part("The switch")
	r.Times("One moment, for visitors", t.pauses)
	r.Said(book, t.notes)
	return r.String(), nil
}

func serverPart(r *said.Report, l *oldserver.List) {
	if l.Panel == "cPanel" && panelVersion.MatchString(l.Version) {
		r.Say("cPanel " + l.Version)
	} else {
		r.Say("Another panel, or another version than we know")
	}
	if is := systemKnown.FindString(l.System); is != "" {
		r.Say(is)
	} else {
		r.Say("Another system than we know")
	}
	r.Count("Accounts", len(l.Accounts))
	owners, resold, suspended, mdbox, elsewhere := map[string]bool{}, 0, 0, 0, 0
	php, sizes := map[string]int{}, []int64{}
	for _, a := range l.Accounts {
		if a.Owner != "" && a.Owner != "root" && a.Owner != a.User {
			owners[a.Owner] = true
			resold++
		}
		for was, n := range map[bool]*int{a.Suspended: &suspended, a.Mail == "mdbox": &mdbox, len(a.Elsewhere) > 0: &elsewhere} {
			if was {
				*n++
			}
		}
		for _, v := range a.PHP {
			if !phpKnown.MatchString(v) {
				v = "of another kind"
			}
			php["Accounts with PHP "+v]++
		}
		sizes = append(sizes, a.Bytes)
	}
	r.Counts(map[string]int{
		"Resellers": len(owners), "Accounts of customers of resellers": resold, "Suspended accounts": suspended, "Accounts whose mail is kept as mdbox": mdbox, "Accounts with a part on another server": elsewhere,
	})
	r.Counts(php)
	r.Sizes("How large they are", sizes)
	r.Count("Packages", len(l.Packages))
	r.Count("Things that could not be read there", len(l.Notes))
}

// tally adds up what became of accounts.
type tally struct {
	became, word, pages, parts, odd map[string]int
	brings, pauses                  []time.Duration
	problems, said, notes           []string
}

var becameWords = map[string]string{
	stateWaiting: "waiting for their turn", stateLooking: "being looked into", stateLooked: "waiting for a decision", stateUnusable: "could not be looked into",
	stateMoving: "on their way", stateFailed: "did not come", stateMoved: "here, and not live yet",
}

var differenceWords = map[comparison.Difference]string{
	comparison.NoAnswer: "Pages that show an error", comparison.PHPMessage: "Pages with a message of PHP", comparison.PartsMissing: "Pages without some pictures, styles or scripts",
	comparison.LessText: "Pages with much less text", comparison.Elsewhere: "Pages that lead somewhere else", comparison.OtherTitle: "Pages with another title",
	comparison.OtherText: "Pages with another text", comparison.BetterHere: "Pages that are better here",
}

var wordWords = map[comparison.Word]string{
	comparison.Same: "Accounts whose sites are the same", comparison.Different: "Accounts whose sites are different", comparison.Worse: "Accounts with a site that is worse here", comparison.Unknown: "Accounts of which that cannot be said",
}

var partWords = map[movesv1.MovePart]string{
	movesv1.MovePart_MOVE_PART_ACCOUNT: "The account", movesv1.MovePart_MOVE_PART_FILES: "Files", movesv1.MovePart_MOVE_PART_SITES: "Sites", movesv1.MovePart_MOVE_PART_DATABASES: "Databases",
	movesv1.MovePart_MOVE_PART_USERS: "Users of databases", movesv1.MovePart_MOVE_PART_JOBS: "Jobs", movesv1.MovePart_MOVE_PART_KEYS: "SSH keys", movesv1.MovePart_MOVE_PART_CERTIFICATES: "Certificates",
	movesv1.MovePart_MOVE_PART_DNS: "DNS", movesv1.MovePart_MOVE_PART_MAIL: "Mail", movesv1.MovePart_MOVE_PART_FTP: "FTP", movesv1.MovePart_MOVE_PART_OTHER: "Something else",
}

var lineWords = map[movesv1.MoveWord]string{
	movesv1.MoveWord_MOVE_WORD_CHANGES: "changes", movesv1.MoveWord_MOVE_WORD_STAYS: "stays there", movesv1.MoveWord_MOVE_WORD_DECIDE: "had to be decided",
}

func (t *tally) add(w *db.OldServerReportRow) error {
	switch {
	case w.State == stateLive && w.Here:
		t.became["live, by the switch"]++
	case w.State == stateLive:
		t.became["live, by hand"]++
	default:
		t.became[becameWords[w.State]]++
	}
	if w.BackAt != nil {
		t.became["went back once, or more often"]++
	}
	if w.StartedAt != nil && w.EndedAt != nil && w.State != stateFailed {
		t.brings = append(t.brings, w.EndedAt.Sub(*w.StartedAt))
	}
	if w.Problem != "" {
		t.problems = append(t.problems, w.Problem)
	}
	list := &movesv1.GetMoveResponse{}
	if err := protojson.Unmarshal(w.Lines, list); err != nil {
		return err
	}
	for _, l := range list.GetLines() {
		if does := lineWords[l.GetWord()]; does != "" {
			t.parts[partWords[l.GetPart()]+": "+does]++
			if l.GetPart() != movesv1.MovePart_MOVE_PART_JOBS {
				t.said = append(t.said, l.GetText())
			}
		}
	}
	if err := t.compared(w); err != nil {
		return err
	}
	if err := t.came(w); err != nil {
		return err
	}
	if w.PausedAt != nil && w.UnpausedAt != nil {
		t.pauses = append(t.pauses, w.UnpausedAt.Sub(*w.PausedAt))
	}
	t.notes = append(t.notes, w.Notes...)
	if w.SwitchProblem != "" {
		t.notes = append(t.notes, w.SwitchProblem)
	}
	return nil
}

func (t *tally) compared(w *db.OldServerReportRow) error {
	if is := wordWords[comparison.Word(w.Word)]; w.Compared == "compared" && is != "" {
		t.word[is]++
		if w.Accepted {
			t.word["Of these, all right as they are, says somebody"]++
		}
	} else {
		t.word["Accounts that were not compared"]++
	}
	if len(w.Found) == 0 {
		return nil
	}
	var found comparison.Result
	if err := unpack(w.Found, &found); err != nil {
		return err
	}
	for _, s := range found.Sites {
		t.pages["Sites that were compared"]++
		if s.NoCertificate {
			t.pages["Sites without a certificate here, at that time"]++
		}
		for _, p := range s.Pages {
			t.pages["Pages that were compared"]++
			for _, d := range p.What {
				t.pages[differenceWords[d]]++
			}
		}
	}
	return nil
}

// came counts what the last time did not bring as it should.
func (t *tally) came(w *db.OldServerReportRow) error {
	b := w.AgainResult
	if len(b) == 0 {
		b = w.Result
	}
	if len(b) == 0 {
		return nil
	}
	res := &movesv1.MoveReport{}
	if err := protojson.Unmarshal(b, res); err != nil {
		return err
	}
	for _, l := range res.GetLeftOut() {
		t.odd["Files and folders that were left out"] += int(min(l.GetCount(), 1<<40)) //nolint:gosec // bounded
	}
	for _, d := range res.GetDatabases() {
		t.odd["Databases"]++
		if d.GetProblem() != "" || d.GetFailed() > 0 || d.GetCut() {
			t.odd["Databases that are not whole"]++
		}
	}
	for _, u := range res.GetUsers() {
		if !u.GetFound() {
			t.odd["Users of databases with a new password"]++
		}
	}
	t.odd["Certificates that did not come after all"] += len(res.GetCertificates())
	for _, m := range res.GetMailboxes() {
		t.odd["Mailboxes"]++
		if m.GetProblem() != "" {
			t.odd["Mailboxes that are not whole"]++
		}
	}
	return nil
}
