// SPDX-License-Identifier: AGPL-3.0-only

package statuspage

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var (
	now    = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)
	first  = uuid.MustParse("0190a3f4-0000-7000-8000-000000000001")
	second = uuid.MustParse("0190a3f4-0000-7000-8000-000000000002")
)

func ago(d time.Duration) time.Time { return now.Add(-d) }

func two(entries ...Entry) Page {
	return Page{
		Host: "Ada <Hosting>", Panel: "https://panel.example.com", Language: "en", Common: []Part{Panel, DNS}, Entries: entries,
		Servers: []Server{{first, "Server 1", []Part{Sites, Email, Databases}, ago(400 * 24 * time.Hour)}, {second, "Server 2", []Part{Sites}, ago(9 * 24 * time.Hour)}},
	}
}

func fault(server uuid.UUID, state State, began, ends time.Time, parts ...Part) Entry {
	return Entry{ID: uuid.New(), Server: server, State: state, Began: began, Ends: ends, Parts: parts}
}

func work(server uuid.UUID, began, ends time.Time, parts ...Part) Entry {
	return Entry{ID: uuid.New(), Work: true, Server: server, State: Away, Began: began, Ends: ends, Parts: parts}
}

func TestStateOf(t *testing.T) {
	var none time.Time
	for what, c := range map[string]struct {
		entries []Entry
		server  uuid.UUID
		part    Part
		want    State
		all     State
	}{
		"nothing":               {nil, first, Sites, Works, Works},
		"trouble":               {[]Entry{fault(first, Trouble, ago(time.Hour), none, Sites)}, first, Sites, Trouble, Trouble},
		"the worst counts":      {[]Entry{fault(first, Away, ago(time.Hour), none, Sites), fault(first, Trouble, ago(time.Minute), none, Sites)}, first, Sites, Away, Away},
		"another part":          {[]Entry{fault(first, Away, ago(time.Hour), none, Email)}, first, Sites, Works, Away},
		"another server":        {[]Entry{fault(first, Away, ago(time.Hour), none, Sites)}, second, Sites, Works, Away},
		"all servers":           {[]Entry{fault(uuid.Nil, Away, ago(time.Hour), none, Sites)}, second, Sites, Away, Away},
		"over":                  {[]Entry{fault(first, Away, ago(time.Hour), now, Sites)}, first, Sites, Works, Works},
		"later":                 {[]Entry{work(first, now.Add(time.Minute), now.Add(time.Hour), Sites)}, first, Sites, Works, Works},
		"worked on":             {[]Entry{work(first, now, now.Add(time.Hour), Sites)}, first, Sites, WorkedOn, WorkedOn},
		"what fails meanwhile":  {[]Entry{fault(first, Away, ago(time.Minute), none, Sites), work(first, ago(time.Hour), now.Add(time.Hour), Sites)}, first, Sites, WorkedOn, WorkedOn},
		"work elsewhere":        {[]Entry{fault(first, Away, ago(time.Minute), none, Sites), work(second, ago(time.Hour), now.Add(time.Hour), Sites)}, first, Sites, Away, Away},
		"the panel":             {[]Entry{fault(first, Away, ago(time.Minute), none, Sites, Panel)}, uuid.Nil, Panel, Away, Away},
		"a part that is hidden": {[]Entry{fault(second, Away, ago(time.Minute), none, Email)}, second, Email, Away, Works},
	} {
		p := two(c.entries...)
		if got := p.StateOf(c.server, c.part, now); got != c.want {
			t.Errorf("%s: %v, want %v", what, got, c.want)
		}
		if got, _ := p.overall(now); got != c.all {
			t.Errorf("%s, all together: %v, want %v", what, got, c.all)
		}
	}
}

