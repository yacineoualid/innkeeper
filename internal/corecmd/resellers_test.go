// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// agencies adds two resellers to the hotel (ADR-0068): Rosa, with her member Max, and Lea, who only
// reads; and Pit. Each has a project of their own and a customer with one: Rosa has Carl, and Pit
// Dana.
func (h *hotel) agencies() (rosas, carls, pits, danas things) {
	h.t.Helper()
	plan := func(name string, of *uuid.UUID) uuid.UUID {
		id := h.one(`INSERT INTO plans (name, reseller_id, created_at, updated_at) VALUES ($1, $2, now(), now()) RETURNING id`, name, of)
		for kind, most := range map[string]int64{"cpu": 200, "memory": 4 << 30, "processes": 500, "disk_space": 50 << 30} {
			h.one(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, $2, $3) RETURNING plan_id`, id, kind, most)
		}
		return id
	}
	hosts := plan("berts largest", nil)
	blue := h.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Berts Blue', 'panel.blue.example', now(), now()) RETURNING id`)
	much := h.one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) VALUES ('Much', $1, now(), now()) RETURNING id`, hosts)
	ticket := func(own things, name, customer string, of *uuid.UUID) {
		id := h.one(`INSERT INTO tickets (number, thread, customer_id, topic, subject, state, since, language, created_at, changed_at, reseller_id) VALUES ($1, $1, $2, 'other', $1, 'open', now(), 'en', now(), now(), $3) RETURNING id`, "T-"+name, customer, of)
		own[optionsv1.Names_NAMES_TICKET] = id.String()
		message := h.one(`INSERT INTO ticket_messages (ticket_id, kind, name, body, at) VALUES ($1, 'customer', $2, 'Please help', now()) RETURNING id`, id, name)
		sealed, err := h.keyring.Seal([]byte("hunter2"), []byte("ticket secret "+message.String()))
		if err != nil {
			h.t.Fatal(err)
		}
		h.one(`UPDATE ticket_messages SET had_secret = true, secret_sealed = $2 WHERE id = $1 RETURNING id`, message, sealed)
		own[optionsv1.Names_NAMES_TICKET_MESSAGE] = message.String()
	}
	agency := func(name string, roles map[uuid.UUID]string) (things, uuid.UUID) {
		org := h.organization("customer", name+"s agency", roles)
		h.one(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now()) RETURNING organization_id`, org, much)
		own := h.project(name+"s", h.node, org, h.place)
		own[optionsv1.Names_NAMES_RESELLER] = org.String()
		own[optionsv1.Names_NAMES_PLAN] = hosts.String()
		own[optionsv1.Names_NAMES_BRAND] = blue.String()
		ticket(own, name, org.String(), nil)
		return own, org
	}
	customer := func(name string, of uuid.UUID) things {
		org := h.organization("customer", name+"s cafe", map[uuid.UUID]string{h.person(name): auth.CustomerOwner})
		h.one(`UPDATE organizations SET reseller_id = $2 WHERE id = $1 RETURNING id`, org, of)
		theirs := h.project(name+"s", h.node, org, h.place)
		theirs[optionsv1.Names_NAMES_RESELLER] = of.String()
		theirs[optionsv1.Names_NAMES_PLAN] = plan(name+"s plan", &of).String()
		theirs[optionsv1.Names_NAMES_BRAND] = h.one(`INSERT INTO brands (seller_id, name, host, reseller_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1, $2, $3, now(), now()) RETURNING id`, name+"s hosting", "panel."+name+".example", of).String()
		ticket(theirs, name, org.String(), &of)
		// The reseller's own program and webhook, for this customer and all others of theirs.
		h.one(`UPDATE programs SET customer_id = $2, of_reseller = true WHERE id = $1 RETURNING id`, theirs[optionsv1.Names_NAMES_PROGRAM], of)
		h.webhook(theirs, name+"s reseller", &of)
		return theirs
	}
	rosas, rosa := agency("rosa", map[uuid.UUID]string{h.person("rosa"): auth.CustomerOwner, h.person("max"): auth.CustomerMember, h.person("lea"): auth.CustomerReadOnly})
	pits, pit := agency("pit", map[uuid.UUID]string{h.person("pit"): auth.CustomerOwner})
	return rosas, customer("carl", rosa), pits, customer("dana", pit)
}

