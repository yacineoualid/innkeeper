// SPDX-License-Identifier: AGPL-3.0-only

// Package plans says what projects may have and use (ADR-0035). A plan is a
// named set of limits. A project has one, with exceptions of its own, or else
// limits of its own alone. Everything that makes something in a project asks
// Take first, in its transaction and with the project locked.
package plans

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Kind is what a limit is about, as the database has it.
type Kind string

// The kinds of limits.
const (
	CPU           Kind = "cpu"
	Memory        Kind = "memory"
	Processes     Kind = "processes"
	DiskSpace     Kind = "disk_space"
	Sites         Kind = "sites"
	Domains       Kind = "domains"
	Databases     Kind = "databases"
	Apps          Kind = "apps"
	Jobs          Kind = "jobs"
	ContainerApps Kind = "container_apps"
	SSH           Kind = "ssh"

	DiskSpeed      Kind = "disk_speed"
	DiskOperations Kind = "disk_operations"
	NetworkSpeed   Kind = "network_speed"
	PHPRequests    Kind = "php_requests"
	DirectMail     Kind = "direct_mail"

	DatabaseConnections Kind = "database_connections"

	// Zones are domains whose DNS is here. They have no limit of their own: there
	// may be as many as there may be domains (ADR-0036, decision 1).
	Zones Kind = "zones"
	// MailDomains are domains with mail here, of which there may be as many, too.
	MailDomains Kind = "mail_domains"
	Mailboxes   Kind = "mailboxes"
	// MailRecipients is to how many recipients an hour a mailbox can write, and as
	// many the project's programs (ADR-0038, decision 10).
	MailRecipients Kind = "mail_recipients"
)

// UsualMailRecipients is what a plan or a project has that does not say. A sender
// without a limit could spoil the server's good name in an hour.
const UsualMailRecipients = 500

// rule is what there is to know of a kind.
type rule struct {
	kind    Kind
	message planv1.LimitKind
	// name is for people, after "the limit on".
	name string
	// least and most bound the number; zero is allowed besides if none is.
	least, most uint64
	none        bool
	// always says that no limit is no choice.
	always bool
	// one and some are what is counted, and not is what a project may not have
	// at all, for people.
	one, some, not string
}

// maxCount is the largest number of anything that is counted.
const maxCount = 100_000

// rules has every kind, in the order of the contract.
var rules = []rule{
	{kind: CPU, message: planv1.LimitKind_LIMIT_KIND_CPU, name: "the processor", least: account.MinCPUPercent, most: account.MaxCPUPercent, always: true},
	{kind: Memory, message: planv1.LimitKind_LIMIT_KIND_MEMORY, name: "memory", least: account.MinMemoryBytes, most: account.MaxMemoryBytes, always: true},
	{kind: Processes, message: planv1.LimitKind_LIMIT_KIND_PROCESSES, name: "processes", least: account.MinProcesses, most: account.MaxProcesses, always: true},
	{kind: DiskSpace, message: planv1.LimitKind_LIMIT_KIND_DISK_SPACE, name: "disk space", least: account.MinDiskBytes, most: account.MaxDiskBytes},
	counted(Sites, planv1.LimitKind_LIMIT_KIND_SITES, "site", "sites"),
	counted(Domains, planv1.LimitKind_LIMIT_KIND_DOMAINS, "domain", "domains"),
	counted(Databases, planv1.LimitKind_LIMIT_KIND_DATABASES, "database", "databases"),
	counted(Apps, planv1.LimitKind_LIMIT_KIND_APPS, "web app or worker", "web apps and workers"),
	counted(Jobs, planv1.LimitKind_LIMIT_KIND_JOBS, "scheduled job", "scheduled jobs"),
	counted(ContainerApps, planv1.LimitKind_LIMIT_KIND_CONTAINER_APPS, "container app", "container apps"),
	{kind: SSH, message: planv1.LimitKind_LIMIT_KIND_SSH, name: "SSH", none: true, not: "SSH access or a terminal"},
	{kind: DiskSpeed, message: planv1.LimitKind_LIMIT_KIND_DISK_SPEED, name: "disk speed", least: 1e6, most: 100e9},
	{kind: DiskOperations, message: planv1.LimitKind_LIMIT_KIND_DISK_OPERATIONS, name: "disk operations", least: 50, most: 10e6},
	{kind: NetworkSpeed, message: planv1.LimitKind_LIMIT_KIND_NETWORK_SPEED, name: "network speed", least: 1e6, most: 100e9},
	{kind: PHPRequests, message: planv1.LimitKind_LIMIT_KIND_PHP_REQUESTS, name: "PHP requests at once", least: 1, most: 10_000},
	{kind: DirectMail, message: planv1.LimitKind_LIMIT_KIND_DIRECT_MAIL, name: "mail to other servers", none: true, not: "connections to other mail servers"},
	{kind: DatabaseConnections, message: planv1.LimitKind_LIMIT_KIND_DATABASE_CONNECTIONS, name: "database connections", least: 1, most: 1000},
	counted(Mailboxes, planv1.LimitKind_LIMIT_KIND_MAILBOXES, "mailbox", "mailboxes"),
	{kind: MailRecipients, message: planv1.LimitKind_LIMIT_KIND_MAIL_RECIPIENTS, name: "recipients of mail an hour", least: 1, most: 1_000_000},
}

