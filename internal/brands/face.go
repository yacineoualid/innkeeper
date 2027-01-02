// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	"github.com/yacineoualid/innkeeper/internal/brands/look"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// Where the pictures and stylesheets are. What an address leads to never changes: a new picture has
// a new one, and the rest is worked out from the address alone.
const (
	pathPictures = "/brand/picture/"
	pathColors   = "/brand/color/"
	pathLetters  = "/brand/letter/"
	pathManifest = "/brand/site.webmanifest"
)

// ownColor is the colour of our own look, for the letter in an icon.
const ownColor = "#76232F"

// InEmails is how the emails of a brand look (ADR-0086, decision 5), where name is who writes them.
// Without a brand, they are our own.
func (b Brand) InEmails(name string) *mailer.Look {
	l, err := look.Of(cmp.Or(b.Color, ownColor))
	if err != nil { // it was checked when it was entered
		l, _ = look.Of(ownColor)
	}
	paint := func(c look.Colours) mailer.Paint {
		return mailer.Paint{Ground: c.Primary, On: c.OnPrimary, Link: c.PrimaryText}
	}
	return &mailer.Look{Name: name, Light: paint(l.Light), Dark: paint(l.Dark)}
}

// Face is how the pages of a brand look.
func (b Brand) Face() *brandv1.Face {
	out := &brandv1.Face{Name: b.Name, Color: b.Color, Logo: b.Logo.message(), LogoDark: b.LogoDark.message(), Icon: b.Icon.message(), SaysInnkeeper: b.SaysInnkeeper}
	if b.Color != "" {
		out.Stylesheet = pathColors + strings.TrimPrefix(b.Color, "#") + ".css"
	}
	return out
}

func (p *Picture) message() *brandv1.Picture {
	if p == nil {
		return nil
	}
	return &brandv1.Picture{Url: pathPictures + p.ID.String() + ".png", Width: uint32(p.Width), Height: uint32(p.Height)} //nolint:gosec // both are small, and never negative
}

// icon is the address of what stands for a brand in a browser's tab, and what kind of picture that is.
func (b Brand) icon() (address, kind string) {
	if b.Icon != nil {
		return b.Icon.message().GetUrl(), "image/png"
	}
	first, _ := utf8.DecodeRuneInString(b.Name)
	return pathLetters + strings.TrimPrefix(cmp.Or(b.Color, ownColor), "#") + "/" + url.PathEscape(string(unicode.ToUpper(first))) + ".svg", "image/svg+xml"
}

// Between these comments in the head of a page is what a brand has of its own.
var ofBrand = regexp.MustCompile(`(?s)<!-- brand -->.*?<!-- /brand -->`)

// Page has a page of the web app look as its brand does from its first moment: with the title, the
// icon, the colours, and what the app has to know. The console is Innkeeper's, and nobody else sees
// it (ADR-0067, decision 4).
func (b *Book) Page(ctx context.Context, path string, page []byte) []byte {
	at := Here(ctx)
	if at.Name == "" && at.URL == "" { // nobody has said where it is
		at = b.known(ctx)[0]
	}
	face, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(at.Face())
	if err != nil {
		b.log.ErrorContext(ctx, "could not write how a brand looks", "error", err)
		return page
	}
	meta := `<meta name="ik-brand" content="` + html.EscapeString(string(face)) + `" />`
	console := path == "/console" || strings.HasPrefix(path, "/console/") || path == "/setup"
	if console || at.Name == "" && at.Color == "" && at.Icon == nil && at.Logo == nil {
		return bytes.Replace(page, []byte("</head>"), []byte(meta+"</head>"), 1)
	}
	head := meta
	if at.Name != "" || at.Icon != nil {
		icon, kind := at.icon()
		head += `<link rel="icon" href="` + html.EscapeString(icon) + `" type="` + kind + `" />`
		if at.Icon != nil {
			head += `<link rel="apple-touch-icon" href="` + html.EscapeString(icon) + `" />`
		}
		head += `<link rel="manifest" href="` + pathManifest + `" />`
	}
	head += `<meta name="theme-color" content="` + cmp.Or(at.Color, ownColor) + `" /><title>` + html.EscapeString(cmp.Or(at.Name, "Innkeeper")) + `</title>`
	page = ofBrand.ReplaceAllLiteral(page, []byte(head))
	page = bytes.Replace(page, []byte("<html "), []byte("<html data-brand "), 1)
	if sheet := at.Face().GetStylesheet(); sheet != "" {
		// After the app's own: what comes last holds.
		page = bytes.Replace(page, []byte("</head>"), []byte(`<link rel="stylesheet" href="`+sheet+`" id="ik-brand-colors" /></head>`), 1)
	}
	return page
}

// Routes are the pictures and stylesheets of all brands. Everybody may see them: whoever comes to
// the address of a brand does.
func (b *Book) Routes() map[string]http.Handler {
	forever := func(w http.ResponseWriter, kind string, content []byte) {
		h := w.Header()
		h.Set("Content-Type", kind)
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(content) //nolint:gosec // a picture or a stylesheet that we wrote, sent as what it is
	}
	return map[string]http.Handler{
		"GET " + pathPictures + "{file}": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name, png := strings.CutSuffix(r.PathValue("file"), ".png")
			id, err := uuid.Parse(name)
			if !png || err != nil {
				http.NotFound(w, r)
				return
			}
			content, err := b.store.Queries().GetPicture(r.Context(), id)
			if store.IsNotFound(err) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				b.log.ErrorContext(r.Context(), "could not read a picture", "error", err)
				http.Error(w, "something went wrong", http.StatusInternalServerError)
				return
			}
			forever(w, "image/png", content)
		}),
		"GET " + pathColors + "{file}": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name, css := strings.CutSuffix(r.PathValue("file"), ".css")
			l, err := look.Of(name)
			if !css || err != nil || l.Colour != "#"+name {
				http.NotFound(w, r)
				return
			}
			forever(w, "text/css; charset=utf-8", []byte(l.CSS()))
		}),
		"GET " + pathLetters + "{color}/{file}": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			letter, svg := strings.CutSuffix(r.PathValue("file"), ".svg")
			l, err := look.Of(r.PathValue("color"))
			if !svg || err != nil || utf8.RuneCountInString(letter) != 1 || l.Colour != "#"+r.PathValue("color") {
				http.NotFound(w, r)
				return
			}
			if first, _ := utf8.DecodeRuneInString(letter); !unicode.IsLetter(first) && !unicode.IsDigit(first) {
				letter = ""
			}
			forever(w, "image/svg+xml", fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="14" fill="%s"/>`+
				`<text x="32" y="33" fill="%s" font-family="system-ui, sans-serif" font-size="38" font-weight="600" text-anchor="middle" dominant-baseline="central">%s</text></svg>`,
				l.Light.Primary, l.Light.OnPrimary, html.EscapeString(letter)))
		}),
		"GET " + pathManifest: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			at := Here(r.Context())
			icon, kind := at.icon()
			size := "any"
			if at.Icon != nil {
				size = fmt.Sprintf("%dx%d", at.Icon.Width, at.Icon.Height)
			}
			color := cmp.Or(at.Color, ownColor)
			w.Header().Set("Content-Type", "application/manifest+json")
			w.Header().Set("Cache-Control", "no-cache")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": cmp.Or(at.Name, "Innkeeper"), "icons": []map[string]string{{"src": icon, "sizes": size, "type": kind}},
				"theme_color": color, "background_color": color, "display": "standalone",
			})
		}),
	}
}