// without is a thing's names but for some.
func without(t things, names ...optionsv1.Names) things {
	out := maps.Clone(t)
	for _, n := range names {
		delete(out, n)
	}
	return out
}

// kinds are the ways in which a method can be called: about a project, a customer, or a reseller, but
// not about two of them at once.
func (m method) kinds(t things) []things {
	var out []things
	for _, way := range m.ways(without(t, optionsv1.Names_NAMES_RESELLER)) {
		if slices.ContainsFunc(m.names, func(n optionsv1.Names) bool { return way[n] != "" }) {
			out = append(out, way)
		}
	}
	if slices.Contains(m.names, optionsv1.Names_NAMES_RESELLER) && t[optionsv1.Names_NAMES_RESELLER] != "" {
		out = append(out, things{optionsv1.Names_NAMES_RESELLER: t[optionsv1.Names_NAMES_RESELLER]})
	}
	return out
}

// TestResellers calls every method as the people of a reseller: with the things of their customer, as
// far as their role goes; and with those of others, which do not exist for them.
func TestResellers(t *testing.T) {
	read := []string{auth.PermHostingRead, auth.PermProjectsRead, auth.PermCustomersRead, auth.PermPeopleRead, auth.PermPlansRead, auth.PermSupportRead}
	work := append([]string{auth.PermHostingManage, auth.PermBackupsTake, auth.PermProjectsManage, auth.PermProjectsMake, auth.PermCustomersManage, auth.PermSupportAnswer}, read...)
	for who, may := range map[string][]string{"rosa": append([]string{auth.PermPeopleManage, auth.PermPlansManage, auth.PermBrandsManage, auth.PermProgramsManage}, work...), "max": work, "lea": read} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			h, _, berts, _ := newHotel(t)
			rosas, carls, pits, danas := h.agencies()
			ms := contract()
			// What reads goes first, and what removes things last: others need them.
			removes := func(m method) int {
				switch {
				case m.name() == "DeleteTicket":
					return 1
				case strings.HasPrefix(m.name(), "Remove") && m.name() != "RemoveTicketWriter":
					return 2
				}
				return 0
			}
			slices.SortStableFunc(ms, func(a, b method) int {
				if c := removes(a) - removes(b); c != 0 {
					return c
				}
				return strings.Compare(b.rule.Permission, a.rule.Permission)
			})
			let, closed := 0, 0
			for _, m := range ms {
				if m.rule.Permission == "" {
					continue
				}
				open := m.forAll || m.rule.Resellers
				for _, theirs := range []things{pits, danas, berts} {
					for _, way := range m.kinds(theirs) {
						a := h.call(who, m, request(t, m, way))
						if !a.refused() || open && a.message != notYours {
							t.Errorf("%s with the things of somebody else = %+v", m.name(), a)
						}
						for _, id := range theirs {
							if strings.Contains(a.message, id) {
								t.Errorf("%s says %q", m.name(), a.message)
							}
						}
					}
				}
				if !open {
					closed++
					if a := h.call(who, m, request(t, m, carls)); a.code != "permission_denied" || a.message != notRole {
						t.Errorf("%s, for staff = %+v", m.name(), a)
					}
					continue
				}
				// Of what they are as a customer themselves, a reseller changes no more than any other.
				if m.rule.Resellers {
					if own := without(rosas, optionsv1.Names_NAMES_RESELLER); m.about() && slices.ContainsFunc(m.names, func(n optionsv1.Names) bool { return own[n] != "" }) {
						if a := h.call(who, m, request(t, m, own)); !a.refused() {
							t.Errorf("%s with their own things = %+v", m.name(), a)
						}
					}
				}
				for _, way := range m.kinds(carls) {
					// One thing of somebody else's among those of one's own customer.
					for n := range way {
						if len(way) < 2 || !slices.Contains(m.names, n) || slices.IndexFunc(m.names, func(o optionsv1.Names) bool { return o != n && way[o] != "" }) < 0 {
							continue
						}
						mixed := maps.Clone(way)
						mixed[n] = danas[n]
						if a := h.call(who, m, request(t, m, mixed)); a.code != "not_found" || a.message != notYours {
							t.Errorf("%s with somebody else's %v among one's own = %+v", m.name(), n, a)
						}
					}
					a := h.call(who, m, request(t, m, way))
					switch {
					case !slices.Contains(may, m.rule.Permission):
						if !a.refused() {
							t.Errorf("%s = %+v, want that the role does not allow it", m.name(), a)
						}
					case a.refused() && !gone(h, m, carls):
						t.Errorf("%s with %v = %+v, want it let through", m.name(), way, a)
					default:
						let++
					}
					for _, secret := range []string{serverName, h.node.String(), bucketName, "pits", "danas", "berts", "annas", "Annas", "Berts"} {
						if strings.Contains(a.body, secret) {
							t.Errorf("%s shows %s: %s", m.name(), secret, a.body)
						}
					}
				}
			}
			// The numbers only grow: a method that is skipped by mistake shows here.
			if least := map[string]int{"rosa": 260, "max": 210, "lea": 58}[who]; let < least || closed < 195 {
				t.Errorf("only %d methods let %s in, and %d were for the staff", let, who, closed)
			}
			t.Logf("%d let them in, %d are for the staff", let, closed)
		})
	}
}

