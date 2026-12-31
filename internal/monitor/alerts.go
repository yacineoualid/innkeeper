// SPDX-License-Identifier: AGPL-3.0-only

package monitor

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	monitorv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/monitor/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The kinds of alerts, as the database has them (ADR-0029, decision 5).
const (
	kindDisk        = "disk"
	kindService     = "service"
	kindServer      = "server"
	kindCertificate = "certificate"
	kindSite        = "site"
	kindProject     = "project"
	kindLimit       = "limit"
	kindDNSSEC      = "dnssec"
	kindMail        = "mail"
	kindMailList    = "mail_list"
	kindFiles       = "files"
	kindBusy        = "busy"
)

// Whether the staff hear of what is wrong with a customer's project: they too, or they alone.
const (
	staffToo  = "too"
	staffOnly = "only"
)

var alertKinds = map[string]monitorv1.AlertKind{
	kindDisk: monitorv1.AlertKind_ALERT_KIND_DISK, kindService: monitorv1.AlertKind_ALERT_KIND_SERVICE,
	kindServer: monitorv1.AlertKind_ALERT_KIND_SERVER, kindCertificate: monitorv1.AlertKind_ALERT_KIND_CERTIFICATE,
	kindSite: monitorv1.AlertKind_ALERT_KIND_SITE, kindProject: monitorv1.AlertKind_ALERT_KIND_PROJECT,
	kindLimit: monitorv1.AlertKind_ALERT_KIND_LIMIT, kindDNSSEC: monitorv1.AlertKind_ALERT_KIND_DNSSEC,
	kindMail: monitorv1.AlertKind_ALERT_KIND_MAIL, kindMailList: monitorv1.AlertKind_ALERT_KIND_MAIL_LIST,
	kindFiles: monitorv1.AlertKind_ALERT_KIND_FILES, kindBusy: monitorv1.AlertKind_ALERT_KIND_BUSY,
}

const (
	// judgeEvery is how often the rules are looked at.
	judgeEvery = 20 * time.Second
	// A disk is filling up from diskFull on, nearly full from diskGrave on, and
	// well again under diskWell.
	diskFull, diskGrave, diskWell = 0.90, 0.97, 0.85
	// The same goes for a project and its limit; from projectFull on it is full:
	// what it writes seldom fits to the last byte.
	projectFull = 0.99
	// silentAfter is how long a server may say nothing.
	silentAfter = 5 * time.Minute
	// serviceMinutes is in how many minutes in a row a service did not run.
	serviceMinutes = 5
	// A site is down after checksBad checks that failed in a row, and up again
	// after checksGood that went well.
	checksBad, checksGood = 3, 2
	// fresh is how old the last check of a site may be to say anything new.
	fresh = 15 * time.Minute
	// forgotten is how old it may be to leave an alert as it is.
	forgotten = time.Hour
	// certificateLeft is how long before its end a certificate should have been
	// renewed: the edge does so when a third of its time is left.
	certificateLeft = 10 * 24 * time.Hour
	// A limit that did harm is told of once a day at most: what it did in the
	// last limitDay is one alert (ADR-0035, decision 17). That is less than
	// remindEvery, so that what happened once is told once.
	limitDay = 22 * time.Hour
	// Something of a new customer's is busy if it uses nearly all that it may of the processor for
	// busyFor. Digging for coins looks like that, and few sites do (ADR-0052, decision 11). It is
	// over once it uses half of that.
	busyFor            = 3 * time.Hour
	busyFrom, busyWell = 0.80, 0.40
	// showEnded is how long an alert is shown after it is over, and keepEnded
	// how long it is kept.
	showEnded = 7 * 24 * time.Hour
	keepEnded = 90 * 24 * time.Hour

	maxProblem = 300
)

