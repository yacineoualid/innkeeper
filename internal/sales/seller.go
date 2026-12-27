// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var (
	countryCode = regexp.MustCompile(`^[A-Z]{2}$`)
	taxNumber   = regexp.MustCompile(`^([A-Z0-9][A-Z0-9 ./-]{0,49})?$`)
	// An IBAN has its country and two check digits first (ISO 13616).
	ibanLike   = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]+$`)
	iban       = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}$`)
	bankNumber = regexp.MustCompile(`^[A-Z0-9-]{4,34}$`)
	bankCode   = regexp.MustCompile(`^([A-Z0-9-]{4,11})?$`)
	phone      = regexp.MustCompile(`^(\+?[0-9][0-9 ()./-]{4,30})?$`)
)

const (
	maxName    = 200
	maxAddress = 100
	maxLines   = 3
)

// checkIBAN reports whether an IBAN's check digits are right (ISO 7064, mod 97): one
// that was mistyped would send the customers' money elsewhere, or nowhere.
func checkIBAN(n string) bool {
	if !iban.MatchString(n) {
		return false
	}
	rest := 0
	for _, r := range n[4:] + n[:4] {
		if r >= 'A' {
			rest = (rest*100 + int(r-'A') + 10) % 97
		} else {
			rest = (rest*10 + int(r-'0')) % 97
		}
	}
	return rest == 1
}

// tight is a number as banks have it: without the spaces that people write in between.
func tight(n string) string { return strings.ToUpper(strings.Join(strings.Fields(n), "")) }

// checked are the texts of a request, one after the other, until one is wrong.
type checked struct{ err error }

func (c *checked) line(what, text string, least, most int) string {
	text, err := line(what, text, least, most)
	if c.err == nil {
		c.err = err
	}
	return text
}

func (c *checked) match(text string, re *regexp.Regexp, wrong string) string {
	if c.err == nil && !re.MatchString(text) {
		c.err = invalid("%s", wrong)
	}
	return text
}

// parseSeller checks a seller.
func parseSeller(in *salesv1.Seller) (db.UpdateSellerParams, error) {
	c, a := &checked{}, in.GetAddress()
	out := db.UpdateSellerParams{
		LegalName: c.line("the legal name", in.GetLegalName(), 1, maxName),
		TradeName: c.line("the name that people know", in.GetTradeName(), 0, maxName),
		Postcode:  c.line("the postcode", a.GetPostcode(), 0, 20),
		City:      c.line("the city", a.GetCity(), 1, maxAddress),
		Region:    c.line("the state or province", a.GetRegion(), 0, maxAddress),
		Country: c.match(strings.ToUpper(strings.TrimSpace(a.GetCountry())), countryCode,
			"choose a country"),
		Phone:     c.match(strings.TrimSpace(in.GetPhone()), phone, "enter the phone number with digits, such as +33 1 23 45 67 89"),
		TaxNumber: c.match(strings.ToUpper(strings.TrimSpace(in.GetTaxNumber())), taxNumber, "enter the tax number with letters, digits, spaces, dots, slashes and hyphens only"),

		Registration: c.line("the registration", in.GetRegistration(), 0, maxName),
		Currency:     strings.ToUpper(strings.TrimSpace(in.GetCurrency())),
	}
	for _, l := range a.GetLines() {
		if l = c.line("a line of the address", l, 0, maxAddress); l != "" {
			out.AddressLines = append(out.AddressLines, l)
		}
	}
	if b := in.GetBank(); b.GetNumber() != "" || b.GetHolder() != "" || b.GetBankCode() != "" || b.GetBankName() != "" {
		out.BankNumber = tight(b.GetNumber())
		out.BankHolder = c.line("the account's holder", b.GetHolder(), 0, maxName)
		out.BankCode = c.match(tight(b.GetBankCode()), bankCode, "enter the bank's BIC or number with letters, digits and hyphens")
		out.BankName = c.line("the bank's name", b.GetBankName(), 0, maxName)
		switch {
		case c.err != nil:
		case out.BankNumber == "":
			c.err = invalid("enter the number of the bank account, or leave all of it empty")
		case ibanLike.MatchString(out.BankNumber) && !checkIBAN(out.BankNumber):
			c.err = invalid("the IBAN is not right: its check digits do not fit. Compare it with your bank's papers")
		default:
			c.match(out.BankNumber, bankNumber, "enter the IBAN or the account's number with letters, digits and hyphens")
		}
	}
	if c.err != nil {
		return out, c.err
	}
	if len(out.AddressLines) == 0 {
		return out, invalid("enter the street with its number")
	}
	if len(out.AddressLines) > maxLines {
		return out, invalid("the address has more than %d lines before the city: postcode, city and country have fields of their own", maxLines)
	}
	if _, ok := money.CurrencyOf(out.Currency); !ok {
		return out, invalid("choose the currency that new prices begin with")
	}
	if in.GetEmail() != "" {
		var err error
		if out.Email, err = identity.CheckEmail(in.GetEmail()); err != nil {
			return out, err
		}
	}
	return out, nil
}

