// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) one(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) server(name string) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), $1, '{web}', now(), $1, now(), '{}') RETURNING id`, name)
}

func (h *harness) customer(name string) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
}

func (h *harness) project(name string, node uuid.UUID, customer *uuid.UUID) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ($1, $2, 1, 1, 1, now(), now(), $3) RETURNING id`, name, node, customer)
}

func (h *harness) userOf(ctx context.Context) uuid.UUID {
	p, _ := auth.PrincipalFrom(ctx)
	return p.UserID
}

// news is one for everybody, in English, shown now.
func (h *harness) news(title string, more ...func(*answersv1.WrittenNews)) *answersv1.SaveNewsRequest {
	n := &answersv1.WrittenNews{Readers: answersv1.NewsReaders_NEWS_READERS_EVERYBODY, ShownFrom: timestamppb.New(h.now), Texts: []*answersv1.NewsText{{Language: "en", Title: title, Text: "Text of " + title}}}
	for _, m := range more {
		m(n)
	}
	return &answersv1.SaveNewsRequest{News: n, WithoutAdvertising: true}
}

func forServer(id uuid.UUID) func(*answersv1.WrittenNews) {
	return func(n *answersv1.WrittenNews) {
		n.Readers, n.ServerId = answersv1.NewsReaders_NEWS_READERS_SERVER, id.String()
	}
}

func byEmail(n *answersv1.WrittenNews) { n.Email = true }

func (h *harness) saves(req *answersv1.SaveNewsRequest) string {
	h.t.Helper()
	res, err := h.s.SaveNews(h.ben, req)
	h.ok(err)
	return res.GetId()
}

// reads returns the titles of the news that somebody reads. A star is at those that are new to them.
func (h *harness) reads(ctx context.Context, language string) string {
	h.t.Helper()
	res, err := h.s.ListNews(ctx, &answersv1.ListNewsRequest{Language: language})
	h.ok(err)
	var out []string
	for _, n := range res.GetNews() {
		title := n.GetTitle()
		if n.GetUnread() {
			title += "*"
		}
		out = append(out, title)
	}
	return strings.Join(out, " | ")
}

func (h *harness) written(id string) *answersv1.WrittenNews {
	h.t.Helper()
	res, err := h.s.ListWrittenNews(h.ben, nil)
	h.ok(err)
	for _, n := range res.GetNews() {
		if n.GetId() == id {
			return n
		}
	}
	h.t.Fatalf("%s is not there", id)
	return nil
}

// TestNews: who reads what, and when.
func TestNews(t *testing.T) {
	h := newHarness(t)
	h.exec(`UPDATE users SET created_at = $1`, h.now.Add(-time.Hour))
	first, second := h.server("first"), h.server("second")
	tulips := h.customer("Tulips")
	h.exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')`, h.userOf(h.olga), tulips)
	shop := h.project("shop", first, &tulips)
	guests := h.project("guests", second, nil)

	at := func(d time.Duration) *timestamppb.Timestamp { return timestamppb.New(h.now.Add(d)) }
	all := h.saves(h.news("For all", func(n *answersv1.WrittenNews) {
		n.Texts = append(n.Texts, &answersv1.NewsText{Language: "de", Title: "Für alle", Text: "Der Text"})
	}))
	h.saves(h.news("Customers", func(n *answersv1.WrittenNews) {
		n.Readers, n.ShownFrom = answersv1.NewsReaders_NEWS_READERS_CUSTOMERS, at(-time.Minute)
	}))
	h.saves(h.news("On the first", forServer(first), func(n *answersv1.WrittenNews) { n.ShownFrom = at(-2 * time.Minute) }))
	h.saves(h.news("On the second", forServer(second), func(n *answersv1.WrittenNews) { n.ShownFrom = at(-3 * time.Minute) }))
	h.saves(h.news("Older than Olga", func(n *answersv1.WrittenNews) { n.ShownFrom = at(-2 * time.Hour) }))
	draft := h.saves(h.news("A draft", func(n *answersv1.WrittenNews) { n.ShownFrom = nil }))
	coming := h.saves(h.news("Later", func(n *answersv1.WrittenNews) { n.ShownFrom, n.ShownUntil = at(time.Hour), at(2*time.Hour) }))

	for who, c := range map[string]struct {
		ctx      context.Context
		language string
		want     string
	}{
		"a stranger":     {t.Context(), "en", "For all | Older than Olga"},
		"one in German":  {t.Context(), "de", "Für alle | Older than Olga"},
		"one in French":  {t.Context(), "fr", "For all | Older than Olga"},
		"a customer":     {h.olga, "en", "For all* | Customers* | On the first* | Older than Olga"},
		"the staff":      {h.ben, "en", "For all | Customers | On the first | On the second | Older than Olga"},
		"a look of them": {auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.userOf(h.ben), Look: &auth.Look{}}), "en", "For all | Customers | On the first | On the second | Older than Olga"},
	} {
		if got := h.reads(c.ctx, c.language); got != c.want {
			t.Errorf("%s reads %q, want %q", who, got, c.want)
		}
	}
	// A guest of one project is concerned, too. Whoever left it is not.
	h.exec(`INSERT INTO project_members (user_id, account_id, role, created_at) VALUES ($1, $2, 'member', now())`, h.userOf(h.olga), guests)
	h.exec(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1`, shop)
	if got := h.reads(h.olga, "en"); got != "For all* | Customers* | On the second* | Older than Olga" {
		t.Errorf("a guest reads %q", got)
	}

	// Read is read, twice too, and only for whoever says so.
	for range 2 {
		_, err := h.s.MarkNewsRead(h.olga, &answersv1.MarkNewsReadRequest{Id: all})
		h.ok(err)
	}
	if got := h.reads(h.olga, "en"); !strings.HasPrefix(got, "For all | Customers* |") {
		t.Errorf("after reading it, she reads %q", got)
	}
	_, err := h.s.MarkNewsRead(t.Context(), &answersv1.MarkNewsReadRequest{Id: all})
	h.refuses("a stranger", err, connect.CodeUnauthenticated, "sign in")
	_, err = h.s.MarkNewsRead(h.olga, &answersv1.MarkNewsReadRequest{Id: "x"})
	h.refuses("no news", err, connect.CodeNotFound, "deleted")

	// It comes and goes by itself.
	states := func(want map[string]answersv1.NewsState) {
		t.Helper()
		for id, state := range want {
			if got := h.written(id).GetState(); got != state {
				t.Errorf("%s is %v, want %v", h.written(id).GetTexts()[0].GetTitle(), got, state)
			}
		}
	}
	states(map[string]answersv1.NewsState{all: answersv1.NewsState_NEWS_STATE_SHOWN, draft: answersv1.NewsState_NEWS_STATE_DRAFT, coming: answersv1.NewsState_NEWS_STATE_COMING})
	h.now = h.now.Add(time.Hour)
	if got := h.reads(t.Context(), "en"); got != "Later | For all | Older than Olga" {
		t.Errorf("an hour later: %q", got)
	}
	h.now = h.now.Add(time.Hour)
	if got := h.reads(t.Context(), "en"); got != "For all | Older than Olga" {
		t.Errorf("two hours later: %q", got)
	}
	states(map[string]answersv1.NewsState{coming: answersv1.NewsState_NEWS_STATE_OVER})

	// From now on is by our clock, and not by that of whoever writes.
	soon := h.news("At once", func(n *answersv1.WrittenNews) { n.ShownFrom = at(-24 * time.Hour) })
	soon.Now = true
	if w := h.written(h.saves(soon)); !w.GetShownFrom().AsTime().Equal(h.now) {
		t.Errorf("it is shown from %v", w.GetShownFrom().AsTime())
	}
	h.exec(`DELETE FROM news WHERE id IN (SELECT news_id FROM news_texts WHERE title = 'At once')`)

	// A text goes with a change, and all with deleting.
	change := h.news("For all, still")
	change.News.Id = all
	h.saves(change)
	if got := h.reads(t.Context(), "de"); got != "For all, still | Older than Olga" {
		t.Errorf("without the German text: %q", got)
	}
	_, err = h.s.DeleteNews(h.ben, &answersv1.DeleteNewsRequest{Id: all})
	h.ok(err)
	for _, id := range []string{all, "x"} {
		_, err = h.s.DeleteNews(h.ben, &answersv1.DeleteNewsRequest{Id: id})
		h.refuses("deleting it again", err, connect.CodeNotFound, "deleted")
		change.News.Id = id
		_, err = h.s.SaveNews(h.ben, change)
		h.refuses("changing it", err, connect.CodeNotFound, "deleted")
	}
	// Drafts are nobody's business.
	if n := h.count(`SELECT count(*) FROM audit_events WHERE action = 'answers.news_saved'`); n != 8 {
		t.Errorf("%d entries", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_events WHERE action = 'answers.news_deleted' AND details->>'title' = 'For all, still'`); n != 1 {
		t.Errorf("%d entries of the deleted one", n)
	}
}

