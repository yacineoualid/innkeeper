// SPDX-License-Identifier: AGPL-3.0-only

// Package zone says what is right in a domain's zone (ADR-0036): which records
// there may be, how they are written, and which of them do not go together.
package zone

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/miekg/dns"
	"golang.org/x/net/idna"

	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Kind is the kind of a zone's object in a server's desired state.
const Kind = "zone"

const (
	// MaxRecords is how many records a zone may have.
	MaxRecords = 1000
	// MinTTL and MaxTTL bound for how long others may remember a record, in
	// seconds, and DefaultTTL is what it is if nobody says.
	MinTTL, MaxTTL, DefaultTTL = 60, 604_800, 3600
	// maxText bounds the text of a TXT record.
	maxText = 4096
	// Top is the name of the domain itself.
	Top = "@"
)

// Record is one record of a zone.
type Record struct {
	// Name is relative to the zone, such as "www", or Top.
	Name string
	// Type is such as "A".
	Type string
	// TTL is in seconds.
	TTL uint32
	// Data is written as in zone files, with full names that end in a dot. A
	// TXT record's is the plain text.
	Data string
}

// types are those that a zone may have, by how they are written.
var types = map[string]uint16{
	"A": dns.TypeA, "AAAA": dns.TypeAAAA, "CNAME": dns.TypeCNAME, "MX": dns.TypeMX, "TXT": dns.TypeTXT, "SRV": dns.TypeSRV,
	"CAA": dns.TypeCAA, "NS": dns.TypeNS, "TLSA": dns.TypeTLSA, "SSHFP": dns.TypeSSHFP, "HTTPS": dns.TypeHTTPS, "SVCB": dns.TypeSVCB,
}

// Types returns the types that a zone may have.
func Types() []string { return slices.Sorted(maps.Keys(types)) }

// CheckDomain returns a zone's name as it is kept, such as example.com.
func CheckDomain(name string) (string, error) { return site.CleanDomain(name) }

// Problem is what is wrong with one record.
type Problem struct {
	// Index is the record's place in what was checked.
	Index   int
	Message string
}

// Check returns the records of a zone as they are kept, sorted and without
// those that are there twice, or what is wrong with them.
func Check(domain string, in []Record) ([]Record, []Problem) {
	if len(in) > MaxRecords {
		return nil, []Problem{{Index: MaxRecords, Message: fmt.Sprintf("a zone can have %d records", MaxRecords)}}
	}
	var (
		out   []Record
		index []int // of each in in
		bad   []Problem
		seen  = map[Record]bool{}
		all   = zoneOf{domain: domain, types: map[string]map[string]int{}, spf: map[string]int{}}
		ttl   = map[[2]string]uint32{}
	)
	for i, r := range in {
		r, err := clean(domain, r)
		if err != nil {
			bad = append(bad, Problem{i, err.Error()})
			continue
		}
		if key := (Record{Name: r.Name, Type: r.Type, Data: r.Data}); seen[key] {
			continue
		} else {
			seen[key] = true
		}
		out, index = append(out, r), append(index, i)
		if all.types[r.Name] == nil {
			all.types[r.Name] = map[string]int{}
		}
		all.types[r.Name][r.Type]++
		if _, ok := all.spf[r.Name]; !ok && IsSPF(r) {
			all.spf[r.Name] = i
		}
		// Those of one name and type are remembered together, so they have one
		// TTL.
		k := [2]string{r.Name, r.Type}
		if t, ok := ttl[k]; !ok || r.TTL < t {
			ttl[k] = r.TTL
		}
	}
	for i, r := range out {
		if err := all.fits(r, index[i]); err != nil {
			bad = append(bad, Problem{index[i], err.Error()})
		}
		out[i].TTL = ttl[[2]string{r.Name, r.Type}]
	}
	if len(bad) > 0 {
		slices.SortFunc(bad, func(a, b Problem) int { return cmp.Compare(a.Index, b.Index) })
		return nil, bad
	}
	Sort(out)
	return out, nil
}

// IsSPF reports whether a record says who may send mail for a domain.
func IsSPF(r Record) bool {
	return r.Type == "TXT" && (r.Data == "v=spf1" || strings.HasPrefix(r.Data, "v=spf1 "))
}

// zoneOf is what a zone has at which name.
type zoneOf struct {
	domain string
	// types says how many records of each type a name has.
	types map[string]map[string]int
	// spf is the first SPF record of a name.
	spf map[string]int
}

