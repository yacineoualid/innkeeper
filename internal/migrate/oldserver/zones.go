// SPDX-License-Identifier: AGPL-3.0-only

package oldserver

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Zone is the DNS zone of a domain on an old server.
type Zone struct {
	Name    string
	Serial  uint64
	Records []Record
}

// Record is a record of a zone.
type Record struct {
	// Line is its line in the zone, by which cPanel knows it, and raw its name as the zone
	// has it.
	Line int
	raw  string
	// Name is whole, in lower case and without a dot at its end.
	Name string
	Type string
	TTL  int64
	// Data are its values: for an MX record the number and the name, and for a TXT record
	// its texts.
	Data []string
}

// Change is one that is made to a zone. Without Before, the record is added, and without
// After, it is taken out.
type Change struct {
	Zone          string
	Before, After *Record `json:",omitempty"`
}

// Back is the change that undoes one.
func (c Change) Back() Change { return Change{Zone: c.Zone, Before: c.After, After: c.Before} }

// Names are what an old server is known by.
type Names struct {
	Addresses []netip.Addr
	Hosts     []string
}

const (
	// maxZones is how many zones of an account are read, and maxRecords how many records
	// of one.
	maxZones, maxRecords = 300, 5000
	// ShortTTL is for how many seconds others remember a record that is about to change.
	ShortTTL = 300
)

// Zones implements Panel. Names without a zone there are left out.
func (p CPanel) Zones(ctx context.Context, c Runner, names []string) ([]Zone, error) {
	var out []Zone
	if len(names) > maxZones {
		return nil, fmt.Errorf("the account has more than %d domains", maxZones)
	}
	for _, n := range names {
		if !domainName.MatchString(n) || strings.Contains(n, "*") {
			return nil, fmt.Errorf("%q is no domain", n)
		}
		z, err := p.zone(ctx, c, n)
		var no *saidNoError
		if errors.As(err, &no) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, nil
}

func (p CPanel) zone(ctx context.Context, c Runner, name string) (Zone, error) {
	z := Zone{Name: name}
	err := p.call(ctx, c, []string{"parse_dns_zone", "zone=" + name}, "payload", func(f fields) error {
		if f.text("type") != "record" {
			return nil
		}
		if len(z.Records) == maxRecords {
			return fmt.Errorf("the zone %s has more than %d records", name, maxRecords)
		}
		r := Record{Type: strings.ToUpper(f.text("record_type"))}
		var err1, err2, err3 error
		r.Line, err1 = strconv.Atoi(f.text("line_index"))
		r.raw, err2 = decoded(f.text("dname_b64"))
		var all []string
		if raw, ok := f["data_b64"]; ok {
			err3 = json.Unmarshal(raw, &all)
		}
		if errors.Join(err1, err2, err3) != nil || r.Line < 0 || r.Type == "" || len(all) > 100 {
			return fmt.Errorf("the zone %s cannot be read", name)
		}
		for _, d := range all {
			s, err := decoded(d)
			if err != nil {
				return fmt.Errorf("the zone %s cannot be read", name)
			}
			r.Data = append(r.Data, s)
		}
		r.TTL, _ = strconv.ParseInt(f.text("ttl"), 10, 64)
		r.Name = whole(r.raw, name)
		if r.Type == "SOA" && len(r.Data) > 2 {
			z.Serial, _ = strconv.ParseUint(r.Data[2], 10, 32)
		}
		z.Records = append(z.Records, r)
		return nil
	})
	if err == nil && z.Serial == 0 {
		err = fmt.Errorf("the zone %s has no serial number", name)
	}
	return z, err
}

func decoded(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) > 4096 || strings.ContainsRune(string(b), 0) {
		return "", errors.New("it is not base64")
	}
	return string(b), nil
}

// whole is a name as a zone has it, with the zone's behind it.
func whole(name, zone string) string {
	name = strings.ToLower(name)
	switch {
	case strings.HasSuffix(name, "."):
		return strings.TrimSuffix(name, ".")
	case name == "" || name == "@":
		return zone
	}
	return name + "." + zone
}

