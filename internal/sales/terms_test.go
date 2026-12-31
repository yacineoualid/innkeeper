// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestStandingOf(t *testing.T) {
	now := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	// A version is "asks" or "tells", and holds since yesterday or from tomorrow on.
	make := func(what ...string) []db.ListTermVersionsRow {
		var out []db.ListTermVersionsRow
		for i, w := range what {
			v := db.ListTermVersionsRow{Number: int32(i + 1), Asks: strings.HasPrefix(w, "asks"), HoldsFrom: now.Add(-24 * time.Hour)}
			if strings.HasSuffix(w, "later") {
				v.HoldsFrom = now.Add(24 * time.Hour)
			}
			out = append([]db.ListTermVersionsRow{v}, out...)
		}
		return out
	}
	number := func(v *db.ListTermVersionsRow) int32 {
		if v == nil {
			return 0
		}
		return v.Number
	}
	for name, tc := range map[string]struct {
		versions           []db.ListTermVersionsRow
		agreed             int32
		holds, next, asked int32
	}{
		"nothing":                             {nil, 0, 0, 0, 0},
		"a new customer":                      {make("asks"), 0, 1, 0, 1},
		"who agreed":                          {make("asks"), 1, 1, 0, 0},
		"nobody asks":                         {make("tells"), 0, 1, 0, 0},
		"one that only tells comes after":     {make("asks", "tells"), 1, 2, 0, 0},
		"a new customer agrees to what holds": {make("asks", "tells"), 0, 2, 0, 2},
		"a newer one asks":                    {make("asks", "asks"), 1, 2, 0, 2},
		"one is to come":                      {make("asks", "asks later"), 1, 1, 2, 2},
		"first what holds":                    {make("asks", "asks later"), 0, 1, 2, 1},
		"agreed to what is to come":           {make("asks", "asks later"), 2, 1, 2, 0},
		"what comes only tells":               {make("asks", "tells later"), 1, 1, 2, 0},
		"the first is to come":                {make("asks later"), 0, 0, 1, 1},
		"two are to come":                     {make("asks", "asks later", "tells later"), 1, 1, 3, 3},
	} {
		got := standingOf(tc.versions, tc.agreed, now)
		if number(got.holds) != tc.holds || number(got.next) != tc.next || number(got.asked) != tc.asked {
			t.Errorf("%s: holds %d, next %d, asked %d, want %d, %d, %d", name, number(got.holds), number(got.next), number(got.asked), tc.holds, tc.next, tc.asked)
		}
	}
}