// TestStoppedReseller: whom the host has stopped sees all of their customers, and changes nothing. Those
// customers do not notice (ADR-0068, decision 14).
func TestStoppedReseller(t *testing.T) {
	h, _, _, _ := newHotel(t)
	rosas, carls, _, _ := h.agencies()
	h.one(`INSERT INTO reseller_stops (reseller_id, kind, at, reason) VALUES ($1, 'unpaid', now(), 'Bill 7 is not paid.') RETURNING reseller_id`, rosas[optionsv1.Names_NAMES_RESELLER])
	const why = "your host has stopped this for now"
	see, change := 0, 0
	for _, m := range contract() {
		open := m.forAll || m.rule.Resellers
		if m.rule.Permission == "" || !open || !m.about() || !auth.ResellerCan(auth.CustomerOwner, m.rule.Permission) || auth.AboutMoney(m.rule.Permission) {
			continue // she does not sell here: see TestResellerSells
		}
		for _, way := range m.kinds(carls) {
			a := h.call("rosa", m, request(t, m, way))
			switch stopped := a.code == "failed_precondition" && strings.Contains(a.message, why); {
			case auth.ResellerWhileStopped(m.rule.Permission) == stopped, stopped && a.body != "" && strings.Contains(a.body, "Carl"):
				t.Errorf("%s as Rosa = %+v", m.name(), a)
			case stopped:
				change++
			default:
				see++
			}
		}
	}
	// What is their own as a customer is another matter, and so is what Carl does.
	for _, m := range contract() {
		if m.rule.Permission == "" || !m.forAll || !m.about() {
			continue
		}
		for who, own := range map[string]things{"rosa": without(rosas, optionsv1.Names_NAMES_RESELLER, optionsv1.Names_NAMES_TICKET, optionsv1.Names_NAMES_TICKET_MESSAGE), "carl": carls} {
			for _, way := range m.kinds(own) {
				if way[optionsv1.Names_NAMES_RESELLER] != "" {
					continue
				}
				if a := h.call(who, m, request(t, m, way)); strings.Contains(a.message, why) {
					t.Errorf("%s as %s = %+v", m.name(), who, a)
				}
			}
		}
	}
	if see < 60 || change < 150 {
		t.Errorf("only %d methods let her see, and %d do not let her change something", see, change)
	}
	t.Logf("%d methods let her see, and %d do not let her change something", see, change)
}

// TestCustomersOfAReseller: they reach nothing of the reseller's, and nobody else reaches theirs.
func TestCustomersOfAReseller(t *testing.T) {
	h, _, _, _ := newHotel(t)
	rosas, carls, _, _ := h.agencies()
	for _, m := range contract() {
		if m.rule.Permission == "" || !m.forAll && !m.rule.Resellers || !m.about() {
			continue
		}
		for who, theirs := range map[string]things{"carl": rosas, "pit": carls, "dana": carls, "bert": carls} {
			for _, way := range m.kinds(theirs) {
				if a := h.call(who, m, request(t, m, way)); a.code != "not_found" || a.message != notYours {
					t.Errorf("%s as %s = %+v", m.name(), who, a)
				}
			}
		}
	}
}

