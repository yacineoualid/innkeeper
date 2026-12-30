// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/sshkey"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/migrate/plan"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Arrival is a project that arrives from a running server, and its account as it is there
// now (ADR-0063, decision 18).
type Arrival struct {
	// Project is locked by the caller.
	Project db.HostingAccount
	Had     *plan.Had
	Now     *plan.Plan
	// By is who wanted the move; nil if they are no longer here.
	By *uuid.UUID
	IP netip.Addr
}

// Arrived is what came of it.
type Arrived struct {
	// Had is what the project has now.
	Had     *plan.Had
	Changes []plan.Change
	// Sites and Jobs were made now, and wait for GoLive.
	Sites, Jobs []uuid.UUID
	// Databases and Boxes are those that are on both sides, and get their data. Only new
	// mailboxes have rules.
	Databases []plan.Database
	Boxes     []LandedBox
	// Users are new, or have another password there.
	Users []plan.User
}

// KeepUp makes in a project what was made in its account since the last time, and changes
// what was changed there, unless somebody changed that here, too. What was removed there
// is said, and stays. What a door refuses is said, and does not hold up the rest.
func (s *Service) KeepUp(ctx context.Context, tx pgx.Tx, q *db.Queries, a Arrival) (Arrived, error) {
	r := &arriving{lander: lander{s: s, a: a.Project, by: a.By, ip: a.IP, now: s.cfg.Now()}, tx: tx, q: q, had: a.Had, plan: a.Now}
	if r.had.Away == nil {
		r.had.Away = map[string]bool{}
	}
	for _, part := range []func(context.Context) error{r.account, r.sites, r.databases, r.jobs, r.keys, r.zones, r.mail, r.ftpAccounts} {
		if err := part(ctx); err != nil {
			return Arrived{}, err
		}
	}
	r.out.Changes = append(r.out.Changes, r.plan.StaysBehind(&r.had.Plan)...)
	r.had.Lines = r.plan.Lines
	r.out.Had = r.had
	if !r.changed {
		return r.out, nil
	}
	return r.out, sshKeyHandler{s}.accountChanged(ctx, tx, q, r.a.ID, r.now)
}

type arriving struct {
	lander
	tx   pgx.Tx
	q    *db.Queries
	had  *plan.Had
	plan *plan.Plan
	out  Arrived
	// changed says that something changed that is in the project's own object.
	changed bool
}

func (r *arriving) say(part plan.Part, name string, news plan.News, why string, args ...any) {
	if len(args) > 0 {
		why = fmt.Sprintf(why, args...)
	}
	r.out.Changes = append(r.out.Changes, plan.Change{Part: part, Name: name, News: news, Why: why})
}

// try does one thing, and undoes it if a door refuses it. Then the reason is said, and it
// is tried again the next time.
func (r *arriving) try(ctx context.Context, part plan.Part, name string, do func(tx pgx.Tx, q *db.Queries) error) (bool, error) {
	sub, err := r.tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	if err = do(sub, db.New(sub)); err == nil {
		return true, sub.Commit(ctx)
	}
	if back := sub.Rollback(ctx); back != nil {
		return false, errors.Join(err, back)
	}
	if !isRefusal(err) || connect.CodeOf(err) == connect.CodeInternal {
		return false, err
	}
	why := refusalText(err)
	r.say(part, name, plan.Refused, "%s", strings.ToUpper(why[:1])+why[1:]+".")
	return false, nil
}

// goes notes something that came and that the account no longer has.
func (r *arriving) goes(part plan.Part, name, why string) {
	if k := plan.Thing(part, name); !r.had.Away[k] {
		r.had.Away[k] = true
		r.say(part, name, plan.Gone, "%s", why)
	}
}

// back notes something that came and that the account has: it may have been away.
func (r *arriving) back(part plan.Part, name string) { delete(r.had.Away, plan.Thing(part, name)) }

const staysHere = "It is no longer there. Here it stays until you remove it."

func (r *arriving) account(ctx context.Context) error {
	if now := r.plan.Suspended; now != r.had.Suspended {
		if err := r.suspension(ctx, now); err != nil {
			return err
		}
		r.had.Suspended = now
	}
	if home := r.plan.OldHome; home != "" && home != r.had.OldHome {
		if _, err := r.q.SetHomeBefore(ctx, db.SetHomeBeforeParams{ID: r.a.ID, OldHome: home, Now: r.now}); err != nil {
			return err
		}
		r.had.OldHome, r.changed = home, true
	}
	return nil
}

