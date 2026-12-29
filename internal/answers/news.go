// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"encoding/xml"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxNews = 20_000
	// mostNews is how much news somebody reads at once.
	mostNews = 50
	// newsEvery is how often Innkeeper looks for news that has to go out by email.
	newsEvery = 30 * time.Second
	// stale is when news is none any more: if nobody could send it for that long, it stays unsent.
	stale = 24 * time.Hour
)

var (
	readers   = map[string]answersv1.NewsReaders{"everybody": answersv1.NewsReaders_NEWS_READERS_EVERYBODY, "customers": answersv1.NewsReaders_NEWS_READERS_CUSTOMERS, "server": answersv1.NewsReaders_NEWS_READERS_SERVER}
	errNoNews = connect.NewError(connect.CodeNotFound, "somebody has deleted this")
)

// ListNews implements the NewsService.
func (s *Service) ListNews(ctx context.Context, req *answersv1.ListNewsRequest) (*answersv1.ListNewsResponse, error) {
	rows, err := s.store.Queries().ListNews(ctx, newsFor(ctx, readsAs(req.GetLanguage()), s.cfg.Now()))
	if err != nil {
		return nil, s.fail(ctx, "list the news", err)
	}
	out := &answersv1.ListNewsResponse{}
	for _, r := range rows {
		out.News = append(out.News, &answersv1.NewsInList{
			Id: r.ID.String(), Language: r.Language, Title: r.Title, Text: r.Body, ShownFrom: timestamppb.New(r.ShownFrom), Unread: r.Unread, Readers: readers[r.Readers],
		})
	}
	return out, nil
}

// newsFor asks for the news that whoever calls may read.
func newsFor(ctx context.Context, language string, now time.Time) db.ListNewsParams {
	out := db.ListNewsParams{BrandID: brands.Here(ctx).ID, Language: language, Now: now, Most: mostNews}
	if p, ok := auth.PrincipalFrom(ctx); ok {
		out.UserID, out.Staff = p.UserID, p.Role != "" || p.Look != nil
	}
	return out
}

// MarkNewsRead implements the NewsService.
func (s *Service) MarkNewsRead(ctx context.Context, req *answersv1.MarkNewsReadRequest) (*answersv1.MarkNewsReadResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoNews
	}
	if err := s.store.Queries().MarkNewsRead(ctx, db.MarkNewsReadParams{ID: id, UserID: by.User}); err != nil {
		return nil, s.fail(ctx, "mark news as read", err)
	}
	return &answersv1.MarkNewsReadResponse{}, nil
}

// ListWrittenNews implements the NewsEditorService.
func (s *Service) ListWrittenNews(ctx context.Context, _ *answersv1.ListWrittenNewsRequest) (*answersv1.ListWrittenNewsResponse, error) {
	q, now, out := s.store.Queries(), s.cfg.Now(), &answersv1.ListWrittenNewsResponse{}
	rows, err := q.ListWrittenNews(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the news", err)
	}
	texts, err := q.ListNewsTexts(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the news", err)
	}
	for _, r := range rows {
		n := &answersv1.WrittenNews{
			Id: r.ID.String(), Readers: readers[r.Readers], ShownFrom: stamp(r.ShownFrom), ShownUntil: stamp(r.ShownUntil), Email: r.Email, State: stateOf(r, now),
			EmailedAt: stamp(r.EmailedAt), EmailedCustomers: uint32(r.EmailedCustomers), BrandIds: brands.Texts(r.Brands), //nolint:gosec // it counts
		}
		if r.NodeID != nil {
			n.ServerId = r.NodeID.String()
		}
		for _, t := range texts {
			if t.NewsID == r.ID {
				n.Texts = append(n.Texts, &answersv1.NewsText{Language: t.Language, Title: t.Title, Text: t.Body})
			}
		}
		out.News = append(out.News, n)
	}
	servers, err := q.ListNewsServers(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list the servers", err)
	}
	for _, r := range servers {
		out.Servers = append(out.Servers, &answersv1.NewsServer{Id: r.ID.String(), Name: r.Name, Customers: uint32(r.Customers)}) //nolint:gosec // it counts
	}
	if out.Emails, err = s.cfg.Emails(ctx, q); err != nil {
		return nil, s.fail(ctx, "see whether emails can be sent", err)
	}
	return out, nil
}

func stamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func stateOf(n db.News, now time.Time) answersv1.NewsState {
	switch {
	case n.ShownFrom == nil:
		return answersv1.NewsState_NEWS_STATE_DRAFT
	case n.ShownUntil != nil && !n.ShownUntil.After(now):
		return answersv1.NewsState_NEWS_STATE_OVER
	case n.ShownFrom.After(now):
		return answersv1.NewsState_NEWS_STATE_COMING
	}
	return answersv1.NewsState_NEWS_STATE_SHOWN
}

