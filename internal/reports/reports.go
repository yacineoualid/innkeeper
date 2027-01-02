// SPDX-License-Identifier: AGPL-3.0-only

// Package reports takes reports of what is wrong with something that is hosted here, from
// anybody, and has the staff decide about each (ADR-0052, decisions 21 to 25). The EU's Digital
// Services Act wants that of every host, however small: a way to report what is against the law
// (article 16), an answer with the decision, reasons for whoever is suspended (article 17), and
// addresses at which authorities and customers reach the host (articles 11 and 12).
package reports

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	reportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/report/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/report/v1/reportv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// eventReceived has whoever sent a report hear that it came in, and eventDecided what was
	// decided. Their subject is the report's ID.
	eventReceived = "reports.received"
	eventDecided  = "reports.decided"

	// sendBurst and sendRefill bound what comes in from one network. Somebody who looks for
	// false pages all day has many.
	sendBurst  = 20
	sendRefill = 3 * time.Minute
	// allBurst and allRefill bound those from everywhere, so that a flood does not fill the disk.
	allBurst  = 300
	allRefill = 10 * time.Second
	// answersADay bounds the emails that go to one address because somebody entered it.
	answersADay = 20
	// strangersBurst and strangersRefill bound those to all addresses together.
	strangersBurst  = 60
	strangersRefill = time.Minute
	// staffBurst and staffRefill bound the emails to the staff. One can be about many reports.
	staffBurst  = 3
	staffRefill = 5 * time.Minute

	// lookEvery is how often the staff are told of what they were not told yet, and forgetEvery
	// how often old reports go.
	lookEvery   = time.Minute
	forgetEvery = time.Hour
	// nameKept is how long it stays known who sent a report, after the decision, and kept how long
	// the report itself does.
	nameKept = 365 * 24 * time.Hour
	kept     = 4 * 366 * 24 * time.Hour
	// decidedShown is how far back the list of those with a decision goes.
	decidedShown = 90 * 24 * time.Hour

	maxAddresses, maxAddress = 20, 2000
	leastWhy, maxWhy         = 10, 5000
	maxName                  = 120
	maxLine                  = 300
	maxNote                  = 2000
)

// Hosting is what the service needs of the projects; *hosting.Service is it.
type Hosting interface {
	SuspendFor(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, why suspend.Why, by uuid.UUID, ip netip.Addr, silent bool, now time.Time) (told bool, err error)
}

// Config configures the service.
type Config struct {
	Hosting Hosting
	// PublicURL is the panel's address, for links.
	PublicURL string
	// Emails says whether there is a relay for emails; nil for none.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	// Send sends one to somebody who may not be known here.
	Send func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	// Tell has an email sent to those of the staff who look after reports.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error)
	// Publish adds an event to a transaction.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	Now     func() time.Time
}

// Service takes reports.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	// came wakes whoever tells the staff.
	came                        chan struct{}
	senders, all, strangers, us *auth.Limiter
}

var (
	_ reportv1connect.ReportPageServiceHandler = (*Service)(nil)
	_ reportv1connect.ReportServiceHandler     = (*Service)(nil)
)

// New returns the service. Subscribe its Subscribers to the job runner, and run it.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Emails == nil {
		cfg.Emails = func(context.Context, *db.Queries) (bool, error) { return false, nil }
	}
	return &Service{
		store: st, cfg: cfg, log: log, came: make(chan struct{}, 1),
		senders: auth.NewLimiter(sendBurst, sendRefill, cfg.Now), all: auth.NewLimiter(allBurst, allRefill, cfg.Now), strangers: auth.NewLimiter(strangersBurst, strangersRefill, cfg.Now), us: auth.NewLimiter(staffBurst, staffRefill, cfg.Now),
	}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	reportv1connect.RegisterReportPageServiceHandler(server, s)
	reportv1connect.RegisterReportServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}

var kinds = map[reportv1.ReportKind]string{
	reportv1.ReportKind_REPORT_KIND_FALSE_PAGE: "false_page", reportv1.ReportKind_REPORT_KIND_HARMFUL_FILES: "harmful_files", reportv1.ReportKind_REPORT_KIND_ATTACK: "attack",
	reportv1.ReportKind_REPORT_KIND_COPYRIGHT: "copyright", reportv1.ReportKind_REPORT_KIND_CHILD_ABUSE: "child_abuse", reportv1.ReportKind_REPORT_KIND_LAW: "law", reportv1.ReportKind_REPORT_KIND_OTHER: "other",
}

func kindOf(name string) reportv1.ReportKind {
	for k, n := range kinds {
		if n == name {
			return k
		}
	}
	return reportv1.ReportKind_REPORT_KIND_UNSPECIFIED
}

