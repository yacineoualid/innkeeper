// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"bytes"
	"cmp"
	"context"
	"image"
	"image/png"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t   *testing.T
	st  *store.Store
	s   *Service
	now time.Time
	// ben writes the pages, and olga is a customer. A stranger has t.Context().
	ben, olga context.Context

	// What was written to whose owners, in which language they read, and who has no owner.
	told      map[uuid.UUID][]string
	languages map[uuid.UUID]string
	nobody    uuid.UUID
	started   time.Time // when the machine did
	noRelay   bool
	broken    error
	// staff are the letters to the staff, and events what was announced.
	staff, events []string
	keyring       *secrets.Keyring
	// asks is what the bucket of the status page is asked with.
	asks http.RoundTripper
	// made is how often somebody asked who the host is, as each status page does once.
	made atomic.Int32
}

// RoundTrip implements http.RoundTripper.
func (h *harness) RoundTrip(r *http.Request) (*http.Response, error) { return h.asks.RoundTrip(r) }

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), told: map[uuid.UUID][]string{}, languages: map[uuid.UUID]string{}, now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)}
	var err error
	if h.keyring, err = secrets.NewKeyring(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	h.s, err = New(h.st, Config{
		Keyring: h.keyring, HTTP: &http.Client{Transport: h},
		TellStaff: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) (bool, error) {
			h.staff = append(h.staff, subject+"\n"+text)
			return true, nil
		},
		Publish: func(_ context.Context, _ pgx.Tx, e jobs.Event) error {
			h.events = append(h.events, e.Type)
			return nil
		},
		PublicURL: "https://panel.example.com", Now: func() time.Time { return h.now },
		Host: func(_ context.Context, _ *db.Queries, customer uuid.UUID) (suspend.Host, error) {
			h.made.Add(1)
			return suspend.Host{Name: "Ada Hosting", Language: cmp.Or(h.languages[customer], "en")}, nil
		},
		Emails:  func(context.Context, *db.Queries) (bool, error) { return !h.noRelay, nil },
		Zone:    func(context.Context, *db.Queries) (*time.Location, error) { return time.LoadLocation("Europe/Berlin") },
		Started: func() time.Time { return h.started },
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
			if h.broken != nil {
				return false, h.broken
			}
			h.told[customer] = append(h.told[customer], subject+"\n"+text)
			return customer != h.nobody, nil
		},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	person := func(name, role string) context.Context {
		id := uuid.New()
		h.exec(`INSERT INTO users (id, email, name, webauthn_handle) VALUES ($1, $2, $3, $4)`, id, name+"@example.org", name, []byte(name))
		return auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, Name: name, Role: role})
	}
	h.ben, h.olga = person("Ben", auth.RoleSupport), person("Olga", "")
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) count(sql string, args ...any) (n int) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) ok(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) refuses(what string, err error, code connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, code, words)
	}
}

// writes adds a page and publishes it.
func (h *harness) writes(language, title, text string, more ...func(*answersv1.SavePageRequest)) string {
	h.t.Helper()
	req := &answersv1.SavePageRequest{Language: language, Title: title, Text: text, Subject: answersv1.PageSubject_PAGE_SUBJECT_EMAIL}
	for _, m := range more {
		m(req)
	}
	res, err := h.s.SavePage(h.ben, req)
	h.ok(err)
	_, err = h.s.PublishPage(h.ben, &answersv1.PublishPageRequest{Id: res.GetId(), Published: true})
	h.ok(err)
	return res.GetId()
}

// finds returns the titles that somebody finds.
func (h *harness) finds(ctx context.Context, language, text string) string {
	h.t.Helper()
	res, err := h.s.ListHelpPages(ctx, &answersv1.ListHelpPagesRequest{Language: language, Text: text})
	h.ok(err)
	var out []string
	for _, p := range res.GetPages() {
		out = append(out, p.GetTitle())
	}
	return strings.Join(out, " | ")
}

