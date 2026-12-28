// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"

	// The methods that the assistant looks at things with.
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/guard/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/jobs/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/update/v1"
)

const (
	// largest is how much of what it looked at the model gets to see, in bytes, and
	// longestText how much of a single text in it.
	largest     = 24 << 10
	longestText = 2_000
	// mostPoints is into how many spans the numbers over a time are gathered.
	mostPoints = 48
)

// look is something that the assistant can look at: a method of Innkeeper's own API that
// changes nothing (ADR-0042, decision 10). TestLooks holds them to that.
type look struct {
	// name is the tool's, and about says to the model what it is good for.
	name, about string
	// title is it in the panel's words, to which " of NAME" is added.
	title  string
	method string
	// fields are those of the request that the model may set, and what each is; needs are
	// those that it has to.
	fields map[string]string
	needs  []string
	// fixed is what is always asked.
	fixed map[string]any
	// without are parts of the answer that the model does not get to see, wherever they are.
	without []string
	// only is where it is there, if not in both places: some look at all projects for whoever runs
	// the servers, and at one for the support desk.
	only place
	// open says that everybody can see it, also of a ticket that is nobody's.
	open bool
}

type place string

const (
	servers place = "servers"
	desk    place = "desk"
)

const (
	aServer  = "The server's ID, from list_servers."
	aProject = "The project's ID, from list_projects."
	aSite    = "The site's ID, from list_sites."
	aRange   = "How far back: TIME_RANGE_HOUR, TIME_RANGE_DAY, TIME_RANGE_WEEK or TIME_RANGE_QUARTER."
	someLine = "How many of the last lines, at most 200. Begin with 50."
)