var errNotOffered = connect.NewError(connect.CodeFailedPrecondition, "nobody but its owner has anything on this server, so there is nothing to report here")

// Offered says whether anybody can report something at the address at which it is asked for.
func Offered(ctx context.Context, q *db.Queries) (bool, error) {
	h, err := hostOf(ctx, q, brands.Here(ctx).ID)
	return h.offered, err
}

// ReadReportPage implements the ReportPageService.
func (s *Service) ReadReportPage(ctx context.Context, _ *reportv1.ReadReportPageRequest) (*reportv1.ReadReportPageResponse, error) {
	h, err := hostOf(ctx, s.store.Queries(), brands.Here(ctx).ID)
	if err != nil {
		return nil, s.fail(ctx, "see who hosts here", err)
	}
	if !h.offered {
		return &reportv1.ReadReportPageResponse{}, nil
	}
	return &reportv1.ReadReportPageResponse{Offered: true, Host: h.name, Language: h.language, Contacts: h.shown(), Usa: h.usa()}, nil
}

// read reads a report, and refuses what is wrong with it in words for people.
func read(req *reportv1.SendReportRequest, usa bool) (db.InsertReportParams, error) {
	out := db.InsertReportParams{Kind: kinds[req.GetKind()], Language: languageOr(req.GetLanguage(), usual)}
	if out.Kind == "" {
		return out, form.Invalid("choose what it is about")
	}
	var err error
	if out.Addresses, err = readAddresses(req.GetAddresses()); err != nil {
		return out, err
	}
	if out.Why, err = form.Paragraphs("what is wrong with it", req.GetWhy(), maxWhy); err != nil {
		return out, err
	}
	if len([]rune(out.Why)) < leastWhy {
		return out, form.Invalid("say what is wrong with it, so that somebody can see it")
	}
	if out.Name, err = form.Line("your name", req.GetName(), 0, maxName); err != nil {
		return out, err
	}
	if req.GetEmail() != "" {
		if out.Email, err = identity.CheckEmail(req.GetEmail()); err != nil {
			return out, form.Invalid("enter an email address, such as name@example.com, or leave it empty")
		}
	}
	if !req.GetBelieves() {
		return out, form.Invalid("confirm that you believe that all of this is right and complete")
	}
	if !usa || out.Kind != "copyright" {
		return out, nil
	}
	// Title 17, section 512 (c)(3) of the United States Code.
	c := req.GetCopyright()
	for _, f := range []struct {
		to       *string
		what, in string
		most     int
	}{
		{&out.Work, "which work it is", c.GetWork(), 1000}, {&out.Phone, "your telephone number", c.GetPhone(), 40}, {&out.Signature, "your full name as your signature", c.GetSignature(), maxName},
	} {
		if *f.to, err = form.Line(f.what, f.in, 1, f.most); err != nil {
			return out, err
		}
	}
	if out.Postal, err = form.Paragraphs("your address", c.GetAddress(), maxLine); err != nil {
		return out, err
	}
	switch {
	case out.Postal == "":
		err = form.Invalid("enter your address: the law of the USA wants it in a report about copyright")
	case out.Email == "":
		err = form.Invalid("enter your email address: the law of the USA wants it in a report about copyright")
	case !c.GetNotAllowed():
		err = form.Invalid("confirm that nobody allowed this use")
	case !c.GetMayAct():
		err = form.Invalid("confirm under penalty of perjury that you may act for the owner")
	}
	return out, err
}

