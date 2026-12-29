// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/spamfilter"
	"github.com/yacineoualid/innkeeper/internal/agent/webmail"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/maild"
	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

const (
	// mailCheckEvery is how often the agent looks whether the edge has another
	// certificate for the mail server, and mailCountEvery how often it counts how
	// much mail there is.
	mailCheckEvery = 30 * time.Second
	mailCountEvery = 5 * time.Minute
)

// mailServer is a node's Postfix and Dovecot; *mailserver.Server is one.
type mailServer interface {
	Ensure(ctx context.Context, want mailserver.Settings) error
	Stop(ctx context.Context) error
	// Empty puts away the mail of a project without domains, and Purge deletes what
	// was put away long ago.
	Empty(project string) error
	Purge() error
	// ForgetImages removes the images of old mailboxes that nobody needs.
	ForgetImages(boxes map[string]map[string]bool, busy func(box string) bool) error
	// Forget deletes all mail of a project.
	Forget(project string) error
	Count(project, box string) (mailserver.Use, error)
	// Renewed reports whether there is another certificate for the server's name.
	Renewed(host string) bool
}

// mail reconciles the node's mail server and the domains with mail on it
// (ADR-0037). Postfix and Dovecot get everything at once, so each object has all
// of it looked at.
type mail struct {
	server mailServer
	// look keeps the spam filter, and senders watches who sends; nil in tests
	// without them.
	look    *lookout
	senders *senders
	lists   *listings
	// used knows when passwords were used; nil in tests without it.
	used *usedPasswords
	// fetches bring mail of other servers here; nil in tests without them.
	fetches *fetches
	// opener and tickets open mailboxes from the panel.
	opener  mailOpener
	tickets ticketer
	// queue is what still has to go out, and readJournal reads what the mail server
	// said since some time, for one after the other: see reading.
	queue       mailQueue
	readJournal func(ctx context.Context, since time.Time, line func(time.Time, string)) error
	reading     chan struct{}
	// reportsDir is where ik-mail keeps other providers' reports, and names looks up the
	// names of an address.
	reportsDir string
	names      func(ctx context.Context, address string) ([]string, error)
	objects    func(kind string) []*agentv1.DesiredObject
	requeue    func(kind, id string)
	log        *slog.Logger
	now        func() time.Time
	// publish gives the edge the node's routes, among which are the names of the
	// settings for mail; nil on a node without an edge.
	publish func(ctx context.Context) *Result

	mu sync.Mutex
	// uses is how much mail each domain's mailboxes have, by the domain's ID.
	uses map[string]*agentv1.MailDomainReport
}

func newMail(stateDir string) *mail {
	var o OSRelease
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		o = parseOSRelease(string(b))
	}
	filter := spamfilter.New(spamfilter.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID, Codename: o.VersionCodename}, webstack.ExecRunner{})
	server := mailserver.New(mailserver.OS{ID: o.ID, IDLike: o.IDLike, VersionID: o.VersionID}, webstack.ExecRunner{})
	m := &mail{
		server: server, opener: server, tickets: webmail.New(),
		look:    newLookout(filter, slog.Default()),
		senders: newSenders(filepath.Join(stateDir, stopsFile)),
		log:     slog.Default(), now: time.Now, uses: map[string]*agentv1.MailDomainReport{},
	}
	m.queue, m.readJournal, m.reading = postfixQueue{}, readMailJournal, make(chan struct{}, 1)
	m.reportsDir, m.names = mailreport.Dir, net.DefaultResolver.LookupAddr
	m.look.changed, m.senders.changed, m.senders.whose = m.again, m.again, m.whose
	m.lists = &listings{dns: func(ctx context.Context) finder { return filter.Resolver(ctx) }, addresses: ownAddresses, now: time.Now, changed: m.again, file: filepath.Join(stateDir, listsFile)}
	m.lists.load()
	m.used = newUsedPasswords(filepath.Join(stateDir, passwordDaysFile))
	m.used.passwords = m.passwordsOf
	m.fetches = newFetches(server)
	m.fetches.objects = m.desired
	return m
}