// fits says whether a record goes with the others of the zone.
func (z zoneOf) fits(r Record, index int) error {
	here := z.types[r.Name]
	switch {
	case r.Type == "CNAME" && r.Name == Top:
		return errors.New("the domain itself cannot be a CNAME, as it has other records: enter the address")
	case r.Type == "CNAME" && len(here) > 1:
		return fmt.Errorf("%s is a CNAME, so it cannot have other records", Full(z.domain, r.Name))
	case r.Type == "CNAME" && here["CNAME"] > 1:
		return fmt.Errorf("%s can be a CNAME for one name only", Full(z.domain, r.Name))
	case IsSPF(r) && z.spf[r.Name] != index:
		return errors.New("there can be only one SPF record for a name: put both into one")
	case r.Type == "NS" && len(here) > 1:
		return fmt.Errorf("%s has name servers of its own, so its other records belong there", Full(z.domain, r.Name))
	}
	// What these lead to must have an address, and not be another name for it.
	if to := strings.TrimSuffix(target(r), "."); to != "" && r.Type != "CNAME" {
		if n, ok := Relative(z.domain, to); ok && z.types[n]["CNAME"] > 0 {
			return fmt.Errorf("it leads to %s, which is a CNAME: it must lead to a name with an address", to)
		}
	}
	return nil
}

// target is the name that a record leads to; empty if it leads to none.
func target(r Record) string {
	f := strings.Fields(r.Data)
	switch {
	case (r.Type == "CNAME" || r.Type == "NS") && len(f) == 1:
		return f[0]
	case r.Type == "MX" && len(f) == 2 && f[1] != ".":
		return f[1]
	case r.Type == "SRV" && len(f) == 4 && f[3] != ".":
		return f[3]
	}
	return ""
}

// Full returns a record's whole name, without a dot at its end.
func Full(domain, name string) string {
	if name == Top {
		return domain
	}
	return name + "." + domain
}

// Relative returns the name in a zone of a whole name, or false if it is not in
// the zone.
func Relative(domain, full string) (string, bool) {
	if full == domain {
		return Top, true
	}
	return strings.CutSuffix(full, "."+domain)
}

// Sort orders records as people read them: the domain itself first, and each
// name's by type.
func Sort(records []Record) {
	slices.SortFunc(records, func(a, b Record) int {
		if (a.Name == Top) != (b.Name == Top) {
			if a.Name == Top {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Data, b.Data))
	})
}

// clean returns a record as it is kept, or says what is wrong with it alone.
func clean(domain string, r Record) (Record, error) {
	r.Type = strings.ToUpper(strings.TrimSpace(r.Type))
	code, ok := types[r.Type]
	if !ok {
		return r, fmt.Errorf("%q is no type that a record here can have", r.Type)
	}
	var err error
	if r.Name, err = Name(domain, r.Name); err != nil {
		return r, err
	}
	if r.TTL == 0 {
		r.TTL = DefaultTTL
	}
	if r.TTL < MinTTL || r.TTL > MaxTTL {
		return r, fmt.Errorf("the TTL must be from %d seconds to %d, which is a week", MinTTL, MaxTTL)
	}
	if r.Type == "NS" && r.Name == Top {
		return r, errors.New("the domain's own name servers are set here by themselves")
	}
	if r.Type == "TXT" {
		r.Data, err = cleanText(r.Data)
		return r, err
	}
	r.Data, err = cleanData(code, r.Type, r.Data)
	return r, err
}

// Name returns a record's name as it is kept, or says what is wrong with it.
func Name(domain, name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if full, ok := strings.CutSuffix(name, "."); ok {
		// With a dot at its end, it is a whole name.
		if name, ok = Relative(domain, full); !ok {
			return "", fmt.Errorf("%s is not in %s", full, domain)
		}
	}
	if name == "" || name == Top {
		return Top, nil
	}
	name, err := asciiName(name)
	if err != nil {
		return "", err
	}
	for i, l := range strings.Split(name, ".") {
		if l == "*" && i == 0 {
			continue
		}
		if err := checkLabel(l); err != nil {
			return "", fmt.Errorf("the name %q: %w", name, err)
		}
	}
	if len(name)+1+len(domain) > 253 {
		return "", errors.New("the name is too long")
	}
	return name, nil
}

// asciiName writes a name with letters such as "ü" as DNS has it.
func asciiName(name string) (string, error) {
	for i := range len(name) {
		if name[i] >= utf8.RuneSelf {
			out, err := idna.Lookup.ToASCII(name)
			if err != nil {
				return "", fmt.Errorf("the name %q is not valid", name)
			}
			return out, nil
		}
	}
	return name, nil
}