// looks are all that the assistant can look at. None gets files, mail, the contents of
// databases, or the values of an app's environment. None asks anybody outside about a name
// that the model could choose, which could carry something out.
var looks = []look{
	{name: "list_servers", title: "The servers", about: "All servers: system, memory, roles, whether they are online, and how it is with updates of the system.", method: "innkeeper.node.v1.NodeService.ListNodes", without: []string{"sshHostKeys", "cgroupControllers"}},
	{name: "server_numbers", title: "The numbers", about: "A server's processors, memory, disks, network and requests over time, and its services as they are now. Shares are from 0 to 1. Each value over time is the highest in its span.", method: "innkeeper.monitor.v1.MonitorService.GetServerMetrics", fields: map[string]string{"nodeId": aServer, "range": aRange}, needs: []string{"nodeId", "range"}},
	{name: "list_alerts", title: "The alerts", about: "What is wrong now, and what was in the last days. Look here first when something does not work.", method: "innkeeper.monitor.v1.MonitorService.ListAlerts", fields: map[string]string{"accountId": "Only those about this project's ID; leave it out for all."}, only: servers},
	{name: "status_page", title: "The status page", about: "What the host says about faults and planned work that concern many, if anything.", method: "innkeeper.answers.v1.StatusService.ReadStatus", only: desk, open: true, without: []string{"concernsYou"}},
	{name: "project_alerts", title: "The alerts", about: "What is wrong in a project now, and what was in the last days. Look here first when something does not work.", method: "innkeeper.monitor.v1.MonitorService.ListAlerts", fields: map[string]string{"accountId": aProject}, needs: []string{"accountId"}, only: desk},
	{name: "list_advice", title: "The advice", about: "What Innkeeper finds not right on the servers and in the projects, with why and what to do.", method: "innkeeper.advice.v1.AdviceService.ListAdvice"},
	{name: "project_advice", title: "The advice", about: "What Innkeeper finds not right in a project, with why and what to do.", method: "innkeeper.advice.v1.AdviceService.ListProjectAdvice", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}, only: desk},
	{name: "list_projects", title: "The projects", about: "All projects: their server, limits, state and disk space. A project has a system user of its own with the same name.", method: "innkeeper.hosting.v1.HostingService.ListAccounts", without: []string{"permissions"}},
	{name: "project_numbers", title: "The numbers", about: "What a project used of processors, memory and disk over time. Each value is the highest in its span.", method: "innkeeper.monitor.v1.MonitorService.GetProjectMetrics", fields: map[string]string{"accountId": aProject, "range": aRange}, needs: []string{"accountId", "range"}},
	{name: "project_limits", title: "The limits", about: "What a project may have by its plan, and how much of it is in use.", method: "innkeeper.plan.v1.PlanService.ReadProjectLimits", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}},
	{name: "list_sites", title: "The sites", about: "A project's sites: domains, kind, state, version of PHP, and the DNS records that they need.", method: "innkeeper.hosting.v1.SiteService.ListSites", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}},
	{name: "check_domains", title: "The check of the domains", about: "Whether a site's domains lead to the server in the DNS, and how it is with their certificates.", method: "innkeeper.hosting.v1.SiteService.CheckDomains", fields: map[string]string{"siteId": aSite}, needs: []string{"siteId"}},
	{name: "site_log", title: "The log", about: "The end of a site's log: SITE_LOG_ERROR has the errors of the web server and PHP, and SITE_LOG_ACCESS the requests.", method: "innkeeper.hosting.v1.SiteService.ReadSiteLog", fields: map[string]string{"siteId": aSite, "log": "SITE_LOG_ERROR or SITE_LOG_ACCESS.", "lines": someLine}, needs: []string{"siteId", "log", "lines"}},
	{name: "site_traffic", title: "The requests", about: "Requests to a site over time, how many failed, and how long they took. Each value is the highest in its span.", method: "innkeeper.monitor.v1.MonitorService.GetSiteTraffic", fields: map[string]string{"siteId": aSite, "range": aRange}, needs: []string{"siteId", "range"}},
	{name: "wordpress", title: "The WordPress", about: "A site's WordPress: its version, plugins and themes, and which have a newer one. Only for sites that have WordPress.", method: "innkeeper.hosting.v1.WordPressService.ReadWordPress", fields: map[string]string{"siteId": aSite}, needs: []string{"siteId"}, without: []string{"administrators"}},
	{name: "list_apps", title: "The apps", about: "A project's own programs: web apps, workers and scheduled jobs, with their state.", method: "innkeeper.hosting.v1.ProcessService.ListProcesses", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}, without: []string{"value", "runtimes"}},
	{name: "app_log", title: "The log", about: "The end of the log of a web app, worker or job.", method: "innkeeper.hosting.v1.ProcessService.ReadProcessLog", fields: map[string]string{"id": "The app's ID, from list_apps.", "lines": someLine, "runId": "Only of this run of a job, from job_runs."}, needs: []string{"id", "lines"}},
	{name: "job_runs", title: "The runs", about: "When a scheduled job ran, and how that ended.", method: "innkeeper.hosting.v1.ProcessService.ListProcessRuns", fields: map[string]string{"id": "The job's ID, from list_apps."}, needs: []string{"id"}},
	{name: "app_build", title: "The last build", about: "The output of an app's last build.", method: "innkeeper.hosting.v1.ProcessService.ReadProcessBuild", fields: map[string]string{"id": "The app's ID, from list_apps.", "lines": someLine}, needs: []string{"id", "lines"}},
	{name: "list_container_apps", title: "The container apps", about: "A project's container apps, with their services, images and states.", method: "innkeeper.hosting.v1.ContainerAppService.ListContainerApps", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}, without: []string{"value", "file", "registryLogins"}},
	{name: "container_log", title: "The log", about: "The end of the log of a container app's service.", method: "innkeeper.hosting.v1.ContainerAppService.ReadContainerLog", fields: map[string]string{"id": "The container app's ID, from list_container_apps.", "service": "The service's name, from list_container_apps.", "lines": someLine}, needs: []string{"id", "service", "lines"}},
	{name: "list_databases", title: "The databases", about: "A project's databases and their users, with their states.", method: "innkeeper.hosting.v1.DatabaseService.ListDatabases", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}},
	{name: "database_sizes", title: "The sizes of databases", about: "How large a project's databases are.", method: "innkeeper.hosting.v1.DatabaseService.ReadDatabaseSizes", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}},
	{name: "list_backups", title: "The backups", about: "A project's backups: when, how large, and what went wrong.", method: "innkeeper.backup.v1.BackupService.ListBackups", fields: map[string]string{"accountId": aProject}, needs: []string{"accountId"}},
	{name: "backup_problems", title: "The projects without a good backup", about: "The projects whose backups fail or are old, and whether there is a place for backups at all.", method: "innkeeper.backup.v1.BackupService.ListBackupProblems"},
	{name: "harmful_files", title: "The harmful files", about: "Files of a project that look harmful, or are not as their makers published them.", method: "innkeeper.hosting.v1.FileCheckService.GetFileCheck", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}},
	{name: "attacks", title: "Who was kept out", about: "Who guessed passwords and is kept out, by service, and since when.", method: "innkeeper.guard.v1.GuardService.GetGuard"},
	{name: "firewall", title: "The firewall", about: "Which ports a server's firewall lets through.", method: "innkeeper.firewall.v1.FirewallService.GetFirewall", fields: map[string]string{"nodeId": aServer}, needs: []string{"nodeId"}},
	{name: "open_ports", title: "The open ports", about: "Which programs on a server wait for connections, and on which ports.", method: "innkeeper.firewall.v1.FirewallService.ListListeners", fields: map[string]string{"nodeId": aServer}, needs: []string{"nodeId"}},
	{name: "mail_server", title: "The mail server", about: "How it is with a server's mail server, and whether a list of senders of spam has its address.", method: "innkeeper.hosting.v1.MailServerService.GetMailServer", fields: map[string]string{"nodeId": aServer}, needs: []string{"nodeId"}},
	{name: "mail_waiting", title: "The mail that waits", about: "Messages that a server could not deliver yet, and why. Without their contents.", method: "innkeeper.hosting.v1.MailServerService.ListMailQueue", fields: map[string]string{"nodeId": aServer}, needs: []string{"nodeId"}},
	{name: "list_mail", title: "The mailboxes", about: "A project's domains with mail, their mailboxes, and who was stopped from sending.", method: "innkeeper.hosting.v1.MailService.ListMail", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}, without: []string{"passwords"}},
	{name: "mail_trace", title: "The messages", about: "What became of a project's messages of the last days, and what the other server said. Without their contents and subjects.", method: "innkeeper.hosting.v1.MailService.ListMessages", fields: map[string]string{"projectId": aProject, "days": "How many days back, at most 14.", "search": "Only messages with this in an address."}, needs: []string{"projectId", "days"}},
	{name: "list_zones", title: "The domains", about: "The domains of a project whose DNS is here, and whether they lead here.", method: "innkeeper.hosting.v1.ZoneService.ListZones", fields: map[string]string{"projectId": aProject}, needs: []string{"projectId"}},
	{name: "dns_records", title: "The DNS records", about: "All DNS records of a domain whose DNS is here.", method: "innkeeper.hosting.v1.ZoneService.GetZone", fields: map[string]string{"zoneId": "The domain's ID, from list_zones."}, needs: []string{"zoneId"}},
	{name: "innkeeper_updates", title: "The updates of Innkeeper", about: "Which version of Innkeeper runs, and whether a newer one waits.", method: "innkeeper.update.v1.UpdateService.GetUpdates"},
	{name: "audit_log", title: "The audit log", about: "What people did in the panel lately, the newest first.", method: "innkeeper.audit.v1.AuditService.ListEvents", fixed: map[string]any{"pageSize": 50}, fields: map[string]string{"beforeId": "Only what is older than this event's ID."}, without: []string{"actorUserId"}},
	{name: "background_jobs", title: "The background jobs", about: "The control plane's own work that failed or waits.", method: "innkeeper.jobs.v1.JobService.ListJobs", fixed: map[string]any{"pageSize": 30}, fields: map[string]string{"states": "Only those in these states, such as JOB_STATE_RETRYABLE."}, without: []string{"argsJson", "outputJson"}},
}

