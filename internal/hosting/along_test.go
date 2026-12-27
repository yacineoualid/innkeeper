// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestAlong: whoever takes a project elsewhere gets how all of it was set, and no secret.
func TestAlong(t *testing.T) {
	h := newHarness(t)
	var shown string
	defer func() {
		if t.Failed() {
			t.Log(shown)
		}
	}()
	h.addNode("main", time.Second, "control", "web", "dns", "mail-mx", "mail-store", "mail-out")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	mail := h.withMail()
	project, _, _ := h.wholeProject()
	must[*hostingv1.SetEnvironmentVariableResponse](h)(processHandler{h.svc}.SetEnvironmentVariable(h.owner, &hostingv1.SetEnvironmentVariableRequest{ProjectId: project, Name: "TOKEN", Value: "hunter2-hunter2", Secret: true}))
	must[*hostingv1.SetRegistryLoginResponse](h)(containerHandler{h.svc}.SetRegistryLogin(h.owner, &hostingv1.SetRegistryLoginRequest{ProjectId: project, Server: "quay.io", Username: "me", Password: "hunter2-hunter2"}))
	must[*hostingv1.CreateZoneResponse](h)(zoneHandler{h.svc}.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "tulips.example", Records: []*hostingv1.Record{record("@", "TXT", "proof=1")}}))
	must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "tulips.example"}))
	h.svc.cfg.Host = func(context.Context, *db.Queries, uuid.UUID) (suspend.Host, error) {
		return suspend.Host{Name: "Ada <Hosting>", Language: "de"}, nil
	}
	files := func() map[string]string {
		t.Helper()
		texts, err := h.svc.Along(h.owner, uuid.MustParse(project))
		if err != nil {
			t.Fatal(err)
		}
		if texts[0].GetName() != "README.html" {
			t.Errorf("first comes %s", texts[0].GetName())
		}
		out := map[string]string{}
		for _, f := range texts {
			out[f.GetName()] = f.GetText()
		}
		return out
	}
	got := files()
	if page := got["README.html"]; !strings.Contains(page, `<html lang="en">`) || !strings.Contains(page, "at Innkeeper when") || !strings.Contains(page, "settings.json") {
		t.Errorf("the page of a project of the host's own:\n%s", page)
	}
	shown = got["settings.json"]
	var settings map[string]map[string]any
	if err := json.Unmarshal([]byte(got["settings.json"]), &settings); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"project", "sites", "databases", "site_rules_blog", "processes", "container_apps", "mail", "ssh_keys"} {
		if len(settings[name]) == 0 {
			t.Errorf("nothing of the %s: %v", name, settings[name])
		}
	}
	if zone := got["dns/tulips.example.zone"]; !strings.HasPrefix(zone, "$ORIGIN tulips.example.") || !strings.Contains(zone, "proof=1") {
		t.Errorf("the domain's records:\n%s", zone)
	}
	if s := got["settings.json"]; strings.Contains(s, "hunter2") || !strings.Contains(s, "TOKEN") || !strings.Contains(s, "quay.io") || !strings.Contains(s, "example.org") {
		t.Errorf("the settings:\n%s", s)
	}
	// Whatever the database keeps sealed is nowhere in it.
	for table, rows := range h.configuration(project) {
		for key, value := range rows {
			if s, ok := value.(string); ok && len(s) > 8 && (strings.Contains(key, "password") || strings.Contains(key, "sealed") || strings.Contains(key, "private") || strings.Contains(key, "hash")) && strings.Contains(got["settings.json"], s) {
				t.Errorf("%s of %s is in the settings", key, table)
			}
		}
	}

	customer := uuid.MustParse(h.customer("Anna"))
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, customer, project)
	if page := files()["README.html"]; !strings.Contains(page, `<html lang="de">`) || !strings.Contains(page, "Das ist, was Sie bei Ada &lt;Hosting&gt; hatten") {
		t.Errorf("a customer's:\n%s", page)
	}
	if _, err := h.svc.Along(h.owner, uuid.New()); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("no project: %v", err)
	}
}

// TestAlongWords: both languages say the same.
func TestAlongWords(t *testing.T) {
	en, de := along["en"], along["de"]
	if len(en.parts) != len(de.parts) || len(en.left) != len(de.left) {
		t.Fatal("one language says more than the other")
	}
	for i := range en.parts {
		if en.parts[i][0] != de.parts[i][0] || strings.Count(en.parts[i][1], "<code>") != strings.Count(de.parts[i][1], "<code>") {
			t.Errorf("%s: the languages differ", en.parts[i][0])
		}
	}
}