// seen is what somebody reads in a language, with one space between words.
func seen(html []byte, language string) string {
	s := string(html)
	s = s[strings.Index(s, "<body>"):strings.Index(s, "<footer>")]
	other := map[string]string{"en": "de", "de": "en"}[language]
	s = regexp.MustCompile(`(?s)<header>.*</header>`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`(?s)<div id="silent".*?</div>`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`(?s)<p [^>]*hidden>.*?</p>`).ReplaceAllString(s, "") // the script fills it
	s = regexp.MustCompile(`(?s)<(span|p) lang="`+other+`">.*?</(span|p)>`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`</(h1|h2|h3|li|p)>`).ReplaceAllString(s, " | ")
	s = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	return regexp.MustCompile(`( \|)+`).ReplaceAllString(s, " |")
}

func TestHTML(t *testing.T) {
	broken := fault(first, Away, ago(time.Hour), time.Time{}, Databases, Sites)
	broken.Words = []Words{{ago(30 * time.Minute), map[string]string{"en": "We <look>.\nSoon more.", "de": "Wir sehen nach."}}, {ago(time.Minute), map[string]string{"de": "Gefunden."}}}
	p := two(
		broken,
		work(uuid.Nil, now.Add(48*time.Hour), now.Add(49*time.Hour), Sites, Panel),
		work(second, now.Add(24*time.Hour), now.Add(25*time.Hour), Sites),
		work(second, now.Add(8*24*time.Hour), now.Add(9*24*time.Hour), Sites),
		fault(second, Trouble, ago(50*time.Hour), ago(49*time.Hour), Sites),
		fault(first, Trouble, ago(91*24*time.Hour), ago(91*24*time.Hour), Email),
	)
	html, version, err := p.HTML(now)
	if err != nil {
		t.Fatal(err)
	}
	english := "Something does not work | What goes on now | " +
		"Websites, Databases Server 1 Away | since 2027-01-04 09:00 UTC | 2027-01-04 09:30 UTCWe &lt;look&gt;. Soon more. | 2027-01-04 09:59 UTCGefunden. | " +
		"How things are | Server 1 | Websites Away | In the last 90 days, something was wrong on one day. | Email Works | In the last 90 days, nothing was wrong. | Databases Away | In the last 90 days, something was wrong on one day. | " +
		"Server 2 | Websites Works | In the last 10 days, something was wrong on one day. | For all | The panel Works | In the last 90 days, nothing was wrong. | Name servers Works | In the last 90 days, nothing was wrong. | " +
		"90 days ago Today | What stands here is what we know ourselves. If something does not work and is not here, tell us. | " +
		"Planned work | Websites Server 2 Work | from 2027-01-05 10:00 UTC until 2027-01-05 11:00 UTC | " +
		"Websites, The panel All servers Work | from 2027-01-06 10:00 UTC until 2027-01-06 11:00 UTC | " +
		"The last 90 days | Websites Server 2 Has trouble | from 2027-01-02 08:00 UTC until 2027-01-02 09:00 UTC |"
	if got := seen(html, "en"); got != english {
		t.Errorf("in English:\n%s\nwant\n%s", got, english)
	}
	if got := seen(html, "de"); !strings.HasPrefix(got, "Etwas ist ausgefallen | Was gerade los ist | Websites, Datenbanken Server 1 Ausgefallen | seit 2027-01-04 09:00 UTC | 2027-01-04 09:30 UTCWir sehen nach. | 2027-01-04 09:59 UTCGefunden. | Der Stand |") {
		t.Errorf("in German: %s", got)
	}
	for _, want := range []string{"<title>Ada &lt;Hosting&gt; – Status</title>", `data-version="` + version + `"`, `<html lang="en" data-show="en">`, `<a href="https://panel.example.com">`} {
		if !strings.Contains(string(html), want) {
			t.Errorf("there is no %s", want)
		}
	}
	const alarm = "Whoever looks after the server gets an alarm when that happens."
	if p.Watched = true; strings.Contains(string(html), alarm) {
		t.Error("it promises an alarm without a watchdog")
	} else if watched, _, err := p.HTML(now); err != nil || !strings.Contains(string(watched), alarm) {
		t.Errorf("it is silent about the alarm, %v", err)
	}
	p.Watched = false
	// Nothing of it comes from elsewhere, and the browser may do nothing else.
	if m := regexp.MustCompile(`(src=|url\(|@import)`).Find(html); m != nil {
		t.Errorf("it has %s", m)
	}
	script := string(html[strings.Index(string(html), "<script>")+8 : strings.Index(string(html), "</script>")])
	style := string(html[strings.Index(string(html), "<style>")+7 : strings.Index(string(html), "</style>")])
	if !strings.Contains(p.Policy(), hashOf(script)) || !strings.Contains(p.Policy(), hashOf(style)) || strings.Contains(p.Policy(), "unsafe") {
		t.Errorf("the policy %s does not fit", p.Policy())
	}

	// It is the same until something changes, and the time alone can be that.
	for _, c := range []struct {
		at   time.Time
		same bool
	}{{now.Add(time.Minute), true}, {now.Add(24 * time.Hour), false}} {
		_, v, err := p.HTML(c.at)
		if err != nil || (v == version) != c.same {
			t.Errorf("at %s it is the same: %v, %v", c.at, v == version, err)
		}
	}
	var state struct{ At, Page string }
	if err := json.Unmarshal(StateJSON(version, now), &state); err != nil || state.At != "2027-01-04T10:00:00Z" || state.Page != version {
		t.Errorf("the state is %+v, %v", state, err)
	}
}

