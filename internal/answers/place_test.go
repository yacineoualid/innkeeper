// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/bucket"
	"github.com/yacineoualid/innkeeper/internal/bucket/buckettest"
)

// storage is a bucket at another provider, and what the host enters to connect it.
func (h *harness) storage() (*buckettest.Storage, *answersv1.ConnectStatusPlaceRequest) {
	h.t.Helper()
	st := &buckettest.Storage{Name: "tulips"}
	srv := httptest.NewTLSServer(st)
	h.t.Cleanup(srv.Close)
	h.asks = srv.Client().Transport
	return st, &answersv1.ConnectStatusPlaceRequest{Endpoint: srv.URL + "/ ", Bucket: " tulips", AccessKeyId: "AK1", SecretAccessKey: "the-secret\n", Address: srv.URL + "/tulips"}
}

// connected has the page in a bucket, too.
func (h *harness) connected() (st *buckettest.Storage, address string) {
	h.t.Helper()
	h.shows(true, nil)
	st, req := h.storage()
	st.Public(true)
	res, err := h.s.ConnectStatusPlace(h.ben, req)
	h.ok(err)
	h.events = nil
	st.Asked()
	return st, res.GetPlace().GetAddress()
}

func (h *harness) places() {
	h.t.Helper()
	h.ok(h.s.placePage(h.t.Context(), false))
}

func (h *harness) statusURL() string {
	h.t.Helper()
	at, err := StatusURL(h.t.Context(), h.st.Queries(), "https://panel.example.com")
	h.ok(err)
	return at
}

const (
	whole = "PUT index.html, PUT feed.xml, PUT state.json, stranger GET state.json, stranger GET index.html"
	word  = "PUT state.json, stranger GET state.json"
	gone  = "DELETE state.json, DELETE feed.xml, DELETE index.html"
)