// atServers are the looks for whoever runs the servers.
func atServers(l look) bool { return l.only != desk }

// atDesk are those for an answer to a customer (ADR-0056, decision 4): what somebody could see
// who only reads in the customer's panel. Whether they may is checked at each look by the
// control plane. This only spares the model those that would fail.
func atDesk(l look) bool {
	m, err := l.descriptor()
	return err == nil && l.only != servers && (l.open || auth.CustomerCan(auth.CustomerReadOnly, auth.RuleOf(m).Permission))
}

// forAll are those of them that are there for everybody.
func forAll(l look) bool { return l.open && atDesk(l) }

func lookOf(name string, among func(look) bool) (look, bool) {
	i := slices.IndexFunc(looks, func(l look) bool { return l.name == name && among(l) })
	if i < 0 {
		return look{}, false
	}
	return looks[i], true
}

// descriptor returns the look's method, if it is one that changes nothing.
func (l look) descriptor() (protoreflect.MethodDescriptor, error) {
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(l.method))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", l.method, err)
	}
	m, ok := d.(protoreflect.MethodDescriptor)
	if !ok {
		return nil, fmt.Errorf("%s is no method", l.method)
	}
	if o, ok := m.Options().(*descriptorpb.MethodOptions); !ok || o.GetIdempotencyLevel() != descriptorpb.MethodOptions_NO_SIDE_EFFECTS || m.IsStreamingClient() || m.IsStreamingServer() {
		return nil, fmt.Errorf("%s may change something", l.method)
	}
	return m, nil
}