// suspension suspends the project, or has it go on, as the account does. What is
// suspended here for another reason stays so.
func (r *arriving) suspension(ctx context.Context, now bool) error {
	reason, why := suspendedBefore, "The account was suspended there, and so is the project."
	if !now {
		reason, why = "", "The account goes on there, and so does the project."
		rows, err := r.q.ListSuspensions(ctx, []uuid.UUID{r.a.ID})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rows, func(x db.ListSuspensionsRow) bool {
			return x.Suspension.Kind == string(suspend.Staff) && x.Suspension.Reason == suspendedBefore
		}) {
			return nil
		}
	}
	if _, err := r.s.Suspend(ctx, r.tx, r.q, r.a.ID, suspend.Staff, reason, r.by, r.now); err != nil {
		return err
	}
	r.say(plan.Account, "suspended", plan.Changed, "%s", why)
	return nil
}

func (r *arriving) sites(ctx context.Context) error {
	rows, err := r.q.ListSites(ctx, &r.a.ID)
	if err != nil {
		return err
	}
	here := map[string]db.ListSitesRow{}
	for _, x := range rows {
		here[x.Name] = x
	}
	there := map[string]bool{}
	for _, x := range r.plan.Sites {
		name := x.Domains[0]
		there[name] = true
		i := slices.IndexFunc(r.had.Sites, func(h plan.Site) bool { return h.Domains[0] == name })
		if i >= 0 {
			r.back(plan.Sites, name)
			row, is := here[x.Name]
			if !is {
				r.had.Sites[i] = x
			} else if err := r.siteAgain(ctx, &r.had.Sites[i], x, row); err != nil {
				return err
			}
			continue
		}
		var id uuid.UUID
		made, err := r.try(ctx, plan.Sites, name, func(tx pgx.Tx, q *db.Queries) (err error) {
			id, err = r.site(ctx, tx, q, x)
			return err
		})
		if err != nil {
			return err
		}
		if made {
			r.had.Sites = append(r.had.Sites, x)
			r.out.Sites = append(r.out.Sites, id)
			r.say(plan.Sites, name, plan.New, "In %s, with PHP %s. It is closed to visitors until the project goes live.", x.Folder, x.PHP)
		}
	}
	for _, h := range r.had.Sites {
		if _, is := here[h.Name]; is && !there[h.Domains[0]] {
			r.goes(plan.Sites, h.Domains[0], staysHere)
		}
	}
	return nil
}