// serviceNames are the services' names for people.
var serviceNames = map[nodev1.ServerService]string{
	nodev1.ServerService_SERVER_SERVICE_EDGE: "the edge", nodev1.ServerService_SERVER_SERVICE_WEB_SERVER: "Apache",
	nodev1.ServerService_SERVER_SERVICE_MARIADB: "MariaDB", nodev1.ServerService_SERVER_SERVICE_POSTGRESQL: "PostgreSQL",
	nodev1.ServerService_SERVER_SERVICE_NAME_SERVER:   "the name server",
	nodev1.ServerService_SERVER_SERVICE_MAIL_SERVER:   "the mail server",
	nodev1.ServerService_SERVER_SERVICE_MAILBOXES:     "the server for mailboxes",
	nodev1.ServerService_SERVER_SERVICE_SPAM_FILTER:   "the spam filter",
	nodev1.ServerService_SERVER_SERVICE_ATTACK_FILTER: "the filter for attacks",
}

// about is what an alert is about.
type about struct {
	kind, subject string
	node, site    uuid.UUID
	// project is for an alert of the project itself.
	project uuid.UUID
}

// finding is what the rules say of it now. One that is not wrong enough to
// begin an alert, or of which nothing new is known, leaves an alert as it is.
type finding struct {
	wrong, grave bool
	summary      string
	// staff says whether the staff hear of it, if it is about a customer's project.
	staff string
}

// judge looks at all servers and sites, and begins and ends alerts.
func (s *Service) judge(ctx context.Context) error {
	now := s.cfg.Now()
	return s.store.Tx(ctx, func(q *db.Queries) error {
		open, err := q.LockAlerts(ctx)
		if err != nil {
			return err
		}
		found, silent, err := s.look(ctx, q, now)
		if err != nil {
			return err
		}
		for _, a := range open {
			k := about{kind: a.Kind, subject: a.Subject, node: a.NodeID}
			if a.SiteID != nil {
				k.site = *a.SiteID
			}
			if a.AccountID != nil {
				k.project = *a.AccountID
			}
			f, ok := found[k]
			delete(found, k)
			switch {
			// Nothing is known of what is on a server that says nothing.
			case !ok && a.Kind != kindServer && silent[a.NodeID]:
			case !ok:
				err = q.EndAlert(ctx, db.EndAlertParams{ID: a.ID, Now: now})
			case f.wrong && (f.grave != a.Grave || f.summary != a.Summary || f.staff != a.Staff):
				err = q.ChangeAlert(ctx, db.ChangeAlertParams{ID: a.ID, Grave: f.grave, Summary: f.summary, Staff: f.staff})
			}
			if err != nil {
				return err
			}
		}
		for k, f := range found {
			if !f.wrong {
				continue
			}
			p := db.BeginAlertParams{Kind: k.kind, Subject: k.subject, NodeID: k.node, Grave: f.grave, Summary: f.summary, Staff: f.staff, Now: now}
			if k.site != uuid.Nil {
				p.SiteID = &k.site
			}
			if k.project != uuid.Nil {
				p.AccountID = &k.project
			}
			if err := q.BeginAlert(ctx, p); err != nil {
				return err
			}
		}
		return nil
	})
}