// same reports whether two records say the same, but for how long others remember it.
func (r Record) same(o Record) bool {
	if r.Name != o.Name || r.Type != o.Type || len(r.Data) != len(o.Data) {
		return false
	}
	for i, d := range r.Data {
		if r.Type == "TXT" && d != o.Data[i] || !strings.EqualFold(strings.TrimSuffix(d, "."), strings.TrimSuffix(o.Data[i], ".")) {
			return false
		}
	}
	return true
}

// ChangeZones implements Panel. What was done already is not done again. What cannot be
// done is said, and the rest is.
func (p CPanel) ChangeZones(ctx context.Context, c Runner, changes []Change) ([]string, error) {
	var problems []string
	for len(changes) > 0 {
		name := changes[0].Zone
		n := 1
		for n < len(changes) && changes[n].Zone == name {
			n++
		}
		if !domainName.MatchString(name) {
			return problems, fmt.Errorf("%q is no domain", name)
		}
		for _, change := range changes[:n] {
			err := p.change(ctx, c, change)
			var no *saidNoError
			switch {
			case errors.As(err, &no) || errors.Is(err, errElse):
				problems = append(problems, change.describe()+": "+err.Error())
			case err != nil:
				return problems, err
			}
		}
		changes = changes[n:]
	}
	return problems, nil
}

// errElse means that somebody changed a record meanwhile.
var errElse = errors.New("somebody else has changed it")

func (c Change) describe() string {
	r := cmp.Or(c.After, c.Before)
	return fmt.Sprintf("The record %s of %s was not changed", r.Type, r.Name)
}

// change changes one record at a time: how several go into one command is not in the
// documentation, and a mistake there would be one in somebody's DNS.
func (p CPanel) change(ctx context.Context, c Runner, change Change) error {
	if change.Before == nil && change.After == nil {
		return errors.New("a change changes nothing")
	}
	var last error
	for range 3 {
		z, err := p.zone(ctx, c, change.Zone)
		if err != nil {
			return err
		}
		find := func(r *Record) *Record {
			if r == nil {
				return nil
			}
			i := slices.IndexFunc(z.Records, func(o Record) bool { return o.same(*r) })
			if i < 0 {
				return nil
			}
			return &z.Records[i]
		}
		was, is := find(change.Before), find(change.After)
		type entry struct {
			Line *int     `json:"line_index,omitempty"`
			Name string   `json:"dname"`
			TTL  int64    `json:"ttl"`
			Type string   `json:"record_type"`
			Data []string `json:"data"`
		}
		var arg string
		switch {
		case change.After == nil && was == nil, is != nil && is.TTL == change.After.TTL:
			return nil // it is so already
		case change.After == nil:
			arg = "remove=" + strconv.Itoa(was.Line)
		default:
			e := entry{Name: change.After.Name + ".", TTL: change.After.TTL, Type: change.After.Type, Data: change.After.Data}
			at := cmp.Or(is, was)
			if at != nil {
				e.Line, e.Name = &at.Line, at.raw
			}
			if at == nil && change.Before != nil {
				return errElse
			}
			b, err := json.Marshal(e)
			if err != nil {
				return err
			}
			if arg = "add=" + string(b); at != nil {
				arg = "edit=" + string(b)
			}
		}
		last = p.call(ctx, c, []string{"mass_edit_dns_zone", "zone=" + change.Zone, "serial=" + strconv.FormatUint(z.Serial, 10), arg}, "", nil)
		var no *saidNoError
		if last == nil || !errors.As(last, &no) {
			return last
		}
		// Somebody may have changed the zone since it was read. Then its number is another one.
	}
	return last
}

// Names implements Panel.
func (p CPanel) Names(ctx context.Context, c Runner) (Names, error) {
	var out Names
	add := func(s string) {
		if a, err := netip.ParseAddr(s); err == nil && usable(a) && !slices.Contains(out.Addresses, a.Unmap()) && len(out.Addresses) < 1000 {
			out.Addresses = append(out.Addresses, a.Unmap())
		}
	}
	err := p.ask(ctx, c, "listips", "ip", func(f fields) error {
		add(f.text("public_ip"))
		add(f.text("ip"))
		return nil
	})
	if err != nil {
		return out, err
	}
	// With -f, it asks the DNS, or /etc/hosts, and fails if neither knows the server's own
	// name. Without a name, records that lead to it by that name stay, as nobody knows them.
	b, err := output(ctx, c, maxPassed, "hostname", "-f")
	var failed *FailedError
	if errors.As(err, &failed) && failed.Status > 0 {
		b, err = output(ctx, c, maxPassed, "hostname")
	}
	if err != nil {
		return out, err
	}
	if h := strings.ToLower(strings.TrimSpace(string(b))); domainName.MatchString(h) && strings.Contains(h, ".") {
		out.Hosts = append(out.Hosts, h)
	}
	return out, nil
}

