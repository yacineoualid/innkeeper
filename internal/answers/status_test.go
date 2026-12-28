// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/statuspage"
)

const (
	sites     = answersv1.StatusPart_STATUS_PART_SITES
	mail      = answersv1.StatusPart_STATUS_PART_EMAIL
	databases = answersv1.StatusPart_STATUS_PART_DATABASES
	panel     = answersv1.StatusPart_STATUS_PART_PANEL
	names     = answersv1.StatusPart_STATUS_PART_NAME_SERVERS
	away      = answersv1.StatusState_STATUS_STATE_AWAY
	troubled  = answersv1.StatusState_STATUS_STATE_TROUBLE
)

// runs makes a server on which some services ran at last.
func (h *harness) runs(name string, roles string, services ...int) uuid.UUID {
	h.t.Helper()
	h.now = h.now.Add(time.Second) // in the order of the calls
	id := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), $1, $2, $3, $1, now(), '{}') RETURNING id`, name, roles, h.now)
	var all []string
	for _, s := range services {
		all = append(all, fmt.Sprintf(`{"service": %d, "running": true}`, s))
	}
	h.exec(`INSERT INTO server_samples (node_id, minutes, at, seconds, cpu, cpu_waiting, cpu_stolen, load, memory_used, memory_total, swap_used, swap_total, disk_read, disk_written, network_received, network_sent, memory_kills, disks, services)
		VALUES ($1, 1, $2, 60, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, '[]', $3)`, id, h.now, "["+strings.Join(all, ",")+"]")
	return id
}

func (h *harness) alert(kind, subject string, node uuid.UUID) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO alerts (kind, subject, node_id, grave, summary, began_at) VALUES ($1, $2, $3, true, 'secret.host.example', $4) RETURNING id`, kind, subject, node, h.now)
}

func (h *harness) ends(alert uuid.UUID) {
	h.t.Helper()
	h.exec(`UPDATE alerts SET ended_at = $2 WHERE id = $1`, alert, h.now)
}

func (h *harness) shows(byItself bool, names map[string]string) {
	h.t.Helper()
	_, err := h.s.SaveStatusSettings(h.ben, &answersv1.SaveStatusSettingsRequest{Shown: true, ByItself: byItself, Names: names})
	h.ok(err)
}

func (h *harness) looks() {
	h.t.Helper()
	h.ok(h.s.lookForStatus(h.t.Context()))
}

// status is what stands on the page now, for somebody. A star is at what concerns them.
func (h *harness) status(ctx context.Context) string {
	h.t.Helper()
	res, err := h.s.ReadStatus(ctx, nil)
	h.ok(err)
	if res.GetShown() && !res.GetNow().AsTime().Equal(h.now) {
		h.t.Errorf("it says that it is %v, at %v", res.GetNow().AsTime(), h.now)
	}
	var out []string
	for _, e := range res.GetEntries() {
		out = append(out, h.inShort(e))
	}
	return strings.Join(out, " | ")
}

func (h *harness) inShort(e *answersv1.StatusEntry) string {
	var parts []string
	for _, p := range e.GetParts() {
		parts = append(parts, strings.ToLower(strings.TrimPrefix(p.String(), "STATUS_PART_")))
	}
	text := e.GetServer() + " " + strings.Join(parts, ",") + " " + strings.ToLower(strings.TrimPrefix(e.GetState().String(), "STATUS_STATE_"))
	if e.GetWork() {
		text += " work"
	}
	text += " " + e.GetBeganAt().AsTime().Sub(h.now).String()
	if e.GetEndsAt() != nil {
		text += ".." + e.GetEndsAt().AsTime().Sub(h.now).String()
	}
	for _, w := range e.GetWords() {
		for _, t := range w.GetTexts() {
			text += " " + t.GetLanguage() + ":" + t.GetText()
		}
	}
	if e.GetConcernsYou() {
		text += "*"
	}
	return strings.TrimSpace(text)
}