// tools are some of the looks as a model has them.
func tools(among func(look) bool) ([]llm.Tool, error) {
	out := make([]llm.Tool, 0, len(looks))
	for _, l := range looks {
		m, err := l.descriptor()
		if err != nil {
			return nil, err
		}
		if !among(l) {
			continue
		}
		t := llm.Tool{Name: l.name, Description: l.about, Fields: map[string]any{}, Required: l.needs}
		for name, about := range l.fields {
			f := m.Input().Fields().ByJSONName(name)
			if f == nil {
				return nil, fmt.Errorf("%s has no field %s", l.method, name)
			}
			one := map[string]any{"type": "string"}
			switch f.Kind() { //nolint:exhaustive // all others are texts in JSON
			case protoreflect.Uint32Kind, protoreflect.Int32Kind:
				one["type"] = "integer"
			case protoreflect.BoolKind:
				one["type"] = "boolean"
			case protoreflect.EnumKind:
				var values []string
				for i := range f.Enum().Values().Len() {
					if v := f.Enum().Values().Get(i); v.Number() != 0 {
						values = append(values, string(v.Name()))
					}
				}
				one["enum"] = values
			}
			if f.IsList() {
				one = map[string]any{"type": "array", "items": one}
			}
			one["description"] = about
			t.Fields[name] = one
		}
		out = append(out, t)
	}
	return out, nil
}

// request makes the look's request of what the model sent. An error is for the model.
func (l look) request(input []byte) ([]byte, map[string]any, error) {
	m, err := l.descriptor()
	if err != nil {
		return nil, nil, err
	}
	in := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(input))
	d.UseNumber()
	if err := d.Decode(&in); err != nil || d.More() {
		return nil, nil, errors.New("the input is not a JSON object")
	}
	for k, v := range in {
		if _, ok := l.fields[k]; !ok {
			return nil, nil, fmt.Errorf("%s has no field %q", l.name, k)
		}
		if v == nil {
			delete(in, k)
		}
	}
	for _, k := range l.needs {
		if v, ok := in[k]; !ok || v == "" {
			return nil, nil, fmt.Errorf("%s needs %s: %s", l.name, k, l.fields[k])
		}
	}
	if n, ok := in["lines"].(json.Number); ok {
		if v, err := n.Int64(); err == nil {
			in["lines"] = min(max(v, 1), 200)
		}
	}
	all := map[string]any{}
	for k, v := range l.fixed {
		all[k] = v
	}
	for k, v := range in {
		all[k] = v
	}
	b, err := json.Marshal(all)
	if err != nil {
		return nil, nil, err
	}
	msg := dynamicpb.NewMessage(m.Input())
	if err := protojson.Unmarshal(b, msg); err != nil {
		return nil, nil, fmt.Errorf("the input does not fit: %s", strings.TrimPrefix(strings.ReplaceAll(err.Error(), "\u00a0", " "), "proto: "))
	}
	b, err = protojson.Marshal(msg)
	return b, in, err
}

// names has what the assistant has seen so far, by ID, for people who read what it looks
// at.
type names map[string]string

func (n names) learn(v any) {
	switch v := v.(type) {
	case map[string]any:
		if id, ok := v["id"].(string); ok && len(n) < 5_000 {
			for _, k := range []string{"name", "domain", "address"} {
				if s, ok := v[k].(string); ok && s != "" {
					n[id] = s
					break
				}
			}
		}
		for _, x := range v {
			n.learn(x)
		}
	case []any:
		for _, x := range v {
			n.learn(x)
		}
	}
}