// SaveNews implements the NewsEditorService.
func (s *Service) SaveNews(ctx context.Context, req *answersv1.SaveNewsRequest) (*answersv1.SaveNewsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	n, now := req.GetNews(), s.cfg.Now()
	texts, err := newsTexts(n.GetTexts())
	if err != nil {
		return nil, err
	}
	next, err := readNews(n, req.GetNow(), now)
	if err != nil {
		return nil, err
	}
	if next.Email && !req.GetWithoutAdvertising() {
		return nil, form.Invalid("say that there is no advertising in it: customers have not agreed to get that by email")
	}
	out := &answersv1.SaveNewsResponse{Id: n.GetId()}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		of, err := brands.Chosen(ctx, q, n.GetBrandIds())
		if err != nil {
			return err
		}
		var was db.News
		if out.Id != "" {
			id, err := uuid.Parse(out.Id)
			if err != nil {
				return errNoNews
			}
			if was, err = q.LockNews(ctx, id); store.IsNotFound(err) {
				return errNoNews
			} else if err != nil {
				return err
			}
		}
		if err := s.mayChange(ctx, q, was, next, now); err != nil {
			return err
		}
		id := was.ID
		if out.Id == "" {
			if id, err = q.AddNews(ctx, db.AddNewsParams{Brands: of, Readers: next.Readers, NodeID: next.NodeID, ShownFrom: next.ShownFrom, ShownUntil: next.ShownUntil, Email: next.Email, Now: now}); err != nil {
				return err
			}
			out.Id = id.String()
		} else if err := q.ChangeNews(ctx, db.ChangeNewsParams{ID: id, Brands: of, Readers: next.Readers, NodeID: next.NodeID, ShownFrom: next.ShownFrom, ShownUntil: next.ShownUntil, Email: next.Email, Now: now}); err != nil {
			return err
		}
		languages := make([]string, len(texts))
		for i, t := range texts {
			languages[i] = t.Language
			if err := q.SetNewsText(ctx, db.SetNewsTextParams{NewsID: id, Language: t.Language, Title: t.Title, Body: t.Body}); err != nil {
				return err
			}
		}
		if err := q.DeleteOtherNewsTexts(ctx, db.DeleteOtherNewsTextsParams{NewsID: id, Languages: languages}); err != nil {
			return err
		}
		if next.ShownFrom == nil && was.ShownFrom == nil {
			return nil // a draft is nobody's business
		}
		return by.Record(ctx, q, audit.ActionNewsSaved, "news", id, now, map[string]string{"title": texts[0].Title, "readers": next.Readers, "email": strconv.FormatBool(next.Email)})
	})
	if err != nil {
		return nil, s.fail(ctx, "save news", err)
	}
	if next.Email {
		select {
		case s.due <- struct{}{}:
		default:
		}
	}
	return out, nil
}

// newsTexts reads what news says: once in each language.
func newsTexts(in []*answersv1.NewsText) ([]db.NewsText, error) {
	if len(in) == 0 {
		return nil, form.Invalid("write a text")
	}
	out := make([]db.NewsText, 0, len(in))
	for _, t := range in {
		if !known(t.GetLanguage()) || slices.ContainsFunc(out, func(o db.NewsText) bool { return o.Language == t.GetLanguage() }) {
			return nil, form.Invalid("write one text in each language")
		}
		title, err := form.Line("a title", t.GetTitle(), 1, maxTitle)
		if err != nil {
			return nil, err
		}
		body, err := form.Paragraphs("the text", t.GetText(), maxNews)
		if err != nil {
			return nil, err
		}
		if body == "" {
			return nil, form.Invalid("write a text")
		}
		out = append(out, db.NewsText{Language: t.GetLanguage(), Title: title, Body: body})
	}
	return out, nil
}

// readNews reads for whom news is, and when.
func readNews(n *answersv1.WrittenNews, atOnce bool, now time.Time) (db.News, error) {
	out := db.News{Email: n.GetEmail()}
	for name, r := range readers {
		if r == n.GetReaders() {
			out.Readers = name
		}
	}
	if out.Readers == "" {
		return out, form.Invalid("choose for whom it is")
	}
	if out.Readers == "server" {
		id, err := uuid.Parse(n.GetServerId())
		if err != nil {
			return out, form.Invalid("choose a server")
		}
		out.NodeID = &id
	} else if out.Email {
		return out, form.Invalid("only what concerns somebody's own server goes by email")
	}
	if t := n.GetShownFrom(); t != nil {
		at := t.AsTime()
		out.ShownFrom = &at
	}
	if atOnce {
		out.ShownFrom = &now
	}
	if t := n.GetShownUntil(); t != nil {
		at := t.AsTime()
		out.ShownUntil = &at
	}
	switch {
	case out.ShownUntil == nil:
	case out.ShownFrom == nil:
		return out, form.Invalid("say from when it is shown, too")
	case !out.ShownUntil.After(*out.ShownFrom):
		return out, form.Invalid("it has to end after it begins")
	}
	return out, nil
}