// look returns what the rules find, and the servers of which nothing is known.
func (s *Service) look(ctx context.Context, q *db.Queries, now time.Time) (map[about]finding, map[uuid.UUID]bool, error) {
	found, silent := map[about]finding{}, map[uuid.UUID]bool{}
	servers, err := q.ListNodes(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	states, err := q.RecentServerStates(ctx, now.Add(-(serviceMinutes+2)*time.Minute))
	if err != nil {
		return nil, nil, err
	}
	byNode := map[uuid.UUID][]db.RecentServerStatesRow{}
	for _, r := range states {
		byNode[r.NodeID] = append(byNode[r.NodeID], r)
	}
	noEdge, there := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, n := range servers {
		there[n.ID] = true
		if n.LastSeenAt == nil {
			silent[n.ID] = true // it never connected
			continue
		}
		quiet := now.Sub(*n.LastSeenAt)
		if quiet >= nodes.OnlineWindow {
			silent[n.ID] = true
			// After a start of the control plane, the servers get as long to
			// connect again.
			found[about{kind: kindServer, node: n.ID}] = finding{
				wrong: quiet >= silentAfter && now.Sub(s.started) >= silentAfter, grave: true,
				summary: fmt.Sprintf("the server %s has not been heard from since %s", n.Name, s.when(*n.LastSeenAt)),
			}
			continue
		}
		rows := byNode[n.ID]
		if len(rows) == 0 {
			silent[n.ID] = true
			continue
		}
		if err := lookAtDisks(found, n, rows[0]); err != nil {
			return nil, nil, err
		}
		if noEdge[n.ID], err = lookAtServices(found, n, rows); err != nil {
			return nil, nil, err
		}
	}
	if err := s.lookAtSites(ctx, q, found, there, silent, noEdge, now); err != nil {
		return nil, nil, err
	}
	if err := lookAtProjects(ctx, q, found, there, silent, now); err != nil {
		return nil, nil, err
	}
	if err := lookAtLimits(ctx, q, found, there, silent, now); err != nil {
		return nil, nil, err
	}
	if err := lookAtSignatures(ctx, q, found); err != nil {
		return nil, nil, err
	}
	if err := lookAtFiles(ctx, q, found, there); err != nil {
		return nil, nil, err
	}
	if err := lookAtMail(ctx, q, found, there, silent, now); err != nil {
		return nil, nil, err
	}
	if err := lookAtNewcomers(ctx, q, found, there, silent, now); err != nil {
		return nil, nil, err
	}
	return found, silent, s.lookAtCertificates(ctx, q, found, silent, now)
}

func lookAtDisks(found map[about]finding, n db.Node, last db.RecentServerStatesRow) error {
	disks, err := decode[disk](last.Disks)
	if err != nil {
		return err
	}
	for _, d := range disks {
		full := d.fullest()
		if full < diskWell {
			continue
		}
		what := "is full to"
		if d.Files > 0 && float64(d.FilesUsed)/float64(d.Files) >= full {
			what = "has room for no more files soon: it has used"
		}
		found[about{kind: kindDisk, subject: d.Path, node: n.ID}] = finding{
			wrong: full >= diskFull, grave: full >= diskGrave,
			summary: fmt.Sprintf("the disk %s of %s %s %d%%", d.Path, n.Name, what, int(full*100)),
		}
	}
	return nil
}

// lookAtProjects finds the projects that have used up most of their disk space,
// or of the files that go with it (ADR-0031, decision 13).
func lookAtProjects(ctx context.Context, q *db.Queries, found map[about]finding, there, silent map[uuid.UUID]bool, now time.Time) error {
	rows, err := q.ListProjectDisks(ctx, now.Add(-fresh))
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !there[r.NodeID] || silent[r.NodeID] {
			continue
		}
		most := r.DiskBytes / account.BytesPerFile
		space, files := float64(r.DiskUsed)/float64(r.DiskBytes), float64(r.Files)/float64(most)
		used := max(space, files)
		if used < diskWell {
			continue
		}
		of := "its disk space of " + sizeText(r.DiskBytes)
		if files > space {
			of = fmt.Sprintf("the %d files that it may have", most)
		}
		f := finding{wrong: used >= diskFull, grave: used >= projectFull, summary: fmt.Sprintf("the project %s has used %d%% of %s", r.Name, int(used*100), of)}
		if f.grave {
			f.summary = fmt.Sprintf("the project %s is full: it has used all of %s, and cannot write any more", r.Name, of)
		}
		found[about{kind: kindProject, subject: r.Name, node: r.NodeID, project: r.ID}] = f
	}
	return nil
}