func TestStatusPlace(t *testing.T) {
	h := newHarness(t)
	h.runs("one.example", "{control}", 2, 5)
	st, req := h.storage()
	if got := h.statusURL(); got != "" {
		t.Errorf("without a page it is at %q", got)
	}
	_, err := h.s.ConnectStatusPlace(h.ben, req)
	h.refuses("without a page", err, connect.CodeFailedPrecondition, "show one first")
	h.shows(true, nil)
	if got := h.statusURL(); got != "https://panel.example.com/status/" {
		t.Errorf("without a bucket it is at %q", got)
	}

	// Nobody but the host can read the bucket: it says so, and leaves nothing there.
	_, err = h.s.ConnectStatusPlace(h.ben, req)
	h.refuses("one that is not public", err, connect.CodeInvalidArgument, "strangers may not read "+req.GetAddress()+"/state.json. Let everybody read the bucket")
	if st.File("index.html").Body != "" || h.desk().GetPlace() != nil {
		t.Error("something is left of a bucket that did not work")
	}
	_, err = h.s.TryStatusPlace(h.ben, nil)
	h.refuses("no bucket", err, connect.CodeNotFound, "no bucket")

	st.Public(true)
	h.events = nil
	res, err := h.s.ConnectStatusPlace(h.ben, req)
	h.ok(err)
	p, address := res.GetPlace(), req.GetAddress()+"/"
	if p.GetEndpoint() != strings.TrimSuffix(req.GetEndpoint(), "/ ") || p.GetBucket() != "tulips" || p.GetAccessKeyId() != "AK1" || p.GetAddress() != address || !p.GetRightAt().AsTime().Equal(h.now) || p.GetProblem() != "" {
		t.Errorf("connected: %v", p)
	}
	index, feed, state := st.File("index.html"), st.File("feed.xml"), st.File("state.json")
	if index.Type != "text/html; charset=utf-8" || index.Cache != "no-cache" || !strings.Contains(index.Body, "Everything works") || !strings.Contains(index.Body, "Content-Security-Policy") {
		t.Errorf("the page: %q, %q", index.Type, index.Cache)
	}
	if feed.Type != "application/atom+xml; charset=utf-8" || !strings.Contains(feed.Body, "<id>"+address+"index.html</id>") {
		t.Errorf("the feed: %+v", feed)
	}
	if state.Type != "application/json" || state.Cache != "no-store" || !strings.Contains(state.Body, `"at":"2027-01-04T10:00:01Z"`) {
		t.Errorf("the state: %+v", state)
	}
	if st.Agent() != "Innkeeper" || !slices.Equal(h.events, []string{EventStatusMoved}) {
		t.Errorf("asked by %q, events %v", st.Agent(), h.events)
	}
	// Links lead there, for everybody. Nobody has the key.
	if read, err := h.s.ReadStatus(t.Context(), nil); err != nil || read.GetUrl() != address+"index.html" || h.statusURL() != read.GetUrl() {
		t.Errorf("the page is at %q, %v", read.GetUrl(), err)
	}
	if h.desk().GetUrl() != "https://panel.example.com/status/" || h.desk().GetPlace().GetBucket() != "tulips" {
		t.Errorf("the desk: %v", h.desk())
	}
	if n := h.count(`SELECT count(*) FROM status_place WHERE position('the-secret'::bytea IN secret_sealed) = 0`); n != 1 {
		t.Error("the key can be read in the database")
	}
	if n := h.count(`SELECT count(*) FROM audit_events WHERE action = 'answers.status_place_connected' AND details = jsonb_build_object('endpoint', $1::text, 'bucket', 'tulips', 'address', $2::text)`, p.GetEndpoint(), address); n != 1 {
		t.Error("nobody can see who connected it")
	}

	// It hears each minute that somebody is there, and gets all of it when something changes, or an hour is
	// over.
	step := func(what string, after time.Duration, want string) {
		t.Helper()
		st.Asked()
		h.now = h.now.Add(after)
		h.places()
		if got := strings.Join(st.Asked(), ", "); got != want {
			t.Errorf("%s: %s", what, got)
		}
	}
	step("at once", 0, "")
	step("soon", 40*time.Second, "")
	step("nearly a minute later", 19*time.Second, word)
	if got := st.File("state.json").Body; !strings.Contains(got, `"at":"2027-01-04T10:01:00Z"`) {
		t.Errorf("a minute later: %s", got)
	}
	select {
	case <-h.s.changed: // that there is a page
	default:
		t.Error("nobody hears of the settings")
	}
	_, err = h.s.SaveFault(h.ben, &answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{sites}, State: away})
	h.ok(err)
	select {
	case <-h.s.changed:
	default:
		t.Error("nobody hears of a fault")
	}
	step("with a fault", time.Second, whole)
	if got := st.File("index.html").Body; !strings.Contains(got, "Something does not work") {
		t.Error("the fault is not there")
	}
	step("then", time.Second, "")
	step("a minute after that", time.Minute, word)
	step("an hour after that", time.Hour, whole)
	step("and then", time.Minute, word)

	// Somebody asks for it.
	st.Asked()
	tried, err := h.s.TryStatusPlace(h.ben, nil)
	if err != nil || tried.GetPlace().GetProblem() != "" || strings.Join(st.Asked(), ", ") != word {
		t.Errorf("asked for: %v, %v", tried, err)
	}

	// Another key for the same bucket, and another bucket.
	req.AccessKeyId = "AK2"
	was := h.one(`SELECT id FROM status_place`)
	res, err = h.s.ConnectStatusPlace(h.ben, req)
	if err != nil || res.GetPlace().GetAccessKeyId() != "AK2" || h.one(`SELECT id FROM status_place`) == was {
		t.Errorf("another key: %v, %v", res, err)
	}
	req.Bucket = "roses"
	_, err = h.s.ConnectStatusPlace(h.ben, req)
	h.refuses("another bucket", err, connect.CodeFailedPrecondition, "Disconnect it first")

	// What the host put there stays.
	st.Set("note.txt", buckettest.File{Body: "We are at it.", At: h.now})
	h.events = nil
	left, err := h.s.DisconnectStatusPlace(h.ben, nil)
	if err != nil || len(left.GetLeft()) != 0 || st.File("index.html").Body+st.File("feed.xml").Body+st.File("state.json").Body != "" || st.File("note.txt").Body == "" {
		t.Errorf("disconnected: %v, %v", left, err)
	}
	if h.statusURL() != "https://panel.example.com/status/" || h.desk().GetPlace() != nil || !slices.Equal(h.events, []string{EventStatusMoved}) {
		t.Errorf("afterwards at %s, events %v", h.statusURL(), h.events)
	}
	_, err = h.s.DisconnectStatusPlace(h.ben, nil)
	h.refuses("twice", err, connect.CodeNotFound, "no bucket")
	step("without one", time.Hour, "")
}

