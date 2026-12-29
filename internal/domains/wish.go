// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What somebody orders is looked at before they pay: whether they can have the domain, and whether
// all that it needs is there (ADR-0053, decisions 14 to 16).

// maxUnpaid is how many domains a customer can have whose first bill is not paid, and for which no
// money is on its way: each costs the host something at once, and none can be given back.
const maxUnpaid = 3

// Fault is why a domain cannot be ordered.
type Fault int

// The faults. Those with a text have it from elsewhere, in English.
const (
	// NotAName is for what cannot stand before an ending.
	NotAName Fault = iota + 1
	NotSold
	Taken
	Premium
	// NobodyKnows is for a registrar who does not answer now.
	NobodyKnows
	// Missing and Wrong are about what was entered of the holder: Field says what.
	Missing
	Wrong
	// WrongPhone is for a number without the code of its country.
	WrongPhone
	// Refused is what the registrar would not take. Text says why.
	Refused
	// NoTarget is for a domain that leads nowhere, and WrongServer for a name server that cannot be
	// one: Field is its name.
	NoTarget
	WrongServer
	// NoPlace is for a project or a site that cannot have it. Text says why.
	NoPlace
	// PayFirst is for a customer who has some that they did not pay.
	PayFirst
	// NotOut is for a domain that somebody wants back and that did not run out, or whose bill they only
	// have to pay. NoWayBack is for one that the host does not get back, and TooLate for one that costs
	// more by now than when they ordered it.
	NotOut
	NoWayBack
	TooLate
	// NobodyHasIt is for a domain that somebody wants to move here and that is free, NotMovable for an
	// ending where that does not go by a code, IsHere for one that is with us, NoCode if the code is
	// missing, and Signed for one whose DNS is signed elsewhere.
	NobodyHasIt
	NotMovable
	IsHere
	NoCode
	Signed
)

// OrderError is why a domain cannot be ordered, for whoever orders it. The shop has the words.
type OrderError struct {
	Kind        Fault
	Field, Text string
}

func (f *OrderError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("the domain cannot be ordered (%d) %s %s", f.Kind, f.Field, f.Text))
}

func fault(k Fault) error { return &OrderError{Kind: k} }

// Fields of a holder, as faults name them.
const (
	FieldFirstName = "first_name"
	FieldLastName  = "last_name"
	FieldStreet    = "street"
	FieldPostcode  = "postcode"
	FieldCity      = "city"
	FieldCountry   = "country"
	FieldEmail     = "email"
	FieldPhone     = "phone"
	FieldFirm      = "firm"
	FieldRegion    = "region"
)

// Wish is a domain that somebody wants, as it came in.
type Wish struct {
	Name          string
	Holder        *domainv1.Holder
	Project, Site string
	NameServers   []string
	// Code and Records are for one that they move here: the secret of its present provider, and what of
	// its DNS goes along.
	Code    string
	Records []*hostingv1.Record
}

// Wanted is a wish that can be fulfilled.
type Wanted struct {
	Name          string
	Sold          Sold
	Holder        *domainv1.Holder
	Project, Site *uuid.UUID
	NameServers   []string
	// Voucher says that the voucher of the order is for the domain, and not for the hosting.
	Voucher bool
	// Back is one that they had, and that ran out. Nil for a new one. BackLate says that they pay for
	// more than a year, as the registry wants that by now.
	Back     *uuid.UUID
	BackLate bool
	// Nowhere is for one of these whose project is gone.
	Nowhere bool
	// Brought is one that they have with another registrar, and move here with a Code. Records are
	// those of its DNS that go along.
	Brought bool
	Code    string
	Records []byte
}

