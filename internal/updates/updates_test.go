// SPDX-License-Identifier: AGPL-3.0-only

package updates

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	updatev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// harness is a service, and a server that takes GitHub's place.
type harness struct {
	*testing.T
	st    *store.Store
	svc   *Service
	now   time.Time
	user  uuid.UUID
	relay bool
	mails []string

	hub   *httptest.Server
	asked atomic.Int32
	list  string
	files map[string]string
	// answer takes the place of the list, if set.
	answer http.HandlerFunc
}

func newHarness(t *testing.T, version string) *harness {
	h := &harness{T: t, st: storetest.New(t), now: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC), relay: true, files: map[string]string{}}
	h.hub = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ua := r.UserAgent(); ua != "Innkeeper" || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Errorf("the question says more than it should: %s %v", r.URL, r.Header)
		}
		if r.URL.Path == "/releases" {
			h.asked.Add(1)
			if h.answer != nil {
				h.answer(w, r)
				return
			}
			_, _ = w.Write([]byte(h.list))
			return
		}
		body, ok := h.files[strings.TrimPrefix(r.URL.Path, "/download/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(h.hub.Close)
	h.svc = New(h.st, Config{
		Version: version, API: h.hub.URL + "/releases", Downloads: h.hub.URL + "/download", Client: &http.Client{Timeout: 300 * time.Millisecond},
		Now: func() time.Time { return h.now }, PublicURL: "https://panel.example.com",
		Notify: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) (bool, error) {
			if h.relay {
				h.mails = append(h.mails, subject+"\n"+text)
			}
			return h.relay, nil
		},
	}, slog.New(slog.DiscardHandler))
	if err := h.st.Pool().QueryRow(bg, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('ada@example.com', 'Ada', 'x', now()) RETURNING id").Scan(&h.user); err != nil {
		t.Fatal(err)
	}
	return h
}

// releases has GitHub list these tags; one with a "!" is a draft.
func (h *harness) releases(tags ...string) {
	var out []string
	for _, t := range tags {
		name, draft := strings.CutSuffix(t, "!")
		out = append(out, fmt.Sprintf(`{"tag_name": %q, "draft": %v, "published_at": "2026-12-20T23:00:00Z", "body": "much"}`, name, draft))
	}
	h.list = "[" + strings.Join(out, ",") + "]"
}

// describe gives a release its release.json; mended are pairs of a version and
// a problem.
func (h *harness) describe(version, from string, mended ...string) {
	var list []string
	for i := 0; i < len(mended); i += 2 {
		list = append(list, fmt.Sprintf(`{"version": %q, "text": %q}`, mended[i], mended[i+1]))
	}
	h.files["v"+version+"/release.json"] = fmt.Sprintf(`{"version": %q, "date": "2026-12-21", "from": %q,
		"changes": [{"kind": "breaking", "text": "It is another way"}, {"kind": "feature", "text": "A page"}, {"kind": "fix", "text": "A fault"}], "security": [%s]}`,
		version, from, strings.Join(list, ","))
}

func (h *harness) turn() {
	h.Helper()
	if err := h.svc.Turn(bg); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) get() *updatev1.Updates {
	h.Helper()
	r, err := h.svc.GetUpdates(bg, nil)
	if err != nil {
		h.Fatal(err)
	}
	return r.GetUpdates()
}

// TestWhichRelease: a stable version hears of stable ones, a pre-release of
// all, and nobody of what is not newer.
func TestWhichRelease(t *testing.T) {
	h := newHarness(t, "")
	h.releases("v0.2.0-alpha.2", "v0.1.1", "v0.3.0!", "nightly", "v0.2", "v0.1.2", "v0.2.0-alpha.10", "v0.1.0", "0.9.0")
	for _, c := range []struct{ runs, want string }{
		{"0.1.0", "0.1.2"},
		{"0.1.2", ""},
		{"0.1.3-dev.4", ""}, // built after 0.1.2
		{"0.1.2-dev.1", "0.1.2"},
		{"0.2.0-alpha.2", "0.2.0-alpha.10"},
		{"0.2.0-alpha.2.dev.3", "0.2.0-alpha.10"},
		{"0.2.0-rc.1", ""},
		{"0.1.0-rc.1", "0.2.0-alpha.10"},
		{"0.0.0-dev", "0.1.2"},
		{"dev", "0.1.2"},
	} {
		h.svc.cfg.Version = c.runs
		r, err := h.svc.find(bg)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if r != nil {
			got = r.Version
			// It says nothing of itself, as the first ones do.
			if r.Date != "2026-12-20" || r.From != "" {
				t.Errorf("%+v", r)
			}
		}
		if got != c.want {
			t.Errorf("%s hears of %q, want %q", c.runs, got, c.want)
		}
	}
}