func (h *harness) desk() *answersv1.ReadStatusDeskResponse {
	h.t.Helper()
	res, err := h.s.ReadStatusDesk(h.ben, nil)
	h.ok(err)
	if !res.GetNow().AsTime().Equal(h.now) {
		h.t.Errorf("the desk says that it is %v, at %v", res.GetNow().AsTime(), h.now)
	}
	return res
}

func (h *harness) file(path string) *httptest.ResponseRecorder {
	h.t.Helper()
	mux := http.NewServeMux()
	for pattern, handler := range h.s.Routes() {
		mux.Handle(pattern, handler)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequestWithContext(h.t.Context(), http.MethodGet, path, nil))
	return w
}

// TestStatusByItself: what Innkeeper finds stands on the page, as visitors see it, until it is over.
func TestStatusByItself(t *testing.T) {
	h := newHarness(t)
	main := h.runs("main.host.example", "{web,control}", 1, 2, 3, 4, 5, 6, 7, 8, 9)
	other := h.runs("other.host.example", "{web}", 1, 2)
	broken := h.alert("service", "1", main)
	h.looks()
	if n := h.count(`SELECT count(*) FROM status_entries`); n != 0 {
		t.Fatalf("there is no page, and %d entries", n)
	}
	h.shows(true, map[string]string{other.String(): "Munich"})
	h.now = h.now.Add(time.Minute)
	h.looks()
	h.looks()
	// It began before there was an alert.
	if got := h.status(t.Context()); got != "Server 1 sites away -6m0s" {
		t.Errorf("the edge is down, and it says %q", got)
	}
	h.now = h.now.Add(time.Minute)
	h.ends(broken)
	h.now = h.now.Add(time.Minute)
	h.looks()
	if got := h.status(t.Context()); got != "" {
		t.Errorf("it is over, and it says %q", got)
	}
	if got := h.inShort(h.desk().GetEntries()[0].GetEntry()); got != "Server 1 sites away -8m0s..-1m0s" {
		t.Errorf("it was %q", got)
	}

	// Each service is what others notice of it.
	for subject, want := range map[string]string{
		"2": "sites trouble", "3": "sites,databases trouble", "4": "databases trouble", "5": "name_servers trouble", "6": "email away", "7": "email trouble", "8": "email trouble", "9": "", "77": "", "x": "",
	} {
		a := h.alert("service", subject, main)
		h.looks()
		if want != "" {
			want = "Server 1 " + want + " -5m0s"
		}
		if got := h.status(t.Context()); got != want {
			t.Errorf("without the service %s it says %q, want %q", subject, got, want)
		}
		h.ends(a)
		h.looks()
	}
	// The other kinds of alerts are nobody's business.
	for _, kind := range []string{"disk", "site", "certificate"} {
		h.alert(kind, "x", main)
	}
	h.looks()
	if got := h.status(t.Context()); got != "" {
		t.Errorf("it says %q", got)
	}
	// Whole servers: only the first one has a name server, and the panel.
	a, b := h.alert("server", "", main), h.alert("server", "", other)
	h.looks()
	got := strings.Split(h.status(t.Context()), " | ")
	slices.Sort(got)
	if !slices.Equal(got, []string{"Munich sites away -5m0s", "Server 1 sites,email,databases,panel,name_servers away -5m0s"}) {
		t.Errorf("both are away, and it says %q", got)
	}
	h.ends(a)
	h.ends(b)
	h.looks()
	if n := h.count(`SELECT count(*) FROM status_entries WHERE ends_at IS NULL`); n != 0 {
		t.Errorf("%d go on", n)
	}

	// What was goes with the time.
	h.now = h.now.Add(statuspage.Kept + time.Minute)
	h.exec(`UPDATE status_settings SET looked_at = $1`, h.now)
	h.looks()
	if n := h.count(`SELECT count(*) FROM status_entries`); n != 0 {
		t.Errorf("%d are there for ever", n)
	}
}