// siteAgain brings a site up to what it is there.
func (r *arriving) siteAgain(ctx context.Context, h *plan.Site, x plan.Site, row db.ListSitesRow) error {
	bare := func(d string) string { return strings.TrimPrefix(d, "www.") }
	more := map[string][]newDomain{} // with its www name each
	var order []string
	for _, d := range x.Domains {
		r.back(plan.Sites, d)
		if !slices.Contains(h.Domains, d) {
			if more[bare(d)] == nil {
				order = append(order, bare(d))
			}
			more[bare(d)] = append(more[bare(d)], newDomain{name: d})
		}
	}
	touched := func(tx pgx.Tx, q *db.Queries, action string, details map[string]string) error {
		if err := r.written(ctx, q, action, "site", row.ID, details); err != nil {
			return err
		}
		return r.s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: row.ID.String()})
	}
	for _, name := range order {
		done, err := r.try(ctx, plan.Sites, name, func(tx pgx.Tx, q *db.Queries) error {
			if err := (siteHandler{r.s}).insertDomains(ctx, tx, q, r.a, row.ID, more[name], false, r.now); err != nil {
				return err
			}
			if err := q.TouchSite(ctx, db.TouchSiteParams{ID: row.ID, Now: r.now}); err != nil {
				return err
			}
			return touched(tx, q, audit.ActionDomainAdded, map[string]string{"site": row.Name, "domains": domainNames(more[name])})
		})
		if err != nil {
			return err
		}
		if done {
			for _, d := range more[name] {
				h.Domains = append(h.Domains, d.name)
			}
			r.say(plan.Sites, name, plan.New, "The site %s has it, too.", h.Domains[0])
		}
	}
	for _, d := range h.Domains[1:] {
		if !slices.Contains(x.Domains, d) && (bare(d) == d || slices.Contains(x.Domains, bare(d))) {
			r.goes(plan.Sites, d, "The site "+h.Domains[0]+" no longer has it there. Here it does, until you take it out.")
		}
	}
	if x.PHP != h.PHP && row.Kind == site.KindPHP && row.PhpVersion == h.PHP {
		if _, err := r.q.UpdateSiteStack(ctx, db.UpdateSiteStackParams{
			ID: row.ID, Kind: row.Kind, PhpVersion: x.PHP, PhpMemoryLimitMib: row.PhpMemoryLimitMib, PhpUploadMaxMib: row.PhpUploadMaxMib,
			PhpMaxExecutionSeconds: row.PhpMaxExecutionSeconds, PhpDisplayErrors: row.PhpDisplayErrors, Now: r.now,
		}); err != nil {
			return err
		}
		if err := touched(r.tx, r.q, audit.ActionSiteUpdated, map[string]string{"name": row.Name, "kind": row.Kind, "php": x.PHP}); err != nil {
			return err
		}
		r.say(plan.Sites, h.Domains[0], plan.Changed, "It has PHP %s now, instead of %s.", x.PHP, h.PHP)
	}
	h.PHP = x.PHP
	if x.Folder != h.Folder && row.Folder == site.CleanFolder(row.Name, h.Folder) {
		done, err := r.try(ctx, plan.Sites, h.Domains[0], func(tx pgx.Tx, q *db.Queries) error {
			if err := (siteHandler{r.s}).mayMove(ctx, q, row.ID); err != nil {
				return err
			}
			if err := q.SetSiteFolder(ctx, db.SetSiteFolderParams{ID: row.ID, Folder: site.CleanFolder(row.Name, x.Folder), Now: r.now}); err != nil {
				return err
			}
			return touched(tx, q, audit.ActionSiteUpdated, map[string]string{"name": row.Name, "folder": x.Folder})
		})
		if err != nil || !done {
			return err
		}
		r.say(plan.Sites, h.Domains[0], plan.Changed, "It is in %s now, instead of %s.", x.Folder, h.Folder)
	}
	h.Folder = x.Folder
	return nil
}

func (r *arriving) databases(ctx context.Context) error {
	rows, err := r.q.ListDatabases(ctx, r.a.ID)
	if err != nil {
		return err
	}
	here, forUsers := map[string]bool{}, map[string]uuid.UUID{}
	for _, x := range rows {
		here[plan.Thing(plan.Part(x.Engine), x.Name)] = true
		if x.Engine == database.MariaDB {
			forUsers[x.Name] = x.ID
		}
	}
	same := func(a, b plan.Database) bool { return a.Engine == b.Engine && a.From == b.From }
	for _, x := range r.plan.Databases {
		k := plan.Thing(plan.Part(x.Engine), x.Name)
		if slices.ContainsFunc(r.had.Databases, func(h plan.Database) bool { return same(h, x) }) {
			r.back(plan.Databases, x.From)
			if here[k] {
				r.out.Databases = append(r.out.Databases, x)
			}
			continue
		}
		var id uuid.UUID
		made, err := r.try(ctx, plan.Databases, x.From, func(tx pgx.Tx, q *db.Queries) (err error) {
			id, err = r.database(ctx, tx, q, x)
			return err
		})
		if err != nil {
			return err
		}
		if !made {
			continue
		}
		r.had.Databases, r.out.Databases = append(r.had.Databases, x), append(r.out.Databases, x)
		if x.Engine == database.MariaDB {
			forUsers[x.Name] = id
		}
		r.say(plan.Databases, x.From, plan.New, "%s", strings.TrimSpace("It comes with its data. "+r.plan.Renamed(x.Engine, x.From, x.Name, len(r.plan.Users) > 0)))
	}
	for _, h := range r.had.Databases {
		if here[plan.Thing(plan.Part(h.Engine), h.Name)] && !slices.ContainsFunc(r.plan.Databases, func(x plan.Database) bool { return same(h, x) }) {
			r.goes(plan.Databases, h.From, staysHere)
		}
	}
	return r.users(ctx, forUsers)
}

