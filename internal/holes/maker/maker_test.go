// SPDX-License-Identifier: AGPL-3.0-only

package maker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
)

var now = time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC)

// made is an entry as those firms write them, with made-up names.
type made struct {
	id, by, text, cwe, vector string
	score                     float64
	affected                  string
	links                     []string
	adp                       string
	published                 string
	state                     string
}

func (m made) json() string {
	links := []map[string]string{}
	for _, l := range m.links {
		links = append(links, map[string]string{"url": l})
	}
	cna := map[string]any{
		"affected": json.RawMessage(m.affected), "descriptions": []map[string]string{{"lang": "en", "value": m.text}, {"lang": "es", "value": "unauthenticated"}}, "references": links,
	}
	if m.cwe != "" {
		cna["problemTypes"] = []any{map[string]any{"descriptions": []map[string]string{{"cweId": m.cwe, "description": m.cwe}}}}
	}
	if m.vector != "" {
		cna["metrics"] = []any{map[string]any{"cvssV3_1": map[string]any{"baseScore": m.score, "vectorString": m.vector}}}
	}
	containers := map[string]any{"cna": cna}
	if m.adp != "" {
		containers["adp"] = json.RawMessage(m.adp)
	}
	state, published := m.state, m.published
	if state == "" {
		state = "PUBLISHED"
	}
	if published == "" {
		published = "2026-05-01T10:00:00.000Z"
	}
	b, err := json.Marshal(map[string]any{"cveMetadata": map[string]string{"cveId": m.id, "state": state, "assignerShortName": m.by, "datePublished": published}, "containers": containers})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func archive(t *testing.T, all map[string]string) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for name, text := range all {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &b
}

const (
	open   = "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N"
	member = "CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:L/I:L/A:N"
	active = `[{"metrics":[{"other":{"type":"ssvc","content":{"options":[{"Exploitation":"active"},{"Automatable":"yes"}]}}}]}]`
)

func upTo(product, version string) string {
	return fmt.Sprintf(`[{"vendor":"v","product":%q,"defaultStatus":"unaffected","versions":[{"version":"0","status":"affected","lessThanOrEqual":%q,"versionType":"semver"}]}]`, product, version)
}

func TestMake(t *testing.T) {
	names := &Names{
		Made: now,
		Plugins: map[string]Name{
			"tulip-forms": {"Tulip Forms – Contact Form", "2.6"}, "rose-shop": {"Rose Shop", "4.1"}, "tabs-a": {"Tabs", "1"}, "tabs-b": {"Tabs", "1"}, "lily": {"Lily", "1.0"}, "daisy": {"Daisy", "3.1"},
		},
		Themes: map[string]Name{"meadow": {"Meadow", "1.4"}},
	}
	entries := []made{
		// Named, by Patchstack.
		{id: "CVE-2026-1", by: "Patchstack", text: "SQL Injection in Tulip Forms", cwe: "CWE-89", vector: open, score: 7.5, adp: active, affected: `[{"collectionURL":"https://wordpress.org/plugins","packageName":"tulip-forms","product":"Tulip Forms","vendor":"v","defaultStatus":"unaffected","versions":[{"version":"n/a","status":"affected","lessThanOrEqual":"2.4","changes":[{"at":"2.5","status":"unaffected"}],"versionType":"custom"}]}]`},
		// By its links, of which others lead elsewhere.
		{
			id: "CVE-2026-2", by: "Wordfence", text: "This makes it possible for authenticated attackers, with Subscriber-level access and above, to change settings.", cwe: "CWE-862", vector: member, score: 6.4, affected: upTo("The Rose Shop", "4.0"),
			links: []string{"https://www.wordfence.com/threat-intel/vulnerabilities/id/1?source=cve", "https://plugins.trac.wordpress.org/browser/rose-shop/tags/4.0/a.php#L1", "https://plugins.trac.wordpress.org/changeset/3131/rose-shop/trunk", "https://plugins.trac.wordpress.org/changeset?old=1%40rose-shop%2Ftrunk&new=2%40rose-shop%2Ftrunk"},
		},
		// By the title, which the one before has told.
		{id: "CVE-2026-3", by: "WPScan", text: "The plugin does not escape a setting, which could allow unauthenticated users to run Reflected Cross-Site Scripting", affected: `[{"vendor":"Unknown","product":"The Rose Shop","versions":[{"version":"3.9","status":"affected","lessThan":"3.9","versionType":"custom"}]}]`},
		// By the title at WordPress.org.
		{id: "CVE-2026-4", by: "WPScan", text: "x", affected: upTo("Lily", "1.0")},
		// Two have that title.
		{id: "CVE-2026-5", by: "WPScan", text: "x", affected: upTo("Tabs", "0.9")},
		// A paid edition, which counts on its own.
		{id: "CVE-2026-6", by: "Wordfence", text: "x", affected: upTo("Daisy Pro", "7.2"), links: []string{"https://wordpress.org/plugins/daisy/"}},
		// One that was closed an hour ago: the names are of yesterday.
		{id: "CVE-2027-7", by: "Patchstack", text: "x", published: "2027-01-02T17:00:00.000Z", affected: `[{"collectionURL":"https://wordpress.org/plugins","packageName":"daisy","product":"Daisy","versions":[{"version":"0","status":"affected","lessThan":"3.2"}]}]`},
		// A theme.
		{id: "CVE-2026-8", by: "Patchstack", text: "x", affected: `[{"collectionURL":"https://wordpress.org/themes","packageName":"meadow","product":"Meadow","versions":[{"version":"n/a","status":"affected","lessThanOrEqual":"1.3"}]}]`},
		// WordPress itself, as its makers write.
		{id: "CVE-2026-9", by: "GitHub_M", text: "WordPress is a publishing platform", affected: `[{"vendor":"WordPress","product":"wordpress-develop","versions":[{"version":">= 6.4, < 6.4.3","status":"affected"}]}]`},
		// What is no business of ours, or says too little.
		{id: "CVE-2026-20", by: "mitre", text: "The WordPress plugin Foo before 1.2", affected: `[{"vendor":"n/a","product":"n/a","versions":[{"version":"n/a","status":"affected"}]}]`},
		{id: "CVE-2026-21", by: "Other", text: "A camera that can show WordPress pages", affected: upTo("Camera", "1")},
		{id: "CVE-2026-22", by: "WPScan", text: "x", affected: upTo("Lily", "all of them")},
		{id: "CVE-2026-23", by: "WPScan", text: "x", affected: upTo("Lily", "1.0"), state: "REJECTED"},
	}
	all := map[string]string{"cves/delta.json": "wordpress", "cves/2026/9xxx/CVE-2026-99999.json": "WordPress {", "cves/2026/1xxx/CVE-2026-1000.json": `{"cveMetadata":{}}`}
	for _, e := range entries {
		all["cves/2026/0xxx/"+e.id+".json"] = e.json()
	}
	asked := ""
	m := &Maker{Names: names, Safe: []string{"7.2"}, Now: now, Newest: func(_ context.Context, _ holes.Kind, folder string) (string, error) {
		asked += folder + " "
		return "3.2", nil
	}}
	l, err := m.Make(t.Context(), archive(t, all), "abc")
	if err != nil {
		t.Fatal(err)
	}
	pro := holes.Hole{CVE: "2026-6", In: []holes.Range{{To: "7.2"}}, Elsewhere: true}
	want := &holes.List{
		Format: holes.Format, Made: now, Of: "abc", Terms: Terms,
		Core: holes.Core{Safe: []string{"7.2"}, Holes: []holes.Hole{{CVE: "2026-9", In: []holes.Range{{From: "6.4", Fixed: "6.4.3"}}}}},
		Plugins: map[string]holes.Entry{
			"tulip-forms": {Newest: "2.6", Holes: []holes.Hole{{CVE: "2026-1", In: []holes.Range{{Fixed: "2.5"}}, Who: holes.Anyone, What: holes.Database, Points: 75, Used: true}}},
			"rose-shop": {Newest: "4.1", Holes: []holes.Hole{
				{CVE: "2026-3", In: []holes.Range{{Fixed: "3.9"}}, Who: holes.Anyone, Click: true, What: holes.Scripts},
				{CVE: "2026-2", In: []holes.Range{{To: "4.0"}}, Who: holes.Account, What: holes.Rights, Points: 64},
			}},
			"lily":  {Newest: "1.0", Holes: []holes.Hole{{CVE: "2026-4", In: []holes.Range{{To: "1.0"}}}}},
			"daisy": {Newest: "3.1", Holes: []holes.Hole{{CVE: "2027-7", In: []holes.Range{{Fixed: "3.2"}}}, pro}},
		},
		Themes: map[string]holes.Entry{"meadow": {Newest: "1.4", Holes: []holes.Hole{{CVE: "2026-8", In: []holes.Range{{To: "1.3"}}}}}},
		Titles: map[string][]holes.Hole{"tabs": {{CVE: "2026-5", In: []holes.Range{{To: "0.9"}}}}, "daisy pro": {pro}},
	}
	if !reflect.DeepEqual(l, want) {
		a, _ := json.MarshalIndent(l, "", " ")
		b, _ := json.MarshalIndent(want, "", " ")
		t.Errorf("got %s\nwant %s", a, b)
	}
	if asked != "daisy " {
		t.Errorf("asked WordPress.org about %q", asked)
	}
	if m.Ways["cannot be read"] != 1 || m.Ways["names no versions"] != 1 {
		t.Errorf("counted %v", m.Ways)
	}

	m.Newest = func(context.Context, holes.Kind, string) (string, error) { return "", errors.New("no answer") }
	if _, err := m.Make(t.Context(), archive(t, all), "abc"); err == nil {
		t.Error("a list was made without WordPress.org's word")
	}
	one := archive(t, map[string]string{"cves/CVE-2026-1.json": entries[0].json()}).Bytes()
	if _, err := m.Make(t.Context(), bytes.NewReader(one[:600]), "abc"); err == nil {
		t.Error("a list was made from half of an entry")
	}
}

func TestWho(t *testing.T) {
	for _, c := range []struct {
		vector, text, cwe string
		who               holes.Who
		click             bool
	}{
		{open, "unauthenticated attackers", "", holes.Anyone, false},
		{open, "attackers with Subscriber-level access", "", holes.Account, false},
		{"CVSS:3.1/PR:N/UI:R", "", "", holes.Anyone, true},
		{"CVSS:4.0/PR:N/UI:P", "", "", holes.Anyone, true},
		{member, "with Subscriber-level access and above", "", holes.Account, false},
		{member, "with contributor-level access and above", "", holes.Writer, false},
		{member, "an Author can", "", holes.Writer, false},
		{member, "Missing Authorization vulnerability in X", "", holes.Login, false},
		{"CVSS:3.1/PR:H/UI:N", "with Shop Manager-level access", "", holes.Admin, false},
		{"", "could allow unauthenticated users to perform SQL injection", "", holes.Anyone, false},
		{"", "unauthenticated Stored XSS", "", holes.Anyone, false},
		{"", "make a logged in admin change settings via a CSRF attack", "CWE-352", holes.Admin, true},
		{"", "any authenticated users, such as subscriber", "", holes.Account, false},
		{"", "nothing is said", "", "", false},
	} {
		m := made{id: "CVE-2026-1", text: c.text, cwe: c.cwe, vector: c.vector, score: 5, affected: "[]"}
		r := &record{}
		if err := json.Unmarshal([]byte(m.json()), r); err != nil {
			t.Fatal(err)
		}
		if who, click := r.who(); who != c.who || click != c.click {
			t.Errorf("%s %q: %q %v, want %q %v", c.vector, c.text, who, click, c.who, c.click)
		}
	}
}

func TestRanges(t *testing.T) {
	for in, want := range map[string][]holes.Range{
		`{"versions":[{"status":"affected","version":"1.3.8.5","lessThan":"1.3.8.5"}]}`:                                                         {{Fixed: "1.3.8.5"}},
		`{"versions":[{"status":"affected","version":"2.0.0","lessThan":"2.26"},{"status":"affected","version":"0","lessThan":"1.26"}]}`:        {{From: "2.0.0", Fixed: "2.26"}, {Fixed: "1.26"}},
		`{"versions":[{"status":"affected","version":"v1.3"}]}`:                                                                                 {{From: "1.3", To: "1.3"}},
		`{"versions":[{"status":"affected","version":"< 5.8.3"}]}`:                                                                              {{Fixed: "5.8.3"}},
		`{"versions":[{"status":"affected","version":"<= 5.8.3"}]}`:                                                                             {{To: "5.8.3"}},
		`{"versions":[{"status":"affected","version":"versions prior to 6.0.3"}]}`:                                                              {{Fixed: "6.0.3"}},
		`{"versions":[{"status":"affected","version":">= 5.8"}]}`:                                                                               nil,
		`{"versions":[{"status":"affected","version":"n/a"}]}`:                                                                                  nil,
		`{"versions":[{"status":"affected","version":"0","lessThanOrEqual":"*"}]}`:                                                              nil,
		`{"versions":[{"status":"unaffected","version":"1.2"}]}`:                                                                                nil,
		`{"defaultStatus":"affected","versions":[{"status":"unaffected","version":"1.2"},{"status":"unaffected","version":"1.1.9"}]}`:           {{Fixed: "1.1.9"}},
		`{"versions":[{"status":"affected","version":"0","lessThanOrEqual":"2.4","changes":[{"at":"2.6","status":"unaffected"}]}]}`:             {{Fixed: "2.6"}},
		`{"versions":[{"status":"affected","version":"0","lessThanOrEqual":"2.4","changes":[{"at":"trunk","status":"unaffected"}]}]}`:           {{To: "2.4"}},
		`{"versions":[{"status":"affected","version":"0","lessThanOrEqual":"2.4'); DROP"},{"status":"affected","version":"0","lessThan":"1"}]}`: {{Fixed: "1"}},
	} {
		var a affected
		if err := json.Unmarshal([]byte(in), &a); err != nil {
			t.Fatal(err)
		}
		if got := a.ranges(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", in, got, want)
		}
	}
}

func TestNames(t *testing.T) {
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		page := q.Get("request[page]")
		switch {
		case r.URL.Path == "/core/stable-check/1.0/":
			all := map[string]string{"7.2": "latest", "7.1.5": "outdated"}
			for i := range 600 {
				all[fmt.Sprintf("5.%d", i)] = "insecure"
			}
			_ = json.NewEncoder(w).Encode(all)
		case q.Get("action") == "query_plugins" && q.Get("request[per_page]") == "250" && page == "1":
			_, _ = w.Write([]byte(`{"info":{"pages":3},"plugins":[{"name":"Tulip &#8211; Forms","slug":"Tulip-Forms","version":"2.6"},{"name":"x","slug":"../x","version":"1"}]}`))
		case q.Get("action") == "query_plugins" && page == "2":
			if tries++; tries == 1 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"info":{"pages":3},"plugins":{"7":{"name":"Rose","slug":"rose","version":false}}}`))
		case q.Get("action") == "query_plugins" && page == "3":
			_, _ = w.Write([]byte(`{"info":{"pages":3},"plugins":[]}`))
		case q.Get("action") == "query_themes" && page == "1":
			_, _ = w.Write([]byte(`{"info":{"pages":1},"themes":[{"name":"Meadow","slug":"meadow","version":"1.4"}]}`))
		case q.Get("action") == "plugin_information" && q.Get("request[slug]") == "rose":
			_, _ = w.Write([]byte(`{"version":"1.2"}`))
		default:
			http.Error(w, `{"error":"Plugin not found."}`, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	w := &WordPress{Client: srv.Client(), API: srv.URL, Pause: time.Millisecond}
	if all, err := w.all(t.Context(), holes.Plugin); err != nil || !reflect.DeepEqual(all, map[string]Name{"tulip-forms": {"Tulip – Forms", "2.6"}, "rose": {"Rose", ""}}) {
		t.Errorf("plugins: %v, %v", err, all)
	}
	if all, err := w.all(t.Context(), holes.Theme); err != nil || len(all) != 1 {
		t.Errorf("themes: %v, %v", err, all)
	}
	if _, err := w.Names(t.Context(), now); err == nil || !strings.Contains(err.Error(), "2 plugins") {
		t.Errorf("two plugins are all that there are: %v", err)
	}
	if v, err := w.Newest(t.Context(), holes.Plugin, "rose"); err != nil || v != "1.2" {
		t.Errorf("newest: %q, %v", v, err)
	}
	if v, err := w.Newest(t.Context(), holes.Plugin, "gone"); err != nil || v != "" {
		t.Errorf("one that is gone: %q, %v", v, err)
	}
	if safe, err := w.Safe(t.Context()); err != nil || !reflect.DeepEqual(safe, []string{"7.2", "7.1.5"}) {
		t.Errorf("safe: %v, %v", safe, err)
	}
}