// TestStatusOfOurselves: if the control plane was gone, nobody wrote that down.
func TestStatusOfOurselves(t *testing.T) {
	h := newHarness(t)
	h.runs("main", "{web,control}", 1, 6)
	h.shows(true, nil)
	h.looks()
	h.now = h.now.Add(4 * time.Minute)
	h.looks()
	if n := h.count(`SELECT count(*) FROM status_entries`); n != 0 {
		t.Errorf("after an update there are %d", n)
	}
	h.started = h.now.Add(-time.Hour)
	h.now = h.now.Add(10 * time.Minute)
	h.looks()
	last := func() string {
		t.Helper()
		return h.inShort(h.desk().GetEntries()[0].GetEntry())
	}
	// Its sites may well have been there. With one server, it has no name.
	if got := last(); got != "panel away -10m0s..0s" {
		t.Errorf("the control plane was away: %q", got)
	}
	h.now = h.now.Add(20 * time.Minute)
	h.started = h.now.Add(-time.Minute)
	h.looks()
	if got := last(); got != "sites,email,panel away -20m0s..0s" {
		t.Errorf("the server was away: %q", got)
	}
	if s := startedAt(); s.After(time.Now()) || time.Since(s) > 1000*24*time.Hour {
		t.Errorf("this machine started at %s", s)
	}
}

// TestStatusJudged: the staff have the last word about what Innkeeper found.
func TestStatusJudged(t *testing.T) {
	h := newHarness(t)
	main := h.runs("main", "{web,control}", 1, 6)
	h.shows(false, nil)
	h.alert("service", "6", main)
	h.looks()
	if got := h.status(t.Context()); got != "" {
		t.Errorf("nobody has said that it is so, and it says %q", got)
	}
	found := h.desk().GetEntries()[0]
	if !found.GetFound() || found.GetShown() || found.GetFalseAlarm() {
		t.Errorf("the staff see %v", found)
	}
	judge := func(shown, falseAlarm bool) {
		t.Helper()
		_, err := h.s.JudgeFault(h.ben, &answersv1.JudgeFaultRequest{Id: found.GetEntry().GetId(), Shown: shown, FalseAlarm: falseAlarm})
		h.ok(err)
	}
	judge(true, false)
	if got := h.status(t.Context()); got != "email away -5m0s" {
		t.Errorf("shown: %q", got)
	}
	judge(true, true)
	h.looks()
	if got := h.status(t.Context()); got != "" {
		t.Errorf("a false alarm: %q", got)
	}
	_, err := h.s.DeleteStatusEntry(h.ben, &answersv1.DeleteStatusEntryRequest{Id: found.GetEntry().GetId()})
	h.refuses("deleting it", err, connect.CodeInvalidArgument, "false alarm")
	// What it is about can be corrected, and it is still the same one.
	judge(true, false)
	_, err = h.s.SaveFault(h.ben, &answersv1.SaveFaultRequest{Id: found.GetEntry().GetId(), Parts: []answersv1.StatusPart{sites, mail}, State: troubled})
	h.ok(err)
	h.looks()
	if got := h.status(t.Context()); got != "sites,email trouble -5m0s" {
		t.Errorf("corrected: %q", got)
	}
}

