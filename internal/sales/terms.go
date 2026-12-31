// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/withdrawal"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxTermsName = 80
	maxTermsBody = 200_000
)

var (
	errNoTerms    = connect.NewError(connect.CodeNotFound, "there is no such text, or it holds no longer")
	errNoVersion  = connect.NewError(connect.CodeNotFound, "there is no such version")
	errTermsTaken = connect.NewError(connect.CodeAlreadyExists, "another text has this name: add a version to it, or retire it")
	errAnother    = connect.NewError(connect.CodeFailedPrecondition, "this is not what you are asked to agree to any more: load the page again, and read the newest version")
)

// termsRoles are what texts can be.
var termsRoles = map[salesv1.TermsRole]string{
	salesv1.TermsRole_TERMS_ROLE_TERMS: "terms", salesv1.TermsRole_TERMS_ROLE_PRIVACY: "privacy", salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL: "withdrawal", salesv1.TermsRole_TERMS_ROLE_PROVIDER: "provider",
	salesv1.TermsRole_TERMS_ROLE_ACCESSIBILITY: "accessibility", salesv1.TermsRole_TERMS_ROLE_DATA: "data", salesv1.TermsRole_TERMS_ROLE_OTHER: "other",
}

func parseRole(r salesv1.TermsRole) (string, error) {
	if r == salesv1.TermsRole_TERMS_ROLE_UNSPECIFIED {
		return "other", nil
	}
	name := termsRoles[r]
	if name == "" {
		return "", invalid("say what the text is")
	}
	return name, nil
}

// version is a version of a text that is to be published.
type version struct {
	body  string
	words []words
	from  time.Time
	asks  bool
	later bool
}

func parseVersion(in *salesv1.NewVersion, now time.Time) (version, error) {
	body, err := paragraphs("the text", in.GetBody(), maxTermsBody)
	if err != nil {
		return version{}, err
	}
	if body == "" {
		return version{}, invalid("enter the text")
	}
	out := version{body: body, from: now, asks: in.GetAsks()}
	for _, w := range in.GetWords() {
		one, err := parseWords("the text", w.GetLanguage(), w.GetName(), w.GetBody(), maxTermsName, maxTermsBody)
		if err != nil {
			return version{}, err
		}
		if one.text == "" {
			return version{}, invalid("enter the text in the other language, too")
		}
		if slices.ContainsFunc(out.words, func(o words) bool { return o.language == one.language }) {
			return version{}, errTwice
		}
		out.words = append(out.words, one)
	}
	if in.GetHoldsFrom() != nil {
		from := in.GetHoldsFrom().AsTime()
		// The day of today began some hours ago.
		if from.Before(now.Add(-48 * time.Hour)) {
			return version{}, invalid("a version cannot hold from a day in the past: nobody could read it then")
		}
		if from.After(now) {
			out.from, out.later = from, true
		}
	}
	return out, nil
}

func versionMessage(v db.ListTermVersionsRow) *salesv1.TermsVersion {
	return &salesv1.TermsVersion{
		Id: v.ID.String(), Number: uint32(v.Number), HoldsFrom: timestamppb.New(v.HoldsFrom), Asks: v.Asks, //nolint:gosec // counts from 1
		CreatedAt: timestamppb.New(v.CreatedAt), CreatedBy: v.CreatedByName, Agreed: uint32(v.Agreed), Language: v.Language, Languages: v.Languages, //nolint:gosec // a count
	}
}

// texts are all of a seller's, with their versions, the newest first.
type texts struct {
	all      []db.Term
	versions map[uuid.UUID][]db.ListTermVersionsRow
}

// readTexts are those of a seller.
func readTexts(ctx context.Context, q *db.Queries, seller uuid.UUID) (texts, error) {
	out := texts{versions: map[uuid.UUID][]db.ListTermVersionsRow{}}
	var err error
	if out.all, err = q.ListTerms(ctx, seller); err != nil {
		return out, err
	}
	rows, err := q.ListTermVersions(ctx, seller)
	for _, v := range rows {
		out.versions[v.TermsID] = append(out.versions[v.TermsID], v)
	}
	return out, err
}

