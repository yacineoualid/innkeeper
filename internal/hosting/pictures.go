// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"hash/fnv"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// picture is how a site can be shown small (ADR-0079).
type picture struct {
	kind hostingv1.SitePicture
	// address is where the site, its picture or its icon is.
	address string
	color   string
	name    string
}

// facesOf returns what is known of how some sites can be shown.
func facesOf(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID]db.SiteFacesRow, error) {
	rows, err := q.SiteFaces(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]db.SiteFacesRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// namesOfSite are the names at which a site is, without those that only lead there.
func namesOfSite(s *hostingv1.Site) []string {
	var out []string
	for _, d := range s.GetDomains() {
		if d.GetRedirectTo() == "" {
			out = append(out, d.GetName())
		}
	}
	if p := s.GetPreviewDomain(); p != "" {
		out = append(out, p)
	}
	return out
}

// pictureOf chooses how a site is shown. What its server read is shown only if it is at one of the names that the
// site has now, and the site itself only if nothing was changed since then: it may ask for a password by now.
func pictureOf(f db.SiteFacesRow, hosts []string) picture {
	out := picture{name: f.Name, color: colorOf(f), kind: hostingv1.SitePicture_SITE_PICTURE_LETTER}
	own := func(address string) bool {
		u, err := url.Parse(address)
		return err == nil && u.Scheme == "https" && slices.Contains(hosts, u.Host)
	}
	switch {
	case f.Locked || f.SuspendedAt != nil || f.Watched && (f.Problem != "" || f.LookedAt == nil):
		// Of one that nobody is to look after, nothing is known that is still true.
		out.kind = hostingv1.SitePicture_SITE_PICTURE_DOOR
	case f.Framed && own(f.Page) && f.LookedAt.After(f.UpdatedAt):
		out.kind, out.address = hostingv1.SitePicture_SITE_PICTURE_PAGE, f.Page
	case own(f.Image):
		out.kind, out.address = hostingv1.SitePicture_SITE_PICTURE_SHARED, f.Image
	case own(f.Icon):
		out.kind, out.address = hostingv1.SitePicture_SITE_PICTURE_ICON, f.Icon
	}
	return out
}

// colors are for sites that name none, or one on which white cannot be read. White has a contrast of 4.5 or more on each.
var colors = [...]string{"#7a3b2e", "#6b2c45", "#2f6276", "#3a4a8c", "#8a6212", "#4b4f55", "#5c6b2b", "#56407a", "#1f6b5c", "#9b3c55", "#3f5f3a", "#77502a"}

func colorOf(f db.SiteFacesRow) string {
	if f.Color != "" && whiteOn(f.Color) >= 3 {
		return f.Color
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(f.Name))
	return colors[h.Sum32()%uint32(len(colors))]
}

// whiteOn returns the contrast of white on a colour, as WCAG measures it.
func whiteOn(color string) float64 {
	light := 0.0
	for i, weight := range []float64{0.2126, 0.7152, 0.0722} {
		v, err := strconv.ParseUint(color[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return 1
		}
		c := float64(v) / 255
		if c <= 0.04045 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		light += weight * c
	}
	return 1.05 / (light + 0.05)
}

// picturePage shows a site, its picture, its icon or its letter, and nothing else. It is made for a frame of the panel
// that is made smaller, so it is as large as a screen. Nothing in it can be clicked or reached with a key.
var picturePage = template.Must(template.New("picture").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><title>{{.Name}}</title>
<style nonce="{{.Nonce}}">html,body{margin:0;height:100%;overflow:hidden;background:{{.Color}}}iframe,.wide{display:block;border:0;width:100%;height:100%;object-fit:cover;object-position:top}iframe{background:#fff}.mid{height:100%;display:grid;place-items:center;color:#fff;font:600 38vh/1 system-ui,sans-serif}.icon{width:34vh;height:34vh;object-fit:contain;padding:5vh;border-radius:9vh;background:#fff}</style>
{{if .Page}}<iframe src="{{.Page}}" title="{{.Name}}" sandbox="" referrerpolicy="no-referrer" credentialless scrolling="no" tabindex="-1"></iframe>
{{else if .Image}}<img class="wide" src="{{.Image}}" alt="" referrerpolicy="no-referrer">
{{else if .Icon}}<div class="mid"><img class="icon" src="{{.Icon}}" alt="" referrerpolicy="no-referrer"></div>
{{else}}<div class="mid">{{.Letter}}</div>{{end}}</html>
`))

// servePicture answers the panel's own frame with a site's picture. Only there does the panel show something from
// elsewhere, so only this page's policy allows it, for the one address that it is about.
func (s *Service) servePicture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, signedIn := auth.PrincipalFrom(ctx)
	id, err := uuid.Parse(r.PathValue("site"))
	if !signedIn || err != nil {
		http.NotFound(w, r)
		return
	}
	pic, project, err := s.pictureFor(ctx, id)
	may := false
	if err == nil {
		may, err = s.mayRead(ctx, p, project)
	}
	if store.IsNotFound(err) || err == nil && !may {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.log.ErrorContext(ctx, "show a site's picture", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	page := struct {
		Name, Nonce, Letter string
		Color               template.CSS
		Page, Image, Icon   string
	}{Name: pic.name, Nonce: base64.RawStdEncoding.EncodeToString(raw), Color: template.CSS(pic.color), Letter: strings.ToUpper(pic.name[:1])} //nolint:gosec // checked: # and six digits
	policy := "default-src 'none'; style-src 'nonce-" + page.Nonce + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
	from := ""
	if u, err := url.Parse(pic.address); err == nil && pic.address != "" {
		from = "https://" + u.Host
	}
	switch pic.kind {
	case hostingv1.SitePicture_SITE_PICTURE_PAGE:
		page.Page, policy = pic.address, policy+"; frame-src "+from
	case hostingv1.SitePicture_SITE_PICTURE_SHARED:
		page.Image, policy = pic.address, policy+"; img-src "+from
	case hostingv1.SitePicture_SITE_PICTURE_ICON:
		page.Icon, policy = pic.address, policy+"; img-src "+from
	default:
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	_ = picturePage.Execute(w, page)
}

// pictureFor returns how a site is shown, and its project.
func (s *Service) pictureFor(ctx context.Context, id uuid.UUID) (picture, uuid.UUID, error) {
	q := s.store.Queries()
	st, err := q.GetSiteForSync(ctx, id)
	if err != nil {
		return picture{}, uuid.Nil, err
	}
	faces, err := q.SiteFaces(ctx, []uuid.UUID{id})
	if err != nil {
		return picture{}, uuid.Nil, err
	}
	if len(faces) == 0 {
		return picture{}, uuid.Nil, pgx.ErrNoRows
	}
	hosts, err := hostsOf(ctx, q, st)
	if err != nil {
		return picture{}, uuid.Nil, err
	}
	return pictureOf(faces[0], hosts.all()), faces[0].AccountID, nil
}

// mayRead reports whether somebody may see a project.
func (s *Service) mayRead(ctx context.Context, p *auth.Principal, project uuid.UUID) (bool, error) {
	if s.cfg.Access == nil {
		return p.Can(auth.PermHostingRead), nil
	}
	return s.cfg.Access.May(ctx, p, auth.InProject(project), auth.PermHostingRead)
}