// TestStatusBySomebody: the staff write down a fault, say what they do, and that it is over.
func TestStatusBySomebody(t *testing.T) {
	h := newHarness(t)
	main, other := h.runs("main", "{web,control}", 1, 6), h.runs("other", "{web}", 1)
	h.shows(true, nil)
	tulips := h.customer("Tulips")
	h.exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')`, h.userOf(h.olga), tulips)
	h.project("shop", other, &tulips)

	add := func(req *answersv1.SaveFaultRequest) string {
		t.Helper()
		res, err := h.s.SaveFault(h.ben, req)
		h.ok(err)
		return res.GetId()
	}
	first := add(&answersv1.SaveFaultRequest{ServerId: main.String(), Parts: []answersv1.StatusPart{mail}, State: troubled, BeganAt: timestamppb.New(h.now.Add(-time.Hour)), Texts: []*answersv1.StatusText{{Language: "de", Text: "Wir sehen nach."}}})
	h.now = h.now.Add(time.Minute)
	all := add(&answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{panel, sites}, State: away})
	say := func(id string, over bool, texts ...*answersv1.StatusText) error {
		_, err := h.s.SayOnStatus(h.ben, &answersv1.SayOnStatusRequest{Id: id, Texts: texts, Over: over})
		return err
	}
	h.now = h.now.Add(time.Minute)
	h.ok(say(first, false, &answersv1.StatusText{Language: "en", Text: "A disk."}, &answersv1.StatusText{Language: "de", Text: "Eine Platte."}))
	want := "sites,panel away -1m0s | Server 1 email trouble -1h2m0s de:Wir sehen nach. en:A disk. de:Eine Platte."
	if got := h.status(t.Context()); got != want {
		t.Errorf("a stranger reads %q", got)
	}
	// What is on the other server does not concern her, and what is on all does.
	if got := h.status(h.olga); got != strings.Replace(want, "-1m0s", "-1m0s*", 1) {
		t.Errorf("a customer reads %q", got)
	}
	h.ok(say(first, true))
	h.ok(say(all, true, &answersv1.StatusText{Language: "en", Text: "Done."}))
	h.now = h.now.Add(time.Minute)
	h.ok(say(all, true, &answersv1.StatusText{Language: "en", Text: "Really."})) // it stays over since then
	if got := h.status(t.Context()); got != "" {
		t.Errorf("it is over, and it says %q", got)
	}
	_, err := h.s.DeleteStatusEntry(h.ben, &answersv1.DeleteStatusEntryRequest{Id: first})
	h.ok(err)
	if got := h.desk().GetEntries(); len(got) != 1 || h.inShort(got[0].GetEntry()) != "sites,panel away -2m0s..-1m0s en:Done. en:Really." {
		t.Errorf("there is %v", got)
	}

	for what, c := range map[string]struct {
		req   *answersv1.SaveFaultRequest
		words string
	}{
		"nothing":               {&answersv1.SaveFaultRequest{State: away}, "what does not work"},
		"no state":              {&answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{sites}}, "trouble or is away"},
		"what is not there":     {&answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{databases}, State: away}, "Databases"},
		"no name server":        {&answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{names}, State: away}, "Name servers"},
		"mail there":            {&answersv1.SaveFaultRequest{ServerId: other.String(), Parts: []answersv1.StatusPart{mail}, State: away}, "Email"},
		"no server":             {&answersv1.SaveFaultRequest{ServerId: uuid.NewString(), Parts: []answersv1.StatusPart{sites}, State: away}, "choose a server"},
		"what comes":            {&answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{sites}, State: away, BeganAt: timestamppb.New(h.now.Add(time.Hour))}, "plan work"},
		"another language":      {&answersv1.SaveFaultRequest{Parts: []answersv1.StatusPart{sites}, State: away, Texts: []*answersv1.StatusText{{Language: "fr", Text: "x"}}}, "each language"},
		"after it ended itself": {&answersv1.SaveFaultRequest{Id: all, Parts: []answersv1.StatusPart{sites}, State: away, BeganAt: timestamppb.New(h.now.Add(time.Second))}, "plan work"},
	} {
		_, err := h.s.SaveFault(h.ben, c.req)
		h.refuses(what, err, connect.CodeInvalidArgument, c.words)
	}
	h.now = h.now.Add(time.Hour)
	_, err = h.s.SaveFault(h.ben, &answersv1.SaveFaultRequest{Id: all, Parts: []answersv1.StatusPart{sites}, State: away, BeganAt: timestamppb.New(h.now.Add(-30 * time.Minute))})
	h.refuses("after its end", err, connect.CodeInvalidArgument, "before it ended")
	h.refuses("no words", say(all, false), connect.CodeInvalidArgument, "write a text")
	for _, id := range []string{first, "x"} {
		h.refuses("one that is gone", say(id, true), connect.CodeNotFound, "deleted")
		_, err := h.s.SaveFault(h.ben, &answersv1.SaveFaultRequest{Id: id, Parts: []answersv1.StatusPart{sites}, State: away})
		h.refuses("one that is gone", err, connect.CodeNotFound, "deleted")
	}
	for action, want := range map[string]int{"answers.status_saved": 2, "answers.status_said": 4, "answers.status_deleted": 1, "answers.status_settings_saved": 1} {
		if n := h.count(`SELECT count(*) FROM audit_events WHERE action = $1`, action); n != want {
			t.Errorf("%d entries for %s, want %d", n, action, want)
		}
	}
}