// TestWhatTheHostSells: whoever a reseller looks after has nothing to do with the host's terms, and with
// how it is paid. If they were the host's customer before, they still find their bills.
func TestWhatTheHostSells(t *testing.T) {
	h, _, _, _ := newHotel(t)
	rosas, carls, _, _ := h.agencies()
	may := func(who string) (perms []string) {
		t.Helper()
		var me struct {
			Customers []struct{ Permissions []string }
		}
		for _, m := range contract() {
			if m.name() == "GetCurrentUser" {
				if err := json.Unmarshal([]byte(h.call(who, m, []byte("{}")).body), &me); err != nil || len(me.Customers) != 1 {
					t.Fatalf("%s: %+v, %v", who, me, err)
				}
			}
		}
		for _, p := range me.Customers[0].Permissions {
			if auth.ForBuyers(p) {
				perms = append(perms, p)
			}
		}
		return perms
	}
	calls := func(who string, theirs things, want bool) {
		t.Helper()
		n := 0
		for _, m := range contract() {
			if !auth.ForBuyers(m.rule.Permission) || !m.about() || !m.forAll {
				continue
			}
			for _, way := range m.kinds(theirs) {
				n++
				if a := h.call(who, m, request(t, m, way)); (a.code != "permission_denied") != want || a.message == notYours {
					t.Errorf("%s as %s = %+v", m.name(), who, a)
				}
			}
		}
		if n < 20 {
			t.Errorf("only %d calls", n)
		}
		if got := len(may(who)) == 3; got != want {
			t.Errorf("%s may %v", who, may(who))
		}
	}
	calls("rosa", rosas, true)
	calls("carl", carls, false)
	seller := h.one(`UPDATE sellers SET (legal_name, address_lines, city, country, currency, created_at, updated_at) = ROW('Bert', '{A street}', 'Berlin', 'DE', 'EUR', now(), now()) RETURNING id`)
	h.one(`INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 1, 0, 1, 'en', now(), now()) RETURNING id`, seller, carls[optionsv1.Names_NAMES_CUSTOMER])
	calls("carl", carls, true)
}

// TestResellerLooks: somebody of a reseller looks at a customer's panel as the staff do, until the
// customer is somebody else's.
func TestResellerLooks(t *testing.T) {
	h, _, berts, _ := newHotel(t)
	rosas, carls, _, danas := h.agencies()
	byName := map[string]method{}
	for _, m := range contract() {
		byName[m.name()] = m
	}
	begin := func(who string, at things) (id string, a answer) {
		t.Helper()
		b, err := json.Marshal(map[string]string{"customerId": at[optionsv1.Names_NAMES_CUSTOMER], "reason": "Carl sees no backups"})
		if err != nil {
			t.Fatal(err)
		}
		a = h.call(who, byName["BeginLook"], b)
		var res struct{ Look struct{ ID string } }
		if a.code == "" {
			if err := json.Unmarshal([]byte(a.body), &res); err != nil {
				t.Fatal(err)
			}
		}
		return res.Look.ID, a
	}
	for _, at := range []things{danas, berts, rosas} {
		if id, a := begin("rosa", at); id != "" || !a.refused() {
			t.Errorf("a look at somebody else = %+v", a)
		}
	}
	id, a := begin("rosa", carls)
	if id == "" {
		t.Fatalf("%+v", a)
	}
	h.looks["rosa"] = id
	list := func() answer { return h.call("rosa", byName["ListAccounts"], []byte("{}")) }
	if a := list(); !strings.Contains(a.body, carls[optionsv1.Names_NAMES_PROJECT]) || strings.Contains(a.body, rosas[optionsv1.Names_NAMES_PROJECT]) {
		t.Errorf("the projects that she sees: %+v", a)
	}
	// Somebody else cannot take part in it.
	h.looks["pit"] = id
	if a := h.call("pit", byName["ListAccounts"], []byte("{}")); a.code != "failed_precondition" {
		t.Errorf("Pit with her look: %+v", a)
	}
	h.one(`UPDATE organizations SET reseller_id = $2 WHERE id = $1 RETURNING id`, carls[optionsv1.Names_NAMES_CUSTOMER], danas[optionsv1.Names_NAMES_RESELLER])
	if a := list(); a.code != "failed_precondition" || !strings.Contains(a.message, "is over") {
		t.Errorf("after he went to somebody else: %+v", a)
	}
}