// Want finds a domain that somebody asks a seller about, and says whether they can have it, or with moves whether
// they can move it here. An error for them is a *OrderError. If a registrar has to be asked, may is
// called first, and what it returns is the error.
func (s *Service) Want(ctx context.Context, q *db.Queries, seller uuid.UUID, staff bool, name string, moves bool, may func() error) (Wanted, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	all, err := s.Sold(ctx, q, seller, staff)
	if err != nil {
		return Wanted{}, err
	}
	endings := make([]string, len(all))
	for i, e := range all {
		endings[i] = e.Ending.Name
	}
	before, ending, ok := registrar.Split(name, endings)
	if !ok {
		return Wanted{}, fault(NotSold)
	}
	if before != label(before) || !labelLike.MatchString(before) {
		return Wanted{}, fault(NotAName)
	}
	out := Wanted{Name: name, Sold: all[slices.Index(endings, ending)], Brought: moves}
	if moves && !out.Sold.Ending.MovesByCode {
		return out, fault(NotMovable)
	}
	if _, err := q.LivingDomain(ctx, name); err == nil && moves {
		return out, fault(IsHere)
	} else if err == nil {
		return out, fault(Taken) // also one with an account for trying out
	} else if !store.IsNotFound(err) {
		return out, err
	}
	if _, known := s.found.get(foundKey(Name{Label: before, Sold: out.Sold}), s.now()); !known {
		if err := may(); err != nil {
			return out, err
		}
	}
	switch free := s.Free(ctx, before, []Sold{out.Sold})[0]; {
	case moves && free == registrar.IsTaken:
		return out, nil
	case moves && free != registrar.IsUnknown:
		return out, fault(NobodyHasIt)
	case free == registrar.IsFree:
		return out, nil
	case free == registrar.IsTaken:
		return out, fault(Taken)
	case free == registrar.IsPremium:
		return out, fault(Premium)
	}
	return out, fault(NobodyKnows)
}

// Check looks at all of a wish of a customer whose name Want found. language is that in which the
// registrar writes to the holder.
func (s *Service) Check(ctx context.Context, q *db.Queries, customer uuid.UUID, w Wish, want Wanted, language string) (Wanted, error) {
	if n, err := q.UnpaidDomains(ctx, customer); err != nil {
		return want, err
	} else if n >= maxUnpaid {
		return want, fault(PayFirst)
	}
	want, err := s.CheckHolder(want, w.Holder, language)
	if err != nil {
		return want, err
	}
	if want.Brought {
		return s.whereBrought(ctx, customer, w, want)
	}
	return s.where(ctx, customer, w, want)
}

// CheckHolder looks at whose a domain is to be: whether all is there, and whether its registrar takes
// it. An error for them is a *OrderError.
func (s *Service) CheckHolder(want Wanted, holder *domainv1.Holder, language string) (Wanted, error) {
	var err error
	if want.Holder, err = cleanHolder(holder); err != nil {
		return want, err
	}
	c, err := s.registrarOf(want.Sold.Registrar)
	if err != nil {
		return want, err
	}
	switch err := c.Fits(holderFor(want.Holder, language), want.Sold.Ending.Name); {
	case errors.Is(err, registrar.ErrRefused):
		return want, &OrderError{Kind: Refused, Text: because(err)}
	}
	return want, err
}

// because is what stands behind an error's own words.
func because(err error) string {
	text := err.Error()
	for _, is := range []error{registrar.ErrRefused, registrar.ErrCannot} {
		text = strings.TrimPrefix(text, is.Error()+": ")
	}
	return text
}

// where looks at where the domain is to lead.
func (s *Service) where(ctx context.Context, customer uuid.UUID, w Wish, want Wanted) (Wanted, error) {
	if w.Project == "" {
		return elsewhere(w, want)
	}
	if s.cfg.Hosting == nil {
		return want, fault(NoTarget)
	}
	project, err := uuid.Parse(w.Project)
	if err != nil {
		return want, fault(NoTarget)
	}
	want.Project = &project
	site := uuid.Nil
	if w.Site != "" {
		if site, err = uuid.Parse(w.Site); err != nil {
			return want, fault(NoTarget)
		}
		want.Site = &site
	}
	may := s.cfg.Hosting.MayRegister
	if want.Brought {
		may = s.cfg.Hosting.MayBring
	}
	err = may(ctx, customer, project, site, want.Name)
	var refused *connect.Error
	if errors.As(err, &refused) {
		return want, &OrderError{Kind: NoPlace, Text: strings.TrimSuffix(refused.Message(), ".")}
	}
	return want, err
}

// mostServers is how many name servers a domain can have that every registry takes.
const mostServers = 6