func (h *harness) work(server string, from, until time.Duration, more ...func(*answersv1.SaveWorkRequest)) (string, error) {
	req := &answersv1.SaveWorkRequest{
		ServerId: server, Parts: []answersv1.StatusPart{sites}, BeginsAt: timestamppb.New(h.now.Add(from)), EndsAt: timestamppb.New(h.now.Add(until)),
		Texts: []*answersv1.StatusText{{Language: "en", Text: "New disks."}, {Language: "de", Text: "Neue Platten."}},
	}
	for _, m := range more {
		m(req)
	}
	res, err := h.s.SaveWork(h.ben, req)
	return res.GetId(), err
}

// TestPlannedWork: it stands there a week before, and what fails meanwhile is part of it.
func TestPlannedWork(t *testing.T) {
	h := newHarness(t)
	main, other := h.runs("main", "{web,control}", 1, 6), h.runs("other", "{web}", 1)
	h.shows(true, nil)
	id, err := h.work(main.String(), 8*24*time.Hour, 8*24*time.Hour+time.Hour)
	h.ok(err)
	if got := h.status(t.Context()); got != "" {
		t.Errorf("more than a week before it says %q", got)
	}
	h.now = h.now.Add(24 * time.Hour)
	if got := h.status(t.Context()); got != "Server 1 sites away work 168h0m0s..169h0m0s en:New disks. de:Neue Platten." {
		t.Errorf("a week before it says %q", got)
	}
	h.refuses("ending it before", func() error {
		_, err := h.s.SayOnStatus(h.ben, &answersv1.SayOnStatusRequest{Id: id, Over: true})
		return err
	}(), connect.CodeInvalidArgument, "has not begun")

	look := func() {
		t.Helper()
		h.exec(`UPDATE status_settings SET looked_at = $1`, h.now)
		h.looks()
	}
	h.now = h.now.Add(7*24*time.Hour + 10*time.Minute)
	here, there := h.alert("service", "1", main), h.alert("service", "1", other)
	post := h.alert("service", "6", main)
	look()
	got := strings.Split(h.status(t.Context()), " | ")
	slices.Sort(got)
	if !slices.Equal(got, []string{"Server 1 email away -5m0s", "Server 1 sites away work -10m0s..50m0s en:New disks. de:Neue Platten.", "Server 2 sites away -5m0s"}) {
		t.Errorf("while somebody works there it says %q", got)
	}
	// What lasts longer than the work is a fault from its end on.
	h.now = h.now.Add(51 * time.Minute)
	h.ends(there)
	h.ends(post)
	look()
	if got := h.status(t.Context()); got != "Server 1 sites away -1m0s" {
		t.Errorf("after the work it says %q", got)
	}
	h.ends(here)
	look()

	for what, c := range map[string]struct {
		from, until time.Duration
		more        func(*answersv1.SaveWorkRequest)
		words       string
	}{
		"no end":      {time.Hour, time.Hour, nil, "after it begins"},
		"over":        {-2 * time.Hour, -time.Hour, nil, "over already"},
		"for ever":    {time.Hour, 15 * 24 * time.Hour, nil, "14 days"},
		"no words":    {time.Hour, 2 * time.Hour, func(r *answersv1.SaveWorkRequest) { r.Texts = nil }, "say what you do"},
		"no time":     {time.Hour, 2 * time.Hour, func(r *answersv1.SaveWorkRequest) { r.EndsAt = nil }, "from when"},
		"no part":     {time.Hour, 2 * time.Hour, func(r *answersv1.SaveWorkRequest) { r.Parts = nil }, "what does not work"},
		"mail there":  {time.Hour, 2 * time.Hour, func(r *answersv1.SaveWorkRequest) { r.Parts = []answersv1.StatusPart{mail} }, "Email"},
		"two English": {time.Hour, 2 * time.Hour, func(r *answersv1.SaveWorkRequest) { r.Texts[1].Language = "en" }, "each language"},
	} {
		_, err := h.work(other.String(), c.from, c.until, func(r *answersv1.SaveWorkRequest) {
			if c.more != nil {
				c.more(r)
			}
		})
		h.refuses(what, err, connect.CodeInvalidArgument, c.words)
	}
	// Work is no fault, and a fault no work.
	_, err = h.s.SaveFault(h.ben, &answersv1.SaveFaultRequest{Id: id, Parts: []answersv1.StatusPart{sites}, State: away})
	h.refuses("work as a fault", err, connect.CodeNotFound, "deleted")
	_, err = h.s.JudgeFault(h.ben, &answersv1.JudgeFaultRequest{Id: id, FalseAlarm: true})
	h.refuses("a false alarm about work", err, connect.CodeInvalidArgument, "delete it")
	fault := h.desk().GetEntries()[0].GetEntry().GetId()
	_, err = h.work("", time.Hour, 2*time.Hour, func(r *answersv1.SaveWorkRequest) { r.Id = fault })
	h.refuses("a fault as work", err, connect.CodeNotFound, "deleted")
}