func (r *arriving) users(ctx context.Context, databases map[string]uuid.UUID) error {
	rows, err := r.q.ListDatabaseUsers(ctx, r.a.ID)
	if err != nil {
		return err
	}
	here := map[string]uuid.UUID{}
	for _, x := range rows {
		if x.Engine == database.MariaDB {
			here[x.Name] = x.ID
		}
	}
	for _, x := range r.plan.Users {
		// A database that could not come yet may come the next time, and rights to it then.
		x.Grants = maps.Clone(x.Grants)
		maps.DeleteFunc(x.Grants, func(name, _ string) bool { _, is := databases[name]; return !is })
		i := slices.IndexFunc(r.had.Users, func(h plan.User) bool { return h.From == x.From })
		if i >= 0 {
			r.back(plan.Users, x.From)
			if id, is := here[x.Name]; is {
				if err := r.userAgain(ctx, r.had.Users[i], x, id, databases); err != nil {
					return err
				}
			}
			r.had.Users[i] = x
			continue
		}
		made, err := r.try(ctx, plan.Users, x.From, func(tx pgx.Tx, q *db.Queries) error { return r.user(ctx, tx, q, x, databases) })
		if err != nil {
			return err
		}
		if made {
			r.had.Users, r.out.Users = append(r.had.Users, x), append(r.out.Users, x)
			why := "It has its password."
			switch {
			case x.Hash != nil:
				why = "Its password is looked for in the settings of the sites."
			case x.Verifier == "":
				why = "Its password cannot be taken over, so it has a new one."
			}
			r.say(plan.Users, x.From, plan.New, "%s", strings.TrimSpace(why+" "+r.plan.Renamed(database.MariaDB, x.From, x.Name, x.Hash != nil || x.Verifier != "")))
		}
	}
	for _, h := range r.had.Users {
		if _, is := here[h.Name]; is && !slices.ContainsFunc(r.plan.Users, func(x plan.User) bool { return x.From == h.From }) {
			r.goes(plan.Users, h.From, staysHere)
		}
	}
	return nil
}

