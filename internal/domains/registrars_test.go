// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider/openprovidertest"
	"github.com/yacineoualid/innkeeper/internal/registrar/opensrs/opensrstest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

const (
	atOpenprovider = domainv1.RegistrarKind_REGISTRAR_KIND_OPENPROVIDER
	atOpenSRS      = domainv1.RegistrarKind_REGISTRAR_KIND_OPENSRS
)

func TestConnect(t *testing.T) {
	h := newHarness(t)
	for name, c := range map[string]struct {
		kind         domainv1.RegistrarKind
		user, secret string
	}{
		"no registrar":           {0, "x", "y"},
		"no name":                {atOpenSRS, " ", opensrstest.Key},
		"no secret":              {atOpenSRS, opensrstest.Username, "  "},
		"a wrong password":       {atOpenprovider, openprovidertest.Username, "not-this-one"},
		"a wrong key":            {atOpenSRS, opensrstest.Username, "not-this-one"},
		"a name of two lines":    {atOpenSRS, "ada\nhosting", opensrstest.Key},
		"what no registrar uses": {atOpenSRS, opensrstest.Username, strings.Repeat("not-this-one", 50)},
	} {
		if _, err := h.connect(c.kind, c.user, c.secret, false); connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Contains(err.Error(), "not-this-one") {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.opensrs.Elsewhere = true
	if _, err := h.connect(atOpenSRS, opensrstest.Username, opensrstest.Key, false); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "Add the server's address") {
		t.Errorf("from another address: %v", err)
	}
	h.opensrs.Elsewhere = false
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	if _, err := h.connect(atOpenSRS, opensrstest.Username, opensrstest.Key, false); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("no answer: %v", err)
	}
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(false) })
	if n := h.number(`SELECT count(*) FROM registrars`); n != 0 {
		t.Fatalf("%d were kept", n)
	}

	r, err := h.connect(atOpenprovider, " "+openprovidertest.Username+" ", openprovidertest.Password+"\n", false)
	h.ok(err)
	if r.GetKind() != atOpenprovider || r.GetAccountId() != "4711" || r.GetAccountName() != openprovidertest.Company || r.GetUsername() != openprovidertest.Username || r.GetTrial() || r.GetBalance().GetUnits() != 100_00 || r.GetBalance().GetCurrency() != "EUR" {
		t.Errorf("%v", r)
	}
	if n := h.number(`SELECT count(*) FROM registrars WHERE position($1::bytea IN secret_sealed) > 0`, []byte(openprovidertest.Password)); n != 0 {
		t.Error("the password is not sealed")
	}
	if _, err = h.connect(atOpenSRS, opensrstest.Username, opensrstest.Key, false); err != nil {
		t.Fatal(err)
	}
	if all := h.registrars(); len(all) != 2 || all[1].GetKind() != atOpenSRS || all[1].GetBalance().GetCurrency() != "USD" {
		t.Errorf("%v", all)
	}

	// The same account again is the same row, and another one has to wait.
	again, err := h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, false)
	if err != nil || again.GetId() != r.GetId() {
		t.Errorf("%v, %v", again, err)
	}
	if _, err := h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("the one for trying out, beside: %v", err)
	}

	if _, err := h.s.DisconnectRegistrar(h.ctx, &domainv1.DisconnectRegistrarRequest{Id: r.GetId()}); err != nil {
		t.Fatal(err)
	}
	if len(h.registrars()) != 1 || h.number(`SELECT count(*) FROM registrars WHERE secret_sealed IS NOT NULL`) != 1 {
		t.Error("the secret is still there")
	}
	for _, id := range []string{r.GetId(), "x", ""} {
		if _, err := h.s.DisconnectRegistrar(h.ctx, &domainv1.DisconnectRegistrarRequest{Id: id}); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("disconnect %q: %v", id, err)
		}
	}
	// What was registered through it goes on where it was.
	if again, err = h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, false); err != nil || again.GetId() != r.GetId() {
		t.Errorf("%v, %v", again, err)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action LIKE 'domain.registrar%' AND NOT details::text LIKE '%password%'`); n != 5 {
		t.Errorf("%d entries in the audit log", n)
	}
}

func TestNobodySells(t *testing.T) {
	h := newHarness(t)
	h.exec(`UPDATE installation SET profile = 'personal_server'`)
	if _, err := h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("where nothing is sold: %v", err)
	}
	h.exec(`UPDATE installation SET profile = 'commercial_shared'`)
	h.exec(`UPDATE sellers SET legal_name = ''`) // nobody has said who sells
	if _, err := h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, false); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Seller") {
		t.Errorf("without a seller: %v", err)
	}
}

// Each hour Innkeeper looks how much money is there. What the staff have to see to, they hear
// of once.
func TestLooks(t *testing.T) {
	h := newHarness(t)
	r, err := h.connect(atOpenSRS, opensrstest.Username, opensrstest.Key, false)
	h.ok(err)
	h.opensrs.World.Set(func(w *registrartest.World) { w.SetBalance(12_34) })
	h.pass(time.Hour)
	h.ok(h.s.CheckRegistrars(t.Context()))
	if r := h.registrars()[0]; r.GetBalance().GetUnits() != 12_34 || !r.GetCheckedAt().AsTime().Equal(h.now) {
		t.Errorf("%v", r)
	}

	// No answer is not something that somebody can see to, and what is known stays.
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	last := h.now
	h.pass(time.Hour)
	if err := h.s.CheckRegistrars(t.Context()); err == nil {
		t.Error("nobody notices that there was no answer")
	}
	if r := h.registrars()[0]; r.GetProblem() != "" || r.GetBalance().GetUnits() != 12_34 || !r.GetCheckedAt().AsTime().Equal(last) || len(h.staff) != 0 {
		t.Errorf("%v, %v", r, h.staff)
	}
	if _, err := h.s.CheckRegistrar(h.ctx, &domainv1.CheckRegistrarRequest{Id: r.GetId()}); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("by hand: %v", err)
	}
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(false) })

	h.opensrs.Elsewhere = true
	since := h.now
	for range 3 {
		if err := h.s.CheckRegistrars(t.Context()); err == nil {
			t.Error("nobody notices")
		}
		h.pass(time.Hour)
	}
	if r := h.registrars()[0]; !strings.Contains(r.GetProblem(), "takes no calls from this server") || !r.GetProblemSince().AsTime().Equal(since) {
		t.Errorf("%v", r)
	}
	if len(h.staff) != 1 || !strings.Contains(h.staff[0], "https://panel.example.com/console/sales/domains") {
		t.Errorf("the staff heard %q", h.staff)
	}
	if res, err := h.s.CheckRegistrar(h.ctx, &domainv1.CheckRegistrarRequest{Id: r.GetId()}); err != nil || res.GetRegistrar().GetProblem() == "" {
		t.Errorf("by hand: %v, %v", res, err)
	}
	h.opensrs.Elsewhere = false
	if res, err := h.s.CheckRegistrar(h.ctx, &domainv1.CheckRegistrarRequest{Id: r.GetId()}); err != nil || res.GetRegistrar().GetProblem() != "" || res.GetRegistrar().GetProblemSince() != nil {
		t.Errorf("mended: %v, %v", res, err)
	}
}

// Innkeeper stays signed in, and signs in anew with another password.
func TestStaysSignedIn(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, false)
	h.ok(err)
	before := h.openprovider.SignIns()
	for range 5 {
		h.ok(h.s.CheckRegistrars(t.Context()))
	}
	if n := h.openprovider.SignIns() - before; n != 1 {
		t.Errorf("it signed in %d times", n)
	}
	_, err = h.connect(atOpenprovider, openprovidertest.Username, openprovidertest.Password, false)
	h.ok(err)
	h.ok(h.s.CheckRegistrars(t.Context()))
	if n := h.openprovider.SignIns() - before; n != 3 {
		t.Errorf("after the password was entered again, it signed in %d times", n)
	}
}
