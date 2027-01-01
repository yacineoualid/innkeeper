// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/statuspage"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// statusEvery is how often Innkeeper looks for what is wrong.
	statusEvery = 20 * time.Second
	// noticed is how long something is wrong before there is an alert (package monitor).
	noticed = 5 * time.Minute
	// absent is how long the control plane was gone if that stands on the page.
	absent = 5 * time.Minute
	// tellBefore is how long before work its customers get a letter at the earliest.
	tellBefore = 7 * 24 * time.Hour
	// servedFor is how long visitors get the same page there, and servedTime how long making it may take.
	servedFor, servedTime = 5 * time.Second, 10 * time.Second
	// statusPath is where the page is, on the panel's address.
	statusPath = "/status/"
)

// what is wrong with a server as visitors see it.
type trouble struct {
	parts []statuspage.Part
	state statuspage.State
}

var (
	stateWords = map[statuspage.State]string{statuspage.Trouble: "trouble", statuspage.Away: "away"}
	// ofService is what others notice if a service does not run. It is nothing for the filter for
	// attacks: how somebody could attack us is nobody's business.
	ofService = map[nodev1.ServerService]trouble{
		nodev1.ServerService_SERVER_SERVICE_EDGE:        {[]statuspage.Part{statuspage.Sites}, statuspage.Away},
		nodev1.ServerService_SERVER_SERVICE_WEB_SERVER:  {[]statuspage.Part{statuspage.Sites}, statuspage.Trouble},
		nodev1.ServerService_SERVER_SERVICE_MARIADB:     {[]statuspage.Part{statuspage.Sites, statuspage.Databases}, statuspage.Trouble},
		nodev1.ServerService_SERVER_SERVICE_POSTGRESQL:  {[]statuspage.Part{statuspage.Databases}, statuspage.Trouble},
		nodev1.ServerService_SERVER_SERVICE_NAME_SERVER: {[]statuspage.Part{statuspage.DNS}, statuspage.Trouble},
		nodev1.ServerService_SERVER_SERVICE_MAIL_SERVER: {[]statuspage.Part{statuspage.Email}, statuspage.Away},
		nodev1.ServerService_SERVER_SERVICE_MAILBOXES:   {[]statuspage.Part{statuspage.Email}, statuspage.Trouble},
		nodev1.ServerService_SERVER_SERVICE_SPAM_FILTER: {[]statuspage.Part{statuspage.Email}, statuspage.Trouble},
	}
	// partOf is what a server has if a service is there.
	partOf = map[nodev1.ServerService]statuspage.Part{
		nodev1.ServerService_SERVER_SERVICE_EDGE: statuspage.Sites, nodev1.ServerService_SERVER_SERVICE_WEB_SERVER: statuspage.Sites,
		nodev1.ServerService_SERVER_SERVICE_MARIADB: statuspage.Databases, nodev1.ServerService_SERVER_SERVICE_POSTGRESQL: statuspage.Databases,
		nodev1.ServerService_SERVER_SERVICE_MAIL_SERVER: statuspage.Email, nodev1.ServerService_SERVER_SERVICE_MAILBOXES: statuspage.Email,
		nodev1.ServerService_SERVER_SERVICE_NAME_SERVER: statuspage.DNS,
	}
)

// statusServer is a server with what runs on it.
type statusServer struct {
	db.ListStatusServersRow
	// shownAs is what it is called on the page: a host name says more than visitors have to know.
	shownAs string
	parts   []statuspage.Part
	// panel says that the control plane is there, and names that it has a name server.
	panel, names bool
}

// statusServers returns the servers in the order in which they joined.
func statusServers(ctx context.Context, q *db.Queries) ([]statusServer, error) {
	rows, err := q.ListStatusServers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]statusServer, len(rows))
	for i, r := range rows {
		s := statusServer{ListStatusServersRow: r, shownAs: r.Name, panel: slices.Contains(r.Roles, "control")}
		if s.shownAs == "" && len(rows) > 1 {
			s.shownAs = "Server " + strconv.Itoa(i+1)
		}
		var runs []struct {
			Service nodev1.ServerService `json:"service"`
		}
		if err := json.Unmarshal(r.Services, &runs); err != nil {
			return nil, fmt.Errorf("read the services of a server: %w", err)
		}
		for _, v := range runs {
			part, ok := partOf[v.Service]
			switch {
			case part == statuspage.DNS:
				s.names = true
			case ok && !slices.Contains(s.parts, part):
				s.parts = append(s.parts, part)
			}
		}
		// In the order of the page, whatever the agent says first.
		slices.SortFunc(s.parts, func(a, b statuspage.Part) int {
			return slices.Index(statuspage.Parts, a) - slices.Index(statuspage.Parts, b)
		})
		out[i] = s
	}
	return out, nil
}

