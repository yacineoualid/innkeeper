// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1/answersv1connect"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1/billingv1connect"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1/shopv1connect"
	"github.com/yacineoualid/innkeeper/internal/pay"
)

// hostLike is a host that a Content-Security-Policy can name. Others would need quotes, or
// could end the rule and begin another.
var hostLike = regexp.MustCompile(`^[A-Za-z0-9.-]+(?::[0-9]{1,5})?$`)

// newPayPage serves the page for paying (ADR-0049, decision 6). It is the one page that runs a
// program from outside, that of the payment service. So it has rules of its own: the browser
// runs nothing but ours and theirs, and can call nothing here but the service for paying. The
// panel, with its sites and files, is out of reach.
func newPayPage(assets fs.FS, from pay.Sources, page Page) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		withService(w.Header(), r.Host, billingv1connect.PayServiceName, from)
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Header().Set("Cache-Control", "no-store") // the address is worth something
		servePage(w, r, assets, "pay.html", page)
	})
}

// withService sets the rules for a page that runs the program of a payment service, and may
// call one service of the control plane.
func withService(h http.Header, host, service string, from pay.Sources) {
	h.Set("Content-Security-Policy", alonePolicy(host, from, service))
	// The service may open windows of its own, such as PayPal's. A window with another page of
	// ours, which has "same-origin", is cut off from this one all the same.
	h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
	h.Set("Permissions-Policy", "payment=(self"+quoted(from.Frames)+")")
}

// newShopPage serves the shop (ADR-0051, decision 8), a page of its own for the same reasons.
// Only the page for ordering runs the payment service's program. The rest of the shop has
// nothing from outside.
func newShopPage(assets fs.FS, from pay.Sources, page Page) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch h := w.Header(); {
		case strings.HasPrefix(r.URL.Path, "/store/order/"):
			withService(h, r.Host, shopv1connect.ShopServiceName, from)
			h.Set("X-Robots-Tag", "noindex")
		default:
			h.Set("Content-Security-Policy", alonePolicy(r.Host, pay.Sources{}, shopv1connect.ShopServiceName, answersv1connect.HelpPageServiceName, answersv1connect.NewsServiceName))
			// Help pages and news are for whoever looks for them (ADR-0055).
			if !slices.Contains([]string{"/store", "/store/help", "/store/news"}, r.URL.Path) && !strings.HasPrefix(r.URL.Path, "/store/help/") {
				h.Set("X-Robots-Tag", "noindex")
			}
		}
		h := w.Header()
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/store/done/") {
			h.Set("Cache-Control", "no-store") // the address is worth something
		}
		servePage(w, r, assets, "shop.html", page)
	})
}

func quoted(sources []string) string {
	var b strings.Builder
	for _, s := range sources {
		if !strings.Contains(s, "*") {
			b.WriteString(` "` + s + `"`)
		}
	}
	return b.String()
}

// alonePolicy lets a page call some services of the control plane, and load from us and from
// somebody else what it needs, and nothing more.
func alonePolicy(host string, from pay.Sources, services ...string) string {
	// The path is a part of the rule. Without a host that can be named, the page still works,
	// and what it may call here is wider.
	own := "'self'"
	if hostLike.MatchString(host) {
		all := make([]string, len(services))
		for i, s := range services {
			all[i] = host + RPCPrefix + "/" + s + "/"
		}
		own = strings.Join(all, " ")
	}
	rule := func(name, own string, others []string) string {
		return name + " " + strings.Join(append([]string{own}, others...), " ")
	}
	frames := "'none'"
	if len(from.Frames) > 0 {
		frames = strings.Join(from.Frames, " ")
	}
	return strings.Join([]string{
		"default-src 'none'", rule("script-src", "'self'", from.Scripts), "style-src 'self' 'unsafe-inline'", rule("img-src", "'self' data:", from.Images), "font-src 'self'",
		rule("connect-src", own, from.Calls), "frame-src " + frames, "object-src 'none'", "base-uri 'none'", "form-action 'none'", "frame-ancestors 'none'",
	}, "; ")
}