// passwordsOf returns the ID of the mailbox of an address, and the hashes of its
// passwords in the order in which Dovecot has them.
func (m *mail) passwordsOf(address string) (box string, hashes []string) {
	name, domain, _ := strings.Cut(address, "@")
	for _, o := range m.desired(post.DomainKind) {
		if d := o.GetMailDomain(); !o.GetDeleted() && d.GetName() == domain {
			for _, b := range d.GetMailboxes() {
				if b.GetName() == name {
					return b.GetId(), b.GetPasswordHashes()
				}
			}
		}
	}
	return "", nil
}

// again has the mail server reconciled again, as there is something new to report.
func (m *mail) again() {
	for _, o := range m.desired(post.ServerKind) {
		m.requeue(post.ServerKind, o.GetId())
	}
}

func (m *mail) useDesired(objects func(kind string) []*agentv1.DesiredObject) { m.objects = objects }

func (m *mail) useRequeue(requeue func(kind, id string)) { m.requeue = requeue }

// lane: installing Postfix and Dovecot takes a while, and nothing else has to wait
// for it.
func (m *mail) lane(*agentv1.DesiredObject) (string, bool) { return "mail", true }

func (m *mail) desired(kind string) []*agentv1.DesiredObject {
	if m.objects == nil {
		return nil
	}
	return m.objects(kind)
}

// mailDomain returns an object's domain if it can be applied.
func mailDomain(obj *agentv1.DesiredObject) (mailserver.Domain, error) {
	spec := obj.GetMailDomain()
	if spec == nil {
		return mailserver.Domain{}, errors.New("the object has no domain with mail")
	}
	d := mailserver.Domain{
		Name: spec.GetName(), Account: spec.GetAccount(), UID: spec.GetUid(), Receives: spec.GetReceives(), Rest: spec.GetRest(),
		Selector: spec.GetSelector(), Key: spec.GetKey().GetValue(),
	}
	if name, err := zone.CheckDomain(d.Name); err != nil || name != d.Name {
		return d, fmt.Errorf("%q is not a domain", d.Name)
	}
	for _, b := range spec.GetMailboxes() {
		d.Boxes = append(d.Boxes, mailserver.Box{
			ID: b.GetId(), Name: b.GetName(), Size: b.GetSizeBytes(), Passwords: b.GetPasswordHashes(),
			Rule: maild.Rule{Junk: int(b.GetJunkFrom()), Allow: b.GetAllow(), Block: b.GetBlock()},
		})
	}
	var err error
	if d.LedFrom, err = ledFrom(spec.GetLedFrom()); err != nil {
		return d, err
	}
	for _, a := range spec.GetAddresses() {
		d.Forwards = append(d.Forwards, maild.Forward{Name: a.GetName(), To: a.GetTo()})
	}
	return d, d.Check()
}

// settings are what the mail server is to know, with all domains that can be
// applied; ok is false if there is to be no mail server.
func (m *mail) settings() (s mailserver.Settings, ok bool) {
	for _, o := range m.desired(post.ServerKind) {
		spec := o.GetMailServer()
		if o.GetDeleted() || spec == nil {
			continue
		}
		ok = true
		s.Host, s.Contact, s.Seal, s.Look = spec.GetHost(), spec.GetContact(), []byte(spec.GetSeal().GetValue()), spec.GetLookForSpam()
		s.Webmail = spec.GetWebmail()
		if r := spec.GetRelay(); r.GetHost() != "" {
			s.Relay = &mailserver.Relay{Host: r.GetHost(), Port: r.GetPort(), User: r.GetUser(), Password: r.GetPassword().GetValue()}
		}
		for _, p := range spec.GetProjects() {
			s.Projects = append(s.Projects, maild.Project{Name: p.GetAccount(), UID: p.GetUid(), Hourly: int(p.GetRecipientsAnHour()), Together: int(p.GetTogetherAnHour())})
		}
	}
	suspended := suspendedAccounts(m.objects)
	for _, o := range m.desired(post.DomainKind) {
		if o.GetDeleted() {
			continue
		}
		if d, err := mailDomain(o); err == nil {
			d.Closed = suspended[d.Account]
			s.Domains = append(s.Domains, d)
		}
	}
	if m.senders != nil {
		for _, stop := range m.senders.stopped(nil) {
			s.Stopped = append(s.Stopped, stop.GetSender())
		}
	}
	slices.SortFunc(s.Domains, func(a, b mailserver.Domain) int { return compare(a.Name, b.Name) })
	return s, ok
}