// TestLettersAboutWork: they go out a week before, again if something changes, and if it falls through.
func TestLettersAboutWork(t *testing.T) {
	h := newHarness(t)
	h.now = time.Date(2027, 3, 1, 23, 30, 0, 0, time.UTC)
	main, other := h.runs("main", "{web,control}", 1), h.runs("other", "{web}", 1)
	h.now = time.Date(2027, 3, 1, 23, 30, 0, 0, time.UTC)
	anna, bernd := h.customer("Anna"), h.customer("Bernd")
	h.project("a1", main, &anna)
	h.project("a2", other, &anna)
	h.project("b", other, &bernd)
	h.languages[bernd] = "de"
	h.shows(true, nil)
	tell := func() {
		t.Helper()
		h.ok(h.s.emailWork(t.Context()))
	}
	email := func(r *answersv1.SaveWorkRequest) { r.Email = true }
	id, err := h.work("", 10*24*time.Hour, 10*24*time.Hour+2*time.Hour, email, func(r *answersv1.SaveWorkRequest) { r.Parts = append(r.Parts, panel) })
	h.ok(err)
	_, err = h.work(main.String(), time.Hour, 2*time.Hour) // without a letter
	h.ok(err)
	tell()
	if len(h.told) != 0 {
		t.Fatalf("ten days before: %v", h.told)
	}
	h.now = h.now.Add(3 * 24 * time.Hour)
	h.noRelay = true
	tell()
	if len(h.told) != 0 {
		t.Fatalf("without a relay: %v", h.told)
	}
	h.noRelay = false
	tell()
	tell()
	english := "Planned work on 12 March 2027\nWe work on the server that has your projects, from 12 March 2027, 00:30 CET to 12 March 2027, 02:30 CET.\n\n" +
		"This may not work meanwhile, or not all the time: Websites, The panel.\n\nNew disks.\n\nHow things are: https://panel.example.com/status/\n"
	if got := h.told[anna]; len(got) != 1 || got[0] != english {
		t.Errorf("Anna got %q", got)
	}
	german := "Geplante Arbeiten am 12. März 2027\nWir arbeiten an dem Server mit Ihren Projekten, von 12. März 2027, 00:30 CET bis 12. März 2027, 02:30 CET.\n\n" +
		"Das geht in dieser Zeit nicht oder nicht immer: Websites, Das Panel.\n\nNeue Platten.\n\nSo steht es: https://panel.example.com/status/\n"
	if got := h.told[bernd]; len(got) != 1 || got[0] != german {
		t.Errorf("Bernd got %q", got)
	}
	found := func() *answersv1.DeskEntry {
		t.Helper()
		for _, e := range h.desk().GetEntries() {
			if e.GetEntry().GetId() == id {
				return e
			}
		}
		t.Fatal("it is gone")
		return nil
	}
	if e := found(); e.GetEmailedCustomers() != 2 || !e.GetEmailedAt().AsTime().Equal(h.now) {
		t.Errorf("the staff see %v", e)
	}
	change := func(again bool) {
		t.Helper()
		_, err := h.work("", 8*24*time.Hour, 8*24*time.Hour+time.Hour, func(r *answersv1.SaveWorkRequest) {
			r.Id, r.Again = id, again
			r.Texts = []*answersv1.StatusText{{Language: "de", Text: "Doch später."}}
		})
		h.ok(err)
	}
	change(false)
	h.now = h.now.Add(24 * time.Hour)
	tell()
	if len(h.told[anna]) != 1 {
		t.Errorf("a change alone sends a letter: %q", h.told[anna])
	}
	h.now = h.now.Add(-24 * time.Hour)
	change(true)
	h.now = h.now.Add(24 * time.Hour)
	tell()
	if got := h.told[anna]; len(got) != 2 || !strings.HasPrefix(got[1], "Changed: planned work on 13 March 2027\n") || !strings.Contains(got[1], "\n\nDoch später.\n\n") {
		t.Errorf("Anna got %q", got)
	}
	if got := h.told[bernd]; len(got) != 2 || !strings.HasPrefix(got[1], "Geändert: geplante Arbeiten am 13. März 2027\n") {
		t.Errorf("Bernd got %q", got)
	}
	_, err = h.s.DeleteStatusEntry(h.ben, &answersv1.DeleteStatusEntryRequest{Id: id, Tell: true})
	h.ok(err)
	if got := h.told[bernd]; len(got) != 3 || got[2] != "Keine Arbeiten am 13. März 2027\nDie Arbeiten an dem Server mit Ihren Projekten, geplant von 13. März 2027, 00:30 CET bis 13. März 2027, 01:30 CET, finden nicht statt.\n" {
		t.Errorf("Bernd got %q", got)
	}
	// Nobody hears that something is off of which they have not heard.
	quiet, err := h.work("", 24*time.Hour, 25*time.Hour)
	h.ok(err)
	_, err = h.s.DeleteStatusEntry(h.ben, &answersv1.DeleteStatusEntryRequest{Id: quiet, Tell: true})
	h.ok(err)
	if len(h.told[anna]) != 3 {
		t.Errorf("Anna got %q", h.told[anna])
	}
	h.noRelay = true
	_, err = h.work("", 24*time.Hour, 25*time.Hour, email)
	h.refuses("without a relay", err, connect.CodeFailedPrecondition, "relay")
}

