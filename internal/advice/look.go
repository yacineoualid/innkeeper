// SPDX-License-Identifier: AGPL-3.0-only

package advice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	advicev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/firewall"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/quota"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// phpSoon is how long before the end of a PHP version it is advised about.
	phpSoon = 183 * 24 * time.Hour
	// textsFor is how long an answer of the DNS is believed, and textsWithin how long all
	// questions of one list may take.
	textsFor    = 6 * time.Hour
	textsWithin = 4 * time.Second
	// textsAtOnce is how many are asked at once.
	textsAtOnce = 16
	// maxDetails is how many single things an entry names.
	maxDetails = 20
)

// workOut returns all advice, or that of one project.
func (s *Service) workOut(ctx context.Context, project *uuid.UUID) ([]*advicev1.Advice, error) {
	q := s.store.Queries()
	var out []*advicev1.Advice
	if project == nil {
		for _, look := range []func(context.Context, *db.Queries) ([]*advicev1.Advice, error){s.innkeeper, s.servers} {
			list, err := look(ctx, q)
			if err != nil {
				return nil, err
			}
			out = append(out, list...)
		}
	}
	list, err := s.projects(ctx, q, project)
	return append(out, list...), err
}

// innkeeper is about Innkeeper itself.
func (s *Service) innkeeper(ctx context.Context, q *db.Queries) ([]*advicev1.Advice, error) {
	var out []*advicev1.Advice
	version, mends, err := s.cfg.Update(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case mends:
		out = append(out, &advicev1.Advice{
			Id: "innkeeper-update", Grade: now, Title: "Innkeeper " + version + " closes a hole in the version that runs",
			Why: "How to use it can be read from the change itself, by everybody.", What: "Install the update. The sites run on meanwhile.", Link: "/console/updates",
		})
	case version != "":
		out = append(out, &advicev1.Advice{
			Id: "innkeeper-update", Grade: better, Title: "Innkeeper " + version + " is there",
			Why: "Updates that close a hole are for the newest version, and easier from the one before.", What: "Install the update. The sites run on meanwhile.", Link: "/console/updates",
		})
	}

	place, err := s.cfg.Backups(ctx, q)
	if err != nil {
		return nil, err
	}
	const settings = "/console/settings"
	switch {
	case !place.There:
		out = append(out, &advicev1.Advice{
			Id: "backups-none", Grade: now, Title: "Nothing is backed up",
			Why: "If the disk breaks, or somebody deletes the wrong thing, it is gone for good.", What: "Choose a place for backups in the settings. A bucket at another provider is best.", Link: settings,
		})
	case place.SameDisk:
		out = append(out, &advicev1.Advice{
			Id: "backups-here", Grade: soon, Title: "Backups are on the same disk as the projects",
			Why: "They help if somebody deletes the wrong thing. If the disk breaks, or somebody breaks into the server, they are gone with it.", What: "Choose a bucket at another provider in the settings.", Link: settings,
		})
	case place.OnServer:
		out = append(out, &advicev1.Advice{
			Id: "backups-here", Grade: better, Title: "Backups are in a folder of the server",
			Why:  "If that is a disk elsewhere, all is well. If it is in the same machine, whoever breaks into the server can delete them, and a fire takes both.",
			What: "Choose a bucket at another provider in the settings, or put this entry away if the folder is on another machine.", Link: settings,
		})
	}
	if place.There {
		key, err := q.GetRecoveryKey(ctx)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
		if err == nil && key.KitAt == nil {
			out = append(out, &advicev1.Advice{
				Id: "recovery-kit", Grade: soon, Title: "Nobody has the recovery kit",
				Why: "The backups are encrypted. Without the kit, nobody can read them once this server is lost.", What: "Download the kit in the settings, and keep it somewhere that is not this server.", Link: settings,
			})
		}
	}

	emails, err := s.cfg.Emails(ctx, q)
	if err != nil {
		return nil, err
	}
	if !emails {
		out = append(out, &advicev1.Advice{
			Id: "emails-none", Grade: soon, Title: "Alerts reach nobody",
			Why: "Innkeeper sees when a disk fills up, a site is down or a backup fails, and has no way to write to you.", What: "Enter a relay for emails in the settings.", Link: settings,
		})
	}
	failing, err := q.BrandsWhoseEmailsFail(ctx)
	if err != nil {
		return nil, err
	}
	if len(failing) > 0 {
		a := &advicev1.Advice{
			Id: "emails-brand", Grade: now, Title: "Emails of a brand do not go out",
			Why: "Its customers get no bills, no answers and no way back in.", What: "Look what is wrong with its address or its relay, and send a test.", Link: "/console/brands",
		}
		for _, b := range failing {
			a.Details = append(a.Details, b.Name+": "+b.Problem)
		}
		out = append(out, short(a))
	}
	watchdog, err := s.cfg.Watchdog(ctx, q)
	if err != nil {
		return nil, err
	}
	if watchdog == "" {
		out = append(out, &advicev1.Advice{
			Id: "watchdog-none", Grade: better, Title: "Nobody hears when the whole server is down",
			Why: "A server that is off cannot write an email.", What: "Take a free service that expects a call every few minutes, and enter its address in the settings.", Link: settings,
		})
	}

	staff, err := q.StaffWithOnePasskey(ctx)
	if err != nil {
		return nil, err
	}
	if len(staff) > 0 {
		a := &advicev1.Advice{
			Id: "passkeys-one", Grade: better, Title: "Some of the staff have a single passkey",
			Why: "Whoever loses the device with it cannot sign in, and somebody else has to let them back in.", What: "Have each of them add a second one, such as on a phone, in Your account, under their name.", Link: "/console/account",
		}
		for _, u := range staff {
			a.Details = append(a.Details, u.Name+" ("+u.Email+")")
		}
		out = append(out, short(a))
	}
	return out, nil
}