// mailRoutes are the names at which the edge has the settings of the node's domains
// with mail.
func mailRoutes(objects func(kind string) []*agentv1.DesiredObject) []edgeapi.Route {
	host := ""
	for _, o := range objects(post.ServerKind) {
		if !o.GetDeleted() {
			host = o.GetMailServer().GetHost()
		}
	}
	if host == "" {
		return nil
	}
	var out []edgeapi.Route
	for _, o := range objects(post.DomainKind) {
		if d, err := mailDomain(o); err == nil && !o.GetDeleted() {
			out = append(out, edgeapi.Route{Host: post.SettingsHost(d.Name), Mail: &edgeapi.Mail{Domain: d.Name, Server: host}})
		}
	}
	return out
}

// whose returns the project of a sender, and of a mailbox its ID, for senders.
func (m *mail) whose(sender string) (project, mailbox string) {
	name, domain, isBox := strings.Cut(sender, "@")
	if !isBox {
		for _, o := range m.desired(post.ServerKind) {
			for _, p := range o.GetMailServer().GetProjects() {
				if !o.GetDeleted() && p.GetAccount() == sender {
					return sender, ""
				}
			}
		}
		return "", ""
	}
	for _, o := range m.desired(post.DomainKind) {
		d := o.GetMailDomain()
		if o.GetDeleted() || d.GetName() != domain {
			continue
		}
		for _, b := range d.GetMailboxes() {
			if b.GetName() == name {
				return d.GetAccount(), b.GetId()
			}
		}
	}
	return "", ""
}

func (m *mail) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	domain := obj.GetMailDomain() != nil
	if domain {
		if _, err := mailDomain(obj); err != nil {
			return failed("InvalidSpec", err.Error())
		}
	} else if spec := obj.GetMailServer(); spec == nil {
		return failed("InvalidSpec", "the object has no mail server")
	} else if name, err := zone.CheckDomain(spec.GetHost()); err != nil || name != spec.GetHost() {
		return failed("InvalidSpec", fmt.Sprintf("%q is not the name of a mail server", spec.GetHost()))
	} else if len(spec.GetSeal().GetValue()) < 16 {
		return failed("InvalidSpec", "the mail server has no secret for its senders")
	}
	s, ok := m.settings()
	if !ok {
		return failed("NoMailServer", "this server has no mail server yet")
	}
	err := m.server.Ensure(ctx, s)
	none := mailserver.NoCertificateError{}
	if err != nil && !errors.As(err, &none) {
		return failed("MailServer", err.Error())
	}
	r := ready()
	if !domain {
		// Its domains are well without the certificate and the filter.
		report := &agentv1.MailServerReport{}
		if err != nil {
			r = degraded("NoCertificate", err.Error())
		}
		if m.look != nil {
			var trouble string
			if trouble, report = m.look.set(s.Look); trouble != "" {
				if err != nil {
					r.Message += ". " + trouble
				} else {
					r = degraded("SpamFilter", trouble)
				}
			}
		}
		if m.senders != nil {
			report.Stops = m.senders.stopped(obj.GetMailServer().GetLetGo())
		}
		if m.lists != nil {
			report.Lists = m.lists.report()
		}
		r.MailServer = report
	}
	if domain {
		if bad := m.atEdge(ctx); bad != nil {
			// Without webmail, mail comes and goes all the same.
			if bad.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED {
				return *bad
			}
			r = *bad
		}
		r.MailDomain = m.report(obj)
	}
	return r
}

// atEdge has the edge know the names of the settings; nil if it does.
func (m *mail) atEdge(ctx context.Context) *Result {
	if m.publish == nil {
		return nil
	}
	return m.publish(ctx)
}

func (m *mail) Delete(ctx context.Context, obj *agentv1.DesiredObject) Result {
	s, ok := m.settings()
	if !ok {
		if err := m.server.Stop(ctx); err != nil {
			return failed("MailServer", err.Error())
		}
		if m.look != nil {
			m.look.set(false)
		}
	} else if err := m.server.Ensure(ctx, s); err != nil && !errors.As(err, new(mailserver.NoCertificateError)) {
		return failed("MailServer", err.Error())
	}
	if bad := m.atEdge(ctx); bad != nil && bad.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED {
		return *bad
	}
	if d := obj.GetMailDomain(); d != nil {
		if !slices.ContainsFunc(s.Domains, func(o mailserver.Domain) bool { return o.Account == d.GetAccount() }) && account.CheckName(d.GetAccount()) == nil {
			if err := m.server.Empty(d.GetAccount()); err != nil {
				return failed("MailStore", err.Error())
			}
		}
		if err := m.forgetReports(d.GetName(), s); err != nil {
			return failed("MailReports", err.Error())
		}
		m.mu.Lock()
		delete(m.uses, obj.GetId())
		m.mu.Unlock()
	}
	return deleted()
}