func counted(k Kind, m planv1.LimitKind, one, some string) rule {
	return rule{kind: k, message: m, name: "the number of " + some, least: 1, most: maxCount, none: true, one: one, some: some, not: some}
}

func ruleOf(k Kind) rule {
	i := slices.IndexFunc(rules, func(r rule) bool { return r.kind == k })
	if i < 0 {
		return rule{kind: k} // of a newer version
	}
	return rules[i]
}

// Limits is how much there may be of each kind: nil is no limit. A kind that is
// not in it has none either, or in exceptions what the plan says.
type Limits map[Kind]*uint64

// Most returns how much there may be of a kind, and whether that is limited.
func (l Limits) Most(k Kind) (uint64, bool) {
	if m := l[k]; m != nil {
		return *m, true
	}
	return 0, false
}

// Allows reports whether there may be any of a kind.
func (l Limits) Allows(k Kind) bool {
	most, limited := l.Most(k)
	return !limited || most > 0
}

// with returns the limits with others in their place.
func (l Limits) with(own Limits) Limits {
	out := maps.Clone(l)
	if out == nil {
		out = Limits{}
	}
	maps.Copy(out, own)
	return out
}

// full adds what the limits do not say, and is not simply no limit.
func (l Limits) full() Limits {
	if _, ok := l[MailRecipients]; !ok {
		l[MailRecipients] = number(UsualMailRecipients)
	}
	return l
}

// number is a limit for a Limits.
func number(n uint64) *uint64 { return &n }

// Of are limits on what the kernel holds a project to, as numbers: disk space
// of 0 is no limit.
func Of(cpuPercent int32, memoryBytes int64, processes int32, diskBytes int64) Limits {
	l := Limits{
		CPU: number(uint64(cpuPercent)), Memory: number(uint64(memoryBytes)), Processes: number(uint64(processes)), DiskSpace: nil, //nolint:gosec // checked against their ranges
	}
	if diskBytes > 0 {
		l[DiskSpace] = number(uint64(diskBytes))
	}
	return l
}

// parse checks the limits of a request. whole says that they are all that
// somebody has, so that what must have a number does.
func parse(in []*planv1.Limit, whole bool) (Limits, error) {
	out := Limits{}
	for _, m := range in {
		i := slices.IndexFunc(rules, func(r rule) bool { return r.message == m.GetKind() })
		if i < 0 {
			return nil, fmt.Errorf("there is no limit of kind %d", m.GetKind())
		}
		r := rules[i]
		if _, twice := out[r.kind]; twice {
			return nil, fmt.Errorf("the limit on %s is there twice", r.name)
		}
		if m.Most == nil {
			if r.always {
				return nil, fmt.Errorf("the limit on %s needs a number", r.name)
			}
			out[r.kind] = nil
			continue
		}
		n := m.GetMost()
		if (n < r.least || n > r.most) && (n != 0 || !r.none) {
			return nil, fmt.Errorf("the limit on %s must be %s", r.name, r.span())
		}
		out[r.kind] = number(n)
	}
	for _, r := range rules {
		if whole && r.always && out[r.kind] == nil {
			return nil, fmt.Errorf("the limit on %s needs a number", r.name)
		}
	}
	if whole {
		out.full()
	}
	return out, nil
}

// parsePlan checks the limits of a plan. One that does not speak of mail closes
// the way to other mail servers: whoever breaks into a site sends spam that way,
// and then nobody takes mail from this server any more (ADR-0035, decision 14).
func parsePlan(in []*planv1.Limit) (Limits, error) {
	l, err := parse(in, true)
	if err != nil {
		return nil, err
	}
	if _, ok := l[DirectMail]; !ok {
		l[DirectMail] = number(0)
	}
	return l, nil
}

