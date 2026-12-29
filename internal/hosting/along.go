// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// Along returns what whoever takes a project elsewhere gets besides what is in its backup
// (ADR-0052, decision 26): its settings as JSON, its domains' DNS records as zone files, and a page
// that explains the archive. The settings are what the panel shows the caller, so there is no
// password and no secret in them.
func (s *Service) Along(ctx context.Context, project uuid.UUID) ([]*agentv1.TextFile, error) {
	q, id := s.store.Queries(), project.String()
	a, err := q.GetHostingAccount(ctx, project)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	about, err := json.Marshal(map[string]any{
		"name": a.Name, "created_at": a.CreatedAt.UTC().Format(time.RFC3339),
		"limits": map[string]any{"cpu_percent": a.CpuPercent, "memory_bytes": a.MemoryBytes, "processes": a.Processes, "disk_bytes": a.DiskBytes},
	})
	if err != nil {
		return nil, err
	}
	settings := map[string]json.RawMessage{"project": about}
	add := func(name string, m proto.Message, err error) error {
		if err != nil {
			return fmt.Errorf("the project's %s: %w", strings.ReplaceAll(name, "_", " "), err)
		}
		settings[name], err = protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
		return err
	}
	sites, err := siteHandler{s}.ListSites(ctx, &hostingv1.ListSitesRequest{ProjectId: id})
	if err == nil {
		sites.Removed = nil
	}
	if err := add("sites", sites, err); err != nil {
		return nil, err
	}
	for _, one := range sites.GetSites() {
		rules, err := siteHandler{s}.GetSiteRules(ctx, &hostingv1.GetSiteRulesRequest{SiteId: one.GetId()})
		if err := add("site_rules_"+one.GetName(), rules.GetRules(), err); err != nil {
			return nil, err
		}
	}
	databases, err := databaseHandler{s}.ListDatabases(ctx, &hostingv1.ListDatabasesRequest{ProjectId: id})
	if err := add("databases", databases, err); err != nil {
		return nil, err
	}
	processes, err := processHandler{s}.ListProcesses(ctx, &hostingv1.ListProcessesRequest{ProjectId: id})
	if err == nil {
		processes.Runtimes = nil // which there could be
	}
	if err := add("processes", processes, err); err != nil {
		return nil, err
	}
	containers, err := containerHandler{s}.ListContainerApps(ctx, &hostingv1.ListContainerAppsRequest{ProjectId: id})
	if err := add("container_apps", containers, err); err != nil {
		return nil, err
	}
	mail, err := mailHandler{s}.ListMail(ctx, &hostingv1.ListMailRequest{ProjectId: id})
	if err := add("mail", mail, err); err != nil {
		return nil, err
	}
	keys, err := sshKeyHandler{s}.ListSshKeys(ctx, &hostingv1.ListSshKeysRequest{ProjectId: id})
	if err := add("ssh_keys", keys, err); err != nil {
		return nil, err
	}
	logins, err := ftpHandler{s}.ListFtpAccounts(ctx, &hostingv1.ListFtpAccountsRequest{ProjectId: id})
	if err := add("ftp_accounts", logins, err); err != nil {
		return nil, err
	}
	zones, err := zoneHandler{s}.ListZones(ctx, &hostingv1.ListZonesRequest{ProjectId: id})
	if err != nil {
		return nil, fmt.Errorf("the project's domains: %w", err)
	}
	var h suspend.Host
	if s.cfg.Host != nil && a.CustomerID != nil {
		if h, err = s.cfg.Host(ctx, q, *a.CustomerID); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		return nil, err
	}
	out := []*agentv1.TextFile{{Name: "README.html", Text: alongPage(a.Name, h.Name, h.Language, s.cfg.Now())}, {Name: "settings.json", Text: pretty.String() + "\n"}}
	for _, z := range zones.GetZones() {
		file, err := zoneHandler{s}.WriteZoneFile(ctx, &hostingv1.WriteZoneFileRequest{ZoneId: z.GetId()})
		if err != nil {
			return nil, fmt.Errorf("the records of %s: %w", z.GetName(), err)
		}
		out = append(out, &agentv1.TextFile{Name: "dns/" + z.GetName() + ".zone", Text: file.GetFile()})
	}
	return out, nil
}

// alongWords is the page that explains the archive: its title, what it says first, and what each
// part of the archive is.
type alongWords struct {
	title, intro string
	parts        [][2]string
	missing      string
	left         []string
	day          string
}