func sellerMessage(s db.Seller) *salesv1.Seller {
	out := &salesv1.Seller{
		Id: s.ID.String(), LegalName: s.LegalName, TradeName: s.TradeName, Email: s.Email, Phone: s.Phone, TaxNumber: s.TaxNumber,
		Registration: s.Registration, Currency: s.Currency, UpdatedAt: timestamppb.New(s.UpdatedAt),
		Address: &salesv1.PostalAddress{Lines: s.AddressLines, Postcode: s.Postcode, City: s.City, Region: s.Region, Country: s.Country},
	}
	if s.BankNumber != "" {
		out.Bank = &salesv1.BankAccount{Holder: s.BankHolder, Number: s.BankNumber, BankCode: s.BankCode, BankName: s.BankName}
	}
	return out
}

// ReadSeller implements the SellerService.
func (s *Service) ReadSeller(ctx context.Context, _ *salesv1.ReadSellerRequest) (*salesv1.ReadSellerResponse, error) {
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read the seller", err)
	}
	row, err := q.GetSeller(ctx)
	if err == nil {
		return &salesv1.ReadSellerResponse{Seller: sellerMessage(row)}, nil
	}
	if !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read the seller", err)
	}
	// What the setup asked. Its address is one text: only somebody who knows it can say
	// what in it is the city.
	b, err := setup.Business(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the setup's answers", err)
	}
	out := &salesv1.Seller{
		LegalName: b.GetLegalName(), TaxNumber: b.GetTaxId(), Currency: b.GetCurrency(),
		Address: &salesv1.PostalAddress{Country: b.GetCountry()},
	}
	for l := range strings.Lines(b.GetAddress()) {
		if l = strings.TrimSpace(l); l != "" {
			out.Address.Lines = append(out.Address.Lines, l)
		}
	}
	return &salesv1.ReadSellerResponse{Seller: out}, nil
}

// SaveSeller implements the SellerService.
func (s *Service) SaveSeller(ctx context.Context, req *salesv1.SaveSellerRequest) (*salesv1.SaveSellerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	want, err := parseSeller(req.GetSeller())
	if err != nil {
		return nil, err
	}
	want.Now = s.cfg.Now()
	var saved db.Seller
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		// It also keeps two from being the first at once.
		i, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		if err := opened(i.Profile); err != nil {
			return err
		}
		was, err := q.GetSeller(ctx)
		switch {
		case store.IsNotFound(err):
			saved, err = q.InsertSeller(ctx, db.InsertSellerParams{
				LegalName: want.LegalName, TradeName: want.TradeName, AddressLines: want.AddressLines, Postcode: want.Postcode, City: want.City,
				Region: want.Region, Country: want.Country, Email: want.Email, Phone: want.Phone, TaxNumber: want.TaxNumber, Registration: want.Registration,
				BankHolder: want.BankHolder, BankNumber: want.BankNumber, BankCode: want.BankCode, BankName: want.BankName, Currency: want.Currency, Now: want.Now,
			})
		case err == nil:
			want.ID = was.ID
			saved, err = q.UpdateSeller(ctx, want)
		}
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionSellerSaved, "seller", saved.ID, want.Now, sellerDetails(was, saved))
	})
	if err != nil {
		return nil, s.fail(ctx, "save the seller", err)
	}
	return &salesv1.SaveSellerResponse{Seller: sellerMessage(saved)}, nil
}

// sellerDetails says for the audit log what changed. Of a bank account, it has the ends
// of the number: enough to see that it is another one.
func sellerDetails(was, is db.Seller) map[string]string {
	out := map[string]string{"legal_name": is.LegalName}
	add := func(name, old, now string) {
		if old != now {
			out[name], out["old_"+name] = now, old
		}
	}
	address := func(s db.Seller) string {
		return strings.Join(slices.DeleteFunc(append(slices.Clone(s.AddressLines), s.Postcode, s.City, s.Region, s.Country), func(l string) bool { return l == "" }), ", ")
	}
	ends := func(n string) string {
		if len(n) < 12 {
			return strings.Repeat("*", len(n))
		}
		return n[:4] + "…" + n[len(n)-4:]
	}
	add("legal_name", was.LegalName, is.LegalName)
	add("trade_name", was.TradeName, is.TradeName)
	add("address", address(was), address(is))
	add("email", was.Email, is.Email)
	add("phone", was.Phone, is.Phone)
	add("tax_number", was.TaxNumber, is.TaxNumber)
	add("registration", was.Registration, is.Registration)
	add("currency", was.Currency, is.Currency)
	add("bank_holder", was.BankHolder, is.BankHolder)
	add("bank_code", was.BankCode, is.BankCode)
	add("bank_name", was.BankName, is.BankName)
	if was.BankNumber != is.BankNumber {
		out["bank_number"], out["old_bank_number"] = ends(is.BankNumber), ends(was.BankNumber)
	}
	return out
}