// lookAtLimits finds the projects whose limits did harm in the last day: somebody
// did not get what they wanted. Being slowed down is what a limit is for, and is
// only shown (ADR-0035, decision 17).
func lookAtLimits(ctx context.Context, q *db.Queries, found map[about]finding, there, silent map[uuid.UUID]bool, now time.Time) error {
	rows, err := q.LimitsThatHarmed(ctx, now.Add(-limitDay))
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !there[r.NodeID] || silent[r.NodeID] {
			continue
		}
		var what []string
		say := func(n int64, one, many string) {
			switch {
			case n == 1:
				what = append(what, one)
			case n > 1:
				what = append(what, fmt.Sprintf(many, n))
			}
		}
		say(r.VisitorsRefused, "a visitor read that its site is busy", "%d visitors read that its site is busy")
		say(r.ProgramsEnded, "a program was ended because its memory was used up", "%d programs were ended because its memory was used up")
		say(r.ConnectionsRefused, "a connection to its databases was refused", "%d connections to its databases were refused")
		say(r.RecipientsRefused, "a recipient of its mail had to wait", "%d recipients of its mail had to wait")
		found[about{kind: kindLimit, subject: r.Name, node: r.NodeID, project: r.ID}] = finding{
			wrong: true, summary: fmt.Sprintf("the project %s reached its limits: within a day, %s", r.Name, strings.Join(what, ", and ")),
		}
	}
	return nil
}

// lookAtSignatures finds the domains that the registry says are signed with
// another key than they are here, or although they are not. It does not matter
// whether the server says anything: what the registry has is known here
// (ADR-0036, decision 24).
func lookAtSignatures(ctx context.Context, q *db.Queries, found map[about]finding) error {
	rows, err := q.SignedZonesInUse(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.Signing != "" && zone.Known(r.Name, r.Dnskey, r.FoundSigners) {
			continue
		}
		why := "the registry says that it is signed (DNSSEC), and it is not"
		if r.Signing != "" {
			why = "the registry has another key for it (DNSSEC) than it is signed with"
		}
		found[about{kind: kindDNSSEC, subject: r.Name, node: r.NodeID, project: r.AccountID}] = finding{
			wrong: true, grave: true, summary: fmt.Sprintf("large parts of the internet do not find the domain %s: %s", r.Name, why),
		}
	}
	return nil
}

// lookAtMail finds the senders that a server stopped, as they behaved like a spammer
// (ADR-0038, decision 11).
func lookAtMail(ctx context.Context, q *db.Queries, found map[about]finding, there, silent map[uuid.UUID]bool, now time.Time) error {
	servers, err := q.ListLiveNodeObjects(ctx, post.ServerKind)
	if err != nil {
		return err
	}
	for _, s := range servers {
		r := &agentv1.MailServerReport{}
		if !there[s.NodeID] || silent[s.NodeID] || len(s.Report) == 0 || proto.Unmarshal(s.Report, r) != nil {
			continue
		}
		lookAtLists(found, s.NodeID, r.GetLists())
		if len(r.GetStops()) == 0 {
			continue
		}
		projects, err := q.MailProjectsOnNode(ctx, s.NodeID)
		if err != nil {
			return err
		}
		ids := map[string]uuid.UUID{}
		for _, p := range projects {
			ids[p.Name] = p.ID
		}
		gone, err := q.MailLetGoOnNode(ctx, db.MailLetGoOnNodeParams{NodeID: s.NodeID, Since: now.Add(-post.LetGoFor)})
		if err != nil {
			return err
		}
		for _, stop := range r.GetStops() {
			id, ok := ids[stop.GetAccount()]
			if !ok || slices.ContainsFunc(gone, func(g db.MailLetGoOnNodeRow) bool { return g.StopID.String() == stop.GetId() }) {
				continue
			}
			who := "the mailbox " + stop.GetSender()
			if stop.GetMailboxId() == "" {
				who = "the project " + stop.GetSender() + " with its sites and apps"
			}
			found[about{kind: kindMail, subject: plain(stop.GetSender()), node: s.NodeID, project: id}] = finding{
				wrong: true, grave: true, summary: who + " cannot send mail for now: " + whyStopped(stop), staff: staffToo,
			}
		}
	}
	return nil
}

