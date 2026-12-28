// SPDX-License-Identifier: AGPL-3.0-only

package mailbox

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/emersion/go-msgauth/dkim"
	"golang.org/x/net/publicsuffix"
)

// mostSignatures is how many signatures of an email are looked at: each costs a question in the DNS.
const mostSignatures = 5

// Sure reports whether an email is from whom it says (ADR-0054, decision 12): a signature of the
// sender's own domain is on it, and it was written to one of the mailbox's addresses. Without that, one
// that somebody once sent to another person could be sent on to here by them. An error says that the
// DNS did not answer, so that nobody knows yet.
func Sure(ctx context.Context, raw []byte, e Email, mine []string, lookup func(ctx context.Context, name string) ([]string, error)) (bool, error) {
	_, domain, ok := strings.Cut(e.Address, "@")
	if !ok || e.doubled {
		return false, nil
	}
	to := func(all []string) bool {
		return slices.ContainsFunc(all, func(a string) bool {
			return slices.ContainsFunc(mine, func(m string) bool { return strings.EqualFold(m, a) })
		})
	}
	inTo, inCc := to(e.To), to(e.Cc)
	if !inTo && !inCc {
		return false, nil
	}
	all, _ := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{
		LookupTXT: func(name string) ([]string, error) { return lookup(ctx, name) }, MaxVerifications: mostSignatures,
	})
	var later error
	for _, v := range all {
		if !sameOwner(v.Domain, domain) {
			continue
		}
		if v.Err != nil {
			if dkim.IsTempFail(v.Err) {
				later = v.Err
			}
			continue
		}
		signed := func(key string) bool {
			return slices.ContainsFunc(v.HeaderKeys, func(k string) bool { return strings.EqualFold(k, key) })
		}
		// To whom it goes has to be signed, or it says nothing.
		if inTo && signed("To") || inCc && signed("Cc") {
			return true, nil
		}
	}
	return false, later
}

// sameOwner reports whether two domains belong to one owner, such as mail.example.com and
// example.com, and not two below a name such as co.uk.
func sameOwner(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSuffix(a, ".")), strings.ToLower(strings.TrimSuffix(b, "."))
	if a == b {
		return a != ""
	}
	one, err := publicsuffix.EffectiveTLDPlusOne(a)
	two, err2 := publicsuffix.EffectiveTLDPlusOne(b)
	return err == nil && err2 == nil && one == two
}