func TestDaily(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.releases("v0.1.0")
	if u := h.get(); u.GetVersion() != "0.1.0" || !u.GetDaily() || u.LookedAt != nil || u.Newer != nil {
		t.Errorf("before: %v", u)
	}
	h.turn()
	if u := h.get(); u.GetLookedAt().AsTime() != h.now || u.Newer != nil || h.asked.Load() != 1 {
		t.Errorf("after the first look: %v, asked %d times", u, h.asked.Load())
	}
	h.releases("v0.1.0", "v0.1.1")
	h.describe("0.1.1", "0.1.0", "0.1.1", "Strangers could read it")
	h.now = h.now.Add(24*time.Hour - time.Second)
	h.turn()
	if h.asked.Load() != 1 {
		t.Error("it asked again on the same day")
	}
	h.now = h.now.Add(time.Second)
	h.turn()
	n := h.get().GetNewer()
	if n.GetVersion() != "0.1.1" || n.GetDate() != "2026-12-21" || n.GetUrl() != "https://github.com/yacineoualid/innkeeper/releases/tag/v0.1.1" || n.GetTooFar() ||
		len(n.GetChanges()) != 3 || n.GetChanges()[0].GetKind() != updatev1.ChangeKind_CHANGE_KIND_BREAKING || !slices.Equal(n.GetMends(), []string{"Strangers could read it"}) {
		t.Errorf("the release: %v", n)
	}
	// Once it is installed, it is not newer any longer, before the next look.
	h.svc.cfg.Version = "0.1.1"
	if u := h.get(); u.Newer != nil {
		t.Errorf("after the update: %v", u)
	}
	// A version that is too old for it.
	h.svc.cfg.Version = "0.1.0-rc.1"
	h.describe("0.1.1", "0.1.0")
	h.now = h.now.Add(24 * time.Hour)
	h.turn()
	if n := h.get().GetNewer(); !n.GetTooFar() || n.GetFrom() != "0.1.0" || len(n.GetMends()) != 0 {
		t.Errorf("from too old a version: %v", n)
	}
}

func TestNoAnswer(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.releases("v0.1.1")
	h.describe("0.1.1", "0.1.0")
	h.turn()
	good := h.now
	status := func(code int, header ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if len(header) == 2 {
				w.Header().Set(header[0], header[1])
			}
			w.WriteHeader(code)
		}
	}
	for _, c := range []struct {
		name   string
		answer http.HandlerFunc
		want   string
	}{
		{"too many questions", status(403, "X-RateLimit-Remaining", "0"), "GitHub takes no more questions from this server's address for now"},
		{"too many of them", status(429), "GitHub takes no more questions from this server's address for now"},
		{"no", status(403), "GitHub answered 403"},
		{"broken", status(500), "GitHub answered 500"},
		{"gone", status(404), "GitHub does not have /releases"},
		{"nonsense", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }, "GitHub's answer could not be read"},
		{"slow", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}, "127.0.0.1 did not answer in time"},
	} {
		h.now, h.answer = h.now.Add(24*time.Hour), c.answer
		h.turn()
		// What was known before stays.
		if u := h.get(); u.GetProblem() != c.want || u.GetLookedAt().AsTime() != good || u.GetNewer().GetVersion() != "0.1.1" {
			t.Errorf("%s: %v", c.name, u)
		}
	}
	// It asks again an hour later, and not before.
	asked := h.asked.Load()
	h.answer, h.now = nil, h.now.Add(59*time.Minute)
	h.turn()
	if h.asked.Load() != asked {
		t.Error("it asked again too early")
	}
	h.now = h.now.Add(time.Minute)
	h.turn()
	if u := h.get(); u.GetProblem() != "" || u.GetLookedAt().AsTime() != h.now {
		t.Errorf("once it answers: %v", u)
	}
	// A release that says something wrong of itself.
	h.files["v0.1.1/release.json"] = `{"version": "0.1.2"}`
	h.now = h.now.Add(24 * time.Hour)
	h.turn()
	if u := h.get(); u.GetProblem() != "what the release 0.1.1 says of itself could not be read" {
		t.Errorf("a wrong description: %v", u)
	}
	h.hub.Close()
	h.now = h.now.Add(24 * time.Hour)
	h.turn()
	if u := h.get(); u.GetProblem() != "127.0.0.1 could not be reached" {
		t.Errorf("without a server: %v", u)
	}
}