func (t texts) message(one db.Term) *salesv1.Terms {
	m := &salesv1.Terms{Id: one.ID.String(), Name: one.Name, Role: valueOf(termsRoles, one.Role)}
	for _, v := range t.versions[one.ID] {
		m.Versions = append(m.Versions, versionMessage(v))
	}
	if one.RetiredAt != nil {
		m.RetiredAt = timestamppb.New(*one.RetiredAt)
	}
	return m
}

// text is one as the contract has it, after a change.
func (s *Service) text(ctx context.Context, seller, id uuid.UUID) (*salesv1.Terms, error) {
	all, err := readTexts(ctx, s.store.Queries(), seller)
	if err != nil {
		return nil, s.fail(ctx, "read the terms", err)
	}
	i := slices.IndexFunc(all.all, func(t db.Term) bool { return t.ID == id })
	if i < 0 {
		return nil, errNoTerms
	}
	return all.message(all.all[i]), nil
}

// ListTerms implements the TermsService.
func (s *Service) ListTerms(ctx context.Context, _ *salesv1.ListTermsRequest) (*salesv1.ListTermsResponse, error) {
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list the terms", err)
	}
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list the terms", err)
	}
	all, err := readTexts(ctx, q, seller)
	if err != nil {
		return nil, s.fail(ctx, "list the terms", err)
	}
	customers, err := q.ListCustomerIDs(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "count the customers", err)
	}
	usual, err := UsualLanguage(ctx, q, seller)
	if err != nil {
		return nil, s.fail(ctx, "read the usual language", err)
	}
	out := &salesv1.ListTermsResponse{Customers: uint32(len(customers)), Language: usual} //nolint:gosec // a count
	for _, t := range all.all {
		out.Terms = append(out.Terms, all.message(t))
	}
	return out, nil
}

// publish adds a version to a text, and has the customers' owners know.
func (s *Service) publish(ctx context.Context, tx pgx.Tx, q *db.Queries, by caller, t db.Term, v version, now time.Time) error {
	usual, err := UsualLanguage(ctx, q, t.SellerID)
	if err != nil {
		return err
	}
	made, err := q.InsertTermVersion(ctx, db.InsertTermVersionParams{TermsID: t.ID, Body: v.body, Language: usual, HoldsFrom: v.from, Asks: v.asks, Now: now, By: &by.User})
	if err != nil {
		return err
	}
	for _, w := range v.words {
		if w.language == usual {
			return invalid("the text itself is in %s, your usual language: enter the other one beside it", languageNames[usual])
		}
		if err := q.InsertTermWords(ctx, db.InsertTermWordsParams{VersionID: made.ID, Language: w.language, Name: w.name, Body: w.text}); err != nil {
			return err
		}
	}
	all := map[string]string{"name": t.Name, "number": strconv.Itoa(int(made.Number)), "holds_from": v.from.UTC().Format(time.DateOnly), "asks": strconv.FormatBool(v.asks)}
	if err := s.record(ctx, q, by, audit.ActionTermsPublished, "terms", t.ID, now, all); err != nil || s.cfg.Tell == nil {
		return err
	}
	from := "It holds from now on."
	if v.later {
		from = "It holds from " + v.from.UTC().Format("2 January 2006") + " on."
	}
	todo := "You need not do anything. You can read it here:"
	if v.asks {
		todo = "Please read it, and agree to it here:"
	}
	text := "There is a new version of “" + t.Name + "”. " + from + "\n\n" + todo + "\n" + s.cfg.PublicURL + "/panel/products\n"
	customers, err := q.ListCustomerIDs(ctx, t.SellerID)
	if err != nil {
		return err
	}
	for _, c := range customers {
		if _, err := s.cfg.Tell(ctx, tx, q, c, "New version: "+t.Name, text); err != nil {
			return err
		}
	}
	return nil
}

