// SPDX-License-Identifier: AGPL-3.0-only

package brands_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"html"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
)

const (
	logo     = brandv1.PictureKind_PICTURE_KIND_LOGO
	logoDark = brandv1.PictureKind_PICTURE_KIND_LOGO_DARK
	icon     = brandv1.PictureKind_PICTURE_KIND_ICON
)

func picture(t *testing.T, w, h int, asJPEG bool) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 200, 255}) //nolint:gosec // only to have something in it
		}
	}
	var b bytes.Buffer
	var err error
	if asJPEG {
		err = jpeg.Encode(&b, m, nil)
	} else {
		err = png.Encode(&b, m)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// with puts a part of its own into a PNG, before its end.
func with(p []byte, kind, content string) []byte {
	part := append([]byte(kind), content...)
	var b bytes.Buffer
	b.Write(p[:len(p)-12])
	_ = binary.Write(&b, binary.BigEndian, uint32(len(content))) //nolint:gosec // short
	b.Write(part)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(part))
	b.Write(p[len(p)-12:])
	return b.Bytes()
}

func (h *harness) get(path, host string) *httptest.ResponseRecorder {
	h.t.Helper()
	mux := http.NewServeMux()
	for pattern, handler := range h.s.Routes() {
		mux.Handle(pattern, handler)
	}
	r := httptest.NewRequestWithContext(h.s.At(h.t.Context(), host), http.MethodGet, path, http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

// TestPictures: what somebody uploads is read as a picture and written anew. Nothing else of it is kept.
func TestPictures(t *testing.T) {
	h := newHarness(t)
	id := h.create("Blue", "panel.blue.example").GetId()
	set := func(kind brandv1.PictureKind, content []byte) (*brandv1.Face, error) {
		res, err := h.s.SetPicture(h.staff, &brandv1.SetPictureRequest{Id: id, Kind: kind, Content: content})
		return res.GetBrand().GetFace(), err
	}
	f, err := set(logo, with(picture(t, 1200, 400, false), "tEXt", "Comment\x00<script>alert(1)</script>"))
	if err != nil || f.GetLogo().GetWidth() != 480 || f.GetLogo().GetHeight() != 160 || f.GetLogoDark() != nil || f.GetIcon() != nil {
		t.Fatalf("%v, %v", f, err)
	}
	got := h.get(f.GetLogo().GetUrl(), "panel.blue.example")
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/png" || !strings.Contains(got.Header().Get("Cache-Control"), "immutable") || bytes.Contains(got.Body.Bytes(), []byte("script")) {
		t.Errorf("%d %v", got.Code, got.Header())
	}
	if m, err := png.DecodeConfig(got.Body); err != nil || m.Width != 480 {
		t.Errorf("%v, %v", m, err)
	}
	first := f.GetLogo().GetUrl()
	// A small one stays as large as it is, a wide one fits, and a JPEG becomes a PNG.
	if f, err = set(logo, picture(t, 90, 30, true)); err != nil || f.GetLogo().GetWidth() != 90 || f.GetLogo().GetUrl() == first {
		t.Errorf("%v, %v", f, err)
	}
	if got := h.get(first, "panel.blue.example"); got.Code != http.StatusNotFound {
		t.Errorf("the old one: %d", got.Code)
	}
	if f, err = set(logoDark, picture(t, 3000, 100, false)); err != nil || f.GetLogoDark().GetWidth() != 960 || f.GetLogoDark().GetHeight() != 32 {
		t.Errorf("%v, %v", f, err)
	}
	if f, err = set(icon, picture(t, 600, 600, false)); err != nil || f.GetIcon().GetWidth() != 512 {
		t.Errorf("%v, %v", f, err)
	}
	if got := h.last(); !strings.HasPrefix(got, "brands.changed ") || !strings.Contains(got, `"picture": "icon"`) {
		t.Error(got)
	}

	huge := picture(t, 2, 2, false)
	binary.BigEndian.PutUint32(huge[16:], 1<<20)
	binary.BigEndian.PutUint32(huge[20:], 1<<20)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	for what, c := range map[string]struct {
		kind    brandv1.PictureKind
		content []byte
		says    string
	}{
		"an SVG":                       {logo, []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), "PNG or JPEG"},
		"a page":                       {logo, []byte("<html>"), "PNG or JPEG"},
		"half a picture":               {logo, picture(t, 300, 100, false)[:200], "PNG or JPEG"},
		"a GIF":                        {logo, []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "PNG or JPEG"},
		"more pixels than it says":     {logo, huge, "too large"},
		"a large file":                 {logo, append(picture(t, 30, 30, false), make([]byte, 1<<20)...), "too large"},
		"a line":                       {logo, picture(t, 200, 5, false), "only a few pixels"},
		"an icon that is no square":    {icon, picture(t, 200, 100, false), "a square"},
		"an icon that is a few pixels": {icon, picture(t, 16, 16, false), "a square"},
		"no kind":                      {0, picture(t, 100, 100, false), "which picture"},
	} {
		if _, err := set(c.kind, c.content); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if f, err = set(logo, nil); err != nil || f.GetLogo() != nil || f.GetLogoDark() == nil {
		t.Errorf("taken away: %v, %v", f, err)
	}
	for _, path := range []string{"/brand/picture/x.png", "/brand/picture/" + id + ".png", "/brand/picture/" + strings.TrimSuffix(strings.TrimPrefix(f.GetIcon().GetUrl(), "/brand/picture/"), ".png")} {
		if got := h.get(path, ""); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, got.Code)
		}
	}
}