func TestNewsIsRight(t *testing.T) {
	h := newHarness(t)
	node, gone := h.server("first"), h.server("gone")
	h.exec(`UPDATE nodes SET removed_at = now() WHERE id = $1`, gone)
	here, left := h.customer("Here"), h.customer("Left")
	h.project("a", node, &here)
	h.project("b", node, &here)
	h.exec(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1`, h.project("c", node, &left))
	res, err := h.s.ListWrittenNews(h.ben, nil)
	h.ok(err)
	if len(res.GetServers()) != 1 || res.GetServers()[0].GetCustomers() != 1 || res.GetServers()[0].GetName() != "first" || !res.GetEmails() {
		t.Errorf("one can write for %v", res)
	}
	text := func(language, title, text string) func(*answersv1.WrittenNews) {
		return func(n *answersv1.WrittenNews) {
			n.Texts = append(n.Texts, &answersv1.NewsText{Language: language, Title: title, Text: text})
		}
	}
	none := func(n *answersv1.WrittenNews) { n.Texts = nil }
	when := func(from, until time.Duration) func(*answersv1.WrittenNews) {
		return func(n *answersv1.WrittenNews) {
			n.ShownFrom, n.ShownUntil = timestamppb.New(h.now.Add(from)), timestamppb.New(h.now.Add(until))
		}
	}
	for what, c := range map[string]struct {
		more  []func(*answersv1.WrittenNews)
		words string
	}{
		"no text":            {[]func(*answersv1.WrittenNews){none}, "write a text"},
		"no title":           {[]func(*answersv1.WrittenNews){none, text("en", " ", "x")}, "title"},
		"an empty text":      {[]func(*answersv1.WrittenNews){none, text("en", "x", " ")}, "write a text"},
		"twice the same":     {[]func(*answersv1.WrittenNews){text("en", "x", "x")}, "one text in each language"},
		"another language":   {[]func(*answersv1.WrittenNews){text("fr", "x", "x")}, "one text in each language"},
		"nobody":             {[]func(*answersv1.WrittenNews){func(n *answersv1.WrittenNews) { n.Readers = 0 }}, "for whom"},
		"no server":          {[]func(*answersv1.WrittenNews){func(n *answersv1.WrittenNews) { n.Readers = 3 }}, "choose a server"},
		"a server that left": {[]func(*answersv1.WrittenNews){forServer(gone)}, "choose a server"},
		"email to all":       {[]func(*answersv1.WrittenNews){byEmail}, "own server"},
		"an email too late":  {[]func(*answersv1.WrittenNews){forServer(node), byEmail, when(-25*time.Hour, time.Hour)}, "more than a day"},
		"over at once":       {[]func(*answersv1.WrittenNews){when(time.Hour, time.Hour)}, "after it begins"},
		"an end alone":       {[]func(*answersv1.WrittenNews){when(0, time.Hour), func(n *answersv1.WrittenNews) { n.ShownFrom = nil }}, "from when"},
	} {
		_, err := h.s.SaveNews(h.ben, h.news("Title", c.more...))
		h.refuses(what, err, connect.CodeInvalidArgument, c.words)
	}
	req := h.news("Title", forServer(node), byEmail)
	req.WithoutAdvertising = false
	_, err = h.s.SaveNews(h.ben, req)
	h.refuses("perhaps advertising", err, connect.CodeInvalidArgument, "advertising")
	req.WithoutAdvertising, h.noRelay = true, true
	_, err = h.s.SaveNews(h.ben, req)
	h.refuses("no relay", err, connect.CodeFailedPrecondition, "relay")
	if n := h.count(`SELECT count(*) FROM news`); n != 0 {
		t.Errorf("%d are there all the same", n)
	}
}

// TestNewsByEmail: it goes to the owners of those who are concerned, once, in their language.
func TestNewsByEmail(t *testing.T) {
	h := newHarness(t)
	node, other := h.server("first"), h.server("second")
	anna, bernd, carla, dora := h.customer("Anna"), h.customer("Bernd"), h.customer("Carla"), h.customer("Dora")
	h.project("a1", node, &anna)
	h.project("a2", node, &anna)
	h.project("b", node, &bernd)
	h.project("c", other, &carla)
	h.project("d", node, &dora)
	h.project("own", node, nil)
	emil := h.customer("Emil")
	h.exec(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1`, h.project("e", node, &emil))
	h.languages[bernd], h.nobody = "de", dora
	due := func() {
		t.Helper()
		h.ok(h.s.emailNews(t.Context()))
	}

	req := h.news("The server moves", forServer(node), byEmail, func(n *answersv1.WrittenNews) {
		n.ShownFrom = timestamppb.New(h.now.Add(time.Hour))
		n.Texts[0].Text = "## When\n\nOn **Monday**, see [here](/store/help/moving) or [there](https://x.example).\n\n![x](picture:0190a3f4-0000-7000-8000-000000000001)"
		n.Texts = append(n.Texts, &answersv1.NewsText{Language: "de", Title: "Der Server zieht um", Text: "Am Montag."})
	})
	id := h.saves(req)
	h.saves(h.news("No email", forServer(node)))
	h.saves(h.news("A draft", forServer(node), byEmail, func(n *answersv1.WrittenNews) { n.ShownFrom = nil }))
	due()
	if len(h.told) != 0 {
		t.Fatalf("it went out before it is shown: %v", h.told)
	}
	h.now = h.now.Add(time.Hour)
	h.broken = errors.New("the database is away")
	if err := h.s.emailNews(t.Context()); err == nil || h.written(id).GetEmailedAt() != nil {
		t.Errorf("it did not go out, and that is said nowhere: %v", err)
	}
	h.broken = nil
	due()
	due()
	if len(h.told) != 3 || len(h.told[carla]) != 0 {
		t.Errorf("it went to %v", h.told)
	}
	english := "The server moves\nWhen\n\nOn Monday, see here (https://panel.example.com/store/help/moving) or there (https://x.example).\n\nYou also find this in your panel: https://panel.example.com/panel/news\n"
	if got := h.told[anna]; len(got) != 1 || got[0] != english {
		t.Errorf("Anna got %q", got)
	}
	if got := h.told[bernd]; len(got) != 1 || got[0] != "Der Server zieht um\nAm Montag.\n\nSie finden das auch in Ihrem Panel: https://panel.example.com/panel/news\n" {
		t.Errorf("Bernd got %q", got)
	}
	// Dora has no owner to write to.
	if w := h.written(id); w.GetEmailedCustomers() != 2 || !w.GetEmailedAt().AsTime().Equal(h.now) {
		t.Errorf("the staff see %v", w)
	}
	if n := h.count(`SELECT count(*) FROM audit_events WHERE action = 'answers.news_emailed' AND actor_user_id IS NULL AND details->>'customers' = '2'`); n != 1 {
		t.Errorf("%d entries", n)
	}

	// The words can be mended then, and nothing else about it.
	req.News.Id = id
	req.News.Texts[0].Title = "The server moves on Monday"
	h.saves(req)
	due()
	if len(h.told[anna]) != 1 {
		t.Errorf("it went out again: %v", h.told[anna])
	}
	req.News.ServerId = other.String()
	_, err := h.s.SaveNews(h.ben, req)
	h.refuses("another server", err, connect.CodeFailedPrecondition, "already")
	req.News.Readers, req.News.Email = answersv1.NewsReaders_NEWS_READERS_EVERYBODY, false
	_, err = h.s.SaveNews(h.ben, req)
	h.refuses("other readers", err, connect.CodeFailedPrecondition, "already")

	// What could not go out for a day is no news, and neither is what is over.
	late := h.saves(h.news("Late", forServer(node), byEmail))
	over := h.saves(h.news("Over", forServer(node), byEmail, func(n *answersv1.WrittenNews) { n.ShownUntil = timestamppb.New(h.now.Add(time.Minute)) }))
	h.noRelay = true
	due()
	h.noRelay, h.now = false, h.now.Add(time.Minute)
	soon := h.now.Add(-time.Minute).Add(stale)
	due()
	if w := h.written(over); w.GetEmailedAt() != nil {
		t.Error("what is over went out")
	}
	if w := h.written(late); w.GetEmailedAt() == nil {
		t.Error("it did not go out once there was a relay again")
	}
	later := h.saves(h.news("Later", forServer(node), byEmail, func(n *answersv1.WrittenNews) { n.ShownFrom = timestamppb.New(h.now.Add(-time.Minute)) }))
	h.now = soon
	due()
	if w := h.written(later); w.GetEmailedAt() != nil {
		t.Error("what is a day old went out")
	}
}