// CreateTerms implements the TermsService.
func (s *Service) CreateTerms(ctx context.Context, req *salesv1.CreateTermsRequest) (*salesv1.CreateTermsResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	name, err := line("the text's name", req.GetName(), 1, maxTermsName)
	if err != nil {
		return nil, err
	}
	role, err := parseRole(req.GetRole())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	v, err := parseVersion(req.GetVersion(), now)
	if err != nil {
		return nil, err
	}
	var id, seller uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		var err error
		if seller, err = sellers.AskedID(ctx, q); err != nil {
			return err
		}
		if err := roleFree(ctx, q, seller, role, uuid.Nil); err != nil {
			return err
		}
		t, err := q.InsertTerms(ctx, db.InsertTermsParams{SellerID: seller, Name: name, Role: role, Now: now})
		if store.IsUniqueViolation(err) {
			return errTermsTaken
		}
		if err != nil {
			return err
		}
		id = t.ID
		return s.publish(ctx, tx, q, by, t, v, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "add a text", err)
	}
	t, err := s.text(ctx, seller, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.CreateTermsResponse{Terms: t}, nil
}

func lockTerms(ctx context.Context, q *db.Queries, id string) (db.Term, error) {
	u, err := uuid.Parse(id)
	if err != nil {
		return db.Term{}, errNoTerms
	}
	if err := keepOpen(ctx, q); err != nil {
		return db.Term{}, err
	}
	t, err := q.LockTerms(ctx, u)
	if store.IsNotFound(err) || err == nil && t.RetiredAt != nil {
		return t, errNoTerms
	}
	return t, err
}

// AddTermsVersion implements the TermsService.
func (s *Service) AddTermsVersion(ctx context.Context, req *salesv1.AddTermsVersionRequest) (*salesv1.AddTermsVersionResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	v, err := parseVersion(req.GetVersion(), now)
	if err != nil {
		return nil, err
	}
	var id, seller uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		t, err := lockTerms(ctx, q, req.GetTermsId())
		if err != nil {
			return err
		}
		id, seller = t.ID, t.SellerID
		all, err := readTexts(ctx, q, seller)
		if err != nil {
			return err
		}
		// Each version holds until the next one does.
		if last := all.versions[t.ID]; len(last) > 0 && v.from.Before(last[0].HoldsFrom) {
			return connect.NewError(connect.CodeFailedPrecondition,
				"version "+strconv.Itoa(int(last[0].Number))+" holds from "+last[0].HoldsFrom.UTC().Format("2 January 2006")+" on: a newer one cannot hold before it")
		}
		return s.publish(ctx, tx, q, by, t, v, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "publish a version", err)
	}
	t, err := s.text(ctx, seller, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.AddTermsVersionResponse{Terms: t}, nil
}

// RetireTerms implements the TermsService.
func (s *Service) RetireTerms(ctx context.Context, req *salesv1.RetireTermsRequest) (*salesv1.RetireTermsResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := lockTerms(ctx, q, req.GetTermsId())
		if err != nil {
			return err
		}
		all, err := readTexts(ctx, q, t.SellerID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(all.versions[t.ID], func(v db.ListTermVersionsRow) bool { return v.Ever > 0 }) {
			err = q.RetireTerms(ctx, db.RetireTermsParams{ID: t.ID, Now: now})
		} else {
			err = q.DeleteTerms(ctx, t.ID)
		}
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionTermsRetired, "terms", t.ID, now, map[string]string{"name": t.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "retire a text", err)
	}
	return &salesv1.RetireTermsResponse{}, nil
}

// roleFree returns an error if another text of the seller that holds is that already.
func roleFree(ctx context.Context, q *db.Queries, seller uuid.UUID, role string, but uuid.UUID) error {
	if role == "other" {
		return nil
	}
	all, err := q.ListTerms(ctx, seller)
	if err != nil {
		return err
	}
	for _, t := range all {
		if t.RetiredAt == nil && t.Role == role && t.ID != but {
			return connect.NewError(connect.CodeAlreadyExists, "you have a text for that, “"+t.Name+"”: add a version to it, or say that it is something else")
		}
	}
	return nil
}