// mayChange says what is wrong with a change of news, or with new ones.
func (s *Service) mayChange(ctx context.Context, q *db.Queries, was, next db.News, now time.Time) error {
	if was.EmailedAt != nil {
		// What people have in their mailbox is not to be about something else.
		if next.NodeID == nil || *next.NodeID != *was.NodeID || !next.Email {
			return connect.NewError(connect.CodeFailedPrecondition, "it has gone out by email already: for others, write it anew")
		}
		return nil
	}
	if next.NodeID != nil {
		servers, err := q.ListNewsServers(ctx)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(servers, func(r db.ListNewsServersRow) bool { return r.ID == *next.NodeID }) {
			return form.Invalid("choose a server")
		}
	}
	if !next.Email {
		return nil
	}
	if ok, err := s.cfg.Emails(ctx, q); err != nil {
		return err
	} else if !ok {
		return connect.NewError(connect.CodeFailedPrecondition, "there is no relay for emails: enter one in the settings, or do without the email")
	}
	if next.ShownFrom != nil && !next.ShownFrom.After(now.Add(-stale)) {
		return form.Invalid("the emails go out when it is shown, and that is more than a day ago")
	}
	return nil
}

// DeleteNews implements the NewsEditorService.
func (s *Service) DeleteNews(ctx context.Context, req *answersv1.DeleteNewsRequest) (*answersv1.DeleteNewsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoNews
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		title, err := q.TitleOfNews(ctx, id)
		if store.IsNotFound(err) {
			return errNoNews
		}
		if err != nil {
			return err
		}
		if err := q.DeleteNews(ctx, id); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionNewsDeleted, "news", id, s.cfg.Now(), map[string]string{"title": title})
	})
	if err != nil {
		return nil, s.fail(ctx, "delete news", err)
	}
	return &answersv1.DeleteNewsResponse{}, nil
}

// Run sends news by email as soon as it is shown, until ctx is done.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(newsEvery)
	defer tick.Stop()
	for {
		if err := s.emailNews(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "send news by email", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.due:
		case <-tick.C:
		}
	}
}