func TestPages(t *testing.T) {
	h := newHarness(t)
	slug := func(id string) string {
		res, err := h.s.ReadWrittenPage(h.ben, &answersv1.ReadWrittenPageRequest{Id: id})
		h.ok(err)
		return res.GetPage().GetPage().GetSlug()
	}
	phone := h.writes("en", "Mail on your phöne: how?", "## Before\n\nTake [this address](https://x.example) and a **password**.\n\nMore.")
	if got := slug(phone); got != "mail-on-your-phoene-how" {
		t.Errorf("its name is %q", got)
	}
	h.writes("de", "E-Mail auf dem Handy", "Nehmen Sie das Postfach.", func(r *answersv1.SavePageRequest) { r.Slug = slug(phone) })
	h.writes("en", "Only for customers", "Our telephone number.", func(r *answersv1.SavePageRequest) { r.CustomersOnly = true })
	draft, err := h.s.SavePage(h.ben, &answersv1.SavePageRequest{Language: "en", Title: "A draft", Text: "phone", Subject: answersv1.PageSubject_PAGE_SUBJECT_SITES})
	h.ok(err)

	// Drafts are for the staff, and some pages for whoever is signed in.
	if got := h.finds(t.Context(), "en", ""); got != "Mail on your phöne: how?" {
		t.Errorf("a stranger finds %q", got)
	}
	if got := h.finds(h.olga, "de", " "); got != "E-Mail auf dem Handy | Only for customers" {
		t.Errorf("a customer finds %q, in German", got)
	}
	read := func(ctx context.Context, slug, language string) (*answersv1.ReadHelpPageResponse, error) {
		return h.s.ReadHelpPage(ctx, &answersv1.ReadHelpPageRequest{Slug: slug, Language: language})
	}
	for _, name := range []string{"only-for-customers", "a-draft", "none"} {
		_, err := read(t.Context(), name, "en")
		h.refuses(name, err, connect.CodeNotFound, "no such page")
	}
	_, err = read(h.olga, "only-for-customers", "en")
	h.ok(err)
	_, err = read(h.olga, "a-draft", "en")
	h.refuses("a draft", err, connect.CodeNotFound, "no such page")
	for language, title := range map[string]string{"en": "Mail on your phöne: how?", "de": "E-Mail auf dem Handy", "fr": "Mail on your phöne: how?"} {
		p, err := read(t.Context(), slug(phone), language)
		h.ok(err)
		if p.GetPage().GetTitle() != title {
			t.Errorf("in %s it is %q", language, p.GetPage().GetTitle())
		}
	}
	all, err := h.s.ListHelpPages(h.ben, &answersv1.ListHelpPagesRequest{Language: "en"})
	h.ok(err)
	if all.GetAddress() != "https://panel.example.com" {
		t.Errorf("links in answers lead to %q", all.GetAddress())
	}
	p, err := read(t.Context(), slug(phone), "en")
	h.ok(err)
	if p.GetPage().GetBegins() != "Take this address and a password." || p.GetText() == "" || !p.GetChangedAt().AsTime().Equal(h.now) {
		t.Errorf("read: %v", p)
	}

	// Whether it helped is counted, and nobody counts for long.
	for i := range saysBurst + 5 {
		_, err := h.s.SayWhetherItHelped(t.Context(), &answersv1.SayWhetherItHelpedRequest{Slug: slug(phone), Language: "en", Helped: i > 2})
		h.ok(err)
	}
	h.now = h.now.Add(saysRefill)
	_, err = h.s.SayWhetherItHelped(t.Context(), &answersv1.SayWhetherItHelpedRequest{Slug: "only-for-customers", Language: "en"})
	h.refuses("a page that they do not see", err, connect.CodeNotFound, "no such page")
	w, err := h.s.ReadWrittenPage(h.ben, &answersv1.ReadWrittenPageRequest{Id: phone})
	h.ok(err)
	if m := w.GetPage(); m.GetHelped() != saysBurst-3 || m.GetNotHelped() != 3 || m.GetRead() != 3 || m.GetPublishedAt() == nil || m.GetAsBrought() {
		t.Errorf("the staff see %v", m)
	}

	// Two pages with one title, a language that is there, and what is missing.
	if got := slug(h.writes("en", "Mail on your phöne: how?", "Another one.")); got != "mail-on-your-phoene-how-2" {
		t.Errorf("the second one is %q", got)
	}
	for what, c := range map[string]struct {
		req   *answersv1.SavePageRequest
		code  connect.Code
		words string
	}{
		"twice":         {&answersv1.SavePageRequest{Slug: slug(phone), Language: "de", Title: "x", Text: "x", Subject: 1}, connect.CodeAlreadyExists, "in this language already"},
		"of no page":    {&answersv1.SavePageRequest{Slug: "none", Language: "de", Title: "x", Text: "x", Subject: 1}, connect.CodeNotFound, "deleted"},
		"no language":   {&answersv1.SavePageRequest{Language: "fr", Title: "x", Text: "x", Subject: 1}, connect.CodeInvalidArgument, "language"},
		"no title":      {&answersv1.SavePageRequest{Language: "en", Title: " ", Text: "x", Subject: 1}, connect.CodeInvalidArgument, "title"},
		"no text":       {&answersv1.SavePageRequest{Language: "en", Title: "x", Text: " ", Subject: 1}, connect.CodeInvalidArgument, "text"},
		"no subject":    {&answersv1.SavePageRequest{Language: "en", Title: "x", Text: "x"}, connect.CodeInvalidArgument, "about"},
		"deleted":       {&answersv1.SavePageRequest{Id: uuid.NewString(), Title: "x", Text: "x", Subject: 1}, connect.CodeNotFound, "deleted"},
		"a wrong ID":    {&answersv1.SavePageRequest{Id: "x", Title: "x", Text: "x", Subject: 1}, connect.CodeNotFound, "deleted"},
		"far too long":  {&answersv1.SavePageRequest{Language: "en", Title: "x", Text: strings.Repeat("x", maxText+1), Subject: 1}, connect.CodeInvalidArgument, "more than"},
		"a long title":  {&answersv1.SavePageRequest{Language: "en", Title: strings.Repeat("x", maxTitle+1), Text: "x", Subject: 1}, connect.CodeInvalidArgument, "more than"},
		"a name to use": {&answersv1.SavePageRequest{Slug: "A b", Language: "en", Title: "x", Text: "x", Subject: 1}, connect.CodeNotFound, "deleted"},
	} {
		_, err := h.s.SavePage(h.ben, c.req)
		h.refuses(what, err, c.code, c.words)
	}

	// A change of what is published is in the log, and one of a draft is not.
	h.now = h.now.Add(time.Hour)
	_, err = h.s.SavePage(h.ben, &answersv1.SavePageRequest{Id: phone, Title: "New", Text: "New", Subject: answersv1.PageSubject_PAGE_SUBJECT_DATA, CustomersOnly: true})
	h.ok(err)
	_, err = h.s.SavePage(h.ben, &answersv1.SavePageRequest{Id: draft.GetId(), Title: "Still a draft", Text: "x", Subject: 1})
	h.ok(err)
	if got := h.finds(t.Context(), "en", ""); strings.Contains(got, "New") {
		t.Errorf("it is for customers now, and a stranger finds %q", got)
	}
	_, err = h.s.PublishPage(h.ben, &answersv1.PublishPageRequest{Id: phone})
	h.ok(err)
	if got := h.finds(h.olga, "en", "new"); got != "" {
		t.Errorf("it is a draft again, and she finds %q", got)
	}
	_, err = h.s.DeletePage(h.ben, &answersv1.DeletePageRequest{Id: draft.GetId()})
	h.ok(err)
	_, err = h.s.DeletePage(h.ben, &answersv1.DeletePageRequest{Id: draft.GetId()})
	h.refuses("twice", err, connect.CodeNotFound, "deleted")
	for action, want := range map[string]int{"answers.page_published": 4, "answers.page_changed": 1, "answers.page_hidden": 1, "answers.page_deleted": 1} {
		if n := h.count(`SELECT count(*) FROM audit_events WHERE action = $1`, action); n != want {
			t.Errorf("%d entries for %s, want %d", n, action, want)
		}
	}
}