// lookAtFiles finds the projects with files that somebody should look at (ADR-0041,
// decision 7). What was found stays so while a server is silent.
func lookAtFiles(ctx context.Context, q *db.Queries, found map[about]finding, there map[uuid.UUID]bool) error {
	checks, err := q.ListFileChecks(ctx)
	if err != nil {
		return err
	}
	all, err := q.ListAllAcceptedFiles(ctx)
	if err != nil {
		return err
	}
	type file struct {
		project   uuid.UUID
		path, sum string
	}
	accepted := map[file]bool{}
	for _, f := range all {
		accepted[file{f.AccountID, f.Path, f.Sha256}] = true
	}
	for _, c := range checks {
		r := &agentv1.FileCheckReport{}
		if !there[c.NodeID] || proto.Unmarshal(c.Report, r) != nil {
			continue
		}
		n, harmful, first, page := 0, 0, "", ""
		for _, f := range r.GetFindings() {
			if accepted[file{c.ID, f.GetPath(), f.GetSha256()}] {
				continue
			}
			bad := len(f.GetSigns()) > 0 || f.GetVirus() != "" || f.GetKind() == agentv1.FileFindingKind_FILE_FINDING_KIND_OUT_OF_PLACE
			if n++; bad {
				harmful++
			}
			if page == "" && slices.Contains(f.GetSigns(), agentv1.FileSign_FILE_SIGN_FALSE_PAGE) {
				page = plain(f.GetPath())
			}
			if first == "" || bad && harmful == 1 {
				first = plain(f.GetPath())
			}
		}
		if n == 0 {
			continue
		}
		s := fmt.Sprintf("the project %s has %s that nobody published, or that somebody changed: %s", c.Name, files(n), first)
		if harmful > 0 {
			s = fmt.Sprintf("the project %s has %s that %s harmful: %s", c.Name, files(harmful), looks(harmful), first)
		}
		if page != "" {
			s = fmt.Sprintf("the project %s has a page that asks for a password or a card under the name of somebody else: %s", c.Name, page)
		}
		if n > 1 {
			s += fmt.Sprintf(", and %d more", n-1)
		}
		f := finding{wrong: true, grave: harmful > 0, summary: s}
		if page != "" || c.IsNew && harmful > 0 {
			f.staff = staffToo // a stranger may have put it there on purpose
		}
		found[about{kind: kindFiles, subject: c.Name, node: c.NodeID, project: c.ID}] = f
	}
	return nil
}

// lookAtNewcomers finds the projects of new customers that keep the processor busy.
func lookAtNewcomers(ctx context.Context, q *db.Queries, found map[about]finding, there, silent map[uuid.UUID]bool, now time.Time) error {
	rows, err := q.BusyNewcomers(ctx, now.Add(-busyFor))
	if err != nil {
		return err
	}
	for _, r := range rows {
		// What is known has to be of nearly all the time.
		if !there[r.NodeID] || silent[r.NodeID] || time.Duration(r.Minutes)*time.Minute < busyFor*9/10 || r.CpuPercent <= 0 {
			continue
		}
		used := float64(r.Used) / (float64(r.Seconds) * 1000 * float64(r.CpuPercent) / 100)
		if used < busyWell {
			continue
		}
		found[about{kind: kindBusy, subject: r.Name, node: r.NodeID, project: r.ID}] = finding{
			wrong: used >= busyFrom, staff: staffOnly,
			summary: fmt.Sprintf("the project %s, whose customer is new, has used %d%% of its share of the processor for %d hours", r.Name, int(min(used, 1)*100), int(busyFor.Hours())),
		}
	}
	return nil
}