// emailNews sends all news that is due.
func (s *Service) emailNews(ctx context.Context) error {
	for more := true; more; {
		err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			now := s.cfg.Now()
			n, err := q.NextNewsToEmail(ctx, db.NextNewsToEmailParams{Now: now, NotBefore: now.Add(-stale)})
			if store.IsNotFound(err) {
				more = false
				return nil
			}
			if err != nil {
				return err
			}
			if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
				more = false // perhaps there is a relay again within the day
				return err
			}
			texts, err := q.TextsOfNews(ctx, n.ID)
			if err != nil {
				return err
			}
			letters := make([]letter, len(texts))
			for i, t := range texts {
				letters[i] = letter{t.Language, t.Title, plain(t.Body, s.cfg.PublicURL) + "\n\n" + alsoThere[t.Language] + s.cfg.PublicURL + "/panel/news"}
			}
			told, err := s.tellCustomers(ctx, tx, q, []uuid.UUID{n.NodeID}, n.Brands, letters, "")
			if err != nil {
				return err
			}
			if err := q.SetNewsEmailed(ctx, db.SetNewsEmailedParams{ID: n.ID, Now: now, Customers: told}); err != nil {
				return err
			}
			_, err = audit.Append(ctx, q, now, audit.Event{
				Action: audit.ActionNewsEmailed, TargetType: "news", TargetID: n.ID.String(), Details: map[string]string{"title": texts[0].Title, "customers": strconv.Itoa(int(told))},
			})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// alsoThere says where an email's text can be read, too.
var alsoThere = map[string]string{"en": "You also find this in your panel: ", "de": "Sie finden das auch in Ihrem Panel: "}

// letter is an email to customers, in one language.
type letter struct{ language, subject, text string }

// tellCustomers writes to the owners of each customer with a project on one of some servers, in their
// language if there is a letter in it. It returns to how many customers it wrote. If the letter leads to a
// page that has the name of the first brand, the customers of another one get the address of their own. of
// are the brands whose customers get it; none for all.
func (s *Service) tellCustomers(ctx context.Context, tx pgx.Tx, q *db.Queries, servers, of []uuid.UUID, letters []letter, page string) (int32, error) {
	customers, err := q.CustomersOnServers(ctx, db.CustomersOnServersParams{NodeIds: servers, BrandIds: of})
	if err != nil {
		return 0, err
	}
	var told int32
	for _, c := range customers {
		h, err := s.cfg.Host(ctx, q, c)
		if err != nil {
			return 0, err
		}
		l := letters[max(0, slices.IndexFunc(letters, func(l letter) bool { return l.language == h.Language }))]
		if page != "" {
			brand, err := brands.Of(ctx, q, c)
			if err != nil {
				return 0, err
			}
			if brand != brands.First {
				l.text = strings.ReplaceAll(l.text, page, ownStatusURL(s.cfg.PublicURL))
			}
		}
		ok, err := s.cfg.Tell(ctx, tx, q, c, l.subject, l.text+"\n")
		if err != nil {
			return 0, err
		}
		if ok {
			told++
		}
	}
	return told, nil
}

var (
	heading = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s+`)
	linked  = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)
)

// plain makes a text for emails and the feed of one with marks. Its links lead to the panel at an address.
func plain(text, panel string) string {
	text = heading.ReplaceAllString(picture.ReplaceAllString(text, ""), "")
	text = linked.ReplaceAllStringFunc(text, func(m string) string {
		p := linked.FindStringSubmatch(m)
		if strings.HasPrefix(p[2], "/") {
			p[2] = panel + p[2]
		}
		return p[1] + " (" + p[2] + ")"
	})
	return strings.TrimSpace(marks.ReplaceAllString(text, ""))
}

// The feed of what is for everybody, as RFC 4287 has it.
type (
	atomFeed struct {
		XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
		ID      string      `xml:"id"`
		Title   string      `xml:"title"`
		Updated string      `xml:"updated"`
		Author  string      `xml:"author>name"`
		Links   []atomLink  `xml:"link"`
		Entries []atomEntry `xml:"entry"`
	}
	atomLink struct {
		Rel  string `xml:"rel,attr"`
		Href string `xml:"href,attr"`
	}
	atomEntry struct {
		ID        string   `xml:"id"`
		Title     string   `xml:"title"`
		Published string   `xml:"published"`
		Updated   string   `xml:"updated"`
		Link      atomLink `xml:"link"`
		Content   string   `xml:"content"`
	}
)

var feedNames = map[string]string{"en": "News", "de": "Neuigkeiten"}

// serveFeed serves the news that is for everybody to programs that look for it.
func (s *Service) serveFeed(w http.ResponseWriter, r *http.Request) {
	ctx, language, now := r.Context(), readsAs(r.URL.Query().Get("language")), s.cfg.Now()
	q := s.store.Queries()
	host, err := s.cfg.Host(ctx, q, uuid.Nil)
	if err != nil {
		s.log.ErrorContext(ctx, "could not serve the news", "error", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	// Whoever is signed in gets no more here: such a program keeps it for others.
	rows, err := q.ListNews(ctx, db.ListNewsParams{BrandID: brands.Here(ctx).ID, Language: language, Now: now, Most: mostNews})
	if err != nil {
		s.log.ErrorContext(ctx, "could not serve the news", "error", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	here := brands.Address(ctx, s.cfg.PublicURL) + "/store/news"
	feed := atomFeed{
		ID: here + ".xml?language=" + language, Title: strings.TrimSpace(host.Name + " " + feedNames[language]), Author: host.Name,
		Links: []atomLink{{"self", here + ".xml?language=" + language}, {"alternate", here + "?language=" + language}},
	}
	newest := now
	if len(rows) > 0 {
		newest = time.Time{}
	}
	for _, n := range rows {
		feed.Entries = append(feed.Entries, atomEntry{
			ID: "urn:uuid:" + n.ID.String(), Title: n.Title, Published: n.ShownFrom.UTC().Format(time.RFC3339), Updated: later(n.ShownFrom, n.ChangedAt).UTC().Format(time.RFC3339),
			Link: atomLink{"alternate", here + "?language=" + language}, Content: plain(n.Body, brands.Address(ctx, s.cfg.PublicURL)),
		})
		newest = later(newest, later(n.ShownFrom, n.ChangedAt))
	}
	feed.Updated = newest.UTC().Format(time.RFC3339)
	h := w.Header()
	h.Set("Content-Type", "application/atom+xml; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=300")
	h.Set("Content-Security-Policy", "default-src 'none'")
	if _, err := w.Write([]byte(xml.Header)); err != nil {
		return
	}
	if err := xml.NewEncoder(w).Encode(feed); err != nil {
		s.log.DebugContext(ctx, "the news did not arrive", "error", err)
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