// checkLabel checks a part of a name between dots. Names of records may have
// underscores, which names of hosts may not.
func checkLabel(l string) error {
	if l == "" {
		return errors.New("a part between two dots is empty")
	}
	if len(l) > 63 {
		return errors.New("a part between two dots is longer than 63 characters")
	}
	if l[0] == '-' || l[len(l)-1] == '-' {
		return errors.New("a part begins or ends with a hyphen")
	}
	for i := range len(l) {
		if c := l[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return errors.New("use letters, digits, hyphens and underscores, with dots between")
		}
	}
	return nil
}

// cleanText checks a TXT record's text. Quotation marks around it, as other
// panels want them, are taken off.
func cleanText(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		parts, err := unquote(s)
		if err != nil {
			return "", err
		}
		s = parts
	}
	if s == "" {
		return "", errors.New("the text is empty")
	}
	if len(s) > maxText {
		return "", fmt.Errorf("the text is longer than %d characters", maxText)
	}
	if !utf8.ValidString(s) || strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
		return "", errors.New("the text has characters that cannot be in it, such as line breaks")
	}
	return s, nil
}

// unquote reads one or more texts in quotation marks, which are one text in
// parts, as long texts have to be.
func unquote(s string) (string, error) {
	var b strings.Builder
	for s != "" {
		if s[0] != '"' {
			return "", errors.New("the text has quotation marks at its beginning only: leave them out")
		}
		i := 1
		for ; i < len(s) && s[i] != '"'; i++ {
			if s[i] == '\\' {
				i++
			}
		}
		if i >= len(s) {
			return "", errors.New("the text has quotation marks at its beginning only: leave them out")
		}
		b.WriteString(unescape(s[1:i]))
		s = strings.TrimSpace(s[i+1:])
	}
	return b.String(), nil
}

// hints say how the data of a type is written, for whoever got it wrong.
var hints = map[string]string{
	"A":     "an IPv4 address, such as 192.0.2.10",
	"AAAA":  "an IPv6 address, such as 2001:db8::10",
	"CNAME": "a name, such as shop.example.com",
	"NS":    "a name server's name, such as ns1.example.com",
	"MX":    "a number and a name, such as 10 mail.example.com",
	"SRV":   "three numbers and a name, such as 0 5 443 sip.example.com",
	"CAA":   `a number, a word and a value, such as 0 issue "letsencrypt.org"`,
	"TLSA":  "three numbers and a hash, such as 3 1 1 and 64 hexadecimal digits",
	"SSHFP": "two numbers and a hash, such as 4 2 and 64 hexadecimal digits",
	"HTTPS": `a number, a name and settings, such as 1 . alpn="h2,h3"`,
	"SVCB":  `a number, a name and settings, such as 1 . alpn="h2,h3"`,
}

// quoted is a text in quotation marks, on one line.
var quoted = regexp.MustCompile(`"(\\.|[^"\\\r\n])*"`)

func cleanData(code uint16, typ, data string) (string, error) {
	wrong := fmt.Errorf("it must be %s", hints[typ])
	data = strings.TrimSpace(data)
	// Outside of quotation marks, these mean something else in zone files.
	if data == "" || strings.ContainsAny(quoted.ReplaceAllString(data, ""), "\r\n;()") {
		return "", wrong
	}
	f := strings.Fields(data)
	// The last field of these is a name, which is a whole one.
	if i, ok := map[string]int{"CNAME": 0, "NS": 0, "MX": 1, "SRV": 3}[typ]; ok {
		if len(f) != i+1 {
			return "", wrong
		}
		to, err := cleanTarget(f[i], typ == "MX" || typ == "SRV")
		if err != nil {
			return "", err
		}
		f[i] = to
		data = strings.Join(f, " ")
	}
	rr, err := dns.NewRR("x.invalid. 60 IN " + typ + " " + data)
	if err != nil || rr == nil || rr.Header().Rrtype != code {
		return "", wrong
	}
	switch v := rr.(type) {
	case *dns.A:
		if a, ok := netip.AddrFromSlice(v.A.To4()); !ok || !a.Is4() {
			return "", wrong
		}
	case *dns.AAAA:
		if a, ok := netip.AddrFromSlice(v.AAAA); !ok || a.Is4In6() {
			return "", wrong
		}
	case *dns.CAA:
		if !slices.Contains([]string{"issue", "issuewild", "issuemail", "issuevmc", "iodef"}, v.Tag) {
			return "", errors.New("a CAA record's word is issue, issuewild, issuemail or iodef")
		}
	case *dns.TLSA:
		if (v.MatchingType == 1 && len(v.Certificate) != 64) || (v.MatchingType == 2 && len(v.Certificate) != 128) {
			return "", errors.New("the hash is not as long as its kind says: 64 hexadecimal digits for 1, 128 for 2")
		}
	case *dns.SSHFP:
		if (v.Type == 1 && len(v.FingerPrint) != 40) || (v.Type == 2 && len(v.FingerPrint) != 64) {
			return "", errors.New("the hash is not as long as its kind says: 40 hexadecimal digits for 1, 64 for 2")
		}
	}
	// As the library writes it: one way for each.
	return strings.TrimPrefix(rr.String(), rr.Header().String()), nil
}