func files(n int) string {
	if n == 1 {
		return "a file"
	}
	return fmt.Sprintf("%d files", n)
}

func looks(n int) string {
	if n == 1 {
		return "looks"
	}
	return "look"
}

// lookAtLists finds the addresses of a server that a list has as one of a sender of spam
// (ADR-0038, decision 17).
func lookAtLists(found map[about]finding, node uuid.UUID, lists []*agentv1.MailListing) {
	on, home := map[string][]string{}, map[string]bool{}
	for _, l := range lists {
		i := slices.IndexFunc(post.SenderLists, func(s post.SenderList) bool { return s.Zone == l.GetList() })
		if i < 0 {
			continue
		}
		switch l.GetState() {
		case agentv1.MailListState_MAIL_LIST_STATE_LISTED:
			on[l.GetAddress()] = append(on[l.GetAddress()], post.SenderLists[i].Name)
		case agentv1.MailListState_MAIL_LIST_STATE_NO_SENDER:
			home[l.GetAddress()] = true
		}
	}
	for a, names := range on {
		many := "a list"
		if len(names) > 1 {
			many = "lists"
		}
		found[about{kind: kindMailList, subject: plain(a), node: node}] = finding{
			wrong: true, grave: slices.Contains(names, post.SenderLists[0].Name),
			summary: fmt.Sprintf("the address %s is on %s of senders of spam: %s. Many providers refuse mail from it", plain(a), many, strings.Join(names, " and ")),
		}
	}
	for a := range home {
		if len(on[a]) == 0 {
			found[about{kind: kindMailList, subject: plain(a), node: node}] = finding{
				wrong: true, summary: fmt.Sprintf("Spamhaus has the address %s as one from which no mail should come. Many providers refuse mail from it", plain(a)),
			}
		}
	}
}

// whyStopped says how a sender behaved like a spammer, within an hour.
func whyStopped(s *agentv1.MailStop) string {
	switch s.GetReason() {
	case agentv1.MailStopReason_MAIL_STOP_REASON_NOBODY_THERE:
		return fmt.Sprintf("within an hour, %d of the %d addresses that it wrote to did not exist", s.GetRefused(), s.GetRecipients())
	case agentv1.MailStopReason_MAIL_STOP_REASON_SPAM:
		return fmt.Sprintf("within an hour, %d of its %d messages looked like spam", s.GetSpam(), s.GetMessages())
	case agentv1.MailStopReason_MAIL_STOP_REASON_NETWORKS:
		return fmt.Sprintf("within an hour, it was used from %d networks, so others know its password", s.GetNetworks())
	}
	return "it behaved like a spammer"
}

// sizeText writes a number of bytes as people read it, such as "10 GiB".
func sizeText(n int64) string {
	units := []string{"bytes", "KiB", "MiB", "GiB", "TiB"}
	v, unit := float64(n), 0
	for v >= 1024 && unit < len(units)-1 {
		v, unit = v/1024, unit+1
	}
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + " " + units[unit]
}

// lookAtServices reports whether the edge does not run now, too.
func lookAtServices(found map[about]finding, n db.Node, rows []db.RecentServerStatesRow) (noEdge bool, err error) {
	down := map[nodev1.ServerService]int{} // minutes in a row, up to now
	for i, r := range rows {
		services, err := decode[service](r.Services)
		if err != nil {
			return false, err
		}
		for _, v := range services {
			if !v.Running && down[v.Service] == i {
				down[v.Service]++
			}
		}
	}
	for v, minutes := range down {
		if minutes == 0 {
			continue
		}
		name := serviceNames[v]
		if name == "" {
			name = "a service"
		}
		found[about{kind: kindService, subject: fmt.Sprint(int32(v)), node: n.ID}] = finding{
			wrong: minutes >= serviceMinutes, grave: true, summary: fmt.Sprintf("%s does not run on %s", name, n.Name),
		}
	}
	return down[nodev1.ServerService_SERVER_SERVICE_EDGE] > 0, nil
}