// TestOneServer: its name says nothing, and all is in one list.
func TestOneServer(t *testing.T) {
	p := Page{Host: "Ada", Language: "de", Servers: []Server{{first, "", []Part{Sites}, ago(time.Hour)}}, Common: []Part{Panel}, Entries: []Entry{work(uuid.Nil, ago(time.Minute), now.Add(time.Hour), Panel)}}
	html, _, err := p.HTML(now)
	want := "We are working on it: the panel | All else works. | What goes on now | The panel Work | from 2027-01-04 09:59 UTC until 2027-01-04 11:00 UTC | How things are | Websites Works | In the last day, nothing was wrong. | The panel Being worked on | In the last day, nothing was wrong. |"
	if got := seen(html, "en"); err != nil || !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "The last 90 days | Nothing was wrong. |") {
		t.Errorf("%s, %v", got, err)
	}
	if !strings.Contains(string(html), `<html lang="de" data-show="de">`) {
		t.Error("it does not begin in German")
	}
}

func TestFeed(t *testing.T) {
	broken := fault(first, Away, ago(3*time.Hour), ago(time.Hour), Sites)
	broken.Words = []Words{{ago(2 * time.Hour), map[string]string{"de": "Nur deutsch"}}}
	planned := work(uuid.Nil, now.Add(time.Hour), now.Add(2*time.Hour), Panel)
	planned.Words = []Words{{ago(24 * time.Hour), map[string]string{"en": "New disks"}}}
	p := two(broken, planned, work(first, now.Add(30*24*time.Hour), now.Add(31*24*time.Hour), Sites))
	raw, err := p.Feed("https://x.example/status/", now)
	var feed atomFeed
	if err != nil || xml.Unmarshal(raw, &feed) != nil || len(feed.Entries) != 2 || feed.Title != "Ada <Hosting> Status" {
		t.Fatalf("%v: %s", err, raw)
	}
	if e := feed.Entries[0]; e.Title != "Work: The panel" || e.Content != "2027-01-04 11:00 UTC – 2027-01-04 12:00 UTC\n\n2027-01-03 10:00 UTC\nNew disks" || e.Published != "2027-01-03T10:00:00Z" || e.Updated != e.Published {
		t.Errorf("the work is %+v", e)
	}
	if e := feed.Entries[1]; e.Title != "Websites (Server 1): Away" || e.Content != "2027-01-04 07:00 UTC – 2027-01-04 09:00 UTC\n\n2027-01-04 08:00 UTC\nNur deutsch" || e.Updated != "2027-01-04T09:00:00Z" || e.Published != "2027-01-04T07:00:00Z" {
		t.Errorf("the fault is %+v", e)
	}
	if feed.Updated != "2027-01-04T09:00:00Z" {
		t.Errorf("it is of %s", feed.Updated)
	}
	if raw, err = two().Feed("https://x.example/status/", now); err != nil || !strings.Contains(string(raw), "<updated>1970-01-01T00:00:00Z</updated>") {
		t.Errorf("an empty one: %v: %s", err, raw)
	}
}