func TestSearch(t *testing.T) {
	h := newHarness(t)
	h.writes("en", "Set up your email on a phone", "Take the address of the mailbox and a password.")
	h.writes("en", "A slow website", "Pictures from a phone are large.")
	h.writes("en", "Your bills", "Pay them by card.")
	h.writes("de", "Postfächer einrichten", "Für jedes Handy ein eigenes Passwort.")
	for text, want := range map[string]string{
		"phone":                         "Set up your email on a phone | A slow website", // the title counts more
		"Emails!":                       "Set up your email on a phone",
		"my phones do not get mailboxe": "Set up your email on a phone | A slow website",
		"picture":                       "A slow website",
		"addr":                          "Set up your email on a phone", // somebody is still writing the word
		"the and of":                    "",
		"x":                             "",
		"!!! & | :* '":                  "",
		"zebra":                         "",
		"Postfach":                      "Postfächer einrichten",
		"das handy":                     "Postfächer einrichten",
		"postfächer":                    "Postfächer einrichten",
		"POSTFACHER":                    "Postfächer einrichten",
		strings.Repeat("card ", 5000):   "Your bills",
	} {
		if got := h.finds(t.Context(), "en", text); got != want {
			t.Errorf("for %.40q: %q, want %q", text, got, want)
		}
	}
	// What is for customers, only they find.
	h.writes("en", "Zebras for customers", "x", func(r *answersv1.SavePageRequest) { r.CustomersOnly = true })
	if got, theirs := h.finds(t.Context(), "en", "zebra"), h.finds(h.olga, "en", "zebra"); got != "" || theirs != "Zebras for customers" {
		t.Errorf("a stranger finds %q, a customer %q", got, theirs)
	}
	// Nobody makes the database look for a book.
	if n := strings.Count(words(strings.Repeat("card ", 5000)), "card"); n != mostWords {
		t.Errorf("it looks for %d words", n)
	}
	// A page that is there in both languages is found once, in the one that somebody reads.
	bills := "your-bills"
	h.writes("de", "Ihre Rechnungen", "Mit Karte bezahlen.", func(r *answersv1.SavePageRequest) { r.Slug = bills })
	if got := h.finds(t.Context(), "de", "karte card"); got != "Ihre Rechnungen" {
		t.Errorf("in German: %q", got)
	}
}