var along = map[string]alongWords{
	"en": {
		title: "Everything of the project %s", intro: "This is what you had at %s when it was packed on %s. You can keep it, or take it to another host.",
		parts: [][2]string{
			{"files/", "The files of the project, with its websites. Each site is in the folder that it had, such as <code>files/sites/main/public</code>."},
			{"databases/", "Each database as SQL. Whoever hosts you next can load it: <code>mariadb NAME &lt; NAME.sql</code> or <code>psql NAME &lt; NAME.sql</code>. phpMyAdmin and Adminer import it, too. For a server with MySQL instead of MariaDB, remove the first line if it says <code>sandbox mode</code>."},
			{"mail/", "The mailboxes, with a folder for each address. Each message is a file that mail programs open. In Thunderbird, you can drag many of them at once into one of your folders. Letters at the end of a name say what became of a message: S was read, R was answered, F was flagged. <code>rules.sieve</code> are the rules by which mail was sorted."},
			{"volumes/", "The data of apps in containers."},
			{"dns/", "The DNS records of each domain, as a zone file. Most providers can import one. Change the addresses in it to those of the new server."},
			{"settings.json", "How everything was set: sites with their domains, databases with their users, apps, jobs, mail addresses, SSH keys. Programs can read it, and so can you."},
		},
		missing: "What is not in it",
		left: []string{
			"Passwords. Nobody can read them here, so you set new ones.", "Secrets that were entered for apps: you have them where you got them.",
			"Contacts in webmail. Whoever has the mailbox exports them there, under Contacts.", "Certificates. The next host gets new ones at no cost.",
			"A folder that is not there means that there was nothing of the kind.",
		},
		day: "2 January 2006",
	},
	"de": {
		title: "Alles aus dem Projekt %s", intro: "Das ist, was Sie bei %s hatten, gepackt am %s. Sie können es aufheben oder zu einem anderen Anbieter mitnehmen.",
		parts: [][2]string{
			{"files/", "Die Dateien des Projekts mit seinen Websites. Jede Website liegt in dem Ordner, den sie hatte, zum Beispiel <code>files/sites/main/public</code>."},
			{"databases/", "Jede Datenbank als SQL. Ihr nächster Anbieter kann sie laden: <code>mariadb NAME &lt; NAME.sql</code> oder <code>psql NAME &lt; NAME.sql</code>. Auch phpMyAdmin und Adminer importieren sie. Für einen Server mit MySQL statt MariaDB entfernen Sie die erste Zeile, wenn darin <code>sandbox mode</code> steht."},
			{"mail/", "Die Postfächer, mit einem Ordner für jede Adresse. Jede Nachricht ist eine Datei, die Mailprogramme öffnen. In Thunderbird können Sie viele auf einmal in einen Ihrer Ordner ziehen. Buchstaben am Ende eines Namens sagen, was aus der Nachricht wurde: S wurde gelesen, R beantwortet, F markiert. <code>rules.sieve</code> sind die Regeln, nach denen E-Mails sortiert wurden."},
			{"volumes/", "Die Daten von Apps in Containern."},
			{"dns/", "Die DNS-Einträge jeder Domain als Zonendatei. Die meisten Anbieter können sie importieren. Ersetzen Sie darin die Adressen durch die des neuen Servers."},
			{"settings.json", "Wie alles eingestellt war: Websites mit ihren Domains, Datenbanken mit ihren Benutzern, Apps, Aufgaben, Mailadressen, SSH-Schlüssel. Programme können es lesen, und Sie auch."},
		},
		missing: "Was nicht darin ist",
		left: []string{
			"Passwörter. Hier kann sie niemand lesen, also vergeben Sie neue.", "Geheime Angaben, die für Apps eingetragen waren: Sie haben sie dort, wo Sie sie bekommen haben.",
			"Kontakte im Webmail. Wer das Postfach hat, exportiert sie dort unter Kontakte.", "Zertifikate. Der nächste Anbieter holt kostenlos neue.",
			"Ein Ordner, der fehlt, heißt, dass es nichts davon gab.",
		},
		day: "02.01.2006",
	},
}

func alongPage(project, host, language string, now time.Time) string {
	w, ok := along[language]
	if !ok {
		language = "en"
		w = along[language]
	}
	if host == "" {
		host = "Innkeeper"
	}
	title := html.EscapeString(fmt.Sprintf(w.title, project))
	var b strings.Builder
	fmt.Fprintf(&b, "<!doctype html>\n<html lang=%q>\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>%s</title>\n", language, title)
	b.WriteString("<style>body{font:16px/1.5 system-ui,sans-serif;max-width:44rem;margin:2rem auto;padding:0 1rem;color-scheme:light dark}dt{font-weight:600;margin-top:1rem}dd{margin:0}</style>\n</head>\n<body>\n")
	fmt.Fprintf(&b, "<h1>%s</h1>\n<p>%s</p>\n<dl>\n", title, html.EscapeString(fmt.Sprintf(w.intro, host, now.UTC().Format(w.day))))
	for _, p := range w.parts {
		fmt.Fprintf(&b, "<dt><code>%s</code></dt>\n<dd>%s</dd>\n", p[0], p[1])
	}
	fmt.Fprintf(&b, "</dl>\n<h2>%s</h2>\n<ul>\n", w.missing)
	for _, l := range w.left {
		fmt.Fprintf(&b, "<li>%s</li>\n", l)
	}
	b.WriteString("</ul>\n</body>\n</html>\n")
	return b.String()
}
