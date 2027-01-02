// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestOrderAtABrand: whoever orders at the address of a brand becomes a customer of that, and nothing
// there says that they are with another one of the same host (ADR-0067).
func TestOrderAtABrand(t *testing.T) {
	h := newShop(t)
	var brand uuid.UUID
	if err := h.st.Pool().QueryRow(t.Context(), `INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`).Scan(&brand); err != nil {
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

	h.at = brands.Brand{ID: brand, Name: "Blue", URL: "https://panel.blue.example", Host: "panel.blue.example", ShopOpen: true}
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
	// The page behind each, and the email with one, name the host as she knows them there.
	q := h.st.Queries()
	for link, want := range map[string]string{links[first.GetToken()]: "Ada Hosting", links[second.GetToken()]: "Blue"} {
		_, token, _ := strings.Cut(link, "#token=")
		raw, err := base64.RawURLEncoding.DecodeString(token)
		h.ok("read the link", err)
		hash := sha256.Sum256(raw)
		at := brands.First
		if want == "Blue" {
			at = brand
		}
		page, err := q.GetOpenInvitationByToken(t.Context(), db.GetOpenInvitationByTokenParams{TokenHash: hash[:], BrandID: at, Now: h.now})
		h.ok("open the link", err)
		email, err := q.InvitationToEmail(t.Context(), db.InvitationToEmailParams{ID: page.ID, Now: h.now})
		h.ok("read what the email says", err)
		if page.Host != want || email.Host != want {
			t.Errorf("the page is of %q, and the email of %q, want %q", page.Host, email.Host, want)
		}
	}
}

// TestShopOfABrand: the shop is closed at the address of a brand until somebody opens it there, and it
// sells what is on sale, by its name (ADR-0067, decision 23).
func TestShopOfABrand(t *testing.T) {
	h := newShop(t)
	id := h.one(`INSERT INTO brands (seller_id, name, host, email, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', 'hello@blue.example', now(), now()) RETURNING id`)
	h.at = brands.Brand{ID: id, Name: "Blue", URL: "https://panel.blue.example", Host: "panel.blue.example", Email: "hello@blue.example"}
	front := func() *shopv1.ReadShopfrontResponse {
		t.Helper()
		f, err := h.s.ReadShopfront(h.stranger(), &shopv1.ReadShopfrontRequest{Language: "en"})
		h.ok("look at the shop", err)
		return f
	}
	if f := front(); f.GetOpen() || len(f.GetGoods()) != 0 || f.GetHost() != "Blue" {
		t.Errorf("before anybody opened it: %v", f)
	}
	if _, err := h.s.Quote(h.stranger(), &shopv1.QuoteRequest{PriceId: h.small, Language: "en", Buyer: anna()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a price there: %v", err)
	}
	h.at.ShopOpen = true
	if f := front(); !f.GetOpen() || len(f.GetGoods()) != 1 || f.GetHost() != "Blue" || f.GetFoot().GetHelpEmail() != "hello@blue.example" {
		t.Errorf("open: %v", f)
	}
	placed := h.places(h.small, "", "en", anna())
	o, err := h.s.ReadOrder(h.stranger(), &shopv1.ReadOrderRequest{Token: placed.GetToken()})
	h.ok("read the order", err)
	if o.GetOrder().GetHost() != "Blue" || o.GetOrder().GetHostEmail() != "hello@blue.example" {
		t.Errorf("the order is with %q, %q", o.GetOrder().GetHost(), o.GetOrder().GetHostEmail())
	}
	h.set(false, false)
	if f := front(); f.GetOpen() {
		t.Error("it is open while the shop is closed")
	}
}