func TestTerms(t *testing.T) {
	h := newHarness(t)
	customer := h.one(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('anna@example.com', 'Anna', 'anna') RETURNING id`)
	h.exec(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'owner')`, customer, id)
	anna := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: "Anna", Email: "anna@example.com"})
	mine := func(ctx context.Context) *salesv1.TermsForCustomer {
		t.Helper()
		res, err := h.s.ListAgreements(ctx, &salesv1.ListAgreementsRequest{CustomerId: customer.String()})
		h.ok("read what holds for them", err)
		if len(res.GetTerms()) != 1 {
			t.Fatalf("they have %v", res)
		}
		return res.GetTerms()[0]
	}

	made, err := h.s.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: "Terms of service", Version: &salesv1.NewVersion{Body: "# Terms\r\n\nBe kind.", Asks: true}})
	h.ok("add a text", err)
	terms := made.GetTerms()
	if len(terms.GetVersions()) != 1 || terms.GetVersions()[0].GetNumber() != 1 || terms.GetVersions()[0].GetCreatedBy() != "Ada" {
		t.Errorf("made %v", terms)
	}
	if len(h.told) != 1 || !strings.HasPrefix(h.told[0], customer.String()+": New version: Terms of service: ") || !strings.Contains(h.told[0], "agree to it here:\nhttps://panel.example.com/panel/products") {
		t.Errorf("told %q", h.told)
	}
	_, err = h.s.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: "terms OF service", Version: &salesv1.NewVersion{Body: "x"}})
	h.code("the same name", err, connect.CodeAlreadyExists, "another text has this name")

	asked := func() []string {
		t.Helper()
		names, err := h.s.Asked(t.Context(), customer)
		h.ok("what is asked of them", err)
		return names
	}
	first := mine(anna).GetAsked()
	if a := asked(); len(a) != 1 || a[0] != "Terms of service" {
		t.Errorf("they are asked to agree to %v", a)
	}
	text, err := h.s.ReadTermsVersion(anna, &salesv1.ReadTermsVersionRequest{VersionId: first.GetId()})
	h.ok("read it", err)
	if text.GetBody() != "# Terms\n\nBe kind." || text.GetName() != "Terms of service" || text.GetNumber() != 1 {
		t.Errorf("it says %v", text)
	}
	agree := func(v *salesv1.TermsVersion) error {
		_, err := h.s.Agree(anna, &salesv1.AgreeRequest{CustomerId: customer.String(), VersionIds: []string{v.GetId()}})
		return err
	}
	h.ok("agree", agree(first))
	if m := mine(anna); m.GetAsked() != nil || len(asked()) != 0 || m.GetAgreement().GetNumber() != 1 || m.GetAgreement().GetBy() != "Anna" || m.GetAgreement().GetEmail() != "anna@example.com" {
		t.Errorf("after they agreed: %v", m)
	}
	if d := h.audited("sales.terms_agreed"); d["name"] != "Terms of service" || d["number"] != "1" || d["customer"] != "Annas Bakery" {
		t.Errorf("the audit log has %v", d)
	}
	h.code("agree twice", agree(first), connect.CodeFailedPrecondition, "load the page again")

	// A second version, from next month on.
	h.now = h.now.Add(time.Hour)
	later := timestamppb.New(h.now.Add(30 * 24 * time.Hour))
	added, err := h.s.AddTermsVersion(h.ctx, &salesv1.AddTermsVersionRequest{TermsId: terms.GetId(), Version: &salesv1.NewVersion{Body: "Be kind, always.", HoldsFrom: later, Asks: true}})
	h.ok("publish another version", err)
	if v := added.GetTerms().GetVersions(); len(v) != 2 || v[0].GetNumber() != 2 || v[1].GetAgreed() != 1 {
		t.Errorf("published %v", v)
	}
	if !strings.Contains(h.told[1], "It holds from 3 February 2027 on.") {
		t.Errorf("told %q", h.told[1])
	}
	if m := mine(anna); m.GetHolds().GetNumber() != 1 || m.GetNext().GetNumber() != 2 || m.GetAsked().GetNumber() != 2 || m.GetNext().GetCreatedBy() != "" || m.GetHolds().GetAgreed() != 0 {
		t.Errorf("before it holds: %v", m)
	}
	_, err = h.s.AddTermsVersion(h.ctx, &salesv1.AddTermsVersionRequest{TermsId: terms.GetId(), Version: &salesv1.NewVersion{Body: "Never mind."}})
	h.code("one that holds before the last", err, connect.CodeFailedPrecondition, "version 2 holds from 3 February 2027 on")
	h.ok("agree to what comes", agree(mine(anna).GetAsked()))
	h.now = later.AsTime().Add(time.Minute)
	if m := mine(anna); m.GetHolds().GetNumber() != 2 || m.GetNext() != nil || m.GetAsked() != nil {
		t.Errorf("once it holds: %v", m)
	}

	// The customer goes, and what they agreed to stays, with their names.
	h.exec(`DELETE FROM memberships WHERE user_id = $1`, id)
	h.exec(`DELETE FROM organizations WHERE id = $1`, customer)
	h.exec(`DELETE FROM users WHERE id = $1`, id)
	var kept string
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT string_agg(customer_name || ', ' || user_name || ', ' || user_email, '; ') FROM agreements WHERE customer_id IS NULL AND user_id IS NULL`).Scan(&kept); err != nil || kept != "Annas Bakery, Anna, anna@example.com; Annas Bakery, Anna, anna@example.com" {
		t.Errorf("kept %q, %v", kept, err)
	}
	for what, sql := range map[string]string{
		"what a version says": `UPDATE term_versions SET body = 'You owe us everything.'`, "when it holds": `UPDATE term_versions SET holds_from = now()`,
		"who agreed": `UPDATE agreements SET user_name = 'Bert'`, "when": `UPDATE agreements SET agreed_at = now()`,
	} {
		if _, err := h.st.Pool().Exec(t.Context(), sql); err == nil || !strings.Contains(err.Error(), "never changes") {
			t.Errorf("%s was changed: %v", what, err)
		}
	}

	// One that somebody agreed to is retired. One to which nobody did goes.
	other, err := h.s.CreateTerms(h.ctx, &salesv1.CreateTermsRequest{Name: "Privacy notice", Version: &salesv1.NewVersion{Body: "We keep little."}})
	h.ok("add another text", err)
	for _, one := range []*salesv1.Terms{terms, other.GetTerms()} {
		_, err := h.s.RetireTerms(h.ctx, &salesv1.RetireTermsRequest{TermsId: one.GetId()})
		h.ok("retire "+one.GetName(), err)
	}
	list, err := h.s.ListTerms(h.ctx, &salesv1.ListTermsRequest{})
	h.ok("list them", err)
	if len(list.GetTerms()) != 1 || list.GetTerms()[0].GetRetiredAt() == nil || list.GetCustomers() != 0 {
		t.Errorf("there are %v", list)
	}
	_, err = h.s.AddTermsVersion(h.ctx, &salesv1.AddTermsVersionRequest{TermsId: terms.GetId(), Version: &salesv1.NewVersion{Body: "x"}})
	h.code("a version of what is retired", err, connect.CodeNotFound, "holds no longer")
}

func TestTermsRefused(t *testing.T) {
	h := newHarness(t)
	for words, r := range map[string]*salesv1.CreateTermsRequest{
		"enter the text's name":       {Version: &salesv1.NewVersion{Body: "x"}},
		"enter the text":              {Name: "Terms", Version: &salesv1.NewVersion{Body: " \n "}},
		"more than 200000 characters": {Name: "Terms", Version: &salesv1.NewVersion{Body: strings.Repeat("é", 200_001)}},
		"a day in the past":           {Name: "Terms", Version: &salesv1.NewVersion{Body: "x", HoldsFrom: timestamppb.New(h.now.Add(-72 * time.Hour))}},
	} {
		_, err := h.s.CreateTerms(h.ctx, r)
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	for _, id := range []string{"", uuid.NewString()} {
		_, err := h.s.ReadTermsVersion(h.ctx, &salesv1.ReadTermsVersionRequest{VersionId: id})
		h.code(fmt.Sprintf("read %q", id), err, connect.CodeNotFound, "no such version")
	}
}

// Nobody on the staff agrees in a customer's name.
func TestOnlyCustomersAgree(t *testing.T) {
	for _, r := range auth.Roles() {
		if (&auth.Principal{Role: r.ID}).Can(auth.PermTermsAgree) {
			t.Errorf("%s can agree for customers", r.ID)
		}
	}
	for _, r := range auth.CustomerRoles() {
		if auth.CustomerCan(r.ID, auth.PermTermsAgree) != (r.ID == auth.CustomerOwner) {
			t.Errorf("a customer's %s: %v", r.ID, auth.CustomerCan(r.ID, auth.PermTermsAgree))
		}
	}
}
