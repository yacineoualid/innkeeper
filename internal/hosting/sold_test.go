// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestSoldDomainNeedsProof: a program of the host's may do what the staff do, but whoever typed the
// domain into it is a stranger (ADR-0065). So a name that leads here already is not served for them.
func TestSoldDomainNeedsProof(t *testing.T) {
	h := newClaiming(t)
	plan := uuid.MustParse(h.plan("Small").GetId())
	program := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "WHMCS", Role: auth.RoleProgram, Program: &auth.Program{May: map[string]auth.Level{"elsewhere": auth.All}}})
	if p, _ := auth.PrincipalFrom(program); !p.Can(auth.PermProjectsManage) {
		t.Fatal("the program may not do what the staff do, so this shows nothing")
	}
	tina := uuid.MustParse(h.tina)
	sell := func(domain string) (made MadeSite, waits string) {
		t.Helper()
		if err := h.svc.ClaimForSite(program, tina, domain); err != nil {
			t.Fatal(err)
		}
		err := h.st.TxPgx(program, func(tx pgx.Tx, q *db.Queries) (err error) {
			if made, err = h.svc.MakeSold(program, tx, q, Sold{Customer: tina, Plan: plan, Domain: domain, By: h.ownerID, IP: netip.MustParseAddr("192.0.2.1")}, h.now); err != nil {
				return err
			}
			waits, err = h.svc.DomainWaits(program, q, tina, domain)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		h.sync() //nolint:contextcheck // the harness has its own
		return made, waits
	}
	served := func(m MadeSite) string {
		h.sites["sold"] = m.Site.String()
		return h.served("sold")
	}

	h.dns["left.example"] = "192.0.2.10"
	made, waits := sell("left.example")
	if made.LeftOut != "" || !strings.Contains(waits, "TXT record") || !strings.Contains(waits, "_innkeeper.left.example") || served(made) != "" {
		t.Errorf("a domain that led here: %q, %q, served at %q", made.LeftOut, waits, served(made))
	}
	h.dns["new.example"] = "198.51.100.7"
	made, waits = sell("new.example")
	if made.LeftOut != "" || waits != "" || served(made) != "new.example www.new.example" {
		t.Errorf("a domain that leads elsewhere: %q, %q, served at %q", made.LeftOut, waits, served(made))
	}
	if made, _ := sell("new.example"); !strings.Contains(made.LeftOut, "new.example already belongs to a site") {
		t.Errorf("a domain that is taken: %q", made.LeftOut)
	}
	// Once it comes here, it is theirs.
	h.dns["new.example"], h.dns["www.new.example"] = "192.0.2.10", "192.0.2.10"
	h.look(time.Minute)
	if got := h.state(h.tina, "new.example"); got != "proven led" {
		t.Errorf("once it leads here, it is %s", got)
	}

	// A site without a domain gets one later, and one that has a domain keeps it.
	bare, _ := sell("")
	name := func(project uuid.UUID, domain string) (leftOut string) {
		t.Helper()
		if err := h.svc.ClaimForSite(program, tina, domain); err != nil {
			t.Fatal(err)
		}
		if err := h.st.TxPgx(program, func(tx pgx.Tx, q *db.Queries) (err error) {
			leftOut, err = h.svc.NameSold(program, tx, q, project, domain, h.now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		h.sync() //nolint:contextcheck // the harness has its own
		return leftOut
	}
	for _, d := range []string{"later.example", "even-later.example"} {
		if got := name(bare.Project, d); got != "" || served(bare) != "later.example www.later.example" {
			t.Errorf("%s: %q, served at %q", d, got, served(bare))
		}
	}
}