func FuzzWords(f *testing.F) {
	f.Add("a phone: 'x' & !b")
	st := storetest.New(f)
	f.Fuzz(func(t *testing.T, text string) {
		w := words(text)
		if w == "" {
			return
		}
		var n int
		if err := st.Pool().QueryRow(t.Context(), `SELECT numnode(to_tsquery('english', $1)) + numnode(to_tsquery('german', $1))`, w).Scan(&n); err != nil {
			t.Errorf("%q: %v", w, err)
		}
	})
}

func TestBegins(t *testing.T) {
	for text, want := range map[string]string{
		"":                                       "",
		"# A\n\n![x](picture:1)\n\nOne *two*":    "One two",
		"```\ncode\n```\n\nThen `this`.":         "Then this.",
		"A [link](https://x.example)\nand one":   "A link and one",
		strings.Repeat("ä", 300):                 strings.Repeat("ä", beginning-1) + "…",
		strings.Repeat("acht zeh, ", 30):         strings.Repeat("acht zeh, ", 15) + "acht zeh…",
		"ab " + strings.Repeat("acht neun ", 30): "ab " + strings.Repeat("acht neun ", 15) + "acht…",
	} {
		if got := begins(text); got != want {
			t.Errorf("%.30q begins with %q", text, got)
		}
	}
}