// commonParts are those that are one for all servers.
func commonParts(servers []statusServer) []statuspage.Part {
	out := []statuspage.Part{statuspage.Panel}
	if slices.ContainsFunc(servers, func(s statusServer) bool { return s.names }) {
		out = append(out, statuspage.DNS)
	}
	return out
}

// whole is what is gone if a whole server is. Without the control plane, its own server is not here to
// ask.
func (s statusServer) whole(all []statusServer) trouble {
	out := trouble{slices.Clone(s.parts), statuspage.Away}
	// The others still know the domains. That is trouble, and no more, but one entry has one state.
	if s.names && !slices.ContainsFunc(all, func(o statusServer) bool { return o.names && o.ID != s.ID }) {
		out.parts = append(out.parts, statuspage.DNS)
	}
	if s.panel {
		out.parts = append(out.parts, statuspage.Panel)
	}
	return out
}

// partNames are the parts as the database has them, in the order of the page.
func partNames(parts []statuspage.Part) []string {
	var out []string
	for _, p := range statuspage.Parts {
		if slices.Contains(parts, p) {
			out = append(out, string(p))
		}
	}
	return out
}

// lookForStatus writes down what is wrong and what is over, so that it stands on the page.
func (s *Service) lookForStatus(ctx context.Context) error {
	return s.store.Tx(ctx, func(q *db.Queries) error {
		now := s.cfg.Now()
		set, err := q.LockStatusSettings(ctx)
		if err != nil {
			return err
		}
		if err := q.SetStatusLooked(ctx, now); err != nil {
			return err
		}
		if err := q.DeleteOldStatusEntries(ctx, now.Add(-statuspage.Kept)); err != nil {
			return err
		}
		servers, err := statusServers(ctx, q)
		if err != nil {
			return err
		}
		if set.Shown && set.LookedAt != nil && now.Sub(*set.LookedAt) >= absent {
			if err := s.wasAway(ctx, q, servers, *set.LookedAt, now, set.ByItself); err != nil {
				return err
			}
		}
		entries, err := q.ListStatusEntries(ctx, now.Add(-noticed))
		if err != nil {
			return err
		}
		alerts, err := q.AlertsForStatus(ctx)
		if err != nil {
			return err
		}
		for _, a := range alerts {
			if a.EntryID != nil {
				if a.EndedAt != nil {
					if err := q.EndStatusEntry(ctx, db.EndStatusEntryParams{ID: *a.EntryID, At: *a.EndedAt}); err != nil {
						return err
					}
				}
				continue
			}
			i := slices.IndexFunc(servers, func(s statusServer) bool { return s.ID == a.NodeID })
			if !set.Shown || i < 0 {
				continue
			}
			wrong := servers[i].whole(servers)
			if a.Kind == "service" {
				n, _ := strconv.Atoi(a.Subject)
				wrong = ofService[nodev1.ServerService(n)] //nolint:gosec // one that is not there has no parts
			}
			began, during := a.BeganAt.Add(-noticed), false
			for _, e := range entries {
				if !e.Work || e.NodeID != nil && *e.NodeID != a.NodeID || !coversAll(e.Parts, wrong.parts) {
					continue
				}
				if !e.BeganAt.After(now) && e.EndsAt.After(now) {
					during = true // it is part of the work
				}
				if !e.EndsAt.After(now) && e.EndsAt.After(began) {
					began = *e.EndsAt
				}
			}
			if during || len(wrong.parts) == 0 {
				continue
			}
			if _, err := q.AddStatusEntry(ctx, db.AddStatusEntryParams{
				NodeID: &a.NodeID, Parts: partNames(wrong.parts), State: stateWords[wrong.state], BeganAt: began, Found: true, AlertID: &a.ID, Shown: set.ByItself, Now: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func coversAll(has []string, wants []statuspage.Part) bool {
	return !slices.ContainsFunc(wants, func(p statuspage.Part) bool { return !slices.Contains(has, string(p)) })
}

// wasAway writes down that the control plane was gone. If its server has started since, all of the
// server was.
func (s *Service) wasAway(ctx context.Context, q *db.Queries, servers []statusServer, since, now time.Time, shown bool) error {
	wrong, node := trouble{[]statuspage.Part{statuspage.Panel}, statuspage.Away}, (*uuid.UUID)(nil)
	if i := slices.IndexFunc(servers, func(s statusServer) bool { return s.panel }); i >= 0 {
		node = &servers[i].ID
		if started := s.cfg.Started(); started.After(since) {
			wrong = servers[i].whole(servers)
		}
	}
	_, err := q.AddStatusEntry(ctx, db.AddStatusEntryParams{
		NodeID: node, Parts: partNames(wrong.parts), State: stateWords[wrong.state], BeganAt: since, EndsAt: &now, Found: true, Shown: shown, Now: now,
	})
	return err
}

// startedAt is when this machine started, or the zero time if it does not say.
func startedAt() time.Time {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}
	}
	first, _, _ := strings.Cut(string(raw), " ")
	up, err := strconv.ParseFloat(strings.TrimSpace(first), 64)
	if err != nil {
		return time.Time{}
	}
	return time.Now().Add(-time.Duration(up * float64(time.Second)))
}

// known is what the page is made of.
type knownStatus struct {
	settings db.StatusSetting
	servers  []statusServer
	entries  []db.StatusEntry
	words    map[uuid.UUID][]statuspage.Words
}

func readStatus(ctx context.Context, q *db.Queries, now time.Time) (knownStatus, error) {
	k := knownStatus{words: map[uuid.UUID][]statuspage.Words{}}
	var err error
	if k.settings, err = q.GetStatusSettings(ctx); err != nil {
		return k, err
	}
	if k.servers, err = statusServers(ctx, q); err != nil {
		return k, err
	}
	since := now.Add(-statuspage.Kept)
	if k.entries, err = q.ListStatusEntries(ctx, since); err != nil {
		return k, err
	}
	words, err := q.ListStatusWords(ctx, since)
	for _, w := range words {
		text := map[string]string{}
		for language, t := range map[string]string{"en": w.English, "de": w.German} {
			if t != "" {
				text[language] = t
			}
		}
		k.words[w.EntryID] = append(k.words[w.EntryID], statuspage.Words{At: w.At, Text: text})
	}
	return k, err
}

// public says whether visitors see an entry.
func public(e db.StatusEntry) bool { return e.Shown && !e.FalseAlarm }

func (k knownStatus) entryOf(e db.StatusEntry) statuspage.Entry {
	out := statuspage.Entry{ID: e.ID, Work: e.Work, State: statuspage.Trouble, Began: e.BeganAt, Words: k.words[e.ID]}
	if e.State == "away" {
		out.State = statuspage.Away
	}
	if e.NodeID != nil {
		out.Server = *e.NodeID
	}
	if e.EndsAt != nil {
		out.Ends = *e.EndsAt
	}
	for _, p := range e.Parts {
		out.Parts = append(out.Parts, statuspage.Part(p))
	}
	return out
}

// page is what visitors see.
func (s *Service) statusPage(ctx context.Context, q *db.Queries, k knownStatus) (statuspage.Page, error) {
	host, err := s.cfg.Host(ctx, q, uuid.Nil)
	if err != nil {
		return statuspage.Page{}, err
	}
	watched, err := isWatched(ctx, q)
	if err != nil {
		return statuspage.Page{}, err
	}
	colour := ""
	if s.cfg.Brands != nil {
		at, err := s.cfg.Brands.Get(ctx, q, brands.Here(ctx).ID)
		if err != nil {
			return statuspage.Page{}, err
		}
		colour = at.Color
	}
	p := statuspage.Page{Watched: watched, Host: host.Name, Colour: colour, Panel: brands.Address(ctx, s.cfg.PublicURL), Language: readsAs(host.Language), Common: commonParts(k.servers)}
	for _, v := range k.servers {
		p.Servers = append(p.Servers, statuspage.Server{ID: v.ID, Name: v.shownAs, Parts: v.parts, Since: v.EnrolledAt})
	}
	for _, e := range k.entries {
		if public(e) {
			p.Entries = append(p.Entries, k.entryOf(e))
		}
	}
	return p, nil
}

// isWatched says whether a watchdog elsewhere hears from this server, and so has somebody woken once it
// does not (ADR-0029).
func isWatched(ctx context.Context, q *db.Queries) (bool, error) {
	address, err := setup.WatchdogURL(ctx, q)
	if err != nil || address == "" {
		return false, err
	}
	w, err := q.GetWatchdogStatus(ctx)
	if store.IsNotFound(err) {
		return false, nil
	}
	return w.CalledAt != nil, err
}

// servedStatus is the page as visitors get it on the panel's address. When something does not work, many
// ask at once, and it is made only once in a few seconds.
type servedStatus struct {
	mu sync.Mutex
	of map[uuid.UUID]servedPage // by brand
}

type servedPage struct {
	at    time.Time
	shown bool
	files statusFiles
}

// forget has the page made anew for the next one who asks.
func (v *servedStatus) forget() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.of = nil
}

// servedFiles returns the page as it was a few seconds ago at most, and whether there is one.
func (s *Service) servedFiles(ctx context.Context, now time.Time) (statusFiles, bool, error) {
	v := &s.served
	v.mu.Lock()
	defer v.mu.Unlock()
	brand := brands.Here(ctx).ID
	if was, ok := v.of[brand]; ok {
		if since := now.Sub(was.at); since >= 0 && since < servedFor {
			return was.files, was.shown, nil
		}
	}
	q := s.store.Queries()
	k, err := readStatus(ctx, q, now)
	if err != nil {
		return statusFiles{}, false, err
	}
	var f statusFiles
	if k.settings.Shown {
		if f, err = s.filesOf(ctx, q, k, ownStatusURL(brands.Address(ctx, s.cfg.PublicURL)), now); err != nil {
			return f, false, err
		}
	}
	if v.of == nil {
		v.of = map[uuid.UUID]servedPage{}
	}
	v.of[brand] = servedPage{now, k.settings.Shown, f}
	return f, k.settings.Shown, nil
}

// serveStatus serves the page and the files beside it.
func (s *Service) serveStatus(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !slices.Contains([]string{"", statuspage.StateFile, statuspage.FeedFile}, file) {
		http.NotFound(w, r)
		return
	}
	now := s.cfg.Now()
	// Whoever goes away does not take the page from those who wait for the same one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), servedTime)
	defer cancel()
	f, shown, err := s.servedFiles(ctx, now)
	if err != nil {
		s.log.ErrorContext(ctx, "could not serve the status page", "error", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	if !shown {
		http.NotFound(w, r)
		return
	}
	h, out := w.Header(), f.html
	h.Set("Content-Security-Policy", f.policy+"; frame-ancestors 'none'")
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	switch file {
	case statuspage.StateFile:
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-store")
		out = statuspage.StateJSON(f.version, now)
	case statuspage.FeedFile:
		h.Set("Content-Type", "application/atom+xml; charset=utf-8")
		out = f.feed
	}
	_, _ = w.Write(out) // whoever asked has gone
}

// workWords are the letters about planned work.
var workWords = map[string]struct{ subject, again, off, on, about, how, gone string }{
	"en": {
		"Planned work on %s", "Changed: planned work on %s", "There is no work on %s",
		"We work on the server that has your projects, from %s to %s.", "This may not work meanwhile, or not all the time: %s.",
		"How things are: ", "The work on the server that has your projects, planned from %s to %s, does not take place.",
	},
	"de": {
		"Geplante Arbeiten am %s", "Geändert: geplante Arbeiten am %s", "Keine Arbeiten am %s",
		"Wir arbeiten an dem Server mit Ihren Projekten, von %s bis %s.", "Das geht in dieser Zeit nicht oder nicht immer: %s.",
		"So steht es: ", "Die Arbeiten an dem Server mit Ihren Projekten, geplant von %s bis %s, finden nicht statt.",
	},
}

// dayIn and clockIn are a time for people in a letter.
func dayIn(t time.Time, language string) string {
	if language == "de" {
		return fmt.Sprintf("%d. %s %d", t.Day(), germanMonths[t.Month()-1], t.Year())
	}
	return t.Format("2 January 2006")
}

func clockIn(t time.Time, language string) string {
	return dayIn(t, language) + ", " + t.Format("15:04 MST")
}

var germanMonths = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}

// workLetter is what customers get about work, in each language, with where the status page is if there is
// one. If off is set, it does not take place.
func workLetter(e db.StatusEntry, words db.StatusWord, zone *time.Location, page string, off bool) []letter {
	var out []letter
	for _, language := range []string{"en", "de"} {
		w := workWords[language]
		began, ends := clockIn(e.BeganAt.In(zone), language), clockIn(e.EndsAt.In(zone), language)
		title, on := w.subject, []string{fmt.Sprintf(w.on, began, ends)}
		if e.Again {
			title = w.again
		}
		if off {
			title, on = w.off, []string{fmt.Sprintf(w.gone, began, ends)}
		} else {
			var parts []string
			for _, p := range e.Parts {
				parts = append(parts, statuspage.PartName(statuspage.Part(p), language))
			}
			said := words.English
			if language == "de" && words.German != "" || said == "" {
				said = words.German
			}
			on = append(on, fmt.Sprintf(w.about, strings.Join(parts, ", ")), said)
			if page != "" {
				on = append(on, w.how+page)
			}
		}
		out = append(out, letter{language, fmt.Sprintf(title, dayIn(e.BeganAt.In(zone), language)), strings.Join(on, "\n\n")})
	}
	return out
}

// tellOfWork writes to the customers on the servers that work is about.
func (s *Service) tellOfWork(ctx context.Context, tx pgx.Tx, q *db.Queries, e db.StatusEntry, off bool) (int32, error) {
	page, err := StatusURL(ctx, q, s.cfg.PublicURL)
	if err != nil {
		return 0, err
	}
	words, err := q.FirstStatusWords(ctx, e.ID)
	if err != nil {
		return 0, err
	}
	var nodes []uuid.UUID
	if e.NodeID != nil {
		nodes = []uuid.UUID{*e.NodeID}
	} else {
		servers, err := q.ListStatusServers(ctx)
		if err != nil {
			return 0, err
		}
		for _, v := range servers {
			nodes = append(nodes, v.ID)
		}
	}
	zone, err := s.cfg.Zone(ctx, q)
	if err != nil {
		return 0, err
	}
	return s.tellCustomers(ctx, tx, q, nodes, []uuid.UUID{}, workLetter(e, words, zone, page, off), page)
}

// emailWork tells of all work that is due.
func (s *Service) emailWork(ctx context.Context) error {
	for more := true; more; {
		err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			now := s.cfg.Now()
			e, err := q.NextWorkToTell(ctx, db.NextWorkToTellParams{Now: now, Until: now.Add(tellBefore)})
			if store.IsNotFound(err) {
				more = false
				return nil
			}
			if err != nil {
				return err
			}
			if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
				more = false // perhaps there is a relay again before it begins
				return err
			}
			told, err := s.tellOfWork(ctx, tx, q, e, false)
			if err != nil {
				return err
			}
			if err := q.SetWorkTold(ctx, db.SetWorkToldParams{ID: e.ID, Now: now, Customers: told}); err != nil {
				return err
			}
			_, err = audit.Append(ctx, q, now, audit.Event{
				Action: audit.ActionStatusEmailed, TargetType: "status_entry", TargetID: e.ID.String(), Details: map[string]string{"customers": strconv.Itoa(int(told))},
			})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// RunStatus keeps the page right, until ctx is done.
func (s *Service) RunStatus(ctx context.Context) {
	tick := time.NewTicker(statusEvery)
	defer tick.Stop()
	for {
		for what, do := range map[string]func(context.Context) error{"look how the servers are": s.lookForStatus, "tell of planned work": s.emailWork} {
			if err := do(ctx); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "could not "+what, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.planned:
		case <-tick.C:
		}
	}
}

var errNoEntry = connect.NewError(connect.CodeNotFound, "somebody has deleted this")