// span says which numbers a limit may have, for people.
func (r rule) span() string {
	switch {
	case r.most == 0:
		return "0 or none"
	case r.kind == CPU:
		return "from 10% to 6400% of one core"
	case r.kind == Memory:
		return "from 128 MiB to 256 GiB"
	case r.kind == DiskSpace:
		return "from 256 MiB to 1 PiB, or none"
	case r.kind == DiskSpeed:
		return "from 1 MB to 100 GB a second, or none"
	case r.kind == NetworkSpeed:
		return "from 1 Mbit to 100 Gbit a second, or none"
	case r.none:
		return fmt.Sprintf("from 0 to %d, or none", r.most)
	}
	if r.always {
		return fmt.Sprintf("from %d to %d", r.least, r.most)
	}
	return fmt.Sprintf("from %d to %d, or none", r.least, r.most)
}

// Extras are how much more there is of each kind than a plan says (ADR-0045, decision
// 13).
type Extras map[Kind]uint64

// ParseExtras checks those of a request: only what has a number can be more.
func ParseExtras(in []*planv1.Limit) (Extras, error) {
	out := Extras{}
	for _, m := range in {
		i := slices.IndexFunc(rules, func(r rule) bool { return r.message == m.GetKind() })
		if i < 0 {
			return nil, fmt.Errorf("there is no limit of kind %d", m.GetKind())
		}
		r := rules[i]
		if _, twice := out[r.kind]; twice {
			return nil, fmt.Errorf("%s is there twice", r.name)
		}
		if r.most == 0 {
			return nil, fmt.Errorf("there cannot be more of %s: it is there or not", r.name)
		}
		if n := m.GetMost(); n == 0 || n > r.most {
			return nil, fmt.Errorf("enter how much more there is for %s, up to what a plan can have", r.name)
		}
		out[r.kind] = m.GetMost()
	}
	return out, nil
}

// Messages returns the extras as the contract has them, in the order of all kinds.
func (e Extras) Messages() []*planv1.Limit {
	var out []*planv1.Limit
	for _, r := range rules {
		if n, ok := e[r.kind]; ok {
			out = append(out, &planv1.Limit{Kind: r.message, Most: number(n)})
		}
	}
	return out
}

// Messages returns the limits as the contract has them, every kind once.
func (l Limits) Messages() []*planv1.Limit {
	out := make([]*planv1.Limit, len(rules))
	for i, r := range rules {
		out[i] = &planv1.Limit{Kind: r.message, Most: l[r.kind]}
	}
	return out
}

// details are the limits for the audit log.
func (l Limits) details(prefix string) map[string]string {
	out := map[string]string{}
	for k, most := range l {
		text := "none"
		if most != nil {
			text = fmt.Sprint(*most)
		}
		name := string(k)
		switch k { // as the audit log has always had them
		case CPU:
			name = "cpu_percent"
		case Memory:
			name = "memory_bytes"
		case DiskSpace:
			name = "disk_bytes"
		}
		out[prefix+name] = text
	}
	return out
}

func stored(most *uint64) pgtype.Int8 {
	if most == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: int64(min(*most, math.MaxInt64)), Valid: true} //nolint:gosec // bounded
}

func loaded(most pgtype.Int8) *uint64 {
	if !most.Valid {
		return nil
	}
	return number(uint64(most.Int64)) //nolint:gosec // never negative, says the database
}

// projectLimits are what a project may have. base is that without the extras which its
// customer has besides (ADR-0045, decision 13): what its plan and its own limits say.
type projectLimits struct {
	Limits
	base Limits
	// own says which of base is the project's own.
	own    map[Kind]bool
	extras Extras
	// newUntil is until when its customer is new; nil for one whom the host knows. later is what
	// the project may have then.
	newUntil *time.Time
	later    Limits
	// ceiling is what the reseller who looks after the customer can give a project at the most
	// (ADR-0068); empty for a customer of the host's. later has it already.
	ceiling Limits
}

// Within returns the limits with no more of anything than others have.
func (l Limits) Within(ceiling Limits) Limits {
	out := maps.Clone(l)
	if out == nil {
		out = Limits{}
	}
	for k := range ceiling {
		if most, limited := ceiling.Most(k); limited {
			if has, limited := l.Most(k); !limited || has > most {
				out[k] = number(most)
			}
		}
	}
	return out
}