func TestPictures(t *testing.T) {
	h := newHarness(t)
	var b bytes.Buffer
	h.ok(png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 4, 4))))
	add := func(content []byte) (string, error) {
		res, err := h.s.AddPagePicture(h.ben, &answersv1.AddPagePictureRequest{Content: content})
		return res.GetId(), err
	}
	id, err := add(append(b.Bytes(), "taken at home"...))
	h.ok(err)
	for what, content := range map[string][]byte{"no picture": []byte("<svg/>"), "2.5 MB": append(bytes.Clone(b.Bytes()), make([]byte, maxPicture)...)} {
		_, err := add(content)
		h.refuses(what, err, connect.CodeInvalidArgument, what)
	}
	mux := http.NewServeMux()
	for pattern, handler := range h.s.Routes() {
		mux.Handle(pattern, handler)
	}
	get := func(ctx context.Context, id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/store/help-pictures/"+id, nil))
		return w
	}
	sees := func(when string, who map[string]bool) {
		t.Helper()
		for name, ctx := range map[string]context.Context{"a stranger": t.Context(), "Olga": h.olga, "Ben": h.ben} {
			if got := get(ctx, id).Code == http.StatusOK; got != who[name] {
				t.Errorf("%s, %s sees it: %v", when, name, got)
			}
		}
	}
	sees("before a page has it", map[string]bool{"Ben": true})
	page := h.writes("en", "With a picture", "![x](picture:"+id+")", func(r *answersv1.SavePageRequest) { r.CustomersOnly = true })
	sees("on a page for customers", map[string]bool{"Ben": true, "Olga": true})
	_, err = h.s.PublishPage(h.ben, &answersv1.PublishPageRequest{Id: page})
	h.ok(err)
	sees("on a draft", map[string]bool{"Ben": true})
	_, err = h.s.PublishPage(h.ben, &answersv1.PublishPageRequest{Id: page, Published: true})
	h.ok(err)
	_, err = h.s.SavePage(h.ben, &answersv1.SavePageRequest{Id: page, Title: "x", Text: "![x](picture:" + id + ")", Subject: 1})
	h.ok(err)
	sees("on a public page", map[string]bool{"Ben": true, "Olga": true, "a stranger": true})
	res := get(t.Context(), id)
	if res.Header().Get("Content-Type") != "image/png" || res.Header().Get("Content-Security-Policy") != "default-src 'none'" || bytes.Contains(res.Body.Bytes(), []byte("at home")) {
		t.Errorf("it comes as %v", res.Header())
	}
	for _, other := range []string{uuid.NewString(), "x"} {
		if code := get(h.ben, other).Code; code != http.StatusNotFound {
			t.Errorf("%s: %d", other, code)
		}
	}
	// One that no page has goes after a day, when the next one comes.
	unused, err := add(b.Bytes())
	h.ok(err)
	h.now = h.now.Add(pictureKept - time.Minute)
	_, err = add(b.Bytes())
	h.ok(err)
	if h.count(`SELECT count(*) FROM help_pictures WHERE id = $1`, unused) != 1 {
		t.Error("it is gone while somebody may still be writing")
	}
	h.now = h.now.Add(2 * time.Minute)
	_, err = add(b.Bytes())
	h.ok(err)
	if h.count(`SELECT count(*) FROM help_pictures WHERE id = $1`, unused) != 0 || h.count(`SELECT count(*) FROM help_pictures WHERE id = $1`, id) != 1 {
		t.Error("the wrong ones are gone")
	}
}