// cleanTarget returns a name that something leads to, with a dot at its end.
// none says that "." is allowed, for "nowhere".
func cleanTarget(name string, none bool) (string, error) {
	if name == "." && none {
		return name, nil
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if _, err := netip.ParseAddr(name); err == nil {
		return "", fmt.Errorf("%s is an address, and it must lead to a name", name)
	}
	name, err := asciiName(name)
	if err != nil {
		return "", err
	}
	if !strings.Contains(name, ".") {
		return "", fmt.Errorf("%q is not a whole name: write one such as %s.example.com", name, cmp.Or(name, "mail"))
	}
	if len(name) > 253 {
		return "", errors.New("the name is too long")
	}
	for _, l := range strings.Split(name, ".") {
		if err := checkLabel(l); err != nil {
			return "", fmt.Errorf("the name %q: %w", name, err)
		}
	}
	return name + ".", nil
}

// RRSet is all records of one name and type, as a name server has them.
type RRSet struct {
	// Name is whole, and ends in a dot.
	Name     string
	Type     string
	TTL      uint32
	Contents []string
}

// Servers is what a zone says of its name servers.
type Servers struct {
	// Names are whole names without a dot at their end.
	Names []string
	// Contact is the mailbox of who looks after them, such as
	// hostmaster@example.com.
	Contact string
}

const (
	// How often other name servers look for a new version if they are not
	// told, how soon they try again, when they give up, and for how long
	// everybody may remember that a name does not exist. They are in the
	// ranges that registries want.
	refresh, retry, expire, negative = 10_800, 3600, 1_209_600, 3600
	serversTTL                       = 86_400
)

// RRSets returns all of a zone's for the name server: its records, sorted and
// put together, and those about the zone itself.
func RRSets(domain string, records []Record, by Servers, serial uint32) []RRSet {
	top := domain + "."
	names := make([]string, len(by.Names))
	for i, n := range by.Names {
		names[i] = n + "."
	}
	first := top
	if len(names) > 0 {
		first = names[0]
	}
	contact := cmp.Or(by.Contact, "hostmaster@"+domain)
	user, host, _ := strings.Cut(contact, "@")
	soa := fmt.Sprintf("%s %s.%s. %d %d %d %d %d", first, strings.ReplaceAll(user, ".", `\.`), host, serial, refresh, retry, expire, negative)
	out := []RRSet{{Name: top, Type: "SOA", TTL: DefaultTTL, Contents: []string{soa}}}
	if len(names) > 0 {
		out = append(out, RRSet{Name: top, Type: "NS", TTL: serversTTL, Contents: names})
	}
	sorted := slices.Clone(records)
	Sort(sorted)
	for _, r := range sorted {
		name, content := Full(domain, r.Name)+".", r.Data
		if r.Type == "TXT" {
			content = Quote(r.Data)
		}
		if last := &out[len(out)-1]; last.Name == name && last.Type == r.Type {
			last.Contents = append(last.Contents, content)
			continue
		}
		out = append(out, RRSet{Name: name, Type: r.Type, TTL: r.TTL, Contents: []string{content}})
	}
	return out
}

// Quote writes a text as zone files have it: in quotation marks, and in parts of
// at most 255 characters.
func Quote(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 255 {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('"')
		for _, c := range []byte(s[i:min(i+255, len(s))]) {
			switch {
			case c == '"' || c == '\\':
				b.WriteByte('\\')
				b.WriteByte(c)
			case c < 0x20 || c >= 0x7f:
				fmt.Fprintf(&b, `\%03d`, c)
			default:
				b.WriteByte(c)
			}
		}
		b.WriteByte('"')
	}
	return b.String()
}