func TestEmail(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.releases("v0.1.1")
	h.describe("0.1.1", "0.1.0", "0.1.0", "One that it does not have any longer")
	h.turn()
	if len(h.mails) != 0 {
		t.Fatalf("an email about a release without a security problem: %q", h.mails)
	}
	h.relay = false
	h.releases("v0.1.2")
	h.describe("0.1.2", "0.1.0", "0.1.2", "Strangers could read it", "0.1.0", "Not this one")
	h.now = h.now.Add(24 * time.Hour)
	h.turn()
	h.relay = true
	for range 3 {
		h.turn()
	}
	if len(h.mails) != 1 {
		t.Fatalf("%d emails once there is a relay", len(h.mails))
	}
	for _, want := range []string{
		"Update Innkeeper: version 0.1.2 fixes a security problem\n", "that your version, 0.1.0, has:\n\n- Strangers could read it\n\n",
		"https://panel.example.com/console/updates\n",
	} {
		if !strings.Contains(h.mails[0], want) {
			t.Errorf("the email has no %q:\n%s", want, h.mails[0])
		}
	}
	if strings.Contains(h.mails[0], "Not this one") {
		t.Errorf("the email has a problem that this version does not have:\n%s", h.mails[0])
	}
	h.now = h.now.Add(remindAfter - time.Hour)
	h.turn()
	if len(h.mails) != 1 {
		t.Error("reminded before a week")
	}
	h.now = h.now.Add(time.Hour)
	h.turn()
	if len(h.mails) != 2 {
		t.Error("not reminded after a week")
	}
	// Another release is told at once.
	h.releases("v0.1.3")
	h.describe("0.1.3", "0.1.0", "0.1.3", "Another", "0.1.2", "Strangers could read it")
	h.now = h.now.Add(24 * time.Hour)
	h.turn()
	if len(h.mails) != 3 || !strings.HasPrefix(h.mails[2], "Update Innkeeper: version 0.1.3 fixes 2 security problems\n") {
		t.Errorf("emails: %q", h.mails)
	}
	h.svc.cfg.Version = "0.1.3"
	h.now = h.now.Add(2 * remindAfter)
	h.turn()
	if len(h.mails) != 3 {
		t.Error("an email after the update")
	}
}

func TestDailyLookOff(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.releases("v0.1.1")
	h.describe("0.1.1", "0.1.0")
	owner := auth.WithPrincipal(bg, &auth.Principal{UserID: h.user, Role: auth.RoleOwner})
	if _, err := h.svc.SetDailyLook(bg, &updatev1.SetDailyLookRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a session: %v", err)
	}
	for range 2 {
		r, err := h.svc.SetDailyLook(owner, &updatev1.SetDailyLookRequest{Daily: false})
		if err != nil || r.GetUpdates().GetDaily() {
			t.Fatalf("%v, %v", r, err)
		}
	}
	h.turn()
	if h.asked.Load() != 0 {
		t.Error("it asked though it should not")
	}
	var events int
	if err := h.st.Pool().QueryRow(bg, "SELECT count(*) FROM audit_events WHERE action = $1", audit.ActionDailyLookChanged).Scan(&events); err != nil || events != 1 {
		t.Errorf("%d events, %v", events, err)
	}
	// Somebody can still ask; two at once ask once.
	for range 2 {
		r, err := h.svc.LookForUpdates(owner, nil)
		if err != nil || r.GetUpdates().GetNewer().GetVersion() != "0.1.1" {
			t.Fatalf("%v, %v", r, err)
		}
	}
	if h.asked.Load() != 1 {
		t.Errorf("asked %d times", h.asked.Load())
	}
}

// TestAlso: who has the releases looked for now gets what else comes from there, and hears of the releases even if
// that fails. The daily look leaves it alone: it has times of its own.
func TestAlso(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.releases("v0.1.1")
	h.describe("0.1.1", "0.1.0")
	asked := 0
	h.svc.cfg.Also = func(context.Context) error {
		asked++
		return errors.New("no")
	}
	h.turn()
	if asked != 0 {
		t.Fatal("the daily look asked for it")
	}
	for range 2 {
		r, err := h.svc.LookForUpdates(bg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if v := r.GetUpdates().GetNewer().GetVersion(); v != "0.1.1" {
			t.Fatalf("it found %q", v)
		}
	}
	if asked != 2 {
		t.Fatalf("it asked %d times", asked)
	}
}
