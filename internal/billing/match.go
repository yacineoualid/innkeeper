// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// bill is one that a transfer may be for.
type bill struct {
	id, customer         uuid.UUID
	number, customerName string
	buyerName, currency  string
	reference            string
	owed                 int64
}

// match is what a transfer is probably for.
type match struct {
	customer     uuid.UUID
	customerName string
	bill         *bill
	why          billingv1.BankMatch
	certain      bool
}

// plain leaves the letters and digits of a text, in capitals: "INV-2027/0001" is
// "INV20270001". That is how a reference has a number.
func plain(s string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c >= '0' && c <= '9' || c >= 'A' && c <= 'Z':
			return c
		case c >= 'a' && c <= 'z':
			return c - 'a' + 'A'
		}
		return -1
	}, s)
}

// mostPieces is how many pieces a number may be broken into, by its own signs, by whoever
// types it, and by banks that break lines where they like.
const mostPieces = 8

// wordsIn are all runs of up to eight pieces of a text, put together. A bill's number that
// stands in the text is one of them.
func wordsIn(text string) []string {
	pieces := strings.FieldsFunc(text, func(c rune) bool { return plain(string(c)) == "" })
	var out []string
	for i := range pieces {
		word := ""
		for j := i; j < min(len(pieces), i+mostPieces); j++ {
			if word += plain(pieces[j]); len(word) > 40 {
				break
			}
			out = append(out, word)
		}
	}
	return out
}

// legalForms and the like say nothing of who somebody is.
var legalForms = []string{"gmbh", "mbh", "ag", "ug", "kg", "ohg", "gbr", "ek", "co", "ltd", "llc", "inc", "limited", "bv", "nv", "sa", "sas", "sarl", "srl", "spa", "ab", "as", "oy", "aps", "sro", "doo", "haftungsbeschrankt", "herr", "frau", "mr", "mrs", "dr", "und", "and", "the", "ou", "oder"}

// Banks write Müller as Mueller, or as Muller. All three are the last one here.
var (
	oneLetter = strings.NewReplacer("ß", "ss", "ø", "o", "ł", "l", "đ", "d")
	umlauts   = strings.NewReplacer("ae", "a", "oe", "o", "ue", "u")
)

// nameWords are the words of a name that tell people apart, without accents.
func nameWords(name string) []string {
	name = oneLetter.Replace(strings.ToLower(name))
	if s, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), name); err == nil {
		name = s
	}
	name = umlauts.Replace(name)
	var out []string
	for _, w := range strings.FieldsFunc(name, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) }) {
		if len(w) > 1 && !slices.Contains(legalForms, w) {
			out = append(out, w)
		}
	}
	return out
}

// sameName reports whether one name has all words of the other, in any order: banks write
// "EXAMPLE, ANNA", and firms are longer on paper than on their account.
func sameName(a, b string) bool {
	x, y := nameWords(a), nameWords(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) == 0 || len(x) == 1 && len(x[0]) < 4 {
		return false
	}
	for _, w := range x {
		if !slices.Contains(y, w) {
			return false
		}
	}
	return true
}

// known is what transfers are compared with.
type known struct {
	// named are the bills whose numbers stand in the transfers, by the number without signs.
	named map[string][]bill
	owed  []bill
	// accounts are those that paid before, and for whom.
	accounts map[string][]db.CustomersOfAccountsRow
}

