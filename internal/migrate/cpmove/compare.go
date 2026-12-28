// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/migrate/form"
)

// Lists is what WHM itself says about accounts and domains: what its
// functions listaccts and get_domain_info return as JSON. Compared with the
// archives it shows whether Read understood them (ADR-0059, decision 6).
type Lists struct {
	accounts map[string]whmAccount
	domains  map[string][]whmDomain
	fields   map[string]*agreement
}

type agreement struct {
	compared, differ int
	how              map[string]bool
}

// whmAccount and whmDomain have the fields that cPanel documents. Numbers can
// come as strings.
type whmAccount struct {
	User      string `json:"user"`
	Domain    string `json:"domain"`
	Plan      string `json:"plan"`
	Owner     string `json:"owner"`
	Email     string `json:"email"`
	IP        string `json:"ip"`
	Shell     string `json:"shell"`
	DiskLimit any    `json:"disklimit"`
	Suspended any    `json:"suspended"`
	Started   any    `json:"unix_startdate"`
}

type whmDomain struct {
	User    string `json:"user"`
	Domain  string `json:"domain"`
	Type    string `json:"domain_type"`
	DocRoot string `json:"docroot"`
	PHP     string `json:"php_version"`
}

// maxList is the largest list that is read: some 100,000 accounts.
const maxList = 256 << 20

// ReadAccounts reads the output of whmapi1 --output=json listaccts.
func (l *Lists) ReadAccounts(r io.Reader) error {
	var in struct {
		Data struct {
			Acct []whmAccount `json:"acct"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxList)).Decode(&in); err != nil {
		return fmt.Errorf("not the output of listaccts as JSON: %w", err)
	}
	if len(in.Data.Acct) == 0 {
		return fmt.Errorf("the list has no accounts: it must be the output of whmapi1 --output=json listaccts")
	}
	l.accounts = map[string]whmAccount{}
	for _, a := range in.Data.Acct {
		l.accounts[a.User] = a
	}
	return nil
}

// ReadDomains reads the output of whmapi1 --output=json get_domain_info.
func (l *Lists) ReadDomains(r io.Reader) error {
	var in struct {
		Data struct {
			Domains []whmDomain `json:"domains"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxList)).Decode(&in); err != nil {
		return fmt.Errorf("not the output of get_domain_info as JSON: %w", err)
	}
	if len(in.Data.Domains) == 0 {
		return fmt.Errorf("the list has no domains: it must be the output of whmapi1 --output=json get_domain_info")
	}
	l.domains = map[string][]whmDomain{}
	for _, d := range in.Data.Domains {
		l.domains[d.User] = append(l.domains[d.User], d)
	}
	return nil
}

func (l *Lists) compare(field string, same bool, how string) {
	if l.fields == nil {
		l.fields = map[string]*agreement{}
	}
	a := l.fields[field]
	if a == nil {
		a = &agreement{how: map[string]bool{}}
		l.fields[field] = a
	}
	a.compared++
	if !same {
		a.differ++
		if how != "" {
			a.how[how] = true
		}
	}
}