func TestFeed(t *testing.T) {
	h := newHarness(t)
	h.now = h.now.In(time.FixedZone("", 3600))
	node := h.server("first")
	get := func(ctx context.Context, query string) (http.Header, atomFeed) {
		t.Helper()
		w := httptest.NewRecorder()
		h.s.Routes()["GET /store/news.xml"].ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/store/news.xml"+query, nil))
		var feed atomFeed
		if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d, %v: %s", w.Code, err, w.Body)
		}
		return w.Header(), feed
	}
	if _, feed := get(t.Context(), ""); len(feed.Entries) != 0 || feed.Updated != "2027-01-04T10:00:00Z" {
		t.Errorf("without news: %+v", feed)
	}
	h.saves(h.news("New <PHP> & more", func(n *answersv1.WrittenNews) { n.Texts[0].Text = "It is **here**." }))
	h.saves(h.news("For customers", func(n *answersv1.WrittenNews) { n.Readers = answersv1.NewsReaders_NEWS_READERS_CUSTOMERS }))
	h.saves(h.news("For some", forServer(node)))

	// Whoever is signed in gets no more: the next one may be somebody else.
	head, feed := get(h.ben, "")
	if len(feed.Entries) != 1 || feed.Title != "Ada Hosting News" || feed.Author != "Ada Hosting" || feed.Updated != "2027-01-04T10:00:00Z" {
		t.Errorf("the feed is %+v", feed)
	}
	if e := feed.Entries[0]; e.Title != "New <PHP> & more" || e.Content != "It is here." || !strings.HasPrefix(e.ID, "urn:uuid:") || e.Link.Href != "https://panel.example.com/store/news?language=en" || e.Published != feed.Updated {
		t.Errorf("the entry is %+v", e)
	}
	if head.Get("Content-Type") != "application/atom+xml; charset=utf-8" || head.Get("Content-Security-Policy") != "default-src 'none'" {
		t.Errorf("it comes as %v", head)
	}
	if _, feed := get(t.Context(), "?language=de"); feed.Title != "Ada Hosting Neuigkeiten" || feed.Links[0].Href != "https://panel.example.com/store/news.xml?language=de" {
		t.Errorf("in German: %+v", feed)
	}
}

// TestNewsAtOnce: nobody waits for the next look.
func TestNewsAtOnce(t *testing.T) {
	h := newHarness(t)
	node, anna := h.server("first"), h.customer("Anna")
	h.project("a", node, &anna)
	h.s.cfg.Now = time.Now
	sent := make(chan string, 1)
	h.s.cfg.Tell = func(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, subject, _ string) (bool, error) {
		sent <- subject
		return true, nil
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		h.s.Run(ctx)
		close(done)
	}()
	time.Sleep(200 * time.Millisecond) // its first look is over
	req := h.news("Now", forServer(node), byEmail)
	req.Now = true
	h.saves(req)
	select {
	case got := <-sent:
		if got != "Now" {
			t.Errorf("it sent %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("nothing went out")
	}
	stop()
	<-done
}