// userAgain gives a database user the rights that are new, and the password that it has
// there now.
func (r *arriving) userAgain(ctx context.Context, h, x plan.User, id uuid.UUID, databases map[string]uuid.UUID) error {
	u, err := r.q.GetDatabaseUser(ctx, id)
	if err != nil {
		return err
	}
	touched := func(action string, details map[string]string) error {
		details["name"] = u.Name
		if err := r.written(ctx, r.q, action, "database_user", id, details); err != nil {
			return err
		}
		return r.s.events.Publish(ctx, r.tx, jobs.Event{Type: EventDatabaseUserChanged, Subject: id.String()})
	}
	more := plan.User{Grants: map[string]string{}}
	for name, preset := range x.Grants {
		if h.Grants[name] != preset {
			more.Grants[name] = preset
		}
	}
	if grants := grantsOf(more, databases); len(grants) > 0 {
		rows, err := r.q.ListDatabaseGrants(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		all := slices.Clone(grants)
		for _, g := range rows {
			if more.Grants[g.DatabaseName] == "" {
				all = append(all, grantRow{database: g.DatabaseID, name: g.DatabaseName, preset: g.Preset})
			}
		}
		slices.SortFunc(all, func(a, b grantRow) int { return strings.Compare(a.name, b.name) })
		if err := errors.Join(r.q.DeleteUserGrants(ctx, id), insertGrants(ctx, r.q, id, all), r.q.TouchDatabaseUsers(ctx, db.TouchDatabaseUsersParams{Ids: []uuid.UUID{id}, Now: r.now})); err != nil {
			return err
		}
		if err := touched(audit.ActionDatabaseGrantsChanged, map[string]string{"grants": grantDetails(all)}); err != nil {
			return err
		}
		names := []string{}
		for _, g := range grants {
			names = append(names, g.name)
		}
		r.say(plan.Users, x.From, plan.Changed, "It has rights to %s now.", strings.Join(names, ", "))
	}
	switch {
	case x.Verifier == h.Verifier && bytes.Equal(x.Hash, h.Hash), x.Verifier != "" && x.Verifier == u.Verifier:
		return nil
	case r.plan.Suspended && x.Verifier == "" && x.Hash == nil:
		return nil // cPanel has changed it for as long as the account is suspended
	}
	switch {
	case x.Verifier == "" && x.Hash == nil:
		r.say(plan.Users, x.From, plan.Changed, "It has another password there, which cannot be taken over: here it keeps the one that it has.")
	case x.Verifier == "":
		r.out.Users = append(r.out.Users, x)
		r.say(plan.Users, x.From, plan.Changed, "It has another password there, which is looked for in the settings of the sites.")
	case h.Verifier != "" && u.Verifier != h.Verifier:
		r.say(plan.Users, x.From, plan.Changed, "It has another password there. Here somebody gave it one, which stays.")
	default:
		if _, err := r.q.SetDatabaseUserVerifier(ctx, db.SetDatabaseUserVerifierParams{ID: id, Verifier: x.Verifier, Now: r.now}); err != nil {
			return err
		}
		if err := touched(audit.ActionDatabasePasswordReset, map[string]string{}); err != nil {
			return err
		}
		r.say(plan.Users, x.From, plan.Changed, "It has another password there, and has it here, too.")
	}
	return nil
}

func (r *arriving) jobs(ctx context.Context) error {
	rows, err := r.q.ListProcesses(ctx, r.a.ID)
	if err != nil {
		return err
	}
	here := map[string]db.ListProcessesRow{}
	for _, x := range rows {
		here[x.Name] = x
	}
	// The plan gives the same jobs the same names.
	there := map[string]bool{}
	var news []plan.Job
	for _, x := range r.plan.Jobs {
		if slices.ContainsFunc(r.had.Jobs, func(h plan.Job) bool { return h.Name == x.Name && h.Same() == x.Same() }) {
			there[x.Name] = true
			r.back(plan.Jobs, x.Name)
		} else {
			news = append(news, x)
		}
	}
	for _, x := range news {
		// One that runs the same at other times is the same job, if there is only one.
		as := func(j plan.Job) bool { return j.Command == x.Command }
		i := slices.IndexFunc(r.had.Jobs, func(h plan.Job) bool { return !there[h.Name] && as(h) })
		if i >= 0 && !r.had.Away[plan.Thing(plan.Jobs, r.had.Jobs[i].Name)] && len(slices.DeleteFunc(slices.Clone(news), func(j plan.Job) bool { return !as(j) })) == 1 {
			h := &r.had.Jobs[i]
			there[h.Name] = true
			if row, is := here[h.Name]; is && row.Schedule == h.Schedule && row.TimeZone == h.TimeZone && row.Command == h.Command {
				if err := r.jobAt(ctx, row, x); err != nil {
					return err
				}
				r.say(plan.Jobs, h.Name, plan.Changed, "It runs at %s (%s) now, instead of %s.", x.Schedule, x.TimeZone, h.Schedule)
			}
			h.Schedule, h.TimeZone = x.Schedule, x.TimeZone
			continue
		}
		var id uuid.UUID
		made, err := r.try(ctx, plan.Jobs, x.Name, func(tx pgx.Tx, q *db.Queries) (err error) {
			id, err = r.job(ctx, tx, q, x)
			return err
		})
		if err != nil {
			return err
		}
		if made {
			there[x.Name] = true
			r.had.Jobs, r.out.Jobs = append(r.had.Jobs, x), append(r.out.Jobs, id)
			r.say(plan.Jobs, x.Name, plan.New, "At %s (%s). It is stopped until the project goes live.", x.Schedule, x.TimeZone)
		}
	}
	for _, h := range r.had.Jobs {
		if _, is := here[h.Name]; is && !there[h.Name] {
			r.goes(plan.Jobs, h.Name, "It is no longer there. Here it runs once the project is live, unless you remove it.")
		}
	}
	return nil
}

// jobAt has a job run at other times.
func (r *arriving) jobAt(ctx context.Context, row db.ListProcessesRow, x plan.Job) error {
	if _, err := r.q.UpdateProcess(ctx, db.UpdateProcessParams{
		ID: row.ID, Command: row.Command, Folder: row.Folder, RuntimeKind: row.RuntimeKind, RuntimeVersion: row.RuntimeVersion, MemoryMaxBytes: row.MemoryMaxBytes,
		HealthPath: row.HealthPath, Schedule: x.Schedule, TimeZone: x.TimeZone, TimeLimitSeconds: row.TimeLimitSeconds, BuildCommand: row.BuildCommand, Now: r.now,
	}); err != nil {
		return err
	}
	if err := r.written(ctx, r.q, audit.ActionProcessUpdated, "process", row.ID, map[string]string{"name": row.Name, "schedule": x.Schedule}); err != nil {
		return err
	}
	return r.s.events.Publish(ctx, r.tx, jobs.Event{Type: EventProcessChanged, Subject: row.ID.String()})
}

func (r *arriving) keys(ctx context.Context) error {
	rows, err := r.q.ListSshKeys(ctx, db.ListSshKeysParams{AccountID: &r.a.ID})
	if err != nil {
		return err
	}
	same := func(a, b plan.Key) bool { return a.Fingerprint == b.Fingerprint }
	n := len(rows)
	for _, x := range r.plan.Keys {
		if slices.ContainsFunc(r.had.Keys, func(h plan.Key) bool { return same(h, x) }) {
			r.back(plan.Keys, x.Name)
			continue
		}
		if !slices.ContainsFunc(rows, func(k db.ListSshKeysRow) bool { return k.Fingerprint == x.Fingerprint }) {
			made, err := r.try(ctx, plan.Keys, x.Name, func(_ pgx.Tx, q *db.Queries) error {
				if err := plans.Allow(ctx, q, r.a.ID, plans.SSH); err != nil {
					return err
				}
				if n >= sshkey.MaxPerProject {
					return connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("a project can have at most %d SSH keys", sshkey.MaxPerProject))
				}
				return r.key(ctx, q, x)
			})
			if err != nil {
				return err
			}
			if !made {
				continue
			}
			n++
			r.changed = true
			r.say(plan.Keys, x.Name, plan.New, "%s", sshkey.TypeLabel(x.Type))
		}
		r.had.Keys = append(r.had.Keys, x)
	}
	for _, h := range r.had.Keys {
		if slices.ContainsFunc(rows, func(k db.ListSshKeysRow) bool { return k.Fingerprint == h.Fingerprint }) && !slices.ContainsFunc(r.plan.Keys, func(x plan.Key) bool { return same(h, x) }) {
			r.goes(plan.Keys, h.Name, "It is no longer there. Here it still lets somebody in: remove it if that is not wanted.")
		}
	}
	return nil
}