func TestLook(t *testing.T) {
	h := newHarness(t)
	id := h.create("Blue", "panel.blue.example").GetId()
	set := func(color string, says bool) (*brandv1.Face, error) {
		res, err := h.s.SetLook(h.staff, &brandv1.SetLookRequest{Id: id, Color: color, SaysInnkeeper: says})
		return res.GetBrand().GetFace(), err
	}
	f, err := set("#0b5fff", false)
	if err != nil || f.GetColor() != "#0B5FFF" || f.GetSaysInnkeeper() || f.GetStylesheet() != "/brand/color/0B5FFF.css" || f.GetName() != "Blue" {
		t.Fatalf("%v, %v", f, err)
	}
	if got := h.get(f.GetStylesheet(), ""); got.Code != http.StatusOK || !strings.HasPrefix(got.Header().Get("Content-Type"), "text/css") || !strings.Contains(got.Body.String(), "--ik-primary: #0B5FFF;") {
		t.Errorf("%d %s", got.Code, got.Body)
	}
	for _, wrong := range []string{"red", "#12", "#0B5FFF;}*{display:none"} {
		if _, err := set(wrong, false); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: %v", wrong, err)
		}
	}
	for _, path := range []string{"/brand/color/red.css", "/brand/color/0b5fff.css", "/brand/color/0B5FFF", "/brand/letter/0B5FFF/AB.svg", "/brand/letter/red/A.svg", "/brand/letter/0B5FFF/A"} {
		if got := h.get(path, ""); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, got.Code)
		}
	}
	if got := h.get("/brand/letter/F1BE48/%3C.svg", ""); got.Code != http.StatusOK || strings.Contains(got.Body.String(), "&lt;") || !strings.Contains(got.Body.String(), "></text>") {
		t.Errorf("a sign that is no letter: %d %s", got.Code, got.Body)
	}
	if got := h.get("/brand/letter/F1BE48/%C3%84.svg", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), ">Ä</text>") || got.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("%d %s", got.Code, got.Body)
	}
	if res, err := h.s.TryColor(h.staff, &brandv1.TryColorRequest{Color: "#e00"}); err != nil || res.GetColor() != "#EE0000" || !res.GetNearDanger() || res.GetDark().GetPrimary() == "" {
		t.Errorf("%v, %v", res, err)
	}
	if f, err = set("", true); err != nil || f.GetColor() != "" || f.GetStylesheet() != "" || !f.GetSaysInnkeeper() {
		t.Errorf("our own: %v, %v", f, err)
	}
}

