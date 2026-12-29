// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// panelNames are names in a zone that only lead to services of cPanel's.
var panelNames = []string{
	"cpanel", "whm", "webdisk", "cpcontacts", "cpcalendars", "webmail", "localhost", "ftp", "_caldav._tcp", "_caldavs._tcp", "_carddav._tcp", "_carddavs._tcp",
	"_cpanel-dcv-test-record", "_acme-challenge",
}

// mailNames lead to the old server's mail. It stays there if the domain's mail does
// not come along; otherwise the mail here writes records of its own.
var mailNames = []string{"mail", "autodiscover", "autoconfig", "_autodiscover._tcp"}

func (p *maker) zones() {
	if len(p.m.Zones) == 0 {
		return
	}
	if !p.f.NameServers {
		p.line(DNS, Stays, "zones", "The name servers are not set up here. The domains' DNS stays where it is: change the records of the sites there.")
		return
	}
	for _, z := range p.m.Zones {
		kind := cpmove.DomainOther
		for _, d := range p.m.Domains {
			if d.Name == z.Domain {
				kind = d.Kind
			}
		}
		switch {
		case p.out[z.Domain]:
			continue
		case kind == cpmove.DomainOther || kind == cpmove.DomainSub:
			p.line(DNS, Stays, z.Domain, "It is no domain of its own in the account.")
			continue
		case !p.hasDomain(z.Domain):
			p.line(DNS, Stays, z.Domain, "The domain does not come along.")
			continue
		case p.f.ZoneTaken != nil && p.f.ZoneTaken(z.Domain) && !p.f.Had.hasZone(z.Domain):
			p.line(DNS, Stays, z.Domain, "Its DNS is here already, and stays as it is.")
			continue
		}
		p.zone(z.Domain)
	}
}

func (p *maker) hasDomain(name string) bool {
	return slices.ContainsFunc(p.Sites, func(s Site) bool { return slices.Contains(s.Domains, name) })
}

// zone takes over the records of a domain, but for those that led to the old
// server's websites and to cPanel. The sites here write their own.
func (p *maker) zone(domain string) {
	all, unread, err := zone.ReadFile(domain, p.c.Zones[domain])
	if err != nil {
		p.line(DNS, Stays, domain, "Its records cannot be read: %v.", err)
		return
	}
	old := p.oldAddresses(all)
	leadsOld := map[string]bool{} // names whose address is the old server's
	for _, r := range all {
		if (r.Type == "A" || r.Type == "AAAA") && old[r.Data] {
			leadsOld[r.Name] = true
		}
	}
	toOld := func(data string) bool { // a full name with a dot at its end
		n, ok := zone.Relative(domain, strings.TrimSuffix(data, "."))
		return ok && leadsOld[n]
	}
	var keep []zone.Record
	var lost []string
	address, mailHost := "", false
	mail := slices.IndexFunc(p.Mail, func(d MailDomain) bool { return d.Name == domain })
	for _, r := range all {
		if r.Type == "A" && r.Name == zone.Top && old[r.Data] {
			address = r.Data
		}
	}
	left := 0
	for _, r := range all {
		full := zone.Full(domain, r.Name)
		service := func(names []string) bool {
			return slices.ContainsFunc(names, func(n string) bool { return r.Name == n || strings.HasPrefix(r.Name, n+".") || r.Name == "www."+n })
		}
		aliased := r.Type == "CNAME" && toOld(r.Data)
		here := (r.Type == "A" || r.Type == "AAAA") && old[r.Data] || aliased
		switch {
		case service(panelNames):
			left++
		case mail >= 0 && (here && service(mailNames) || r.Type == "MX" && p.oldHost(domain, strings.TrimSuffix(r.Data[strings.LastIndexByte(r.Data, ' ')+1:], "."), all, old)):
			left++
		case mail >= 0 && p.Mail[mail].Key != nil && r.Name == dkimSelector+"._domainkey":
			left++ // the same key signs here, and has its record
		case here && service(mailNames):
			// It has to lead to the old server itself: the domain will not.
			if aliased {
				if address == "" {
					left++
					continue
				}
				r.Type, r.Data = "A", address
			}
			mailHost = mailHost || r.Name == "mail"
			keep = append(keep, r)
		case r.Type == "MX" && address != "" && p.mxTop(domain, r):
			f := strings.Fields(r.Data)
			r.Data = f[0] + " mail." + domain + "."
			keep = append(keep, r)
		case here && p.hasDomain(full), here && r.Name == "www":
			left++
		case here:
			left++
			lost = append(lost, full)
		default:
			keep = append(keep, r)
		}
	}
	usesMail := slices.ContainsFunc(keep, func(r zone.Record) bool { return r.Type == "MX" && strings.HasSuffix(r.Data, " mail."+domain+".") })
	if usesMail && !mailHost && address != "" && !slices.ContainsFunc(keep, func(r zone.Record) bool { return r.Name == "mail" }) {
		keep = append(keep, zone.Record{Name: "mail", Type: "A", TTL: zone.DefaultTTL, Data: address})
	}
	checked, problems := zone.Check(domain, keep)
	if len(problems) > 0 {
		// What does not go together is left out, one record after the other.
		var good []zone.Record
		for _, r := range keep {
			if _, bad := zone.Check(domain, append(slices.Clone(good), r)); len(bad) == 0 {
				good = append(good, r)
			} else {
				unread = append(unread, fmt.Sprintf("%s record of %s: %s", r.Type, zone.Full(domain, r.Name), bad[0].Message))
			}
		}
		checked, _ = zone.Check(domain, good)
	}
	p.Zones = append(p.Zones, Zone{Domain: domain, Records: checked})
	word, why := Comes, fmt.Sprintf("%d records. %d that led to the old server or to cPanel are left out: the sites and the mail here have their own.", len(checked), left)
	if len(lost) > 0 {
		word = Changes
		why += " No site here has these names, which led to the old server: " + strings.Join(clip(lost), ", ") + "."
	}
	if len(unread) > 0 {
		word = Changes
		why += " These could not be taken over: " + strings.Join(clip(unread), "; ") + "."
	}
	p.line(DNS, word, domain, "%s", why)
}

// mxTop reports whether mail for the domain goes to the domain's own address.
func (p *maker) mxTop(domain string, r zone.Record) bool {
	f := strings.Fields(r.Data)
	return len(f) == 2 && strings.TrimSuffix(strings.ToLower(f[1]), ".") == domain
}

func clip(l []string) []string {
	const most = 10
	if len(l) <= most {
		return l
	}
	return append(slices.Clone(l[:most]), fmt.Sprintf("and %d more", len(l)-most))
}