// Above says of what the limits have more than others, for people; empty if of nothing.
func (l Limits) Above(ceiling Limits) string {
	for _, r := range rules {
		most, limited := ceiling.Most(r.kind)
		if has, some := l.Most(r.kind); !limited || some && has <= most {
			continue
		}
		if r.most == 0 {
			return r.name + " cannot be on"
		}
		return r.name + " can be at most " + r.amount(most)
	}
	return ""
}

// amount is a number of a kind, for people.
func (r rule) amount(n uint64) string {
	switch {
	case r.most == 0 || n == 0 && r.none:
		return "none"
	case r.kind == CPU:
		return fmt.Sprintf("%d%% of one core", n)
	case r.kind == Memory, r.kind == DiskSpace:
		return fmt.Sprintf("%.4g GiB", float64(n)/(1<<30))
	case r.kind == DiskSpeed:
		return fmt.Sprintf("%d MB a second", n/1e6)
	case r.kind == NetworkSpeed:
		return fmt.Sprintf("%d Mbit a second", n/1e6)
	}
	return fmt.Sprint(n)
}

// NewMailRecipients is to how many recipients an hour all mailboxes and programs of a new
// customer's project can write together (ADR-0052, decision 10). It is enough for the mail of a
// small firm, and of no use for spam.
const NewMailRecipients = 100

// ofNew returns what is left of the limits for a new customer.
func (l Limits) ofNew() Limits {
	out := maps.Clone(l)
	if most, limited := l.Most(MailRecipients); !limited || most > NewMailRecipients {
		out[MailRecipients] = number(NewMailRecipients)
	}
	out[DirectMail] = number(0)
	return out
}

// Newcomer reports whether a project's customer is new, and what that means for it.
func Newcomer(ctx context.Context, q *db.Queries, project uuid.UUID) (bool, error) {
	l, err := limitsOf(ctx, q, []uuid.UUID{project})
	return l[project].newUntil != nil, err
}

// and returns the limits with extras on top. No limit stays none, and nothing gets more
// than a plan could give it.
func (l Limits) and(e Extras) Limits {
	out := maps.Clone(l)
	for k, more := range e {
		if most, limited := l.Most(k); limited {
			out[k] = number(max(most, min(most+more, ruleOf(k).most)))
		}
	}
	return out
}

func limitsOf(ctx context.Context, q *db.Queries, projects []uuid.UUID) (map[uuid.UUID]projectLimits, error) {
	rows, err := q.LimitsOfProjects(ctx, projects)
	if err != nil {
		return nil, fmt.Errorf("read the limits of projects: %w", err)
	}
	out := make(map[uuid.UUID]projectLimits, len(projects))
	for _, id := range projects {
		out[id] = projectLimits{base: Limits{}, own: map[Kind]bool{}, extras: Extras{}, ceiling: Limits{}}
	}
	for _, r := range rows {
		out[r.AccountID].base[Kind(r.Kind)] = loaded(r.Most)
		if r.Own {
			out[r.AccountID].own[Kind(r.Kind)] = true
		}
	}
	extras, err := q.ExtrasOfProjects(ctx, projects)
	if err != nil {
		return nil, fmt.Errorf("read the extras of projects: %w", err)
	}
	for _, e := range extras {
		out[e.AccountID].extras[Kind(e.Kind)] = uint64(e.More) //nolint:gosec // more than zero, says the database
	}
	ceilings, err := q.CeilingsOfProjects(ctx, projects)
	if err != nil {
		return nil, fmt.Errorf("read what resellers may give projects: %w", err)
	}
	for _, c := range ceilings {
		var most *uint64
		if c.Most.Valid {
			most = number(uint64(c.Most.Int64)) //nolint:gosec // never negative, says the database
		}
		out[c.AccountID].ceiling[Kind(c.Kind)] = most
	}
	for _, l := range out {
		if len(l.ceiling) > 0 {
			l.ceiling.full()
		}
	}
	news, err := q.NewUntilOfProjects(ctx, projects)
	if err != nil {
		return nil, fmt.Errorf("read whose customers are new: %w", err)
	}
	until := map[uuid.UUID]time.Time{}
	for _, n := range news {
		until[n.ID] = n.NewUntil
	}
	for id, l := range out {
		l.later = l.base.full().and(l.extras).Within(l.ceiling)
		l.Limits = l.later
		if at, ok := until[id]; ok {
			l.Limits, l.newUntil = l.later.ofNew(), &at
		}
		out[id] = l
	}
	return out, nil
}

