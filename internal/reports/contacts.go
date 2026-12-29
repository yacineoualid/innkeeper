// SPDX-License-Identifier: AGPL-3.0-only

package reports

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	reportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/report/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// usual is the language if nobody chose one.
const usual = "en"

func languageOr(language, other string) string {
	if language == "de" || language == "en" {
		return language
	}
	return other
}

// host is who hosts here, as others see them.
type host struct {
	// offered says that somebody else can have something here.
	offered        bool
	name, language string
	// email is that of who sells, and brand the one that somebody entered for a brand.
	email, brand, country string
	// sells says that there is somebody who sells, who has set in which language customers are
	// written to.
	sells   bool
	entered *reportv1.ReportContacts
}

// usa says that the law of the USA counts for copyright: if the host is there, or has named
// somebody to its Copyright Office.
func (h host) usa() bool { return h.country == "US" || h.entered.GetCopyrightAgent() != nil }

// shown are the contacts that the page has: where nothing was entered, those of who sells.
func (h host) shown() *reportv1.ReportContacts {
	out := &reportv1.ReportContacts{
		CustomersEmail: cmp.Or(h.brand, h.entered.GetCustomersEmail(), h.email), AuthoritiesLanguages: h.entered.GetAuthoritiesLanguages(), CopyrightAgent: h.entered.GetCopyrightAgent(),
	}
	out.AuthoritiesEmail = cmp.Or(h.entered.GetAuthoritiesEmail(), out.GetCustomersEmail())
	if len(out.GetAuthoritiesLanguages()) == 0 {
		out.AuthoritiesLanguages = []string{h.language}
		if h.language != "en" {
			out.AuthoritiesLanguages = append(out.AuthoritiesLanguages, "en")
		}
	}
	return out
}

// hostOf is the host as the people of a brand know them.
func hostOf(ctx context.Context, q *db.Queries, brand uuid.UUID) (host, error) {
	i, err := q.GetInstallation(ctx)
	if err != nil {
		return host{}, err
	}
	h := host{offered: setup.Has(i.Profile, setup.FeatureCustomers), language: usual, entered: &reportv1.ReportContacts{}}
	seller, err := sellers.At(ctx, q, brand)
	switch {
	case store.IsNotFound(err):
		b, err := setup.Business(ctx, q)
		if err != nil {
			return h, err
		}
		h.name, h.country = b.GetLegalName(), b.GetCountry()
	case err != nil:
		return h, err
	default:
		h.sells, h.name, h.email, h.country = true, cmp.Or(seller.TradeName, seller.LegalName), seller.Email, seller.Country
	}
	name, email, err := brands.Entered(ctx, q, brand)
	if err != nil {
		return h, err
	}
	h.name, h.brand = cmp.Or(name, h.name), email
	if h.country == "DE" || h.country == "AT" {
		h.language = "de"
	} else if l, err := sales.UsualLanguage(ctx, q, seller.ID); err != nil {
		return h, err
	} else {
		h.language = languageOr(l, usual)
	}
	row, err := q.GetReportContacts(ctx)
	if store.IsNotFound(err) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	h.entered = &reportv1.ReportContacts{AuthoritiesEmail: row.AuthoritiesEmail, AuthoritiesLanguages: row.AuthoritiesLanguages, CustomersEmail: row.CustomersEmail}
	if row.AgentName != "" {
		h.entered.CopyrightAgent = &reportv1.CopyrightAgent{Name: row.AgentName, Address: row.AgentAddress, Phone: row.AgentPhone, Email: row.AgentEmail}
	}
	return h, nil
}

// HostFor is who hosts a customer, as they know them; with uuid.Nil, for whoever is at the address
// of a brand.
func HostFor(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error) {
	brand := brands.Here(ctx).ID
	if customer != uuid.Nil {
		var err error
		if brand, err = brands.Of(ctx, q, customer); err != nil {
			return suspend.Host{}, err
		}
	}
	h, err := hostOf(ctx, q, brand)
	if err != nil {
		return suspend.Host{}, err
	}
	out := suspend.Host{Name: h.name, Email: h.shown().GetCustomersEmail(), Language: h.language, USA: h.usa()}
	if h.sells {
		out.Language, err = sales.LanguageOf(ctx, q, customer)
	}
	return out, err
}

// ReadReportContacts implements the ReportService.
func (s *Service) ReadReportContacts(ctx context.Context, _ *reportv1.ReadReportContactsRequest) (*reportv1.ReadReportContactsResponse, error) {
	h, err := hostOf(ctx, s.store.Queries(), brands.First)
	if err != nil {
		return nil, s.fail(ctx, "read where the host is reached", err)
	}
	return &reportv1.ReadReportContactsResponse{Contacts: h.entered, Shown: h.shown(), Url: s.cfg.PublicURL + "/report"}, nil
}

// languageCode is one of ISO 639, such as "de".
var languageCode = regexp.MustCompile(`^[a-z]{2}$`)

// SaveReportContacts implements the ReportService.
func (s *Service) SaveReportContacts(ctx context.Context, req *reportv1.SaveReportContactsRequest) (*reportv1.SaveReportContactsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	in, now := req.GetContacts(), s.cfg.Now()
	row := db.SaveReportContactsParams{AuthoritiesLanguages: []string{}, AgentAddress: []string{}, Now: now}
	email := func(to *string, what, in string) {
		if err != nil || strings.TrimSpace(in) == "" {
			return
		}
		if *to, err = identity.CheckEmail(in); err != nil {
			err = form.Invalid("enter an email address for %s, such as name@example.com, or leave it empty", what)
		}
	}
	email(&row.AuthoritiesEmail, "the authorities", in.GetAuthoritiesEmail())
	email(&row.CustomersEmail, "customers", in.GetCustomersEmail())
	for _, l := range in.GetAuthoritiesLanguages() {
		if l = strings.ToLower(strings.TrimSpace(l)); err == nil && !languageCode.MatchString(l) {
			err = form.Invalid("write each language with its two letters, such as de or en")
		}
		if !slices.Contains(row.AuthoritiesLanguages, l) {
			row.AuthoritiesLanguages = append(row.AuthoritiesLanguages, l)
		}
	}
	if err == nil && len(row.AuthoritiesLanguages) > 24 {
		err = form.Invalid("name at most 24 languages")
	}
	if a := in.GetCopyrightAgent(); a != nil && err == nil {
		// All four are what the law of the USA wants on the page.
		if row.AgentName, err = form.Line("the agent's name", a.GetName(), 1, maxName); err == nil {
			row.AgentPhone, err = form.Line("the agent's telephone number", a.GetPhone(), 1, 40)
		}
		for _, l := range a.GetAddress() {
			if l, lerr := form.Line("the agent's address", l, 0, maxLine); lerr != nil {
				err = cmp.Or(err, lerr)
			} else if l != "" {
				row.AgentAddress = append(row.AgentAddress, l)
			}
		}
		if err == nil && (len(row.AgentAddress) == 0 || len(row.AgentAddress) > 8) {
			err = form.Invalid("enter the agent's address, in at most 8 lines")
		}
		if err == nil && a.GetEmail() == "" {
			err = form.Invalid("enter the agent's email address")
		}
		email(&row.AgentEmail, "the agent", a.GetEmail())
	}
	if err != nil {
		return nil, err
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SaveReportContacts(ctx, row); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionReportContactsSaved, "installation", uuid.Nil, now, map[string]string{
			"authorities": row.AuthoritiesEmail, "customers": row.CustomersEmail, "copyright_agent": row.AgentName,
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "save where the host is reached", err)
	}
	return &reportv1.SaveReportContactsResponse{}, nil
}
