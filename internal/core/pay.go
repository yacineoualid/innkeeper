// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1/billingv1connect"
	"github.com/yacineoualid/innkeeper/internal/pay"
)

// hostLike is a host that a Content-Security-Policy can name. Others would need quotes, or
// could end the rule and begin another.
var hostLike = regexp.MustCompile(`^[A-Za-z0-9.-]+(?::[0-9]{1,5})?$`)

// newPayPage serves the page for paying (ADR-0049, decision 6). It is the one page that runs a
// program from outside, that of the payment service. So it has rules of its own: the browser
// runs nothing but ours and theirs, and can call nothing here but the service for paying. The
// panel, with its sites and files, is out of reach.
func newPayPage(assets fs.FS, from pay.Sources) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", payPolicy(r.Host, from))
		// The service may open windows of its own, such as PayPal's. A window with another
		// page of ours, which has "same-origin", is cut off from this one all the same.
		h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		h.Set("Permissions-Policy", "payment=(self"+quoted(from.Frames)+")")
		h.Set("X-Robots-Tag", "noindex")
		h.Set("Cache-Control", "no-store") // the address is worth something
		http.ServeFileFS(w, r, assets, "pay.html")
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

func payPolicy(host string, from pay.Sources) string {
	// The path is a part of the rule. Without a host that can be named, the page still works,
	// and what it may call here is wider.
	own := "'self'"
	if hostLike.MatchString(host) {
		own = host + RPCPrefix + "/" + billingv1connect.PayServiceName + "/"
	}
	rule := func(name, own string, others []string) string {
		return name + " " + strings.Join(append([]string{own}, others...), " ")
	}
	return strings.Join([]string{
		"default-src 'none'", rule("script-src", "'self'", from.Scripts), "style-src 'self' 'unsafe-inline'", rule("img-src", "'self' data:", from.Images), "font-src 'self'",
		rule("connect-src", own, from.Calls), "frame-src " + strings.Join(from.Frames, " "), "object-src 'none'", "base-uri 'none'", "form-action 'none'", "frame-ancestors 'none'",
	}, "; ")
}