// Target is where the records of an account's domains are to lead.
type Target struct {
	// Old is the old server.
	Old Names
	// V4 and V6 are the new one's addresses. It may have only one of them.
	V4, V6 netip.Addr
	// MailHost is the name of the new server's mail server, and Mail says which domains'
	// mail comes here.
	MailHost string
	Mail     map[string]bool
	// Senders are what an SPF record needs besides the addresses, such as include:x.example, and
	// Add records that a zone gets if it has none of that name.
	Senders []string
	Add     []Record
}

// panelNames lead to pages of cPanel's own, which there are only over there.
var panelNames = []string{"cpanel", "whm", "webdisk", "cpcontacts", "cpcalendars", "localhost"}

// mailNames lead to a domain's mail.
var mailNames = []string{"mail", "smtp", "imap", "pop", "webmail", "autodiscover", "autoconfig"}

// Changes says which records of a zone have to change so that they lead to the new server
// (ADR-0064, decision 21).
func (z Zone) Changes(t Target) []Change {
	var out []Change
	change := func(before *Record, after *Record) {
		out = append(out, Change{Zone: z.Name, Before: before, After: after})
	}
	isOld := func(r Record) bool {
		if r.Type != "A" && r.Type != "AAAA" || len(r.Data) != 1 {
			return false
		}
		a, err := netip.ParseAddr(r.Data[0])
		return err == nil && slices.Contains(t.Old.Addresses, a.Unmap())
	}
	first := func(name string) string {
		label, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSuffix(name, "."+z.Name), "www."), ".")
		return label
	}
	// Which domain of those that have mail a name belongs to; mail there comes here, or not.
	mailHere := func(name string) bool {
		for n := name; ; {
			if t.Mail[n] {
				return true
			}
			_, rest, ok := strings.Cut(n, ".")
			if !ok || len(rest) < len(z.Name) {
				return false
			}
			n = rest
		}
	}
	stays := func(name string) bool {
		return name != z.Name && (slices.Contains(panelNames, first(name)) || slices.Contains(mailNames, first(name)) && !mailHere(name))
	}
	// moves are the names whose address changes, and there the one that a name had.
	moves, there := map[string]bool{}, ""
	for _, r := range z.Records {
		if isOld(r) && !stays(r.Name) {
			moves[r.Name] = true
		}
		if isOld(r) && r.Type == "A" && (there == "" || r.Name == z.Name) {
			there = r.Data[0]
		}
	}
	full := func(name string) string { return whole(name, z.Name) }
	mailLeft := false // some mail goes on being the old server's, by a name of its own
	for _, r := range z.Records {
		after := r
		switch {
		case isOld(r) && moves[r.Name]:
			to := t.V4
			if r.Type == "AAAA" {
				to = t.V6
			}
			if !to.IsValid() {
				if r.Type == "A" {
					continue // there is nothing to say: we have no such address
				}
				change(&r, nil)
				continue
			}
			after.Data = []string{to.String()}
		case r.Type == "CNAME" && len(r.Data) == 1 && r.Name != z.Name && slices.Contains(mailNames, first(r.Name)) && !mailHere(r.Name) && moves[full(r.Data[0])] && there != "":
			after.Type, after.Data = "A", []string{there}
		case r.Type == "MX" && len(r.Data) == 2 && mailHere(r.Name):
			if host := full(r.Data[1]); !slices.Contains(t.Old.Hosts, host) || t.MailHost == "" {
				continue
			}
			after.Data = []string{r.Data[0], t.MailHost + "."}
		case r.Type == "MX" && len(r.Data) == 2 && moves[full(r.Data[1])] && there != "":
			mailLeft = true
			after.Data = []string{r.Data[0], "mail." + z.Name + "."}
		case r.Type == "TXT" && (t.Mail[r.Name] || namesSender(r.Data, t.Old.Addresses)):
			after.Data = withSender(r.Data, t.Senders, t.V4, t.V6)
		default:
			continue
		}
		if !after.same(r) {
			// If somebody goes back, others notice that soon, too.
			after.TTL = min(after.TTL, ShortTTL)
			change(&r, &after)
		}
	}
	if name := "mail." + z.Name; mailLeft && !slices.ContainsFunc(z.Records, func(r Record) bool { return r.Name == name }) {
		change(nil, &Record{Name: name, Type: "A", TTL: ShortTTL, Data: []string{there}})
	}
	for _, r := range t.Add {
		in := r.Name == z.Name || strings.HasSuffix(r.Name, "."+z.Name)
		if in && !slices.ContainsFunc(z.Records, func(o Record) bool { return o.Name == r.Name && (o.Type == r.Type || o.Type == "CNAME") }) {
			change(nil, &r)
		}
	}
	return out
}