// TestUsualPages: the pages that Innkeeper brings are there in both languages, become drafts, and name the
// panel's buttons as they are.
func TestUsualPages(t *testing.T) {
	h := newHarness(t)
	list := func() map[string][]string {
		res, err := h.s.ListUsualPages(h.ben, nil)
		h.ok(err)
		out := map[string][]string{}
		for _, p := range res.GetPages() {
			if p.GetTitles()["en"] == "" || p.GetTitles()["de"] == "" || p.GetSubject() == 0 {
				t.Errorf("%s: %v", p.GetSlug(), p)
			}
			slices.Sort(p.Taken)
			out[p.GetSlug()] = p.GetTaken()
		}
		return out
	}
	if n := len(list()); n != 12 {
		t.Errorf("there are %d", n)
	}
	h.exec(`INSERT INTO help_pages (slug, language, subject, title, body, changed_at) VALUES ('your-bills', 'de', 'bills', 'Eigene', 'x', now())`)
	take := func(slugs ...string) uint32 {
		res, err := h.s.TakeUsualPages(h.ben, &answersv1.TakeUsualPagesRequest{Slugs: slugs})
		h.ok(err)
		return res.GetMade()
	}
	if n := take("your-bills", "lost-passkey", "none"); n != 3 {
		t.Errorf("%d drafts", n)
	}
	if n := take("your-bills", "lost-passkey"); n != 0 {
		t.Errorf("%d again", n)
	}
	if got := list(); !slices.Equal(got["your-bills"], []string{"de", "en"}) || len(got["a-slow-website"]) != 0 {
		t.Errorf("taken: %v", got)
	}
	if got := h.finds(h.olga, "en", ""); got != "" {
		t.Errorf("a customer finds the drafts: %q", got)
	}
	res, err := h.s.ListWrittenPages(h.ben, nil)
	h.ok(err)
	brought := map[bool]int{}
	for _, p := range res.GetPages() {
		brought[p.GetAsBrought()]++
	}
	if brought[true] != 3 || brought[false] != 1 {
		t.Errorf("as brought: %v", brought)
	}
	// Once somebody has changed it, it is theirs.
	for _, p := range res.GetPages() {
		if p.GetPage().GetSlug() != "lost-passkey" || p.GetPage().GetLanguage() != "en" {
			continue
		}
		w, err := h.s.ReadWrittenPage(h.ben, &answersv1.ReadWrittenPageRequest{Id: p.GetId()})
		h.ok(err)
		for _, c := range []struct {
			more string
			want bool
		}{{"", true}, {"\n\nMore.", false}, {"", false}} {
			_, err := h.s.SavePage(h.ben, &answersv1.SavePageRequest{Id: p.GetId(), Title: p.GetPage().GetTitle(), Text: w.GetText() + c.more, Subject: p.GetPage().GetSubject()})
			h.ok(err)
			got, err := h.s.ReadWrittenPage(h.ben, &answersv1.ReadWrittenPageRequest{Id: p.GetId()})
			h.ok(err)
			if got.GetPage().GetAsBrought() != c.want {
				t.Errorf("with %q more, it is as brought: %v", c.more, !c.want)
			}
		}
	}
}

// TestUsualNames: what is bold in the pages, and is not a sentence, is something that the panel really says.
func TestUsualNames(t *testing.T) {
	var panel strings.Builder
	err := filepath.WalkDir("../../web/app/src", func(at string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(at, ".test.") || !strings.Contains(filepath.Ext(at), "ts") {
			return err
		}
		raw, err := os.ReadFile(at)
		panel.Write(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	says := strings.Join(strings.Fields(panel.String()), " ")
	pages, err := usualPages()
	if err != nil {
		t.Fatal(err)
	}
	bold, inside := regexp.MustCompile(`\*\*([^*]+)\*\*`), regexp.MustCompile(`\]\(/store/help/([^)]*)\)`)
	n := 0
	for _, p := range pages {
		for language, text := range p.texts {
			for _, m := range bold.FindAllStringSubmatch(text.body, -1) {
				if strings.HasSuffix(m[1], ".") {
					continue // the beginning of a point
				}
				if n++; !strings.Contains(says, ">"+m[1]+"<") && !strings.Contains(says, "> "+m[1]+" <") && !strings.Contains(says, `"`+m[1]+`"`) {
					t.Errorf("%s/%s names %q, which the panel does not have", language, p.slug, m[1])
				}
			}
			for _, m := range inside.FindAllStringSubmatch(text.body, -1) {
				if !slices.ContainsFunc(pages, func(o usualPage) bool { return o.slug == m[1] }) {
					t.Errorf("%s/%s leads to %q, which is not there", language, p.slug, m[1])
				}
			}
		}
	}
	if n < 100 {
		t.Errorf("only %d names were looked for", n)
	}
}