// TestPage: a page of the web app has the look of its address before anything of it has run.
func TestPage(t *testing.T) {
	h := newHarness(t)
	blue := h.create(`<b>"Bärs" & Co`, "panel.blue.example")
	if _, err := h.s.SetLook(h.staff, &brandv1.SetLookRequest{Id: blue.GetId(), Color: "#0B5FFF", SaysInnkeeper: true}); err != nil {
		t.Fatal(err)
	}
	pages := map[string][]byte{}
	for _, name := range []string{"index.html", "shop.html", "pay.html"} {
		b, err := os.ReadFile("../../web/app/" + name)
		if err != nil {
			t.Fatal(err)
		}
		pages[name] = b
	}
	at := func(host, path, page string) string {
		return string(h.s.Page(h.s.At(t.Context(), host), path, pages[page]))
	}
	face := func(page string) map[string]any {
		t.Helper()
		m := regexp.MustCompile(`<meta name="ik-brand" content="([^"]*)" />`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("the page says nothing of its brand: %s", page)
		}
		out := map[string]any{}
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	for name, path := range map[string]string{"index.html": "/panel/projects", "shop.html": "/store", "pay.html": "/pay/x"} {
		p := at("panel.blue.example", path, name)
		for _, want := range []string{
			"<html data-brand lang=\"en\">", "<title>&lt;b&gt;&#34;Bärs&#34; &amp; Co</title>", `<meta name="theme-color" content="#0B5FFF" />`,
			`<link rel="stylesheet" href="/brand/color/0B5FFF.css" id="ik-brand-colors" /></head>`, `<link rel="manifest" href="/brand/site.webmanifest" />`, `<link rel="icon" href="/brand/letter/0B5FFF/%3C.svg" type="image/svg+xml" />`,
		} {
			if !strings.Contains(p, want) {
				t.Errorf("%s has no %s: %s", name, want, p)
			}
		}
		if strings.Contains(p, "favicon") || strings.Contains(p, "<b>") || strings.Count(p, "<title>") != 1 || strings.Contains(p, "<!-- brand -->") {
			t.Errorf("%s: %s", name, p)
		}
		if f := face(p); f["name"] != `<b>"Bärs" & Co` || f["saysInnkeeper"] != true {
			t.Errorf("%s says %v", name, f)
		}
	}
	// The first one has no name yet: nothing changes. The console stays ours at every address.
	for host, path := range map[string]string{"panel.example.com": "/panel", "panel.blue.example": "/console/brands"} {
		p := at(host, path, "index.html")
		if !strings.Contains(p, "<title>Innkeeper</title>") || !strings.Contains(p, "favicon.svg") || strings.Contains(p, "data-brand") || strings.Contains(p, "ik-brand-colors") {
			t.Errorf("%s%s: %s", host, path, p)
		}
		face(p)
	}
	if _, err := h.s.ChangeBrand(h.staff, &brandv1.ChangeBrandRequest{Id: brands.First.String(), Name: "Green"}); err != nil {
		t.Fatal(err)
	}
	if p := at("panel.example.com", "/panel", "index.html"); !strings.Contains(p, "<title>Green</title>") || !strings.Contains(p, "data-brand") || !strings.Contains(p, "/brand/letter/76232F/G.svg") || strings.Contains(p, "ik-brand-colors") {
		t.Errorf("the first one, with a name: %s", p)
	}
	res := h.get("/brand/site.webmanifest", "panel.blue.example")
	var m struct {
		Name  string `json:"name"`
		Color string `json:"theme_color"`
		Icons []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &m); err != nil || m.Name != `<b>"Bärs" & Co` || m.Color != "#0B5FFF" || len(m.Icons) != 1 || m.Icons[0].Src != "/brand/letter/0B5FFF/%3C.svg" {
		t.Errorf("%s, %v", res.Body, err)
	}
	if f, err := h.s.FaceFor(t.Context(), h.st.Queries(), h.customer("Bakery", brands.First)); err != nil || f.GetName() != "Green" {
		t.Errorf("%v, %v", f, err)
	}
}