// servers is about each server.
func (s *Service) servers(ctx context.Context, q *db.Queries) ([]*advicev1.Advice, error) {
	nodes, err := q.ListNodes(ctx, false)
	if err != nil {
		return nil, err
	}
	firewalls, quotas := map[uuid.UUID]*agentv1.FirewallReport{}, map[uuid.UUID]*agentv1.QuotasReport{}
	rows, err := q.ListLiveNodeObjects(ctx, firewall.Kind)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		f := &agentv1.FirewallReport{}
		if r.Report != nil && proto.Unmarshal(r.Report, f) == nil {
			firewalls[r.NodeID] = f
		}
	}
	if rows, err = q.ListLiveNodeObjects(ctx, quota.Kind); err != nil {
		return nil, err
	}
	for _, r := range rows {
		f := &agentv1.QuotasReport{}
		if r.Report != nil && proto.Unmarshal(r.Report, f) == nil {
			quotas[r.NodeID] = f
		}
	}
	projects, err := q.AdviceProjects(ctx, db.AdviceProjectsParams{})
	if err != nil {
		return nil, err
	}
	shared := map[uuid.UUID]bool{}
	for _, p := range projects {
		shared[p.NodeID] = shared[p.NodeID] || p.CustomerID != nil
	}

	var out []*advicev1.Advice
	for _, n := range nodes {
		id, link := n.ID.String(), "/console/servers/"+n.ID.String()
		add := func(a *advicev1.Advice) {
			a.Id, a.ServerName = a.GetId()+":"+id, n.Name
			if a.GetLink() == "" {
				a.Link = link
			}
			out = append(out, a)
		}
		if f := firewalls[n.ID]; f != nil {
			if f.GetSshPasswords() {
				add(&advicev1.Advice{
					Id: "ssh-passwords", Grade: soon, Title: "SSH lets people in with a password",
					Why:  "Programs all over the internet guess passwords all day. One that is right opens the whole server.",
					What: "Sign in with a key, and see that it works. Then write \"PasswordAuthentication no\" and \"KbdInteractiveAuthentication no\" into a file such as /etc/ssh/sshd_config.d/10-keys.conf, and restart ssh.",
				})
			}
			if !f.GetOn() && f.GetOther() == "" {
				add(&advicev1.Advice{
					Id: "firewall-off", Grade: soon, Title: "No firewall runs on the server",
					Why: "Each program that listens can be reached by everybody, also one that somebody started for a moment.", What: "Turn the firewall on, on the server's page. If your provider has one in front of the server, put this entry away.",
				})
			}
		}
		if f := quotas[n.ID]; f != nil && shared[n.ID] && !f.GetOn() && f.GetImpossible() == "" {
			add(&advicev1.Advice{
				Id: "quotas-off", Grade: soon, Title: "Nothing holds customers to their disk space",
				Why: "One project that writes without end fills the disk, and then nothing works for anybody.", What: "Turn the disk limits on, on the server's page. The server restarts once for it.",
			})
		}
		facts := &nodev1.NodeFacts{}
		if (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(n.Facts, facts) != nil {
			continue
		}
		u := facts.GetSystemUpdates()
		if u == nil {
			continue
		}
		command := "apt update && apt upgrade"
		if facts.GetOsId() != "ubuntu" {
			command = "dnf upgrade"
		}
		switch n := u.GetWaitingSecurity(); {
		case n > 0 && !u.GetByThemselves():
			add(&advicev1.Advice{
				Id: "system-updates", Grade: soon, Title: count(n, "update") + " of the system " + verb(n, "closes", "close") + " a hole, and nobody installs " + verb(n, "it", "them"),
				Why:  "The holes are known to everybody from the day of the update on.",
				What: "Install them on the server with: " + command + ". Then have the system do so by itself: see the guide.",
			})
		case !u.GetByThemselves():
			add(&advicev1.Advice{
				Id: "system-updates", Grade: better, Title: "The system does not install updates by itself that close a hole",
				Why: "None waits now. The next one waits until somebody thinks of it.", What: "Have the system install them each night: the guide says how.",
			})
		}
		if u.GetRestartWaits() {
			add(&advicev1.Advice{
				Id: "restart", Grade: soon, Title: "The server waits for a restart",
				Why: "Updates are installed that only take effect then, such as those of the kernel. Until then the old one runs, with its holes.", What: "Restart the server at a quiet hour. The sites are away for a minute or two.",
			})
		}
	}
	return out, nil
}