// Texts cuts a long text into the pieces that a TXT record has.
func Texts(s string) []string {
	var out []string
	for len(s) > 255 {
		out, s = append(out, s[:255]), s[255:]
	}
	return append(out, s)
}

// MailLeads reports whether the mail of a name in the zone comes to the old server.
func (z Zone) MailLeads(old Names, name string) bool {
	leads := func(host string) bool {
		host = whole(host, z.Name)
		return slices.Contains(old.Hosts, host) || slices.ContainsFunc(z.Records, func(r Record) bool {
			if r.Name != host || len(r.Data) != 1 || r.Type != "A" && r.Type != "AAAA" {
				return false
			}
			a, err := netip.ParseAddr(r.Data[0])
			return err == nil && slices.Contains(old.Addresses, a.Unmap())
		})
	}
	any := false
	for _, r := range z.Records {
		if r.Type == "MX" && r.Name == name && len(r.Data) == 2 {
			if any = true; leads(r.Data[1]) {
				return true
			}
		}
	}
	return !any && leads(name+".") // without one, mail goes to where the name leads
}

// Short says which records others are to remember for a short time only, before they
// change.
func Short(changes []Change) []Change {
	var out []Change
	for _, c := range changes {
		if c.Before == nil || c.Before.TTL <= ShortTTL {
			continue
		}
		short := *c.Before
		short.TTL = ShortTTL
		out = append(out, Change{Zone: c.Zone, Before: c.Before, After: &short})
	}
	return out
}

// namesSender reports whether a text is an SPF record with one of these addresses.
func namesSender(data []string, addresses []netip.Addr) bool {
	words := strings.Fields(strings.ToLower(strings.Join(data, "")))
	return len(words) > 0 && words[0] == "v=spf1" && slices.ContainsFunc(words, func(w string) bool {
		_, at, ok := strings.Cut(strings.TrimPrefix(w, "+"), ":")
		at, _, _ = strings.Cut(at, "/")
		a, err := netip.ParseAddr(at)
		return ok && err == nil && slices.Contains(addresses, a.Unmap())
	})
}

// withSender has an SPF record allow the new server to send, too.
func withSender(data, senders []string, addresses ...netip.Addr) []string {
	const begin = "v=spf1"
	s := strings.Join(data, "")
	if rest, ok := strings.CutPrefix(strings.ToLower(s), begin); !ok || rest != "" && rest[0] != ' ' {
		return data
	}
	words := strings.Fields(s)
	add := []string{words[0]}
	for _, a := range addresses {
		if !a.IsValid() {
			continue
		}
		w := "ip4:" + a.String()
		if a.Is6() {
			w = "ip6:" + a.String()
		}
		if !slices.ContainsFunc(words, func(o string) bool { return strings.EqualFold(strings.TrimPrefix(o, "+"), w) }) {
			add = append(add, w)
		}
	}
	for _, w := range senders {
		if !slices.ContainsFunc(words, func(o string) bool { return strings.EqualFold(strings.TrimPrefix(o, "+"), w) }) {
			add = append(add, w)
		}
	}
	if len(add) == 1 {
		return data
	}
	return Texts(strings.Join(append(add, words[1:]...), " "))
}