func TestStatusFiles(t *testing.T) {
	h := newHarness(t)
	main := h.runs("main.host.example", "{web,control}", 1, 6)
	if w := h.file("/status"); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/status/" {
		t.Errorf("%d, %v", w.Code, w.Header())
	}
	files := map[string]string{"/status/": "text/html; charset=utf-8", "/status/state.json": "application/json", "/status/feed.xml": "application/atom+xml; charset=utf-8"}
	for path := range files {
		if w := h.file(path); w.Code != http.StatusNotFound {
			t.Errorf("there is no page, and %s is %d", path, w.Code)
		}
	}
	res, err := h.s.ReadStatus(h.olga, nil)
	h.ok(err)
	if res.GetShown() || res.GetUrl() != "" {
		t.Errorf("there is no page, and it says %v", res)
	}
	h.shows(true, nil)
	h.alert("server", "", main)
	h.looks()
	var html string
	for path, kind := range files {
		w := h.file(path)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != kind || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: %d, %v", path, w.Code, w.Header())
		}
		// What is wrong is known in more words, which are for the staff.
		if strings.Contains(w.Body.String(), "host.example") {
			t.Errorf("%s says what the server is called", path)
		}
		if path == "/status/" {
			html = w.Body.String()
		}
	}
	var state struct{ At, Page string }
	if err := json.Unmarshal(h.file("/status/state.json").Body.Bytes(), &state); err != nil || !strings.Contains(html, `data-version="`+state.Page+`"`) || state.At == "" {
		t.Errorf("the state %+v does not fit the page, %v", state, err)
	}
	if w := h.file("/status/other"); w.Code != http.StatusNotFound {
		t.Errorf("another file: %d", w.Code)
	}
}

