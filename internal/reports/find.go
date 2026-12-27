// SPDX-License-Identifier: AGPL-3.0-only

package reports

import (
	"context"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/net/idna"

	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// readAddresses reads where something is that somebody reports.
func readAddresses(in []string) ([]string, error) {
	var out []string
	for _, a := range in {
		a = undo.Replace(strings.TrimSpace(a))
		if a == "" {
			continue
		}
		a, err := form.Line("an address", a, 1, maxAddress)
		if err != nil {
			return nil, err
		}
		if hostIn(a) == "" {
			return nil, form.Invalid("%.80q is no address: enter one such as https://example.com/page.html", a)
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, form.Invalid("enter the address of what you report, such as https://example.com/page.html")
	}
	if len(out) > maxAddresses {
		return nil, form.Invalid("enter at most %d addresses, and send another report for the others", maxAddresses)
	}
	return out, nil
}

// undo takes back what careful people do to the address of a harmful page, so that nobody opens it
// by accident.
var undo = strings.NewReplacer("hxxp", "http", "hXXp", "http", "[.]", ".", "(.)", ".", "[:]", ":", "[://]", "://")

// hostIn returns the name or the IP address in an address that somebody entered, with a scheme or
// without, or of an email address. It is empty if there is none.
func hostIn(address string) string {
	a := address
	if _, after, ok := strings.Cut(a, "://"); ok {
		a = after
	}
	// To a browser, \ is / too.
	if i := strings.IndexAny(a, "/\\?#"); i >= 0 {
		a = a[:i]
	}
	if i := strings.LastIndex(a, "@"); i >= 0 {
		a = a[i+1:]
	}
	if ip, err := netip.ParseAddr(strings.Trim(a, "[]")); err == nil {
		return ip.WithZone("").String()
	}
	u, err := url.Parse("//" + a)
	if err != nil {
		return ""
	}
	host, err := idna.Lookup.ToASCII(strings.TrimSuffix(u.Hostname(), "."))
	if err != nil || !strings.Contains(host, ".") || strings.ContainsAny(host, " %") || len(host) > 253 {
		return ""
	}
	return strings.ToLower(host)
}

// find returns whose some addresses are, and those that are nobody's here. An IP address is the
// server's, and not a project's.
func find(ctx context.Context, q *db.Queries, addresses []string) (projects []uuid.UUID, notHere []string, err error) {
	var names []string
	for _, a := range addresses {
		h := hostIn(a)
		names = append(names, h, strings.TrimPrefix(h, "www."))
	}
	ipv4, _, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ProjectsAtHosts(ctx, db.ProjectsAtHostsParams{Hosts: names, Previews: strings.TrimPrefix(site.PreviewDomain("", "", ipv4), "-")})
	if err != nil {
		return nil, nil, err
	}
	notHere = []string{}
	for _, a := range addresses {
		h := hostIn(a)
		if _, err := netip.ParseAddr(h); err == nil {
			continue
		}
		order := []string{"site", "star", "mail", "zone"}
		if isEmail(a) {
			order = []string{"mail", "site", "star", "zone"}
		}
		// The closest only: of a site at a name of the host's own, whoever has the site.
		if of := closest(rows, order, h, strings.TrimPrefix(h, "www.")); len(of) == 0 {
			notHere = append(notHere, a)
		} else {
			for _, p := range of {
				if !slices.Contains(projects, p) {
					projects = append(projects, p)
				}
			}
		}
	}
	return projects, notHere, nil
}

func closest(rows []db.ProjectsAtHostsRow, order []string, hosts ...string) (of []uuid.UUID) {
	for _, how := range order {
		for _, h := range hosts {
			for _, r := range rows {
				if r.How == how && r.Host == h {
					of = append(of, r.AccountID)
				}
			}
			if len(of) > 0 {
				return of
			}
		}
	}
	return nil
}

func isEmail(address string) bool {
	return strings.Contains(address, "@") && !strings.ContainsAny(address, "/\\?#")
}