func elsewhere(w Wish, want Wanted) (Wanted, error) {
	for _, n := range w.NameServers {
		if n = strings.TrimSuffix(strings.TrimSpace(n), "."); n == "" {
			continue
		}
		server, err := zone.CheckDomain(n)
		// One below the domain itself needs its address at the registry, too.
		if err != nil || server == want.Name || strings.HasSuffix(server, "."+want.Name) {
			return want, &OrderError{Kind: WrongServer, Field: n}
		}
		if !slices.Contains(want.NameServers, server) {
			want.NameServers = append(want.NameServers, server)
		}
	}
	if len(want.NameServers) < 2 || len(want.NameServers) > mostServers {
		return want, fault(NoTarget)
	}
	return want, nil
}

const maxHolderField = 100

var countryLike = regexp.MustCompile(`^[A-Z]{2}$`)

// cleanHolder returns a holder as all registries can take them, or a *OrderError.
func cleanHolder(in *domainv1.Holder) (*domainv1.Holder, error) {
	var bad error
	line := func(field, text string, needed bool) string {
		text = strings.Join(strings.Fields(text), " ")
		switch {
		case bad != nil:
		case text == "" && needed:
			bad = &OrderError{Kind: Missing, Field: field}
		case len(text) > maxHolderField || strings.ContainsFunc(text, unicode.IsControl):
			bad = &OrderError{Kind: Wrong, Field: field}
		}
		return text
	}
	out := &domainv1.Holder{
		FirstName: line(FieldFirstName, in.GetFirstName(), true), LastName: line(FieldLastName, in.GetLastName(), true), Firm: line(FieldFirm, in.GetFirm(), false),
		Street: line(FieldStreet, in.GetStreet(), true), Postcode: line(FieldPostcode, in.GetPostcode(), true), City: line(FieldCity, in.GetCity(), true), Region: line(FieldRegion, in.GetRegion(), false),
		Country: strings.ToUpper(line(FieldCountry, in.GetCountry(), true)), Email: line(FieldEmail, in.GetEmail(), true), Phone: line(FieldPhone, in.GetPhone(), true),
	}
	if bad != nil {
		return nil, bad
	}
	if !countryLike.MatchString(out.GetCountry()) {
		return nil, &OrderError{Kind: Wrong, Field: FieldCountry}
	}
	if a, err := mail.ParseAddress(out.GetEmail()); err != nil || a.Address != out.GetEmail() || strings.ContainsFunc(out.GetEmail(), func(r rune) bool { return r > unicode.MaxASCII }) {
		return nil, &OrderError{Kind: Wrong, Field: FieldEmail}
	}
	phone, err := registrar.Phone(out.GetPhone())
	if err != nil {
		return nil, fault(WrongPhone)
	}
	out.Phone = phone
	for _, a := range in.GetAnswers() {
		if _, ok := questions[a.GetQuestion()]; ok && a.GetValue() != "" && len(a.GetValue()) <= 3 {
			out.Answers = append(out.Answers, &domainv1.DomainAnswer{Question: a.GetQuestion(), Value: strings.ToUpper(a.GetValue())})
		}
	}
	return out, nil
}

var questions = map[domainv1.DomainQuestion]registrar.Question{
	domainv1.DomainQuestion_DOMAIN_QUESTION_US_NEXUS:       registrar.AsksUSNexus,
	domainv1.DomainQuestion_DOMAIN_QUESTION_US_PURPOSE:     registrar.AsksUSPurpose,
	domainv1.DomainQuestion_DOMAIN_QUESTION_EU_CITIZENSHIP: registrar.AsksEUCitizenship,
}

// Asks are the questions of an ending, as the contract has them.
func (e Sold) Asks() []domainv1.DomainQuestion {
	var out []domainv1.DomainQuestion
	for _, a := range e.Ending.Asks {
		for m, q := range questions {
			if string(q) == a {
				out = append(out, m)
			}
		}
	}
	slices.Sort(out)
	return out
}

// LeadsHere says whether a domain can lead to a project here, which takes name servers.
func (s *Service) LeadsHere(ctx context.Context, q *db.Queries) (bool, error) {
	if s.cfg.Hosting == nil {
		return false, nil
	}
	names, err := s.cfg.Hosting.NameServers(ctx, q, uuid.Nil)
	return len(names) > 0, err
}