// projects is about each project, or one.
func (s *Service) projects(ctx context.Context, q *db.Queries, only *uuid.UUID) ([]*advicev1.Advice, error) {
	rows, err := q.AdviceProjects(ctx, db.AdviceProjectsParams{AccountID: only})
	if err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	var out []*advicev1.Advice
	add := func(project uuid.UUID, section string, a *advicev1.Advice) {
		a.ProjectId, a.ProjectName, a.Link = project.String(), names[project], "/panel/projects/"+project.String()+section
		out = append(out, short(a))
	}
	place, err := s.cfg.Backups(ctx, q)
	if err != nil {
		return nil, err
	}
	accepted, err := q.ListAllAcceptedFiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range rows {
		names[p.ID] = p.Name
		if place.There && !p.NightlyBackups {
			add(p.ID, "/backups", &advicev1.Advice{
				Id: "nightly-off:" + p.ID.String(), Grade: soon, Title: "The project has no nightly backup",
				Why: "What somebody deletes or breaks can only be put back from the last backup that somebody thought of.", What: "Turn nightly backups on.",
			})
		}
		r := &agentv1.FileCheckReport{}
		if len(p.Report) == 0 || proto.Unmarshal(p.Report, r) != nil {
			continue
		}
		for _, a := range fileAdvice(p.ID, r, accepted) {
			add(p.ID, a.GetLink(), a)
		}
		for _, a := range wordPressAdvice(p.ID, r) {
			add(p.ID, a.GetLink(), a)
		}
	}

	sites, err := q.AdvicePHPSites(ctx, only)
	if err != nil {
		return nil, err
	}
	for _, t := range sites {
		if a := phpAdvice(t, s.cfg.Now()); a != nil {
			add(t.AccountID, "/sites/"+t.Name+"/runs", a)
		}
	}

	domains, err := q.AdviceMailDomains(ctx, only)
	if err != nil {
		return nil, err
	}
	texts := s.lookUp(ctx, domains)
	for _, d := range domains {
		t, ok := texts["_dmarc."+d.Name]
		if !ok || slices.ContainsFunc(t, func(v string) bool { return strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "v=dmarc1") }) {
			continue
		}
		add(d.AccountID, "/email", &advicev1.Advice{
			Id: "dmarc:" + d.Name, Grade: soon, Title: "The domain " + d.Name + " does not say what to do with fakes",
			Why:  "Without a DMARC record, others can hardly tell who writes in the domain's name. Large providers trust its real mail less, and may refuse it.",
			What: "Add the record that the domain's page under Email shows.",
		})
	}
	return out, nil
}

