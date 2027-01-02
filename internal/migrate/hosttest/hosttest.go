// SPDX-License-Identifier: AGPL-3.0-only

// Package hosttest makes up a host who moves with everything (ADR-0072): the clients in a WHMCS, and their accounts on a
// server with cPanel. Nobody of the project has either program (ADR-0059).
package hosttest

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

// ending is that of all sites, which no resolver on the internet knows.
const ending = ".iktest"

// Account is an account on the old server. Service is what it is in WHMCS; 0 for a customer of a reseller, whom WHMCS does not know.
type Account struct {
	cpmovetest.Account
	Service int
}

// Wrong is what Innkeeper has to find, as it is wrong on purpose.
type Wrong struct {
	// Taken is an account with a domain that the host's own website has here already.
	Taken, TakenDomain string
	// Tied is an account whose site only works on the old server.
	Tied, TiedDomain string
	// Lost is a client of whom WHMCS says that they have an account, which nobody finds on the server.
	Lost int
}

// Host is all of it.
type Host struct {
	Books    *whmcstest.Host
	Accounts []Account
	Packages map[string]map[string]any
	Wrong    Wrong
}

// The packages that its resellers have made for their own customers.
const theirs = "_starter"

// New makes a host up with so many accounts. The same day and number have the same one.
func New(day time.Time, accounts int) (*Host, error) {
	if accounts < 20 {
		return nil, errors.New("twenty accounts are the least")
	}
	// Each day has another one by chance, and not each of these has what is needed.
	var err error
	for n := range int64(20) {
		var h *Host
		if h, err = chance(day.Unix()+n*1000, day, accounts); err == nil {
			return h, nil
		}
	}
	return nil, err
}

// chance makes one up, if that has all that a check needs.
func chance(seed int64, day time.Time, accounts int) (*Host, error) {
	// WHMCS knows nine of ten accounts. How many clients have these, chance says: a client has one thing or several.
	want := accounts - accounts/10
	rules := whmcstest.Rules{Lead: 14, DomainLead: 14, PerLine: true, TaxDomains: true, TaxItems: true, CreditBeside: true, Resellers: max(1, accounts/40), Settled: true}
	var h *Host
	for clients := want / 2; ; clients++ {
		books := whmcstest.With(rand.New(rand.NewSource(seed)), "9.0.11", day, clients, rules) //nolint:gosec // made up
		h = &Host{Books: books}
		n := len(h.hosted())
		if n >= want-accounts/20 && n <= want {
			break
		}
		if clients > 4*want {
			return nil, errors.New("no host has so many accounts")
		}
	}
	h.rename()
	r := rand.New(rand.NewSource(seed + 1)) //nolint:gosec // made up
	var resellers []string
	for _, s := range h.hosted() {
		p, c := h.Books.Products[s.Product-1], h.Books.Clients[s.Client-1]
		a := account(r, s.User, s.Domain)
		a.Plan, a.Owner, a.Contact, a.Suspended, a.Since = p.Plan, "root", c.Email, s.Status == "Suspended", s.Since
		h.Accounts = append(h.Accounts, Account{a, s.ID})
		if p.Kind == "reselleraccount" && !a.Suspended {
			resellers = append(resellers, a.User)
		}
	}
	if len(resellers) < min(2, rules.Resellers) {
		return nil, errors.New("this host has too few resellers")
	}
	if !slices.ContainsFunc(h.Accounts, func(a Account) bool { return a.Suspended }) {
		return nil, errors.New("this host has suspended nobody")
	}
	for n := 0; len(h.Accounts) <= accounts; n++ { // one of them gets lost below
		name := cpmovetest.Word(r, 8)
		a := account(r, name, name+ending)
		a.Owner = resellers[n%len(resellers)]
		a.Plan = a.Owner + theirs
		h.Accounts = append(h.Accounts, Account{a, 0})
	}
	h.Packages = map[string]map[string]any{}
	for _, a := range h.Accounts {
		h.Packages[a.Plan] = map[string]any{"QUOTA": "2048", "MAXPOP": "25", "MAXSQL": "5", "MAXADDON": "5", "MAXPARK": "5", "MAXSUB": "10"}
	}
	return h, h.spoil()
}

// hosted are the services that have an account on the server.
func (h *Host) hosted() (out []*whmcstest.Service) {
	for i := range h.Books.Services {
		s := &h.Books.Services[i]
		if p := h.Books.Products[s.Product-1]; p.Kind != "other" && (s.Status == "Active" || s.Status == "Suspended") {
			out = append(out, s)
		}
	}
	return out
}

// rename has all sites and addresses end with what no resolver knows. Domains that are registered keep theirs: only the registrar is asked.
// Those that nobody has renewed are gone there, and WHMCS's job says so of them.
func (h *Host) rename() {
	for i := range h.Books.Services {
		s := &h.Books.Services[i]
		s.Domain = strings.TrimSuffix(s.Domain, ".com") + ending
	}
	for i := range h.Books.Clients {
		c := &h.Books.Clients[i]
		c.Email = strings.TrimSuffix(c.Email, ".com") + ending
		if c.Contact != "" {
			c.Contact = strings.TrimSuffix(c.Contact, ".com") + ending
		}
	}
	for i := range h.Books.Domains {
		// The made-up registrar (test/registrars) has no .net.
		if d := &h.Books.Domains[i]; strings.HasSuffix(d.Name, ".net") {
			d.Name = strings.TrimSuffix(d.Name, ".net") + ".eu"
		}
		if d := &h.Books.Domains[i]; d.Status == "Active" && !d.Ends.After(h.Books.Today) {
			d.Status = "Expired"
		}
	}
}