// HolderBefore is who the holder of a customer's last domain was. Nil if they have none.
func (s *Service) HolderBefore(ctx context.Context, q *db.Queries, customer uuid.UUID) (*domainv1.Holder, error) {
	raw, err := q.LastHolder(ctx, customer)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var h domainv1.Holder
	return &h, protojson.Unmarshal(raw, &h)
}

// holderFor is a holder as a registrar gets them.
func holderFor(h *domainv1.Holder, language string) registrar.Holder {
	out := registrar.Holder{
		FirstName: h.GetFirstName(), LastName: h.GetLastName(), Firm: h.GetFirm(), Street: h.GetStreet(), Postcode: h.GetPostcode(), City: h.GetCity(), Region: h.GetRegion(), Country: h.GetCountry(),
		Email: h.GetEmail(), Phone: h.GetPhone(), Language: language, Answers: map[registrar.Question]string{},
	}
	for _, a := range h.GetAnswers() {
		out.Answers[questions[a.GetQuestion()]] = a.GetValue()
	}
	return out
}

// Keep writes down for which domain an order is.
func (s *Service) Keep(ctx context.Context, q *db.Queries, order, price uuid.UUID, w Wanted) error {
	holder, err := protojson.Marshal(w.Holder)
	if err != nil {
		return err
	}
	servers := w.NameServers
	if servers == nil {
		servers = []string{}
	}
	var code []byte
	if w.Code != "" {
		if code, err = s.cfg.Keyring.Seal([]byte(w.Code), codeAAD(w.Name)); err != nil {
			return err
		}
	}
	return q.InsertOrderDomain(ctx, db.InsertOrderDomainParams{
		OrderID: order, Name: w.Name, PriceID: price, RegistrarID: w.Sold.Registrar.ID, Holder: holder, ProjectID: w.Project, SiteID: w.Site, NameServers: servers, Voucher: w.Voucher, BackID: w.Back, BackLate: w.BackLate,
		Brought: w.Brought, CodeSealed: code, Records: w.Records,
	})
}

// Start begins to register the domain of an order that is accepted. One that goes to a site which is
// yet to be made waits for Place. If somebody here was faster, it is a *OrderError, or, if the order
// is paid already, its money goes back at its turn.
func (s *Service) Start(ctx context.Context, q *db.Queries, order, customer, subscription uuid.UUID, paid bool, now time.Time) error {
	o, err := q.GetOrderDomain(ctx, order)
	if err != nil {
		return err
	}
	if o.BackID != nil {
		return s.startBack(ctx, q, o, customer, subscription, now)
	}
	d, err := q.InsertDomain(ctx, db.InsertDomainParams{OrderID: order, CustomerID: customer, SubscriptionID: subscription, Now: now})
	if store.IsNotFound(err) {
		switch {
		case !paid && o.Brought:
			return fault(IsHere)
		case !paid:
			return fault(Taken)
		}
		// By then, the payment is in the books.
		_, err = q.InsertDomainBack(ctx, db.InsertDomainBackParams{OrderID: order, CustomerID: customer, SubscriptionID: subscription, Now: now, NextAt: now.Add(askSoon)})
		return err
	}
	if err != nil {
		return err
	}
	if err := q.ForgetOrderedCode(ctx, order); err != nil {
		return err
	}
	if label, ending := registrar.Cut(d.Name); ending != "" {
		s.found.drop(d.RegistrarID.String() + " " + label + "." + ending)
	}
	return nil
}

// Place says to which project the domain of an order leads, now that it is there, and to which of its
// sites, or nil for none. Wake has it registered at once.
func (s *Service) Place(ctx context.Context, q *db.Queries, order, project uuid.UUID, site *uuid.UUID, wordPress bool, now time.Time) error {
	_, err := q.PlaceDomain(ctx, db.PlaceDomainParams{OrderID: order, ProjectID: &project, SiteID: site, Moves: wordPress && site != nil, Now: now})
	return err
}

// NoPlace is about the domain of an order whose site is not made any more. Its money goes back.
func (s *Service) NoPlace(ctx context.Context, q *db.Queries, order uuid.UUID, now time.Time) error {
	_, err := q.DomainWithoutPlace(ctx, db.DomainWithoutPlaceParams{OrderID: order, Now: now})
	return err
}