// OfProject returns what a project may have, from its plan, its own limits and the
// extras that its customer has for it.
func OfProject(ctx context.Context, q *db.Queries, project uuid.UUID) (Limits, error) {
	l, err := limitsOf(ctx, q, []uuid.UUID{project})
	return l[project].Limits, err
}

// used is how much a project has of what is counted, and of disk space if that
// is known.
func used(r db.UsedByProjectsRow) map[Kind]uint64 {
	out := map[Kind]uint64{}
	for k, n := range map[Kind]int64{
		DiskSpace: r.DiskUsed, Sites: r.Sites, Domains: r.Domains, Databases: r.Databases, Apps: r.Apps, Jobs: r.Jobs,
		ContainerApps: r.ContainerApps, Mailboxes: r.Mailboxes,
	} {
		if n >= 0 {
			out[k] = uint64(n)
		}
	}
	return out
}

// Take lets a project have more of something, or says why it may not. The
// caller holds the project's lock until what it takes is there.
func Take(ctx context.Context, q *db.Queries, project uuid.UUID, more map[Kind]int) error {
	l, err := OfProject(ctx, q, project)
	if err != nil {
		return err
	}
	rows, err := q.UsedByProjects(ctx, []uuid.UUID{project})
	if err != nil || len(rows) != 1 {
		return fmt.Errorf("read what a project has: %d rows, %w", len(rows), err)
	}
	has := used(rows[0])
	for _, r := range rules { // in this order, so that the answer is always the same
		n := more[r.kind]
		most, limited := l.Most(r.kind)
		if n <= 0 || !limited || has[r.kind]+uint64(n) <= most {
			continue
		}
		return r.reached(most, has[r.kind])
	}
	for k, n := range map[Kind]int64{Zones: rows[0].Zones, MailDomains: rows[0].MailDomains} {
		has := uint64(n)                                                                            //nolint:gosec // a count
		if most, limited := l.Most(Domains); limited && more[k] > 0 && has+uint64(more[k]) > most { //nolint:gosec // positive
			return ruleOf(Domains).reached(most, has)
		}
	}
	return nil
}

// TooMuch says what a project has more of than another plan would let it have, in words such
// as "3 sites, and the plan has 1". Its own limits go with the old plan, and extras stay.
func TooMuch(ctx context.Context, q *db.Queries, project, plan uuid.UUID) ([]string, error) {
	_, l, err := OfPlan(ctx, q, plan)
	if err != nil {
		return nil, err
	}
	now, err := limitsOf(ctx, q, []uuid.UUID{project})
	if err != nil {
		return nil, err
	}
	rows, err := q.UsedByProjects(ctx, []uuid.UUID{project})
	if err != nil || len(rows) != 1 {
		return nil, fmt.Errorf("read what a project has: %d rows, %w", len(rows), err)
	}
	return beyond(l.full().and(now[project].extras).Within(now[project].ceiling), rows[0]), nil
}

// WithPlan is what a project may have and use if it gets a plan, its extras included.
func WithPlan(ctx context.Context, q *db.Queries, project, plan uuid.UUID) ([]*planv1.Limit, error) {
	_, l, err := OfPlan(ctx, q, plan)
	if err != nil {
		return nil, err
	}
	now, err := limitsOf(ctx, q, []uuid.UUID{project})
	if err != nil {
		return nil, err
	}
	return l.full().and(now[project].extras).Within(now[project].ceiling).Messages(), nil
}

// beyond says what a project has more of than limits let it have.
func beyond(l Limits, row db.UsedByProjectsRow) []string {
	has := used(row)
	// Domains with DNS or mail here count each for itself.
	has[Domains] = max(has[Domains], uint64(row.Zones), uint64(row.MailDomains)) //nolint:gosec // counts
	var out []string
	for _, r := range rules {
		most, limited := l.Most(r.kind)
		if n := has[r.kind]; limited && n > most {
			out = append(out, r.tooMuch(n, most))
		}
	}
	return out
}

func (r rule) tooMuch(has, most uint64) string {
	if r.kind == DiskSpace {
		return fmt.Sprintf("%.1f GiB of disk space, and the plan has %.1f GiB", float64(has)/(1<<30), float64(most)/(1<<30))
	}
	what := r.some
	if has == 1 {
		what = r.one
	}
	if most == 0 {
		return fmt.Sprintf("%d %s, and the plan has none", has, what)
	}
	return fmt.Sprintf("%d %s, and the plan has %d", has, what, most)
}