func (s *Service) lookAtSites(ctx context.Context, q *db.Queries, found map[about]finding, there, silent, noEdge map[uuid.UUID]bool, now time.Time) error {
	rows, err := q.ListSiteChecks(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		k := about{kind: kindSite, subject: r.Domain, node: r.NodeID, site: r.ID}
		// A server that was removed, or no longer asks the site, says nothing
		// more of it.
		if !there[r.NodeID] || silent[r.NodeID] || r.Good >= checksGood || now.Sub(r.CheckedAt) >= forgotten {
			continue
		}
		found[k] = finding{
			// Without the edge no site answers, which is one alert.
			wrong: r.Bad >= checksBad && now.Sub(r.CheckedAt) < fresh && !noEdge[r.NodeID], grave: true,
			summary: fmt.Sprintf("the site %s does not work: %s", r.Domain, r.Problem),
		}
	}
	return nil
}

func (s *Service) lookAtCertificates(ctx context.Context, q *db.Queries, found map[about]finding, silent map[uuid.UUID]bool, now time.Time) error {
	edges, err := q.ListLiveNodeObjects(ctx, edgeapi.Kind)
	if err != nil {
		return err
	}
	ends := map[uuid.UUID]map[string]time.Time{}
	for _, e := range edges {
		r := &agentv1.EdgeReport{}
		if silent[e.NodeID] || len(e.Report) == 0 || proto.Unmarshal(e.Report, r) != nil {
			continue
		}
		byHost := map[string]time.Time{}
		for _, c := range r.GetCertificates() {
			if at := c.GetNotAfter().AsTime(); at.After(byHost[c.GetHost()]) {
				byHost[c.GetHost()] = at
			}
		}
		ends[e.NodeID] = byHost
	}
	domains, err := q.ListDomainsOfSites(ctx)
	if err != nil {
		return err
	}
	for _, d := range domains {
		end, ok := ends[d.NodeID][d.Name]
		if !ok || end.Sub(now) >= certificateLeft {
			continue
		}
		summary := fmt.Sprintf("the certificate of %s runs out on %s, and could not be renewed", d.Name, s.when(end))
		if now.After(end) {
			summary = fmt.Sprintf("the certificate of %s ran out on %s, so browsers warn of the site", d.Name, s.when(end))
		}
		found[about{kind: kindCertificate, subject: d.Name, node: d.NodeID, site: d.SiteID}] = finding{wrong: true, grave: now.After(end), summary: summary}
	}
	return nil
}

func (s *Service) when(t time.Time) string {
	return t.In(s.cfg.Location).Format("2 January 2006 at 15:04 MST")
}