// report says how much mail a domain's mailboxes have, as it was last counted. A
// domain that was never counted is, now.
func (m *mail) report(obj *agentv1.DesiredObject) *agentv1.MailDomainReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.uses[obj.GetId()]; r != nil {
		return r
	}
	r := m.count(obj)
	m.uses[obj.GetId()] = r
	return r
}

func (m *mail) count(obj *agentv1.DesiredObject) *agentv1.MailDomainReport {
	spec := obj.GetMailDomain()
	r := &agentv1.MailDomainReport{CountedAt: timestamppb.New(m.now())}
	for _, b := range spec.GetMailboxes() {
		u, err := m.server.Count(spec.GetAccount(), b.GetId())
		if err != nil {
			m.log.Warn("cannot count a mailbox's mail", "domain", spec.GetName(), "mailbox", b.GetName(), "error", err)
			continue
		}
		use := &agentv1.MailboxUse{Id: b.GetId(), Bytes: u.Bytes, Messages: u.Messages}
		if m.used != nil {
			use.Passwords, r.WatchedSince = m.used.of(b.GetId(), b.GetPasswordHashes())
		}
		r.Mailboxes = append(r.Mailboxes, use)
	}
	return r
}

// background takes new certificates over, counts the mail, and deletes what was
// put away long ago.
func (m *mail) background(ctx context.Context) {
	if m.look != nil {
		go m.look.run(ctx)
	}
	if m.senders != nil {
		go m.senders.run(ctx)
	}
	if m.lists != nil {
		go m.lists.run(ctx, m.mayBeListedAs)
	}
	if m.fetches != nil {
		m.fetches.begin(ctx)
	}
	var counted, purged time.Time
	for {
		if sleep(ctx, mailCheckEvery); ctx.Err() != nil {
			return
		}
		m.renew()
		m.sweepOpened(ctx)
		if m.now().Sub(counted) >= mailCountEvery {
			counted = m.now()
			m.countAll()
		}
		if m.now().Sub(purged) >= time.Hour {
			purged = m.now()
			if err := m.server.Purge(); err != nil {
				m.log.Warn("cannot delete the mail of removed mailboxes", "error", err)
			}
			if m.fetches != nil {
				if err := m.server.ForgetImages(m.fetches.boxes(), m.fetches.goesOn); err != nil {
					m.log.Warn("cannot delete the images of old mailboxes", "error", err)
				}
			}
		}
	}
}

func (m *mail) renew() {
	for _, o := range m.desired(post.ServerKind) {
		if !o.GetDeleted() && m.server.Renewed(o.GetMailServer().GetHost()) {
			m.log.Info("the mail server gets a new certificate", "name", o.GetMailServer().GetHost())
			m.requeue(post.ServerKind, o.GetId())
		}
	}
}

// countAll counts all mail, and has the domains reported in which it changed.
func (m *mail) countAll() {
	passwords := map[string][]string{}
	defer func() {
		if m.used != nil {
			m.used.save(passwords)
		}
	}()
	for _, o := range m.desired(post.DomainKind) {
		if o.GetDeleted() || o.GetMailDomain() == nil {
			continue
		}
		for _, b := range o.GetMailDomain().GetMailboxes() {
			passwords[b.GetId()] = b.GetPasswordHashes()
		}
		r := m.count(o)
		m.mu.Lock()
		was := m.uses[o.GetId()]
		m.uses[o.GetId()] = r
		m.mu.Unlock()
		if !maps.Equal(usesOf(was), usesOf(r)) {
			m.requeue(post.DomainKind, o.GetId())
		}
	}
}

func usesOf(r *agentv1.MailDomainReport) map[string]string {
	out := map[string]string{}
	for _, b := range r.GetMailboxes() {
		use := fmt.Sprint(b.GetBytes(), " ", b.GetMessages())
		for _, p := range b.GetPasswords() {
			use += " " + p.GetPassword() + " " + p.GetDay()
		}
		out[b.GetId()] = use
	}
	return out
}