// TestStatusPlaceFails: links lead to the server's page after an hour, and the staff hear of it once.
func TestStatusPlaceFails(t *testing.T) {
	h := newHarness(t)
	h.runs("one.example", "{control}", 2)
	st, address := h.connected()
	since := h.now.Add(time.Minute)
	st.Odd(func(w http.ResponseWriter, _ *http.Request, stranger bool) bool {
		if !stranger {
			buckettest.Refuse(w, http.StatusForbidden, "InvalidAccessKeyId")
		}
		return !stranger
	})
	step := func(after time.Duration, want string) *answersv1.StatusPlace {
		t.Helper()
		st.Asked()
		h.now = h.now.Add(after)
		h.places()
		if got := strings.Join(st.Asked(), ", "); got != want {
			t.Errorf("after %s: %s", after, got)
		}
		return h.desk().GetPlace()
	}
	p := step(time.Minute, "PUT state.json")
	if p.GetProblem() != "the page cannot be written there: the storage does not know the access key" || !p.GetProblemSince().AsTime().Equal(since) || p.GetLeftOut() || !p.GetRightAt().AsTime().Equal(since.Add(-time.Minute)) {
		t.Errorf("at first: %v", p)
	}
	// It is not asked all the time, and gets all of it as nobody knows what is there.
	step(50*time.Second, "")
	step(10*time.Second, "PUT index.html")
	if h.statusURL() != address+"index.html" || len(h.staff) != 0 {
		t.Errorf("after two minutes the page is at %s, and the staff have %q", h.statusURL(), h.staff)
	}
	for range 3 {
		p = step(20*time.Minute, "PUT index.html")
	}
	if !p.GetLeftOut() || !p.GetProblemSince().AsTime().Equal(since) || h.statusURL() != "https://panel.example.com/status/" || !slices.Equal(h.events, []string{EventStatusMoved}) {
		t.Errorf("after an hour: %v, at %s, events %v", p, h.statusURL(), h.events)
	}
	step(time.Minute, "PUT index.html")
	want := "Something is wrong with the status page in the bucket tulips\nThe status page is in the bucket tulips, too, so that visitors can read it when your server is away. Since 4 January 2027, 11:01 CET that does not work:\n\nthe page cannot be written there: the storage does not know the access key.\n"
	if len(h.staff) != 1 || !strings.HasPrefix(h.staff[0], want) || !strings.Contains(h.staff[0], "https://panel.example.com/console/answers/status\n") {
		t.Errorf("the staff have %q", h.staff)
	}
	// It works again.
	st.Odd(nil)
	p = step(time.Minute, whole)
	if p.GetProblem() != "" || p.GetProblemSince() != nil || p.GetLeftOut() || h.statusURL() != address+"index.html" || len(h.events) != 2 {
		t.Errorf("again: %v, at %s, events %v", p, h.statusURL(), h.events)
	}
	step(time.Minute, word)

	// Nobody may read it any more, and nobody gets it out of there.
	st.Public(false)
	if p = step(time.Minute, word); !strings.HasPrefix(p.GetProblem(), "strangers may not read "+address+"state.json") {
		t.Errorf("not public any more: %v", p)
	}
	st.Odd(func(w http.ResponseWriter, _ *http.Request, _ bool) bool {
		buckettest.Refuse(w, http.StatusServiceUnavailable, "SlowDown")
		return true
	})
	left, err := h.s.DisconnectStatusPlace(h.ben, nil)
	if err != nil || !slices.Equal(left.GetLeft(), []string{"state.json", "feed.xml", "index.html"}) || h.desk().GetPlace() != nil {
		t.Errorf("disconnected: %v, %v", left, err)
	}
}