func (r *arriving) zones(ctx context.Context) error {
	made := false
	for _, x := range r.plan.Zones {
		if i := slices.IndexFunc(r.had.Zones, func(h plan.Zone) bool { return h.Domain == x.Domain }); i >= 0 {
			r.back(plan.DNS, x.Domain)
			if err := r.zoneAgain(ctx, &r.had.Zones[i], x); err != nil {
				return err
			}
			continue
		}
		done, err := r.try(ctx, plan.DNS, x.Domain, func(tx pgx.Tx, q *db.Queries) error {
			_, err := r.s.insertZone(ctx, tx, q, r.a, x.Domain, x.Records, false, r.by, &r.ip, r.now)
			return err
		})
		if err != nil {
			return err
		}
		if done {
			made = true
			r.had.Zones = append(r.had.Zones, x)
			r.say(plan.DNS, x.Domain, plan.New, "%d records.", len(x.Records))
		}
	}
	if made {
		r.s.zoneIsNew()
	}
	for _, h := range r.had.Zones {
		if !slices.ContainsFunc(r.plan.Zones, func(x plan.Zone) bool { return x.Domain == h.Domain }) {
			r.goes(plan.DNS, h.Domain, "Its DNS is no longer there. Here it stays until you remove it.")
		}
	}
	return nil
}