func readKnown(ctx context.Context, q *db.Queries, seller uuid.UUID, entries []db.BankEntry) (known, error) {
	out := known{named: map[string][]bill{}, accounts: map[string][]db.CustomersOfAccountsRow{}}
	if len(entries) == 0 {
		return out, nil
	}
	seen := map[string]bool{}
	var words, accounts []string
	for _, e := range entries {
		if e.PayerAccount != "" {
			accounts = append(accounts, e.PayerAccount)
		}
		for _, w := range wordsIn(e.Reference + " " + e.Text) {
			if strings.HasPrefix(w, "RF") && len(w) > 4 && !seen[w[4:]] { // a reference has the number after four signs
				seen[w[4:]] = true
				words = append(words, w[4:])
			}
			if !seen[w] {
				seen[w] = true
				words = append(words, w)
			}
		}
	}
	named, err := q.InvoicesInTransfers(ctx, db.InvoicesInTransfersParams{SellerID: seller, Words: words})
	if err != nil {
		return out, err
	}
	for _, r := range named {
		key := r.Reference[4:]
		out.named[key] = append(out.named[key], bill{id: r.ID, customer: r.CustomerID, number: r.Number, customerName: r.CustomerName, currency: r.Currency, reference: r.Reference, owed: r.Owed})
	}
	owed, err := q.InvoicesOwed(ctx, seller)
	if err != nil {
		return out, err
	}
	for _, r := range owed {
		out.owed = append(out.owed, bill{id: r.ID, customer: r.CustomerID, number: r.Number, customerName: r.CustomerName, buyerName: r.BuyerName, currency: r.Currency, reference: r.Reference, owed: r.Owed})
	}
	paid, err := q.CustomersOfAccounts(ctx, db.CustomersOfAccountsParams{SellerID: seller, Accounts: accounts})
	if err != nil {
		return out, err
	}
	for _, r := range paid {
		out.accounts[r.PayerAccount] = append(out.accounts[r.PayerAccount], r)
	}
	return out, nil
}

// match finds out what an entry is for.
func (k known) match(e db.BankEntry) match {
	named, ok := k.byNumber(e)
	if ok && named.certain {
		return named
	}
	if m := k.byAmount(e); m.certain || !ok {
		return m
	}
	return named
}

// byAmount looks at what is owed, who paid, and from which account.
func (k known) byAmount(e db.BankEntry) match {
	var fits []bill
	for _, b := range k.owed {
		if b.currency == e.Currency && b.owed == e.Amount {
			fits = append(fits, b)
		}
	}
	paid := k.accounts[e.PayerAccount]
	if len(paid) == 1 {
		m := match{customer: paid[0].CustomerID, customerName: paid[0].CustomerName, why: billingv1.BankMatch_BANK_MATCH_ACCOUNT}
		for i, b := range fits {
			if b.customer == m.customer {
				m.bill, m.certain = &fits[i], true
				break // the one that is due first
			}
		}
		return m
	}
	var theirs []bill
	for _, b := range fits {
		if sameName(e.Payer, b.customerName) || sameName(e.Payer, b.buyerName) {
			theirs = append(theirs, b)
		}
	}
	oneCustomer := func(all []bill) bool {
		return len(all) > 0 && !slices.ContainsFunc(all, func(b bill) bool { return b.customer != all[0].customer })
	}
	switch {
	case oneCustomer(theirs):
		return match{customer: theirs[0].customer, customerName: theirs[0].customerName, bill: &theirs[0], why: billingv1.BankMatch_BANK_MATCH_NAME, certain: true}
	case oneCustomer(fits):
		return match{customer: fits[0].customer, customerName: fits[0].customerName, bill: &fits[0], why: billingv1.BankMatch_BANK_MATCH_AMOUNT}
	}
	return match{}
}

// byNumber looks for the number of a bill, or its reference. If the bills of two customers
// are named, nobody can say.
func (k known) byNumber(e db.BankEntry) (match, bool) {
	var out match
	found := false
	for _, w := range wordsIn(e.Reference + " " + e.Text) {
		why, key := billingv1.BankMatch_BANK_MATCH_NUMBER, w
		if strings.HasPrefix(w, "RF") && len(w) > 4 && len(k.named[w[4:]]) > 0 {
			why, key = billingv1.BankMatch_BANK_MATCH_REFERENCE, w[4:]
		}
		for i, b := range k.named[key] {
			if why == billingv1.BankMatch_BANK_MATCH_REFERENCE && b.reference != w || b.currency != e.Currency {
				continue
			}
			// "2027" or "0001" may stand there for many reasons.
			sure := why == billingv1.BankMatch_BANK_MATCH_REFERENCE || b.owed == e.Amount || len(key) >= 6 && strings.ContainsFunc(key, unicode.IsLetter)
			if !sure && len(key) < 4 {
				continue
			}
			if found && out.customer != b.customer {
				if sure && out.certain {
					return match{}, false
				}
				if !sure {
					continue
				}
			}
			if !found || sure && !out.certain {
				out, found = match{customer: b.customer, customerName: b.customerName, bill: &k.named[key][i], why: why, certain: sure}, true
			}
		}
	}
	return out, found
}
