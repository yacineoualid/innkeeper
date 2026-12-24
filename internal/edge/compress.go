// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"encoding/json"
	"net/http"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/encode"
)

// minCompressed is from which size on text is compressed: less does not fill a
// packet.
const minCompressed = 1024

// compressible are the types of what gets smaller. Streams of events are not
// among them: they come in small pieces, each at its time. Neither are images,
// films, archives and web fonts, which are compressed in themselves.
var compressible = []string{
	"text/html*", "text/css*", "text/plain*", "text/javascript*", "text/xml*", "text/markdown*", "text/csv*", "text/vtt*", "text/calendar*",
	"application/javascript*", "application/x-javascript*", "application/json*", "application/ld+json*", "application/manifest+json*",
	"application/geo+json*", "application/vnd.api+json*", "application/problem+json*", "application/graphql-response+json*",
	"application/xml*", "application/xhtml+xml*", "application/rss+xml*", "application/atom+xml*", "application/wasm*",
	"image/svg+xml*", "image/x-icon*", "image/vnd.microsoft.icon*", "font/ttf*", "font/otf*", "application/vnd.ms-fontobject*",
}

// compressor compresses the text that sites answer with (ADR-0032, decision 2).
// Caddy's own module does it. It leaves alone what is compressed already, and
// parts of files.
type compressor struct{ enc *encode.Encode }

func newCompressor(ctx caddy.Context) (*compressor, error) {
	enc := &encode.Encode{
		EncodingsRaw: caddy.ModuleMap{"zstd": json.RawMessage("{}"), "gzip": json.RawMessage("{}")},
		Prefer:       []string{"zstd", "gzip"}, MinLength: minCompressed,
		Matcher: &caddyhttp.ResponseMatcher{Headers: http.Header{"Content-Type": compressible}},
	}
	if err := enc.Provision(ctx); err != nil {
		return nil, err
	}
	return &compressor{enc}, enc.Validate()
}

// serve has next answer, and compresses that if it may.
func (c *compressor) serve(w http.ResponseWriter, r *http.Request, next caddyhttp.HandlerFunc) error {
	if c == nil {
		return next(w, r) // a handler of a test's
	}
	if tellsByLength(r) {
		r.Header.Set("Accept-Encoding", "identity")
		return next(w, r)
	}
	return c.enc.ServeHTTP(w, r, next)
}

// tellsByLength reports whether a compressed answer could give a secret away to
// another site (the BREACH attack). That one has a visitor's browser ask for a
// page again and again, with a guess in the address. If the page repeats the
// guess, and has a secret that starts alike, it gets shorter. So whoever may be
// signed in gets plain answers to what another site made their browser ask for,
// but for a link that they followed themselves: an attack takes thousands.
// Browsers say all this, and a page cannot make them say something else.
func tellsByLength(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none": // no browser, the site itself, or the visitor
		return false
	}
	followed := r.Header.Get("Sec-Fetch-User") == "?1" && r.Header.Get("Sec-Fetch-Dest") == "document"
	return !followed && r.Header.Get("Cookie") != ""
}