// titleOf says what a look is about, such as "The log of shop".
func (n names) titleOf(l look, in map[string]any) string {
	t := l.title
	for _, k := range l.needs {
		s, _ := in[k].(string)
		if name := n[s]; name != "" {
			t += " of " + name
			break
		}
	}
	return t
}

// see calls the look's method for whoever asks, or as part of a look at a customer's panel, and
// returns what the model gets to see, and the names of what is in it.
func (s *Service) see(ctx context.Context, as string, l look, request []byte) (string, names, error) {
	i := strings.LastIndexByte(l.method, '.')
	b, err := s.cfg.Call(ctx, as, l.method[:i]+"/"+l.method[i+1:], request)
	if err != nil {
		if ce := (*connect.Error)(nil); errors.As(err, &ce) {
			return "", nil, ce
		}
		return "", nil, err
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return "", nil, err
	}
	seen := names{}
	seen.learn(v)
	text, err := shape(v, l.without)
	return text, seen, err
}

// shape makes an answer short enough: without what is not for the model, with numbers over
// time in fewer spans, and with an end to long lists.
func shape(v any, without []string) (string, error) {
	v = slim(v, without)
	m, ok := v.(map[string]any)
	if !ok {
		return "", errors.New("the answer is no object")
	}
	if len(m) == 0 {
		return "There is nothing.", nil
	}
	all := map[string]int{} // how long the lists were
	b, err := encode(m)
	for err == nil && len(b) > largest {
		// The longest list loses its end, but for a log, whose end is the newest.
		key, size := "", 0
		for k, x := range m {
			if l, ok := x.([]any); ok && len(l) > 1 {
				if n, _ := encode(l); len(n) > size {
					key, size = k, len(n)
				}
			}
		}
		if key == "" {
			return strings.ToValidUTF8(string(b[:largest]), "") + "… (cut off here)", nil
		}
		l := m[key].([]any)
		keep := max(1, min(len(l)-1, len(l)*max(largest-(len(b)-size), largest/4)/size))
		if all[key] == 0 {
			all[key] = len(l)
		}
		note := fmt.Sprintf("only the first %d of %d are here", keep, all[key])
		if key == "lines" {
			l = l[len(l)-keep:]
			note = fmt.Sprintf("only the last %d lines are here", keep)
		} else {
			l = l[:keep]
		}
		m[key], m[key+"_cut"] = l, note
		b, err = encode(m)
	}
	return string(b), err
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // a log is to be read as it is
	err := e.Encode(v)
	return bytes.TrimSpace(b.Bytes()), err
}

func slim(v any, without []string) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if slices.Contains(without, k) {
				delete(v, k)
				continue
			}
			if l, ok := x.([]any); ok && k == "points" && len(l) > mostPoints {
				x = gather(l)
			}
			v[k] = slim(x, without)
		}
	case []any:
		for i := range v {
			v[i] = slim(v[i], without)
		}
	case string:
		if len(v) > longestText {
			return strings.ToValidUTF8(v[:longestText], "") + "… (cut off here)"
		}
		return strings.ToValidUTF8(v, "")
	case json.Number:
		if f, err := v.Float64(); err == nil && strings.ContainsAny(v.String(), ".eE") && !math.IsInf(f, 0) {
			return json.Number(strconv.FormatFloat(f, 'g', 3, 64))
		}
	}
	return v
}

// gather makes fewer points of many: each has the highest of every number in its span.
func gather(points []any) []any {
	per := (len(points) + mostPoints - 1) / mostPoints
	var out []any
	for span := range slices.Chunk(points, per) {
		one := map[string]any{}
		for _, p := range span {
			m, ok := p.(map[string]any)
			if !ok {
				continue
			}
			for k, x := range m {
				old, there := one[k]
				if !there {
					one[k] = x
					continue
				}
				if a, ok := number(old); ok && k != "at" {
					if b, ok := number(x); ok && b > a {
						one[k] = x
					}
				}
			}
		}
		out = append(out, one)
	}
	return out
}

// number reads a number, which JSON has as a text if it is a large one.
func number(v any) (float64, bool) {
	s := ""
	switch v := v.(type) {
	case json.Number:
		s = v.String()
	case string:
		if len(v) < 21 && utf8.ValidString(v) && strings.Trim(v, "0123456789") == "" {
			s = v
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}