// Allow lets somebody use what a project may or may not have, such as SSH.
func Allow(ctx context.Context, q *db.Queries, project uuid.UUID, k Kind) error {
	l, err := OfProject(ctx, q, project)
	if err != nil {
		return err
	}
	if !l.Allows(k) {
		return ruleOf(k).reached(0, 0)
	}
	return nil
}

// reached is the answer to whoever wants more than there may be.
func (r rule) reached(most, has uint64) error {
	what := r.some
	if most == 1 {
		what = r.one
	}
	text := fmt.Sprintf("this project may have at most %d %s, and has %d: make room first, or have the limit raised", most, what, has)
	if most == 0 {
		text = "this project may not have " + r.not
	}
	e := connect.NewError(connect.CodeResourceExhausted, text)
	return withDetail(e, &planv1.LimitReached{Kind: r.message, Most: most})
}

// newDomainsAnHour is how many domains a project may get within an hour. Each
// needs a certificate, and the authority gives a server only so many
// (ADR-0035, decision 15).
const newDomainsAnHour = 20

// TakeDomains is Take for new domains, which also must not come too fast.
// Whoever is on the staff is not held to that.
func TakeDomains(ctx context.Context, q *db.Queries, a db.HostingAccount, more int, staff bool, now time.Time) error {
	if more == 0 {
		return nil
	}
	if err := Take(ctx, q, a.ID, map[Kind]int{Domains: more}); err != nil {
		return err
	}
	n := int32(more) //nolint:gosec // a request has two at most
	if a.DomainsSince == nil || now.Sub(*a.DomainsSince) >= time.Hour {
		a.DomainsAdded, a.DomainsSince = 0, &now
	}
	if !staff && a.DomainsAdded+n > newDomainsAnHour {
		return connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf(
			"this project got %d new domains within an hour, which is as many as it may: try again after %s", a.DomainsAdded,
			a.DomainsSince.Add(time.Hour).UTC().Format("15:04 MST")))
	}
	return q.SetDomainsAdded(ctx, db.SetDomainsAddedParams{ID: a.ID, DomainsAdded: a.DomainsAdded + n, DomainsSince: a.DomainsSince})
}

// Save gives a project a plan, or none, and limits of its own. It does not
// change what the project's server knows: see apply.
func Save(ctx context.Context, q *db.Queries, project uuid.UUID, plan *uuid.UUID, own Limits) error {
	if err := q.SetProjectPlan(ctx, db.SetProjectPlanParams{ID: project, PlanID: plan}); err != nil {
		return err
	}
	if err := q.DeleteProjectLimits(ctx, project); err != nil {
		return err
	}
	for k, most := range own {
		if err := q.InsertProjectLimit(ctx, db.InsertProjectLimitParams{AccountID: project, Kind: string(k), Most: stored(most)}); err != nil {
			return err
		}
	}
	return nil
}

// Detach has a project keep what its plan says as limits of its own, for when it goes to somebody who
// has other plans. It changes nothing of what the project may have.
func Detach(ctx context.Context, q *db.Queries, project uuid.UUID) error {
	l, err := limitsOf(ctx, q, []uuid.UUID{project})
	if err != nil {
		return err
	}
	return Save(ctx, q, project, nil, l[project].base)
}

// DetachAll is Detach with what a project has more by extras, which end together with its plan.
func DetachAll(ctx context.Context, q *db.Queries, project uuid.UUID) error {
	l, err := limitsOf(ctx, q, []uuid.UUID{project})
	if err != nil {
		return err
	}
	return Save(ctx, q, project, nil, l[project].base.and(l[project].extras))
}

// Apply writes what comes of a project's plan and its own limits where the rest
// of Innkeeper reads it, and counts that as a change for its server.
func Apply(ctx context.Context, q *db.Queries, project uuid.UUID, now time.Time) error {
	l, err := OfProject(ctx, q, project)
	if err != nil {
		return err
	}
	n := func(k Kind) uint64 { most, _ := l.Most(k); return most }
	_, err = q.UpdateHostingAccountLimits(ctx, db.UpdateHostingAccountLimitsParams{
		ID: project, CpuPercent: int32(n(CPU)), MemoryBytes: int64(n(Memory)), Processes: int32(n(Processes)), //nolint:gosec // checked against their ranges
		DiskBytes: int64(n(DiskSpace)), Now: now, //nolint:gosec // as above
	})
	return err
}