// TestStatusPlaceHidden: a host who takes the page away takes away the one in the bucket, too.
func TestStatusPlaceHidden(t *testing.T) {
	h := newHarness(t)
	h.runs("one.example", "{control}", 2)
	st, address := h.connected()
	hide := func(shown bool) {
		t.Helper()
		_, err := h.s.SaveStatusSettings(h.ben, &answersv1.SaveStatusSettingsRequest{Shown: shown, ByItself: true})
		h.ok(err)
	}
	step := func(what string, after time.Duration, want string) {
		t.Helper()
		st.Asked()
		h.now = h.now.Add(after)
		h.places()
		if got := strings.Join(st.Asked(), ", "); got != want {
			t.Errorf("%s: %s", what, got)
		}
	}
	broken := func(w http.ResponseWriter, r *http.Request, _ bool) bool {
		if r.Method == http.MethodDelete {
			buckettest.Refuse(w, http.StatusForbidden, "AccessDenied")
			return true
		}
		return false
	}
	st.Odd(broken)
	hide(false)
	if h.statusURL() != "" || !slices.Equal(h.events, []string{EventStatusMoved}) {
		t.Errorf("taken away it is at %q, events %v", h.statusURL(), h.events)
	}
	step("taken away", 0, gone)
	if p := h.desk().GetPlace(); p.GetProblem() != "the page cannot be deleted there: the access key may not do that in this bucket" {
		t.Errorf("it cannot be deleted: %v", p)
	}
	step("soon", time.Second, "")
	st.Odd(nil)
	step("a minute later", time.Minute, gone)
	if p := h.desk().GetPlace(); p.GetProblem() != "" || st.File("index.html").Body != "" {
		t.Errorf("deleted: %v", p)
	}
	step("then", time.Hour, "")
	hide(true)
	hide(true)
	if len(h.events) != 2 {
		t.Errorf("shown again: events %v", h.events)
	}
	step("shown again", 0, whole)
	if h.statusURL() != address+"index.html" {
		t.Errorf("shown again it is at %q", h.statusURL())
	}
}

// odd has strangers get another answer for one file.
func odd(file string, answer func(w http.ResponseWriter)) func(*harness, *buckettest.Storage, *answersv1.ConnectStatusPlaceRequest) {
	return func(_ *harness, st *buckettest.Storage, _ *answersv1.ConnectStatusPlaceRequest) {
		st.Odd(func(w http.ResponseWriter, r *http.Request, stranger bool) bool {
			if !stranger || !strings.HasSuffix(r.URL.Path, "/"+file) {
				return false
			}
			answer(w)
			return true
		})
	}
}

// deaf is a network in which nobody answers.
type deaf struct{}

func (deaf) RoundTrip(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }

// TestStatusPlaceRefused has all that keeps a bucket from being connected.
func TestStatusPlaceRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(h *harness, st *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest)
		want string
	}{
		"no https": {func(_ *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			req.Endpoint = "http://s3.example.com"
		}, "the endpoint must start with https://"},
		"the panel's address": {func(_ *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			req.Address = "https://PANEL.example.com:8443/x/"
		}, "the panel's own address"},
		"an address with a question": {func(_ *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			req.Address += "?a=b"
		}, "one such as https://status.example.com/"},
		"Cloudflare without an address": {func(_ *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			req.Endpoint, req.Address = "https://abc.eu.r2.cloudflarestorage.com", ""
		}, "say where visitors find the bucket"},
		"backups go there": {func(h *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			h.exec(`UPDATE installation SET answers = $1`, fmt.Sprintf(`{"backups": {"target": "BACKUP_TARGET_S3", "s3": {"endpoint": "%s/", "bucket": "tulips"}}}`, strings.TrimSuffix(req.GetEndpoint(), "/ ")))
		}, "this bucket has backups in it"},
		"backups went there": {func(h *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			h.exec(`INSERT INTO backup_places (kind, endpoint, bucket, secret_sealed, created_at, updated_at) VALUES ('s3', $1, 'tulips', 'x', now(), now())`, strings.TrimSuffix(req.GetEndpoint(), "/ "))
		}, "this bucket has backups in it"},
		"backups of another Innkeeper": {func(_ *harness, st *buckettest.Storage, _ *answersv1.ConnectStatusPlaceRequest) {
			st.Set("innkeeper/projects/1/config", buckettest.File{Body: "x"})
		}, "this bucket has backups in it"},
		"somebody's site": {func(_ *harness, st *buckettest.Storage, _ *answersv1.ConnectStatusPlaceRequest) {
			st.Set("index.html", buckettest.File{Body: "<h1>Our shop"})
		}, "not Innkeeper's. Take an empty bucket"},
		"somebody's site, with a key that only writes": {func(_ *harness, st *buckettest.Storage, _ *answersv1.ConnectStatusPlaceRequest) {
			st.Set("index.html", buckettest.File{Body: "<h1>Our shop"})
			st.Odd(func(w http.ResponseWriter, r *http.Request, stranger bool) bool {
				if stranger || r.Method == http.MethodPut {
					return false
				}
				buckettest.Refuse(w, http.StatusForbidden, "AccessDenied")
				return true
			})
		}, "not Innkeeper's. Take an empty bucket"},
		"the wrong bucket": {func(_ *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			req.Bucket, req.Address = "roses", ""
			req.Address = strings.TrimSuffix(req.GetEndpoint(), "/ ") + "/tulips/"
		}, "the page cannot be written there: there is no such bucket"},
		"an address where nothing is": {func(_ *harness, _ *buckettest.Storage, req *answersv1.ConnectStatusPlaceRequest) {
			req.Address += "/more"
		}, "/tulips/more/state.json. Is this the address"},
		"one that leads on": {odd("state.json", func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://elsewhere.example/state.json")
			w.WriteHeader(http.StatusMovedPermanently)
		}), "leads on to https://elsewhere.example/state.json"},
		"an error":       {odd("state.json", func(w http.ResponseWriter) { w.WriteHeader(http.StatusTooManyRequests) }), "answers with the error 429"},
		"something else": {odd("state.json", func(w http.ResponseWriter) { _, _ = io.WriteString(w, "<h1>Welcome") }), "something else is at"},
		"an old copy": {odd("state.json", func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, `{"at": "2027-01-04T09:57:00Z", "page": "abc"}`)
		}), "visitors get an old copy of"},
		"an old copy of the page": {odd("index.html", func(w http.ResponseWriter) { _, _ = io.WriteString(w, `<main data-version="abc">`) }), "visitors get an old copy of"},
		"a page to download": {func(_ *harness, st *buckettest.Storage, _ *answersv1.ConnectStatusPlaceRequest) {
			st.NoTypes = true
		}, `the storage says that it is "application/octet-stream"`},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.runs("one.example", "{control}", 2)
			h.shows(true, nil)
			st, req := h.storage()
			st.Public(true)
			tc.do(h, st, req)
			before := st.File("index.html")
			_, err := h.s.ConnectStatusPlace(h.ben, req)
			h.refuses(name, err, connect.CodeInvalidArgument, tc.want)
			if strings.Contains(fmt.Sprint(err), "the-secret") {
				t.Errorf("it tells the key: %v", err)
			}
			if got := st.File("index.html"); got != before || h.desk().GetPlace() != nil {
				t.Errorf("there was %+v, and now is %+v", before, got)
			}
		})
	}
	// Nobody is there at all.
	h := newHarness(t)
	h.shows(true, nil)
	_, req := h.storage()
	h.asks = deaf{}
	_, err := h.s.ConnectStatusPlace(h.ben, req)
	h.refuses("nobody there", err, connect.CodeInvalidArgument, "the page cannot be written there: nobody answers there")
}