// zoneAgain makes in a zone the changes that were made to it there. Records that only are
// here stay.
func (r *arriving) zoneAgain(ctx context.Context, h *plan.Zone, x plan.Zone) error {
	z, err := r.q.ZoneNamed(ctx, x.Domain)
	if store.IsNotFound(err) || err == nil && z.AccountID != r.a.ID {
		h.Records = x.Records // somebody removed it here
		return nil
	}
	if err != nil {
		return err
	}
	if z, err = r.q.LockZone(ctx, z.ID); err != nil {
		return err
	}
	before, err := zoneHandler{r.s}.version(ctx, r.q, z.ID, z.Version)
	if err != nil {
		return err
	}
	after := slices.DeleteFunc(slices.Clone(before), func(y zone.Record) bool {
		return slices.Contains(h.Records, y) && !slices.Contains(x.Records, y)
	})
	var refused []string
	for _, y := range x.Records {
		if slices.Contains(h.Records, y) || slices.ContainsFunc(after, func(o zone.Record) bool { return o.Name == y.Name && o.Type == y.Type && o.Data == y.Data }) {
			continue
		}
		next, bad := zone.Check(x.Domain, append(slices.Clone(after), y))
		if len(bad) > 0 {
			refused = append(refused, fmt.Sprintf("the %s record of %s: %s", y.Type, zone.Full(x.Domain, y.Name), bad[0].Message))
			continue
		}
		after = next
	}
	h.Records = x.Records
	added, removed := difference(before, after)
	if added+removed > 0 {
		if err := r.s.saveVersion(ctx, r.tx, r.q, z, after, added, removed, pgtype.Int4{}, r.by, &r.ip, map[string]string{"name": z.Name, "project": r.a.Name}); err != nil {
			return err
		}
	}
	if len(refused) > 0 {
		r.say(plan.DNS, x.Domain, plan.Changed, "New records: %d. Taken out: %d. These could not be taken over: %s.", added, removed, strings.Join(refused[:min(len(refused), 10)], "; "))
	} else if added+removed > 0 {
		r.say(plan.DNS, x.Domain, plan.Changed, "New records: %d. Taken out: %d.", added, removed)
	}
	return nil
}

func (r *arriving) ftpAccounts(ctx context.Context) error {
	rows, err := r.q.ListFtpAccounts(ctx, r.a.ID)
	if err != nil {
		return err
	}
	here := map[string]db.FtpAccount{}
	for _, x := range rows {
		here[strings.ToLower(x.FtpAccount.Login)] = x.FtpAccount
	}
	same := func(a, b plan.FTPLogin) bool { return strings.EqualFold(a.Login, b.Login) }
	for _, x := range r.plan.FTP {
		f, is := here[strings.ToLower(x.Login)]
		i := slices.IndexFunc(r.had.FTP, func(h plan.FTPLogin) bool { return same(h, x) })
		if i < 0 {
			made, err := r.try(ctx, plan.FTP, x.Login, func(_ pgx.Tx, q *db.Queries) error {
				if is {
					return connect.NewError(connect.CodeAlreadyExists, "there is an FTP account "+x.Login+" already")
				}
				return r.ftp(ctx, q, x)
			})
			if err != nil {
				return err
			}
			if made {
				r.had.FTP, r.changed = append(r.had.FTP, x), true
				why := "It has its password."
				if x.Hash == "" {
					why = "Its password cannot be taken over: make a new one."
				}
				r.say(plan.FTP, x.Login, plan.New, "%s", why)
			}
			continue
		}
		r.back(plan.FTP, x.Login)
		h := r.had.FTP[i]
		if is && x.Hash != h.Hash && x.Hash != "" && f.Hash == h.Hash {
			if err := r.q.SetFtpPassword(ctx, db.SetFtpPasswordParams{ID: f.ID, Hash: x.Hash}); err != nil {
				return err
			}
			if err := r.ftpWritten(ctx, r.q, audit.ActionFTPPasswordSet, f); err != nil {
				return err
			}
			r.changed = true
			r.say(plan.FTP, x.Login, plan.Changed, "It has another password there, and has it here, too.")
		}
		if is && x.Folder != h.Folder && f.Folder == h.Folder {
			f.Folder = x.Folder
			if err := r.q.UpdateFtpAccount(ctx, db.UpdateFtpAccountParams{ID: f.ID, Folder: f.Folder, ReadOnly: f.ReadOnly}); err != nil {
				return err
			}
			if err := r.ftpWritten(ctx, r.q, audit.ActionFTPAccountChanged, f); err != nil {
				return err
			}
			r.changed = true
			r.say(plan.FTP, x.Login, plan.Changed, "It sees another folder now: %s.", f.Folder)
		}
		r.had.FTP[i] = x
	}
	for _, h := range r.had.FTP {
		if _, is := here[strings.ToLower(h.Login)]; is && !slices.ContainsFunc(r.plan.FTP, func(x plan.FTPLogin) bool { return same(h, x) }) {
			r.goes(plan.FTP, h.Login, "It is no longer there. Here it still lets somebody in: remove it if that is not wanted.")
		}
	}
	return nil
}