// Compare compares what an archive says with the lists. The backup may be
// older than the list, so a few that differ are to be expected.
func (l *Lists) Compare(m *Manifest, d *form.Data) {
	shapes := func(ours, theirs string) string {
		return "we read: " + d.Shape(ours) + ", WHM says: " + d.Shape(theirs)
	}
	if l.accounts != nil {
		a, ok := l.accounts[m.Account.User]
		l.compare("the account is on WHM's list", ok, "")
		if ok {
			main := ""
			for _, x := range m.Domains {
				if x.Kind == DomainMain {
					main = x.Name
				}
			}
			for _, f := range []struct{ field, ours, theirs string }{
				{"main domain", main, strings.ToLower(a.Domain)},
				{"package", m.Account.Plan, clip(a.Plan, 128)},
				{"owner", m.Account.Owner, clip(a.Owner, 64)},
				{"IP address", m.Account.IP, a.IP},
				{"shell", m.Account.Shell, a.Shell},
			} {
				l.compare(f.field, f.ours == f.theirs, shapes(f.ours, f.theirs))
			}
			first, _, _ := strings.Cut(a.Email, ",")
			first = strings.ToLower(strings.TrimSpace(first))
			if first == "*unknown*" {
				first = ""
			}
			l.compare("contact address", m.Account.ContactEmail == first, shapes(m.Account.ContactEmail, first))
			l.compare("suspended", m.Account.Suspended == (fmt.Sprint(a.Suspended) == "1"), fmt.Sprintf("we read: %v", m.Account.Suspended))
			ours, theirs := m.Account.QuotaBytes, megabytes(a.DiskLimit)
			l.compare("limit on space", ours == theirs, "we read "+times(ours, theirs))
			if s, err := strconv.ParseInt(fmt.Sprint(whole(a.Started)), 10, 64); err == nil && s > 0 && !m.Account.Created.IsZero() {
				l.compare("date of the start", m.Account.Created.Unix() == s, "")
			}
		}
	}
	if l.domains == nil {
		return
	}
	theirs := map[string]whmDomain{}
	for _, x := range l.domains[m.Account.User] {
		theirs[strings.ToLower(x.Domain)] = x
	}
	for _, x := range m.Domains {
		delete(theirs, x.Via) // the subdomain that an addon domain is attached to, which we show with it
	}
	for _, x := range m.Domains {
		t, ok := theirs[x.Name]
		l.compare("domains that we read are on WHM's list", ok, string(x.Kind))
		if !ok {
			continue
		}
		delete(theirs, x.Name)
		l.compare("kind of a domain", string(x.Kind) == strings.ToLower(t.Type), "we read: "+string(x.Kind)+", WHM says: "+d.Shape(t.Type))
		if x.Kind != DomainParked {
			rel, _ := relHome(m.Account.HomePath, t.DocRoot)
			l.compare("folder of a site", rel == x.DocumentRoot, shapes(x.DocumentRoot, rel))
			l.compare("version of PHP", x.PHPVersion == t.PHP || x.PHPVersion == "" && t.PHP == "inherit", shapes(x.PHPVersion, t.PHP))
		}
	}
	const back = "domains on WHM's list that we read"
	for range len(l.domains[m.Account.User]) - len(theirs) {
		l.compare(back, true, "")
	}
	for _, x := range theirs {
		l.compare(back, false, d.Shape(x.Type))
	}
}

// Note writes how far the lists agree into the report.
func (l *Lists) Note(r *form.Report) {
	for _, f := range slices.Sorted(maps.Keys(l.fields)) {
		a := l.fields[f]
		r.Note("compared with WHM > "+f+" > agrees", a.compared-a.differ, a.compared)
		if a.differ > 0 && len(a.how) > 0 {
			how := slices.Sorted(maps.Keys(a.how))
			r.Note("compared with WHM > "+f+" > differs, "+strings.Join(how[:min(len(how), 5)], "; "), a.differ, a.compared)
		}
	}
}

// megabytes reads a limit of WHM's, such as unlimited, 1024 or 1024M.
func megabytes(v any) int64 {
	s := strings.TrimSuffix(fmt.Sprint(whole(v)), "M")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 1<<40 {
		return 0
	}
	return n << 20
}

// whole keeps JSON's numbers from being written with an exponent.
func whole(v any) any {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return v
}

// times says how two sizes stand to each other, without telling them.
func times(ours, theirs int64) string {
	switch {
	case ours == 0:
		return "none, and WHM has one"
	case theirs == 0:
		return "one, and WHM has none"
	case ours > theirs:
		return fmt.Sprintf("%d times WHM's, or somewhat more", ours/theirs)
	default:
		return fmt.Sprintf("1/%d of WHM's, or somewhat more", theirs/ours)
	}
}