// TestPlaceAddress: where visitors find a bucket if nobody says it.
func TestPlaceAddress(t *testing.T) {
	for _, tc := range []struct{ endpoint, name, raw, want string }{
		{"https://fsn1.your-objectstorage.com", "tulips-status", "", "https://tulips-status.fsn1.your-objectstorage.com/"},
		{"https://s3.example.com:9000", "status.tulips.example", "", "https://s3.example.com:9000/status.tulips.example/"},
		{"https://abc.r2.cloudflarestorage.com", "status", " https://status.tulips.example ", "https://status.tulips.example/"},
		{"https://s3.example.com", "status", "https://status.tulips.example/a/index.html", "https://status.tulips.example/a/"},
	} {
		got, err := placeAddress(tc.raw, "https://panel.example.com", bucket.Bucket{Endpoint: tc.endpoint, Name: tc.name})
		if err != nil || got != tc.want {
			t.Errorf("%s of %s at %q: %q, %v", tc.name, tc.endpoint, tc.raw, got, err)
		}
	}
}

// TestStatusWatched: the page says that somebody is woken only if a watchdog has heard from the server.
func TestStatusWatched(t *testing.T) {
	h := newHarness(t)
	h.runs("one.example", "{control}", 2)
	h.shows(true, nil)
	says := func() bool {
		t.Helper()
		k, err := readStatus(t.Context(), h.st.Queries(), h.now)
		h.ok(err)
		p, err := h.s.statusPage(t.Context(), h.st.Queries(), k)
		h.ok(err)
		return p.Watched
	}
	if says() {
		t.Error("without a watchdog")
	}
	h.exec(`UPDATE installation SET answers = '{"watchdog_url": "https://watchdog.example/1"}'`)
	if says() {
		t.Error("with one that never heard of us")
	}
	h.ok(h.st.Queries().SetWatchdogCalled(t.Context(), h.now))
	if !says() {
		t.Error("with one that did")
	}
}