// TestDays: a day counts if something was wrong on it for five minutes, and nobody knows of a day before
// the server came. Work that was announced is no fault.
func TestDays(t *testing.T) {
	day := 24 * time.Hour
	midnight := now.Truncate(day)
	p := two(
		fault(first, Trouble, midnight.Add(-3*day-time.Hour), midnight.Add(-3*day+4*time.Minute), Sites), // too short on the next day
		fault(uuid.Nil, Away, midnight.Add(-5*day-time.Hour), midnight.Add(-4*day+time.Hour), Sites),     // on three days, on all servers
		fault(first, Trouble, midnight.Add(-5*day), midnight.Add(-5*day+time.Hour), Sites),               // the worse one counts
		work(first, midnight.Add(-2*day), midnight.Add(-2*day+time.Hour), Sites),
		fault(first, Trouble, ago(time.Hour), time.Time{}, Sites),
		fault(first, Away, ago(time.Hour), time.Time{}, Email),
	)
	says := func(days []State) string {
		var b strings.Builder
		for _, s := range days {
			b.WriteString(map[State]string{unknown: "?", Works: ".", Trouble: "t", Away: "A"}[s])
		}
		return b.String()
	}
	if got, want := says(p.days(first, Sites, ago(400*day), now)), strings.Repeat(".", 83)+"AAA...t"; got != want {
		t.Errorf("the days are\n%s, want\n%s", got, want)
	}
	if got := says(p.days(second, Sites, ago(4*day), now)); got != strings.Repeat("?", 85)+"A...." {
		t.Errorf("those of the second server are %s", got)
	}
	if got := says(two().days(uuid.Nil, Panel, two().since(), now)); got != strings.Repeat(".", shown) {
		t.Errorf("those of the panel are %s", got)
	}
}

// TestOnOne: one part that is not as it should be is a sentence, in both languages.
func TestOnOne(t *testing.T) {
	for _, c := range []struct {
		part   Part
		state  State
		en, de string
	}{
		{Sites, Away, "Websites are away", "Websites sind ausgefallen"},
		{Email, Trouble, "Email has trouble", "E-Mail ist gestört"},
		{Panel, Away, "The panel is away", "Das Panel ist ausgefallen"},
		{DNS, Trouble, "Name servers have trouble", "Nameserver sind gestört"},
		{Databases, WorkedOn, "We are working on it: databases", "Wir arbeiten daran: Datenbanken"},
	} {
		if got := onOne(c.part, c.state); got != (both{c.en, c.de}) {
			t.Errorf("%s: %v", c.part, got)
		}
	}
}

// TestHostsColour: the door is the host's, and the browser still runs nothing but ours.
func TestHostsColour(t *testing.T) {
	p := two()
	p.Colour = "#1D4F6E"
	html, _, err := p.HTML(now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--host: #1D4F6E; --on-host: #FFFFFF;", "--host: #3D6E8F; --on-host: #FFFFFF;", `<span class="door" aria-hidden="true">A</span>Ada`} {
		if !strings.Contains(string(html), want) {
			t.Errorf("there is no %s", want)
		}
	}
	if p.Policy() == two().Policy() || !strings.Contains(p.Policy(), hashOf(p.css())) || strings.Contains(string(html), "#76232F") {
		t.Errorf("the policy is %s", p.Policy())
	}
}

// TestColours: the page has those of the panel, which are tested for contrast.
func TestColours(t *testing.T) {
	raw, err := os.ReadFile("../../web/packages/tokens/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	hex := regexp.MustCompile(`#[0-9A-F]{6}`)
	theirs, all := hex.FindAllString(string(raw), -1), hex.FindAllString(pageCSS, -1)
	if len(all) != 30 {
		t.Errorf("there are %d", len(all))
	}
	for _, c := range all {
		if !slices.Contains(theirs, c) {
			t.Errorf("%s is no colour of the panel", c)
		}
	}
}
