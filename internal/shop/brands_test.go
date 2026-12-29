// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
)

// TestOrderAtABrand: whoever orders at the address of a brand becomes a customer of that, and nothing
// there says that they are with another one of the same host (ADR-0067).
func TestOrderAtABrand(t *testing.T) {
	h := newShop(t)
	var brand uuid.UUID
	if err := h.st.Pool().QueryRow(t.Context(), `INSERT INTO brands (name, host, created_at, updated_at) VALUES ('Blue', 'panel.blue.example', now(), now()) RETURNING id`).Scan(&brand); err != nil {
		t.Fatal(err)
	}
	_, err := h.sales.CreateVoucher(h.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "welcome", Kind: salesv1.VoucherKind_VOUCHER_KIND_NO_FEE, NewOnly: true}})
	h.ok("make a voucher", err)
	problem := func() string {
		t.Helper()
		_, q := h.ask(h.small, "welcome", "en", anna())
		return q.GetVoucherProblem()
	}
	first := h.places(h.small, "", "en", anna())
	h.pays(first.GetToken(), goodCard)
	h.finish(first.GetToken())
	if problem() == "" {
		t.Error("she is new at the first one still")
	}

	h.at = brands.Brand{ID: brand, Name: "Blue", URL: "https://panel.blue.example", Host: "panel.blue.example"}
	if why := problem(); why != "" {
		t.Errorf("the other one says %q", why)
	}
	if busy, err := h.st.Queries().BrandHasPeople(t.Context(), brand); err != nil || busy.People || busy.Ordering {
		t.Errorf("before: %v, %v", busy, err)
	}
	second := h.places(h.small, "", "en", anna())
	if busy, err := h.st.Queries().BrandHasPeople(t.Context(), brand); err != nil || busy.People || !busy.Ordering {
		t.Errorf("while she orders: %v, %v", busy, err)
	}
	h.pays(second.GetToken(), goodCard)
	h.finish(second.GetToken())
	h.state(second.GetToken(), orderAccepted)
	if busy, err := h.st.Queries().BrandHasPeople(t.Context(), brand); err != nil || !busy.People || busy.Ordering {
		t.Errorf("afterwards: %v, %v", busy, err)
	}
	for token, want := range map[string]uuid.UUID{first.GetToken(): brands.First, second.GetToken(): brand} {
		if got, err := h.st.Queries().BrandOfCustomer(t.Context(), h.row(token).CustomerID); err != nil || got != want {
			t.Errorf("a customer of %s, %v, want %s", got, err, want)
		}
	}
	// Each has a link of its own, at the address where she ordered.
	h.at = brands.Brand{}
	links := map[string]string{}
	for _, token := range []string{first.GetToken(), second.GetToken()} {
		res, err := h.s.OpenAccount(h.stranger(), &shopv1.OpenAccountRequest{Token: token})
		h.ok("get into the account", err)
		links[token] = res.GetUrl()
	}
	if !strings.HasPrefix(links[first.GetToken()], "https://panel.example.com/invite#token=") || !strings.HasPrefix(links[second.GetToken()], "https://panel.blue.example/invite#token=") {
		t.Errorf("the links are %v", links)
	}
}