// SetTermsRole implements the TermsService.
func (s *Service) SetTermsRole(ctx context.Context, req *salesv1.SetTermsRoleRequest) (*salesv1.SetTermsRoleResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	role, err := parseRole(req.GetRole())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	var id, seller uuid.UUID
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		t, err := lockTerms(ctx, q, req.GetTermsId())
		if err != nil {
			return err
		}
		if id, seller = t.ID, t.SellerID; t.Role == role {
			return nil
		}
		if err := roleFree(ctx, q, seller, role, id); err != nil {
			return err
		}
		if err := q.SetTermsRole(ctx, db.SetTermsRoleParams{ID: id, Role: role}); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionTermsRole, "terms", id, now, map[string]string{"name": t.Name, "role": role})
	})
	if err != nil {
		return nil, s.fail(ctx, "say what a text is", err)
	}
	t, err := s.text(ctx, seller, id)
	if err != nil {
		return nil, err
	}
	return &salesv1.SetTermsRoleResponse{Terms: t}, nil
}

// DraftTerms implements the TermsService.
func (s *Service) DraftTerms(ctx context.Context, req *salesv1.DraftTermsRequest) (*salesv1.DraftTermsResponse, error) {
	if req.GetRole() != salesv1.TermsRole_TERMS_ROLE_WITHDRAWAL {
		return nil, connect.NewError(connect.CodeNotFound, "there is no text to begin with for this: it has to fit your business")
	}
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "draft a text", err)
	}
	seller, err := sellers.Asked(ctx, q)
	if store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "say first who sells: the text has your name and address in it")
	}
	if err != nil {
		return nil, s.fail(ctx, "draft a text", err)
	}
	usual, err := UsualLanguage(ctx, q, seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "draft a text", err)
	}
	about := withdrawal.About{Name: seller.LegalName, Phone: seller.Phone, Email: seller.Email, URL: s.cfg.PublicURL + "/withdraw"}
	place := strings.TrimSpace(seller.Postcode + " " + seller.City)
	out := &salesv1.DraftTermsResponse{}
	for _, l := range languages(usual) {
		about.Address = strings.Join(append(slices.Clone(seller.AddressLines), place, paper.Country(l, seller.Country)), ", ")
		if t, ok := withdrawal.For(l, about); ok {
			out.Words = append(out.Words, &salesv1.TermsWords{Language: l, Name: t.Name, Body: t.Body})
		}
	}
	return out, nil
}

// ReadTermsVersion implements the TermsService.
func (s *Service) ReadTermsVersion(ctx context.Context, req *salesv1.ReadTermsVersionRequest) (*salesv1.ReadTermsVersionResponse, error) {
	id, err := uuid.Parse(req.GetVersionId())
	if err != nil {
		return nil, errNoVersion
	}
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read a version", err)
	}
	row, err := q.GetTermVersion(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoVersion
	}
	if err != nil {
		return nil, s.fail(ctx, "read a version", err)
	}
	v := row.TermVersion
	out := &salesv1.ReadTermsVersionResponse{Name: row.Name, Number: uint32(v.Number), HoldsFrom: timestamppb.New(v.HoldsFrom), Body: v.Body, Language: v.Language} //nolint:gosec // counts from 1
	others, err := q.ListTermWords(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read a version", err)
	}
	for _, w := range others {
		out.Words = append(out.Words, &salesv1.TermsWords{Language: w.Language, Name: w.Name, Body: w.Body})
	}
	return out, nil
}

// standing is how a text is with a customer.
type standing struct {
	holds, next, asked *db.ListTermVersionsRow
}

// standingOf works it out from the versions, the newest first, and the newest one to
// which the customer agreed.
func standingOf(versions []db.ListTermVersionsRow, agreed int32, now time.Time) standing {
	var out standing
	for i := range versions {
		v := &versions[i]
		if v.HoldsFrom.After(now) {
			if out.next == nil {
				out.next = v
			}
		} else if out.holds == nil {
			out.holds = v
		}
	}
	// Whoever is asked agrees to what holds, and not to an older one that asked first. If
	// that is settled, they are asked about what comes.
	asks := func(upTo *db.ListTermVersionsRow, from int32) bool {
		return upTo != nil && slices.ContainsFunc(versions, func(v db.ListTermVersionsRow) bool { return v.Asks && v.Number > from && v.Number <= upTo.Number })
	}
	switch {
	case asks(out.holds, agreed):
		out.asked = out.holds
	case out.holds == nil && asks(out.next, agreed), out.holds != nil && asks(out.next, max(agreed, out.holds.Number)):
		out.asked = out.next
	}
	return out
}