// SendReport implements the ReportPageService.
func (s *Service) SendReport(ctx context.Context, req *reportv1.SendReportRequest) (*reportv1.SendReportResponse, error) {
	q := s.store.Queries()
	h, err := hostOf(ctx, q, brands.Here(ctx).ID)
	if err != nil {
		return nil, s.fail(ctx, "take a report", err)
	}
	if !h.offered {
		return nil, errNotOffered
	}
	row, err := read(req, h.usa())
	if err != nil {
		return nil, err
	}
	peer, now := auth.PeerAddr(ctx), s.cfg.Now()
	ok, _ := s.senders.Allow(peer)
	if ok {
		ok, _ = s.all.AllowPerson(uuid.Nil)
	}
	if !ok {
		text := "many reports came in in a short time: try again in some minutes"
		if h.shown().GetCustomersEmail() != "" {
			text += ", or write to " + h.shown().GetCustomersEmail()
		}
		return nil, connect.NewError(connect.CodeResourceExhausted, text)
	}
	row.Now, row.Number, row.BrandID = now, newNumber(), brands.Here(ctx).ID
	projects, notHere, err := find(ctx, q, row.Addresses)
	if err != nil {
		return nil, s.fail(ctx, "find whose the reported addresses are", err)
	}
	row.NotHere = notHere
	emailed := false
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if row.Email != "" {
			n, err := q.CountReportsOf(ctx, db.CountReportsOfParams{Email: row.Email, Since: now.Add(-24 * time.Hour)})
			if err != nil {
				return err
			}
			if emailed, err = s.cfg.Emails(ctx, q); err != nil {
				return err
			}
			emailed = emailed && n < answersADay
		}
		id, err := q.InsertReport(ctx, row)
		if err != nil {
			return err
		}
		for _, p := range projects {
			if err := q.AddReportedProject(ctx, db.AddReportedProjectParams{ReportID: id, AccountID: p}); err != nil {
				return err
			}
		}
		if emailed {
			if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventReceived, Subject: id.String()}); err != nil {
				return err
			}
		}
		var ip *netip.Addr
		if peer.IsValid() {
			ip = &peer
		}
		_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionReportReceived, ActorIP: ip, TargetType: "report", TargetID: id.String(), Details: map[string]string{"number": row.Number, "kind": row.Kind}})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "take a report", err)
	}
	select {
	case s.came <- struct{}{}:
	default:
	}
	return &reportv1.SendReportResponse{Number: row.Number, ReceivedAt: timestamppb.New(now), Text: textOf(row, h.name), Emailed: emailed}, nil
}

// newNumber makes up the number of a report, such as "R-7KQM-X2PD": without the characters that
// people take for one another.
func newNumber() string {
	const from = "23456789ABCDEFGHJKMNPQRSTVWXYZ" // 30 of them
	b, out := make([]byte, 1), []byte("R-")
	for len(out) < 11 {
		if len(out) == 6 {
			out = append(out, '-')
		}
		if _, _ = rand.Read(b); int(b[0]) < 256/len(from)*len(from) {
			out = append(out, from[int(b[0])%len(from)])
		}
	}
	return string(out)
}

// Run tells the staff of what came in, and forgets what is old, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	look, forget := time.NewTicker(lookEvery), time.NewTicker(forgetEvery)
	defer look.Stop()
	defer forget.Stop()
	for {
		if err := s.tellStaff(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "tell the staff of reports", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.came:
		case <-look.C:
		case <-forget.C:
			if err := s.forget(ctx); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "forget old reports", "error", err)
			}
		}
	}
}

func (s *Service) forget(ctx context.Context) error {
	q, now := s.store.Queries(), s.cfg.Now()
	return errors.Join(q.ForgetReporters(ctx, now.Add(-nameKept)), q.DeleteOldReports(ctx, now.Add(-kept)))
}

// tellStaff writes to the staff about the reports of which they did not hear yet. In a flood of
// reports, one email is about many.
func (s *Service) tellStaff(ctx context.Context) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		rows, err := q.UntoldReports(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		if ok, _ := s.us.AllowPerson(uuid.Nil); !ok {
			return nil // together with those that come until then
		}
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		about, err := q.ReportedProjects(ctx, ids)
		if err != nil {
			return err
		}
		subject, text := staffNotice(rows, about, s.cfg.PublicURL)
		if s.cfg.Tell != nil {
			if _, err := s.cfg.Tell(ctx, tx, q, subject, text); err != nil {
				return err
			}
		}
		return q.SetReportsTold(ctx, db.SetReportsToldParams{Ids: ids, Now: s.cfg.Now()})
	})
}

// Subscribers returns the jobs that write to whoever sent a report.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "reports", Types: []string{eventReceived, eventDecided}, Handle: s.answer}}
}

var errMany = errors.New("many answers to reports go out at the moment: this one waits")

// answer writes to whoever sent a report that it came in, or what was decided.
func (s *Service) answer(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	r, err := q.GetReport(ctx, id)
	if store.IsNotFound(err) || err == nil && (r.Email == "" || e.Type == eventDecided && r.Outcome == "") {
		return nil
	}
	if err != nil {
		return err
	}
	h, err := hostOf(ctx, q, r.BrandID)
	if err != nil {
		return err
	}
	// Anybody can enter anybody's address.
	if ok, _ := s.strangers.AllowPerson(uuid.Nil); !ok {
		return errMany
	}
	subject, text := received(r, s.cfg.PublicURL+"/report")
	if e.Type == eventDecided {
		subject, text = decided(r, h)
	}
	return s.cfg.Send(ctx, r.BrandID, mailer.Email{To: r.Email, From: h.name, ReplyTo: h.shown().GetCustomersEmail(), Subject: subject, Text: text, Language: r.Language})
}
