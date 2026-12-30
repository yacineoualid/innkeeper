// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Formers has the product here that one of WHMCS became, by its number there; empty if it is not on sale.
type Formers func(ctx context.Context, number uint64) (string, error)

// The addresses at which customers of a WHMCS found what they have (ADR-0071, decision 26): they are in their
// emails and bookmarks, and on the host's website. Where the host takes the name of its WHMCS along, they lead to
// what is here now.
var (
	formerPages = map[string]string{
		"clientarea.php": "/panel", "cart.php": "/store", "register.php": "/store", "domainchecker.php": "/store/domains", "index.php": "/",
		"login.php": "/sign-in", "dologin.php": "/sign-in", "pwreset.php": "/sign-in", "logout.php": "/sign-in",
		"submitticket.php": "/panel/help", "supporttickets.php": "/panel/help", "viewticket.php": "/panel/help",
		"knowledgebase.php": "/store/help", "announcements.php": "/store/news",
		"viewinvoice.php": "/panel/bills", "dl.php": "/panel/bills",
	}
	// The parts of the client area.
	formerActions = map[string]string{
		"invoices": "/panel/bills", "masspay": "/panel/bills", "addfunds": "/panel/bills", "creditcard": "/panel/bills", "paymentmethods": "/panel/bills",
		"services": "/panel/products", "products": "/panel/products", "productdetails": "/panel/products", "cancel": "/panel/products",
		"domains": "/panel/domains", "domaindetails": "/panel/domains", "details": "/panel/account", "security": "/panel/account", "contacts": "/panel/people", "users": "/panel/people",
	}
	// How often something is billed, as WHMCS and as the shop call it.
	formerCycles = map[string]string{
		"onetime": "once", "monthly": "month", "quarterly": "quarter", "semiannually": "half_year", "annually": "year", "biennially": "two_years", "triennially": "three_years",
	}
)

// formerly sends whoever opens an address of a WHMCS to what is here now. All others go to next. What stands in the
// address only chooses among our own pages.
func formerly(product Formers, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to := former(r, product); to != "" {
			// It is not for ever: a host can go back.
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, to, http.StatusFound) //nolint:gosec // one of our own pages, whatever was asked for
			return
		}
		next.ServeHTTP(w, r)
	})
}

func former(r *http.Request, product Formers) string {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || !strings.HasSuffix(r.URL.Path, ".php") {
		return ""
	}
	folder, name := path.Split(path.Clean("/" + r.URL.Path))
	to := formerPages[name]
	// WHMCS often is in a folder, such as /billing. Its staff's own pages are not here.
	if folder = strings.Trim(folder, "/"); to == "" || strings.Contains(folder, "/") || folder == "admin" || folder != "" && name == "index.php" {
		return ""
	}
	q := r.URL.Query()
	switch name {
	case "clientarea.php":
		if page := formerActions[q.Get("action")]; page != "" {
			return page
		}
	case "viewinvoice.php", "dl.php":
		if n := numbered(q.Get("id")); n > 0 && (name != "dl.php" || q.Get("type") == "i") {
			return to + "?old=" + strconv.FormatUint(n, 10)
		}
		if name == "dl.php" {
			return "/panel"
		}
	case "cart.php":
		n := numbered(q.Get("pid"))
		if n == 0 || product == nil {
			break
		}
		id, err := product(r.Context(), n)
		if err != nil || id == "" {
			break // the shop itself says what there is
		}
		to = "/store/order/" + url.PathEscape(id)
		if c := formerCycles[q.Get("billingcycle")]; c != "" {
			to += "?period=" + c
		}
	}
	return to
}

// numbered is a number in an address; 0 for none.
func numbered(s string) uint64 {
	n, err := strconv.ParseUint(s, 10, 62)
	if err != nil {
		return 0
	}
	return n
}