// recordChecks keeps what a server's checks of its sites found.
func (s *Service) recordChecks(ctx context.Context, node uuid.UUID, checks []*agentv1.SiteCheck) error {
	now, q := s.cfg.Now(), s.store.Queries()
	for _, c := range checks[:min(len(checks), maxSites)] {
		id, err := uuid.Parse(c.GetSiteId())
		at := c.GetAt().AsTime()
		if err != nil || at.Before(now.Add(-late)) || at.After(now.Add(early)) {
			continue
		}
		if err := q.RecordSiteCheck(ctx, db.RecordSiteCheckParams{
			SiteID: id, NodeID: node, At: at, Problem: plain(c.GetProblem()), TookMs: int32(min(max(c.GetTook().AsDuration().Milliseconds(), 0), 3_600_000)), //nolint:gosec // capped
		}); err != nil {
			return err
		}
		if f := c.GetFace(); f != nil {
			if err := q.RecordSiteFace(ctx, db.RecordSiteFaceParams{
				SiteID: id, NodeID: node, At: at, Page: faceAddress(f.GetPage()), Framed: f.GetFramed(), Image: faceAddress(f.GetImage()), Icon: faceAddress(f.GetIcon()), Color: faceColor(f.GetColor()), Wordpress: f.GetWordpress(),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// faceAddress and faceColor keep what a server says of a site's face only if it is what it should be. Whether an
// address is one of the site's own is looked at when it is shown: its domains may be others then.
func faceAddress(s string) string {
	u, err := url.Parse(s)
	if err != nil || len(s) > 2000 || u.Scheme != "https" || u.Hostname() == "" || u.Host != u.Hostname() || u.User != nil {
		return ""
	}
	return u.String()
}

var aColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func faceColor(s string) string {
	if aColor.MatchString(s) {
		return s
	}
	return ""
}

// plain makes a server's words fit into a line.
func plain(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool { return !unicode.IsPrint(r) || r == ' ' }), " ")
	if r := []rune(s); len(r) > maxProblem {
		s = string(r[:maxProblem]) + "…"
	}
	return s
}

// ListAlerts returns what is wrong, and what was lately.
func (s *Service) ListAlerts(ctx context.Context, req *monitorv1.ListAlertsRequest) (*monitorv1.ListAlertsResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	params := db.ListAlertsParams{Since: s.cfg.Now().Add(-showEnded), Servers: p.Can(auth.PermNodesRead)}
	if req.GetAccountId() != "" {
		id, err := uuid.Parse(req.GetAccountId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
		}
		params.AccountID = &id
	}
	rows, err := s.store.Queries().ListAlerts(ctx, params)
	if err != nil {
		return nil, s.fail(ctx, "list the alerts", err)
	}
	out := &monitorv1.ListAlertsResponse{}
	for _, r := range rows {
		a := &monitorv1.Alert{
			Id: r.ID.String(), Kind: alertKinds[r.Kind], Subject: r.Subject, Summary: sentence(r.Summary), Grave: r.Grave,
			BeganAt: timestamppb.New(r.BeganAt), NodeId: r.NodeID.String(), Server: r.Server,
			Site: value(r.Site), Project: value(r.Project),
		}
		if r.EndedAt != nil {
			a.EndedAt = timestamppb.New(*r.EndedAt)
		}
		if r.SiteID != nil {
			a.SiteId = r.SiteID.String()
		}
		if r.AccountID != nil {
			a.AccountId = r.AccountID.String()
		}
		out.Alerts = append(out.Alerts, a)
	}
	return out, nil
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// sentence writes a summary as one.
func sentence(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	r[0] = unicode.ToUpper(r[0])
	if !slices.Contains([]rune{'.', '!', '?', '…'}, r[len(r)-1]) {
		r = append(r, '.')
	}
	return string(r)
}

// SetSiteWatched turns the checks of a site off, or on again.
func (s *Service) SetSiteWatched(ctx context.Context, req *monitorv1.SetSiteWatchedRequest) (*monitorv1.SetSiteWatchedResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.SiteAndServer(ctx, id); store.IsNotFound(err) {
			return connect.NewError(connect.CodeNotFound, "no site has this ID")
		} else if err != nil {
			return err
		}
		name, err := q.SetSiteWatched(ctx, db.SetSiteWatchedParams{ID: id, Watched: req.GetWatched(), Now: now})
		if store.IsNotFound(err) {
			return nil // it is so already
		}
		if err != nil {
			return err
		}
		// What was found before says nothing once it is watched again.
		if err := q.ForgetSiteCheck(ctx, id); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteWatched, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"name": name, "watched": fmt.Sprint(req.GetWatched())},
		}); err != nil {
			return err
		}
		return s.cfg.SiteChanged(ctx, tx, id)
	})
	if err != nil {
		return nil, s.fail(ctx, "change whether a site is watched", err)
	}
	return &monitorv1.SetSiteWatchedResponse{}, nil
}