// account is one as hosts have them: no two are the same.
func account(r *rand.Rand, name, domain string) cpmovetest.Account {
	a := cpmovetest.Account{
		User: name, Domain: domain, Home: "/home/" + name, PHP: []string{"ea-php82", "ea-php82", "ea-php83", "ea-php81", "ea-php74"}[r.Intn(5)],
		Forwards: map[string]string{"*": []string{name, `":fail: No Such User Here"`, ":blackhole:"}[r.Intn(3)]}, FTP: []string{"web"}, Files: map[string]string{},
	}
	if r.Intn(2) == 0 {
		a.Home = "/home2/" + name
	}
	for range r.Intn(3) {
		a.Addons = append(a.Addons, cpmovetest.Word(r, 9)+ending)
	}
	if r.Intn(3) == 0 {
		a.Parked = []string{cpmovetest.Word(r, 9) + ending}
	}
	if r.Intn(2) == 0 {
		a.Subs = []string{cpmovetest.Word(r, 5)}
		// cPanel gets certificates for these as well, and does not manage to for all.
		if s := a.Subs[0] + "." + domain; r.Intn(4) > 0 {
			a.Files["apache_tls/"+s] = cpmovetest.Certificate(s, "www."+s)
		}
	}
	for n := range r.Intn(4) {
		a.Mailboxes = append(a.Mailboxes, cpmovetest.Mailbox{Name: []string{"info", "sales", "anna"}[n], Messages: r.Intn(6), Quota: int64(r.Intn(2)) << 28})
	}
	if len(a.Mailboxes) > 0 {
		a.Forwards["team@"+domain] = "info@" + domain
	}
	for n := range r.Intn(3) {
		a.Databases = append(a.Databases, cpmovetest.Database{Name: []string{"wp", "shop"}[n], Password: cpmovetest.Word(r, 14), Rows: 5 + r.Intn(200)})
	}
	if r.Intn(2) == 0 {
		a.Jobs = []string{fmt.Sprintf("%d %d * * * /usr/local/bin/php %s/nightly.php >/dev/null 2>&1", r.Intn(60), r.Intn(24), a.Home)}
		a.Files["homedir/nightly.php"] = "<?php // once a night\n"
	}
	links := ""
	for n := range 2 + r.Intn(4) {
		f := fmt.Sprintf("page-%d.html", n+1)
		a.Files["homedir/public_html/"+f] = fmt.Sprintf("<!doctype html><title>Page %d of %s</title><link rel=\"stylesheet\" href=\"style.css\"><h1>Page %[1]d</h1><p>%s</p>\n", n+1, domain, words(r, 60))
		links += "<li><a href=\"" + f + "\">Page " + fmt.Sprint(n+1) + "</a></li>"
	}
	if len(a.Databases) > 0 {
		links += "<li><a href=\"guests.php\">Our guests</a></li>"
		guests := ""
		for n := range a.Databases[0].Rows {
			guests += fmt.Sprintf("<li>Guest %d of %s_%s</li>\n", n+1, name, a.Databases[0].Name)
		}
		// The made-up server has no database, so there a file says what one would.
		a.Files["homedir/guests-there"] = guests
		a.Files["homedir/public_html/guests.php"] = "<?php\nif (is_dir('/usr/local/cpanel')) { readfile(dirname(__DIR__) . '/guests-there'); exit; }\n" + strings.TrimPrefix(cpmovetest.Guests, "<?php\n")
	}
	a.Files["homedir/public_html/index.php"] = "<?php echo '<!doctype html><title>" + domain + "</title><link rel=\"stylesheet\" href=\"style.css\"><h1>" + domain + "</h1><p>PHP ', PHP_MAJOR_VERSION, '</p><p>" + words(r, 80) + "</p><ul>" + links + "</ul>';\n"
	return a
}

func words(r *rand.Rand, n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = cpmovetest.Word(r, 2+r.Intn(8))
	}
	return strings.Join(out, " ")
}

// spoil has some of it wrong. Each is of another client, and of nobody whose services are suspended or are several.
func (h *Host) spoil() error {
	services := map[int]int{}
	for _, s := range h.Books.Services {
		services[s.Client]++
	}
	var plain []int
	for i, a := range h.Accounts {
		if a.Service == 0 || a.Suspended {
			continue
		}
		s := h.Books.Services[a.Service-1]
		if p := h.Books.Products[s.Product-1]; p.Kind == "hostingaccount" && services[s.Client] == 1 && h.Books.Clients[s.Client-1].Status == "Active" {
			plain = append(plain, i)
		}
	}
	if len(plain) < 3 {
		return errors.New("this host has too few simple clients")
	}
	taken, tied, lost := &h.Accounts[plain[0]], &h.Accounts[plain[1]], h.Accounts[plain[2]]
	h.Wrong = Wrong{Taken: taken.User, TakenDomain: "our-own" + ending, Tied: tied.User, TiedDomain: tied.Domain, Lost: h.Books.Services[lost.Service-1].Client}
	taken.Addons = append(taken.Addons, h.Wrong.TakenDomain)
	page := "homedir/public_html/index.php"
	tied.Files[page] = "<?php if (!is_dir('/usr/local/cpanel')) { http_response_code(500); exit('No licence for this server'); } ?>" + tied.Files[page]
	h.Accounts = slices.Delete(h.Accounts, plain[2], plain[2]+1)
	return nil
}