// fileAdvice is about the files that somebody should look at. Its link is one within the project.
func fileAdvice(project uuid.UUID, r *agentv1.FileCheckReport, accepted []db.ListAllAcceptedFilesRow) []*advicev1.Advice {
	a := &advicev1.Advice{
		Id: "files:" + project.String(), Grade: soon, Title: "Files are not as their makers published them",
		Why:  "Somebody may have changed them on purpose. If nobody did, somebody broke in.",
		What: "Look at each on the page Security. There you can put the makers' own back, or say that it belongs there.",
		Link: "/security",
	}
	for _, f := range r.GetFindings() {
		if slices.ContainsFunc(accepted, func(o db.ListAllAcceptedFilesRow) bool {
			return o.AccountID == project && o.Path == f.GetPath() && o.Sha256 == f.GetSha256()
		}) {
			continue
		}
		if len(f.GetSigns()) > 0 || f.GetVirus() != "" || f.GetKind() == agentv1.FileFindingKind_FILE_FINDING_KIND_OUT_OF_PLACE {
			a.Grade, a.Title = now, "Files look harmful"
			a.Why = "They look like what intruders leave behind, so that they can come back."
			a.What = "Set them aside on the page Security, and do what it says besides: a file that is gone closes no hole."
		}
		a.Details = append(a.Details, f.GetPath())
	}
	if len(a.GetDetails()) == 0 {
		return nil
	}
	return []*advicev1.Advice{a}
}

// wordPressAdvice is about each WordPress with updates, or with plugins that WordPress.org
// took away. Its links are those within the project.
func wordPressAdvice(project uuid.UUID, r *agentv1.FileCheckReport) []*advicev1.Advice {
	var out []*advicev1.Advice
	at := map[string]*advicev1.Advice{}
	entry := func(kind, root string, grade advicev1.AdviceGrade, title, why, what, detail string) {
		key := kind + ":" + root
		a := at[key]
		if a == nil {
			sum := sha256.Sum256([]byte(root))
			a = &advicev1.Advice{Id: kind + ":" + project.String() + ":" + hex.EncodeToString(sum[:8]), Grade: grade, Title: title, Why: why, What: what, Link: "/sites"}
			if parts := strings.Split(root, "/"); len(parts) == 3 && parts[0] == "sites" && parts[2] == "public" {
				a.Link += "/" + parts[1]
			}
			at[key], out = a, append(out, a)
		}
		a.Grade = min(a.GetGrade(), grade)
		a.Details = append(a.Details, detail)
	}
	for _, i := range r.GetItems() {
		name := strings.TrimSpace(i.GetTitle() + " " + i.GetVersion())
		if i.GetKind() == agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS {
			name = "WordPress " + i.GetVersion()
		}
		where := siteOf(i.GetRoot())
		switch {
		case i.GetGone() && i.GetUnsafe():
			entry("plugin-gone", i.GetRoot(), now, "The WordPress of "+where+" has plugins that WordPress.org took away",
				"Nobody gives out these any more, and nobody closes their holes. One was taken away for a hole.", "Remove them in WordPress, and take others that do the same.", name+", for a hole in it")
		case i.GetGone():
			entry("plugin-gone", i.GetRoot(), soon, "The WordPress of "+where+" has plugins that WordPress.org took away",
				"Nobody gives out these any more, and nobody closes their holes.", "Remove them in WordPress, and take others that do the same.", name)
		case Older(i.GetVersion(), i.GetNewest()):
			entry("wordpress-updates", i.GetRoot(), soon, "The WordPress of "+where+" has updates",
				"Most sites that are broken into fall to a hole for which there was an update.", "Install them with the button on the site's page. The old state is put back if the site does not work then.", name+" → "+i.GetNewest())
		}
	}
	return out
}

