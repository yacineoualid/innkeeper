// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/miekg/dns"
)

// MaxFile is how large a zone file may be.
const MaxFile = 1 << 20

// maxRead is how many records a zone file may have, with those that are left out
// without a word, such as signatures.
const maxRead = 20 * MaxRecords

// errNotHere is for records that are the name servers' own business, or not in
// the zone.
var errNotHere = errors.New("it is not a record of this zone's own")

// fromRR returns a record as it is kept.
func fromRR(domain string, rr dns.RR) (Record, error) {
	h := rr.Header()
	typ := dns.TypeToString[h.Rrtype]
	name := strings.ToLower(h.Name)
	switch h.Rrtype {
	case dns.TypeSOA, dns.TypeDNSKEY, dns.TypeCDS, dns.TypeCDNSKEY, dns.TypeRRSIG, dns.TypeNSEC, dns.TypeNSEC3, dns.TypeNSEC3PARAM, dns.TypeZONEMD:
		return Record{}, errNotHere
	case dns.TypeNS:
		if name == dns.Fqdn(domain) {
			return Record{}, errNotHere
		}
	}
	if _, ok := Relative(domain, strings.TrimSuffix(name, ".")); !ok {
		return Record{}, fmt.Errorf("it is not in %s", domain)
	}
	r := Record{Name: name, Type: typ, TTL: min(max(h.Ttl, MinTTL), MaxTTL), Data: strings.TrimPrefix(rr.String(), h.String())}
	if t, ok := rr.(*dns.TXT); ok {
		r.Data = ""
		for _, s := range t.Txt {
			r.Data += unescape(s)
		}
		// Here, those would be the marks around a text, and somebody meant them to
		// be when they entered it there.
		if strings.HasPrefix(r.Data, `"`) {
			return Record{}, errors.New("its text begins with a quotation mark, which is most likely a mistake: add the record yourself")
		}
	}
	return clean(domain, r)
}

// unescape undoes what the library does to the characters of a text: \" and \\,
// and \123 for a byte.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		if i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 10, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		i++
		b.WriteByte(s[i])
	}
	return b.String()
}

// leftOut says of a record why it cannot be taken over.
func leftOut(rr dns.RR, err error) string {
	h := rr.Header()
	typ := dns.TypeToString[h.Rrtype]
	if typ == "" {
		typ = "TYPE" + strconv.Itoa(int(h.Rrtype))
	}
	return fmt.Sprintf("%s record of %s: %v", typ, strings.TrimSuffix(strings.ToLower(h.Name), "."), err)
}

// ReadFile returns the records of a zone file, as other providers write them, and
// says which it leaves out. Those of the zone itself are left out without a word.
func ReadFile(domain, text string) (records []Record, left []string, err error) {
	if len(text) > MaxFile {
		return nil, nil, fmt.Errorf("the file is larger than %d KiB", MaxFile>>10)
	}
	p := dns.NewZoneParser(strings.NewReader(text), dns.Fqdn(domain), "")
	p.SetDefaultTTL(DefaultTTL)
	read := 0
	for rr, ok := p.Next(); ok; rr, ok = p.Next() {
		// One line can make thousands ($GENERATE), also of those that do not count.
		if read++; read > maxRead {
			return nil, nil, fmt.Errorf("the file has more than %d records", maxRead)
		}
		r, err := fromRR(domain, rr)
		switch {
		case errors.Is(err, errNotHere):
			continue
		case err != nil:
			left = append(left, leftOut(rr, err))
		default:
			records = append(records, r)
		}
		if len(records)+len(left) > MaxRecords {
			return nil, nil, fmt.Errorf("a zone can have %d records, and the file has more", MaxRecords)
		}
	}
	if err := p.Err(); err != nil {
		return nil, nil, fmt.Errorf("it is not a zone file: %s", strings.TrimPrefix(err.Error(), "dns: "))
	}
	if len(records)+len(left) == 0 {
		return nil, nil, errors.New("the file has no records of this domain")
	}
	Sort(records)
	return slices.Compact(records), left, nil
}

// WriteFile returns a zone as a file that other providers can read.
func WriteFile(domain string, records []Record, by Servers, serial uint32) string {
	var b strings.Builder
	fmt.Fprintf(&b, "$ORIGIN %s.\n", domain)
	for _, s := range RRSets(domain, records, by, serial) {
		name := Top
		if n, ok := Relative(domain, strings.TrimSuffix(s.Name, ".")); ok {
			name = n
		}
		for _, c := range s.Contents {
			fmt.Fprintf(&b, "%s\t%d\tIN\t%s\t%s\n", name, s.TTL, s.Type, c)
		}
	}
	return b.String()
}