// TestStatusForMany: when something does not work, many ask at once, and one page is made for all.
func TestStatusForMany(t *testing.T) {
	h := newHarness(t)
	h.runs("main.host.example", "{web,control}", 1)
	h.shows(true, nil)
	h.made.Store(0)
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			if w := h.file([]string{"/status/", "/status/state.json", "/status/feed.xml"}[i%3]); w.Code != http.StatusOK {
				t.Errorf("one of many got %d", w.Code)
			}
		})
	}
	wg.Wait()
	if n := h.made.Load(); n != 1 {
		t.Errorf("for 60 visitors the page was made %d times", n)
	}
	broken := func() bool { return strings.Contains(h.file("/status/").Body.String(), "Something does not work") }
	h.exec(`INSERT INTO status_entries (work, parts, state, began_at, created_at) VALUES (false, '{panel}', 'away', $1, $1)`, h.now)
	h.now = h.now.Add(4 * time.Second)
	if broken() || !strings.Contains(h.file("/status/state.json").Body.String(), h.now.Format(time.RFC3339)) {
		t.Error("it is made anew too soon, or does not say that somebody is there now")
	}
	if h.now = h.now.Add(time.Second); !broken() {
		t.Error("after five seconds it is the old one")
	}
	// What the staff do is there at once.
	h.shows(true, map[string]string{})
	h.made.Store(0)
	h.file("/status/")
	if h.made.Load() != 1 {
		t.Error("what the staff change waits")
	}
	// Whoever goes away does not spoil it for the others.
	h.now = h.now.Add(time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	h.s.serveStatus(w, httptest.NewRequest(http.MethodGet, "/status/", nil).WithContext(ctx))
	if w.Code != http.StatusOK {
		t.Errorf("somebody who left got %d", w.Code)
	}
}

func TestStatusSettings(t *testing.T) {
	h := newHarness(t)
	first := h.runs("first", "{web,control}", 1)
	h.shows(true, map[string]string{first.String(): " Berlin "})
	d := h.desk()
	if len(d.GetServers()) != 1 || d.GetServers()[0].GetShownAs() != "Berlin" || d.GetServers()[0].GetHostName() != "first" || !d.GetShown() || !d.GetByItself() || !slices.Equal(d.GetCommon(), []answersv1.StatusPart{panel}) || d.GetUrl() != "https://panel.example.com/status/" || !d.GetEmails() {
		t.Errorf("the staff see %v", d)
	}
	h.shows(false, map[string]string{first.String(): ""})
	if d := h.desk(); d.GetServers()[0].GetShownAs() != "" || d.GetByItself() {
		t.Errorf("one server without a name: %v", d)
	}
	h.runs("second", "{web}", 5)
	if d := h.desk(); d.GetServers()[1].GetShownAs() != "Server 2" || len(d.GetServers()[1].GetParts()) != 0 || !slices.Equal(d.GetCommon(), []answersv1.StatusPart{panel, names}) {
		t.Errorf("two servers: %v", d)
	}
	for what, c := range map[string]struct{ id, name, words string }{
		"no server":   {uuid.NewString(), "x", "no such server"},
		"nonsense":    {"x", "x", "no such server"},
		"a long name": {first.String(), strings.Repeat("x", 41), "40"},
	} {
		_, err := h.s.SaveStatusSettings(h.ben, &answersv1.SaveStatusSettingsRequest{Shown: true, Names: map[string]string{c.id: c.name}})
		h.refuses(what, err, connect.CodeInvalidArgument, c.words)
	}
}