// siteOf names a WordPress by its site, as its folder is sites/NAME/public.
func siteOf(root string) string {
	parts := strings.Split(root, "/")
	if len(parts) == 3 && parts[0] == "sites" && parts[2] == "public" {
		return parts[1]
	}
	return path.Clean(root)
}

// Older says whether a version comes before another. Numbers count as such, and what is no
// number comes before one, as in 1.0-beta and 1.0.1.
func Older(version, newest string) bool {
	if version == "" || newest == "" {
		return false
	}
	a, b := parts(version), parts(newest)
	for i := range max(len(a), len(b)) {
		x, y := at(a, i), at(b, i)
		if x != y {
			return x < y
		}
	}
	return false
}

func parts(v string) []int {
	var out []int
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == '.' || r == '-' || r == '_' || r == '+' }) {
		n, err := strconv.Atoi(p)
		if err != nil {
			digits := len(p) - len(strings.TrimLeft(p, "0123456789"))
			if n, err = strconv.Atoi(p[:digits]); err != nil {
				n = -1
			} else {
				out = append(out, n)
				n = -1
			}
		}
		out = append(out, n)
	}
	return out
}

func at(p []int, i int) int {
	if i < len(p) {
		return p[i]
	}
	return 0
}

func phpAdvice(t db.AdvicePHPSitesRow, at time.Time) *advicev1.Advice {
	i := slices.IndexFunc(site.PHPVersions, func(v site.PHPVersion) bool { return v.Version == t.PhpVersion })
	if i < 0 {
		return nil
	}
	v := site.PHPVersions[i]
	until := v.SecurityUntil.Format("2 January 2006")
	const what = "Choose a newer version in the site's settings, and look whether the site works. It goes back just as fast."
	switch {
	case !v.SecuritySupported(at):
		return &advicev1.Advice{
			Id: "php:" + t.ID.String(), Grade: soon, Title: fmt.Sprintf("The site %s runs on PHP %s, whose holes nobody closes", t.Name, v.Version),
			Why: "The PHP project closed holes in it until " + until + ".", What: what,
		}
	case v.SecurityUntil.Sub(at) < phpSoon:
		return &advicev1.Advice{
			Id: "php:" + t.ID.String(), Grade: better, Title: fmt.Sprintf("The site %s runs on PHP %s, which ends soon", t.Name, v.Version),
			Why: "The PHP project closes holes in it until " + until + ", and not after that.", What: what,
		}
	}
	return nil
}

// looked is an answer of the DNS.
type looked struct {
	texts []string
	at    time.Time
}

// lookUp asks the DNS for the domains' rules about fakes. Of those that do not answer in
// time, nothing is said.
func (s *Service) lookUp(ctx context.Context, domains []db.AdviceMailDomainsRow) map[string][]string {
	out := map[string][]string{}
	if s.cfg.TXT == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, textsWithin)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, textsAtOnce)
	for _, d := range domains {
		name := "_dmarc." + d.Name
		s.mu.Lock()
		l, ok := s.texts[name]
		s.mu.Unlock()
		if ok && s.cfg.Now().Sub(l.at) < textsFor {
			continue
		}
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			texts, err := s.cfg.TXT(ctx, name)
			if err != nil {
				return
			}
			at := s.cfg.Now()
			if len(texts) == 0 {
				at = at.Add(10*time.Minute - textsFor) // soon somebody adds it, and looks again
			}
			s.mu.Lock()
			s.texts[name] = looked{texts, at}
			s.mu.Unlock()
		})
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, l := range s.texts {
		if s.cfg.Now().Sub(l.at) >= textsFor {
			delete(s.texts, name)
		} else {
			out[name] = l.texts
		}
	}
	return out
}

// short leaves out what nobody reads.
func short(a *advicev1.Advice) *advicev1.Advice {
	if n := len(a.GetDetails()); n > maxDetails {
		a.Details = append(slices.Clone(a.GetDetails()[:maxDetails]), fmt.Sprintf("and %d more", n-maxDetails))
	}
	return a
}

func count(n uint32, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func verb(n uint32, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