func (s *Service) agreements(ctx context.Context, q *db.Queries, customer uuid.UUID, now time.Time) ([]*salesv1.TermsForCustomer, error) {
	seller, err := sellers.IDOf(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	all, err := readTexts(ctx, q, seller)
	if err != nil {
		return nil, err
	}
	agreed, err := q.ListAgreements(ctx, customer)
	if err != nil {
		return nil, err
	}
	var out []*salesv1.TermsForCustomer
	for _, t := range all.all {
		if t.RetiredAt != nil {
			continue
		}
		m := &salesv1.TermsForCustomer{TermsId: t.ID.String(), Name: t.Name}
		var last int32
		for _, a := range agreed {
			if a.TermsID != t.ID || a.Number <= last {
				continue
			}
			last = a.Number
			m.Agreement = &salesv1.Agreement{Number: uint32(a.Number), By: a.UserName, Email: a.UserEmail, At: timestamppb.New(a.AgreedAt)} //nolint:gosec // counts from 1
			if a.Ip != nil {
				m.Agreement.Ip = a.Ip.String()
			}
		}
		at := standingOf(all.versions[t.ID], last, now)
		for to, v := range map[**salesv1.TermsVersion]*db.ListTermVersionsRow{&m.Holds: at.holds, &m.Next: at.next, &m.Asked: at.asked} {
			if v != nil {
				*to = versionMessage(*v)
				(*to).Agreed, (*to).CreatedBy = 0, "" // of the others, and of the staff
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// Asked returns the names of the texts to which a customer is asked to agree; none where nothing is sold.
func (s *Service) Asked(ctx context.Context, customer uuid.UUID) ([]string, error) {
	q := s.store.Queries()
	if err := open(ctx, q); errors.Is(err, form.ErrClosed) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	all, err := s.agreements(ctx, q, customer, s.cfg.Now())
	var out []string
	for _, t := range all {
		if t.GetAsked() != nil {
			out = append(out, t.GetName())
		}
	}
	return out, err
}

// ListAgreements implements the TermsService.
func (s *Service) ListAgreements(ctx context.Context, req *salesv1.ListAgreementsRequest) (*salesv1.ListAgreementsResponse, error) {
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q := s.store.Queries()
	err = open(ctx, q)
	var out []*salesv1.TermsForCustomer
	if err == nil {
		out, err = s.agreements(ctx, q, id, s.cfg.Now())
	}
	if err != nil {
		return nil, s.fail(ctx, "read what a customer agreed to", err)
	}
	return &salesv1.ListAgreementsResponse{Terms: out}, nil
}

// Agree implements the TermsService.
func (s *Service) Agree(ctx context.Context, req *salesv1.AgreeRequest) (*salesv1.AgreeResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	if len(req.GetVersionIds()) == 0 {
		return nil, invalid("say to what you agree")
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		org, err := q.LockCustomer(ctx, customer)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		all, err := s.agreements(ctx, q, customer, now)
		if err != nil {
			return err
		}
		for _, id := range req.GetVersionIds() {
			i := slices.IndexFunc(all, func(t *salesv1.TermsForCustomer) bool { return t.GetAsked().GetId() == id })
			if id == "" || i < 0 {
				return errAnother
			}
			row := db.InsertAgreementParams{
				VersionID: uuid.MustParse(id), CustomerID: customer, UserID: &p.UserID, CustomerName: org.Name, UserName: p.Name, UserEmail: p.Email, Now: now,
			}
			if by.IP.IsValid() {
				row.Ip = &by.IP
			}
			if _, err := q.InsertAgreement(ctx, row); err != nil {
				return err
			}
			if err := s.record(ctx, q, by, audit.ActionTermsAgreed, "customer", customer, now, map[string]string{
				"customer": org.Name, "name": all[i].GetName(), "number": strconv.Itoa(int(all[i].GetAsked().GetNumber())),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "note an agreement", err)
	}
	return &salesv1.AgreeResponse{}, nil
}
