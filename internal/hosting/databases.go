// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// databaseHandler serves innkeeper.hosting.v1.DatabaseService (ADR-0023).
// Each change publishes EventDatabaseChanged or EventDatabaseUserChanged; a
// job then places the database or user in its project's server's desired
// state, where the agent makes it.
type databaseHandler struct{ s *Service }

// Events published when a database or a database user is created, changed
// or removed. Their subject is its ID.
const (
	EventDatabaseChanged     = "hosting.database_changed"
	EventDatabaseUserChanged = "hosting.database_user_changed"
)

var (
	errNoDatabase     = connect.NewError(connect.CodeNotFound, "no database has this ID, or it was removed")
	errNoDatabaseUser = connect.NewError(connect.CodeNotFound, "no database user has this ID, or it was removed")
	errNoProject      = connect.NewError(connect.CodeNotFound, "no project has this ID, or it is being removed")
)

// engines maps the API's engines to the database's names, and back.
var engines = map[hostingv1.DatabaseEngine]string{
	hostingv1.DatabaseEngine_DATABASE_ENGINE_MARIADB:    database.MariaDB,
	hostingv1.DatabaseEngine_DATABASE_ENGINE_POSTGRESQL: database.PostgreSQL,
}

var presets = map[hostingv1.DatabasePreset]string{
	hostingv1.DatabasePreset_DATABASE_PRESET_ALL:        database.PresetAll,
	hostingv1.DatabasePreset_DATABASE_PRESET_READ_WRITE: database.PresetReadWrite,
	hostingv1.DatabasePreset_DATABASE_PRESET_READ_ONLY:  database.PresetReadOnly,
}

func engineOf(e hostingv1.DatabaseEngine) (string, error) {
	if s, ok := engines[e]; ok {
		return s, nil
	}
	return "", connect.NewError(connect.CodeInvalidArgument, "choose MariaDB or PostgreSQL")
}

func engineMessage(s string) hostingv1.DatabaseEngine {
	for k, v := range engines {
		if v == s {
			return k
		}
	}
	return hostingv1.DatabaseEngine_DATABASE_ENGINE_UNSPECIFIED
}

func presetMessage(s string) hostingv1.DatabasePreset {
	for k, v := range presets {
		if v == s {
			return k
		}
	}
	return hostingv1.DatabasePreset_DATABASE_PRESET_UNSPECIFIED
}

func engineName(e string) string {
	if e == database.PostgreSQL {
		return "PostgreSQL"
	}
	return "MariaDB"
}

func (h databaseHandler) ListDatabases(ctx context.Context, req *hostingv1.ListDatabasesRequest) (*hostingv1.ListDatabasesResponse, error) {
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	q := h.s.store.Queries()
	dbs, err := q.ListDatabases(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list databases", err)
	}
	users, err := h.users(ctx, q, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list database users", err)
	}
	out := &hostingv1.ListDatabasesResponse{Users: users}
	for _, d := range dbs {
		out.Databases = append(out.Databases, databaseMessage(d))
	}
	return out, nil
}

// users returns a project's users with their grants.
func (h databaseHandler) users(ctx context.Context, q *db.Queries, accountID uuid.UUID) ([]*hostingv1.DatabaseUser, error) {
	rows, err := q.ListDatabaseUsers(ctx, accountID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	grants, err := q.ListDatabaseGrants(ctx, ids)
	if err != nil {
		return nil, err
	}
	byUser := map[uuid.UUID][]*hostingv1.DatabaseGrant{}
	for _, g := range grants {
		byUser[g.UserID] = append(byUser[g.UserID], &hostingv1.DatabaseGrant{
			DatabaseId: g.DatabaseID.String(), DatabaseName: g.DatabaseName, Preset: presetMessage(g.Preset),
		})
	}
	out := make([]*hostingv1.DatabaseUser, len(rows))
	for i, r := range rows {
		state, reason, msg := databaseState(r.Placed, r.Generation, r.ObservedGeneration, r.State, r.Reason, r.Message)
		out[i] = &hostingv1.DatabaseUser{
			Id:              r.ID.String(),
			ProjectId:       r.AccountID.String(),
			Engine:          engineMessage(r.Engine),
			Name:            r.Name,
			Grants:          byUser[r.ID],
			ConnectionLimit: uint32(r.ConnectionLimit), //nolint:gosec // 1 to 1000, checked by the database
			State:           state,
			Reason:          reason,
			Message:         msg,
			CreatedAt:       timestamppb.New(r.CreatedAt),
			PasswordSetAt:   timestamppb.New(r.PasswordSetAt),
		}
	}
	return out, nil
}

func databaseMessage(d db.ListDatabasesRow) *hostingv1.Database {
	state, reason, msg := databaseState(d.Placed, d.Generation, d.ObservedGeneration, d.State, d.Reason, d.Message)
	m := &hostingv1.Database{
		Id:        d.ID.String(),
		ProjectId: d.AccountID.String(),
		Engine:    engineMessage(d.Engine),
		Name:      d.Name,
		Host:      database.MariaDBHost,
		Port:      database.MariaDBPort,
		State:     state,
		Reason:    reason,
		Message:   msg,
		CreatedAt: timestamppb.New(d.CreatedAt),
	}
	if d.Engine == database.PostgreSQL {
		m.Host, m.Port = database.PostgreSQLHost, database.PostgreSQLPort
	}
	return m
}

// databaseState works out what the panel shows from what the server
// reported.
func databaseState(placed bool, generation, observed int64, state, reason, msg string) (hostingv1.DatabaseState, string, string) {
	switch {
	case !placed:
		return hostingv1.DatabaseState_DATABASE_STATE_WAITING, "", ""
	case observed < generation:
		return hostingv1.DatabaseState_DATABASE_STATE_APPLYING, "", ""
	}
	switch state {
	case "ready":
		return hostingv1.DatabaseState_DATABASE_STATE_READY, "", ""
	case "degraded":
		return hostingv1.DatabaseState_DATABASE_STATE_DEGRADED, reason, msg
	case "failed":
		return hostingv1.DatabaseState_DATABASE_STATE_FAILED, reason, msg
	}
	return hostingv1.DatabaseState_DATABASE_STATE_APPLYING, "", ""
}

// lockProject locks a project that can be changed: one that is not being
// removed, nor about to be.
func lockProject(ctx context.Context, q *db.Queries, id uuid.UUID) (db.HostingAccount, error) {
	a, err := lockPresent(ctx, q, id)
	if err == nil && a.LeavingSince != nil {
		return a, errLeaving
	}
	return a, err
}

// lockPresent locks a project that is not removed.
func lockPresent(ctx context.Context, q *db.Queries, id uuid.UUID) (db.HostingAccount, error) {
	a, err := q.LockHostingAccount(ctx, id)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return a, errNoProject
	}
	return a, err
}

// checkPostgresName refuses a PostgreSQL name that a database or user of
// the engine already has: a database's owner role takes its name.
func checkPostgresName(ctx context.Context, q *db.Queries, engine, name string) error {
	if engine != database.PostgreSQL {
		return nil
	}
	taken, err := q.PostgresNameTaken(ctx, name)
	if err != nil {
		return err
	}
	if taken {
		return connect.NewError(connect.CodeAlreadyExists,
			"a PostgreSQL database or user is already named "+name+"; in PostgreSQL a user cannot have a database's name")
	}
	return nil
}

// insertDatabase makes a database by its full name, in q's transaction. The
// caller holds the project's lock, and tells of it.
func insertDatabase(ctx context.Context, q *db.Queries, a db.HostingAccount, engine, name string, createdBy *uuid.UUID, now time.Time) (db.Database, error) {
	if err := database.CheckFullName(a.Name, name); err != nil {
		return db.Database{}, connect.NewError(connect.CodeInvalidArgument, "database name: "+err.Error())
	}
	if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Databases: 1}); err != nil {
		return db.Database{}, err
	}
	if err := checkPostgresName(ctx, q, engine, name); err != nil {
		return db.Database{}, err
	}
	created, err := q.InsertDatabase(ctx, db.InsertDatabaseParams{AccountID: a.ID, Engine: engine, Name: name, CreatedBy: createdBy, Now: now})
	if store.IsUniqueViolation(err) {
		return created, connect.NewError(connect.CodeAlreadyExists,
			"a "+engineName(engine)+" database is already named "+name+", or it is still being removed")
	}
	return created, err
}

// newUser makes a user with a new password, in q's transaction.
func newUser(ctx context.Context, q *db.Queries, a db.HostingAccount, engine, part string, createdBy *uuid.UUID, now time.Time) (db.DatabaseUser, string, error) {
	password := database.GeneratePassword()
	verifier, err := database.Verifier(engine, password)
	if err != nil {
		return db.DatabaseUser{}, "", err
	}
	u, err := insertUser(ctx, q, a, engine, database.FullName(a.Name, part), verifier, createdBy, now)
	return u, password, err
}

// insertUser makes a user by its full name with a password's verifier, in q's
// transaction.
func insertUser(ctx context.Context, q *db.Queries, a db.HostingAccount, engine, name, verifier string, createdBy *uuid.UUID, now time.Time) (db.DatabaseUser, error) {
	if err := database.CheckFullName(a.Name, name); err != nil {
		return db.DatabaseUser{}, connect.NewError(connect.CodeInvalidArgument, "user name: "+err.Error())
	}
	if err := database.CheckVerifier(engine, verifier); err != nil {
		return db.DatabaseUser{}, err
	}
	if err := checkPostgresName(ctx, q, engine, name); err != nil {
		return db.DatabaseUser{}, err
	}
	u, err := q.InsertDatabaseUser(ctx, db.InsertDatabaseUserParams{
		AccountID: a.ID, Engine: engine, Name: name, Verifier: verifier,
		ConnectionLimit: database.DefaultConnectionLimit, CreatedBy: createdBy, Now: now,
	})
	if store.IsUniqueViolation(err) {
		return u, connect.NewError(connect.CodeAlreadyExists,
			"a "+engineName(engine)+" user is already named "+name+", or it is still being removed")
	}
	return u, err
}

func (h databaseHandler) CreateDatabase(ctx context.Context, req *hostingv1.CreateDatabaseRequest) (*hostingv1.CreateDatabaseResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	engine, err := engineOf(req.GetEngine())
	if err != nil {
		return nil, err
	}
	if err := database.CheckName(req.GetName()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "database name: "+err.Error())
	}
	withUser := req.GetUserName() != ""
	if withUser {
		if err := database.CheckName(req.GetUserName()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "user name: "+err.Error())
		}
		if engine == database.PostgreSQL && req.GetUserName() == req.GetName() {
			return nil, connect.NewError(connect.CodeInvalidArgument,
				"in PostgreSQL a user cannot have its database's name; choose another, such as "+req.GetName()+"_app")
		}
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var created db.Database
	var user db.DatabaseUser
	var password string
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		name := database.FullName(a.Name, req.GetName())
		if created, err = insertDatabase(ctx, q, a, engine, name, &p.UserID, now); err != nil {
			return err
		}
		details := map[string]string{"name": name, "engine": engine, "project": a.Name}
		events := []jobs.Event{{Type: EventDatabaseChanged, Subject: created.ID.String()}}
		if withUser {
			if user, password, err = newUser(ctx, q, a, engine, req.GetUserName(), &p.UserID, now); err != nil {
				return err
			}
			err = q.InsertDatabaseGrant(ctx, db.InsertDatabaseGrantParams{UserID: user.ID, DatabaseID: created.ID, Preset: database.PresetAll})
			if err != nil {
				return err
			}
			details["user"] = user.Name
			events = append(events, jobs.Event{Type: EventDatabaseUserChanged, Subject: user.ID.String()})
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDatabaseCreated, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "database", TargetID: created.ID.String(), Details: details,
		})
		if err != nil {
			return err
		}
		return publishAll(ctx, s.events, tx, events)
	})
	if err != nil {
		return nil, s.fail(ctx, "create database", err)
	}
	resp := &hostingv1.CreateDatabaseResponse{Password: password}
	if resp.Database, err = h.oneDatabase(ctx, accountID, created.ID); err != nil {
		return nil, err
	}
	if withUser {
		if resp.User, err = h.oneUser(ctx, accountID, user.ID); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

// maxCopies is how many copies of one database a day has names for.
const maxCopies = 26

// AddDatabaseCopy adds an empty database for a restore that puts one of a
// project's databases beside itself (ADR-0028, decision 7). Its name is that
// one's with the backup's day. Nobody has rights on it yet. It may be one more
// than the project's plan has: what comes from a backup comes whole.
func (s *Service) AddDatabaseCopy(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, engine, name string, day time.Time, by *uuid.UUID, ip *netip.Addr) (string, error) {
	part := strings.TrimPrefix(name, a.Name+"_")
	for n := range maxCopies {
		suffix := day.Format("_0102")
		if n > 0 {
			suffix += string(rune('a' + n))
		}
		to := database.FullName(a.Name, strings.TrimRight(part[:min(len(part), 32-len(suffix))], "_")+suffix)
		if err := database.CheckFullName(a.Name, to); err != nil {
			return "", connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		taken, err := q.DatabaseNameTaken(ctx, db.DatabaseNameTakenParams{Engine: engine, Name: to})
		if err != nil {
			return "", err
		}
		if taken {
			continue
		}
		now := s.cfg.Now()
		created, err := q.InsertDatabase(ctx, db.InsertDatabaseParams{AccountID: a.ID, Engine: engine, Name: to, CreatedBy: by, Now: now})
		if err != nil {
			return "", err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDatabaseCreated, ActorUserID: by, ActorIP: ip, TargetType: "database", TargetID: created.ID.String(),
			Details: map[string]string{"name": to, "engine": engine, "project": a.Name, "copy_of": name},
		}); err != nil {
			return "", err
		}
		return to, publishAll(ctx, s.events, tx, []jobs.Event{{Type: EventDatabaseChanged, Subject: created.ID.String()}})
	}
	return "", connect.NewError(connect.CodeFailedPrecondition, "there are too many copies of "+name+" from that day: remove some first")
}

func publishAll(ctx context.Context, p Publisher, tx pgx.Tx, events []jobs.Event) error {
	for _, e := range events {
		if err := p.Publish(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}

func (h databaseHandler) oneDatabase(ctx context.Context, accountID, id uuid.UUID) (*hostingv1.Database, error) {
	rows, err := h.s.store.Queries().ListDatabases(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "read the database", err)
	}
	for _, r := range rows {
		if r.ID == id {
			return databaseMessage(r), nil
		}
	}
	return nil, errNoDatabase
}

func (h databaseHandler) oneUser(ctx context.Context, accountID, id uuid.UUID) (*hostingv1.DatabaseUser, error) {
	users, err := h.users(ctx, h.s.store.Queries(), accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "read the database user", err)
	}
	for _, u := range users {
		if u.GetId() == id.String() {
			return u, nil
		}
	}
	return nil, errNoDatabaseUser
}

func (h databaseHandler) RemoveDatabase(ctx context.Context, req *hostingv1.RemoveDatabaseRequest) (*hostingv1.RemoveDatabaseResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the database ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.GetDatabase(ctx, id)
		if store.IsNotFound(err) {
			return errNoDatabase
		}
		if err != nil {
			return err
		}
		if _, err := q.LockHostingAccount(ctx, d.AccountID); err != nil {
			return err
		}
		return s.removeDatabase(ctx, tx, q, id, p.UserID, ip, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "remove database", err)
	}
	return &hostingv1.RemoveDatabaseResponse{}, nil
}

// removeDatabase removes a database. The caller holds the project's lock,
// which keeps grants from being given to the database while it goes.
func (s *Service) removeDatabase(ctx context.Context, tx pgx.Tx, q *db.Queries, id, by uuid.UUID, ip netip.Addr, now time.Time) error {
	removed, err := q.RemoveDatabase(ctx, db.RemoveDatabaseParams{ID: id, Now: now})
	if store.IsNotFound(err) {
		return errNoDatabase
	}
	if err != nil {
		return err
	}
	users, err := q.DeleteDatabaseGrants(ctx, id)
	if err != nil {
		return err
	}
	if err := q.TouchDatabaseUsers(ctx, db.TouchDatabaseUsersParams{Ids: users, Now: now}); err != nil {
		return err
	}
	who, from := actor(by, ip)
	_, err = audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionDatabaseRemoved, ActorUserID: who, ActorIP: from,
		TargetType: "database", TargetID: id.String(),
		Details: trying(ctx, map[string]string{"name": removed.Name, "engine": removed.Engine}),
	})
	if err != nil {
		return err
	}
	events := []jobs.Event{{Type: EventDatabaseChanged, Subject: id.String()}}
	for _, u := range users {
		events = append(events, jobs.Event{Type: EventDatabaseUserChanged, Subject: u.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}

// grantRow is a checked grant.
type grantRow struct {
	database uuid.UUID
	name     string
	preset   string
}

// checkGrants checks grants against the project's databases of an engine,
// in q's transaction, which holds the project's lock.
func checkGrants(ctx context.Context, q *db.Queries, accountID uuid.UUID, engine string, in []*hostingv1.DatabaseGrant) ([]grantRow, error) {
	if len(in) == 0 {
		return nil, nil
	}
	dbs, err := q.ListDatabases(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]grantRow, 0, len(in))
	for _, g := range in {
		id, err := uuid.Parse(g.GetDatabaseId())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "a database ID is not valid")
		}
		preset, ok := presets[g.GetPreset()]
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, "choose All, Read and write or Read only for each database")
		}
		i := slices.IndexFunc(dbs, func(d db.ListDatabasesRow) bool { return d.ID == id })
		if i < 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, "a database is not one of the project's, or it was removed")
		}
		if dbs[i].Engine != engine {
			return nil, connect.NewError(connect.CodeInvalidArgument,
				"a "+engineName(engine)+" user cannot have access to the "+engineName(dbs[i].Engine)+" database "+dbs[i].Name)
		}
		if slices.ContainsFunc(out, func(r grantRow) bool { return r.database == id }) {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the database "+dbs[i].Name+" is listed twice")
		}
		out = append(out, grantRow{database: id, name: dbs[i].Name, preset: preset})
	}
	return out, nil
}

func insertGrants(ctx context.Context, q *db.Queries, user uuid.UUID, grants []grantRow) error {
	for _, g := range grants {
		if err := q.InsertDatabaseGrant(ctx, db.InsertDatabaseGrantParams{UserID: user, DatabaseID: g.database, Preset: g.preset}); err != nil {
			return err
		}
	}
	return nil
}

func grantDetails(grants []grantRow) string {
	parts := make([]string, len(grants))
	for i, g := range grants {
		parts[i] = g.name + ":" + g.preset
	}
	return strings.Join(parts, ",")
}

func (h databaseHandler) CreateDatabaseUser(ctx context.Context, req *hostingv1.CreateDatabaseUserRequest) (*hostingv1.CreateDatabaseUserResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	engine, err := engineOf(req.GetEngine())
	if err != nil {
		return nil, err
	}
	if err := database.CheckName(req.GetName()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "user name: "+err.Error())
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var user db.DatabaseUser
	var password string
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, accountID)
		if err != nil {
			return err
		}
		grants, err := checkGrants(ctx, q, accountID, engine, req.GetGrants())
		if err != nil {
			return err
		}
		if user, password, err = newUser(ctx, q, a, engine, req.GetName(), &p.UserID, now); err != nil {
			return err
		}
		if err := insertGrants(ctx, q, user.ID, grants); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionDatabaseUserCreated, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "database_user", TargetID: user.ID.String(),
			Details: map[string]string{"name": user.Name, "engine": engine, "project": a.Name, "grants": grantDetails(grants)},
		})
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventDatabaseUserChanged, Subject: user.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "create database user", err)
	}
	m, err := h.oneUser(ctx, accountID, user.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateDatabaseUserResponse{User: m, Password: password}, nil
}

// changeUser runs change on a user that is not removed, under its
// project's lock, then records the audit event and publishes the user's
// event.
func (h databaseHandler) changeUser(ctx context.Context, rawID, what string,
	change func(q *db.Queries, u db.GetDatabaseUserRow, now time.Time) (action string, details map[string]string, err error),
) (uuid.UUID, uuid.UUID, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return uuid.Nil, uuid.Nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		return uuid.Nil, uuid.Nil, connect.NewError(connect.CodeInvalidArgument, "the user ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	now := s.cfg.Now()
	var accountID uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		u, err := q.GetDatabaseUser(ctx, id)
		if store.IsNotFound(err) {
			return errNoDatabaseUser
		}
		if err != nil {
			return err
		}
		if _, err := q.LockHostingAccount(ctx, u.AccountID); err != nil {
			return err
		}
		if u, err = q.GetDatabaseUser(ctx, id); err != nil {
			return err
		}
		if u.RemovedAt != nil {
			return errNoDatabaseUser
		}
		accountID = u.AccountID
		action, details, err := change(q, u, now)
		if err != nil {
			return err
		}
		details["name"] = u.Name
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "database_user", TargetID: id.String(), Details: details,
		})
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventDatabaseUserChanged, Subject: id.String()})
	})
	if err != nil {
		return uuid.Nil, uuid.Nil, s.fail(ctx, what, err)
	}
	return accountID, id, nil
}

func (h databaseHandler) SetDatabaseGrants(ctx context.Context, req *hostingv1.SetDatabaseGrantsRequest) (*hostingv1.SetDatabaseGrantsResponse, error) {
	accountID, id, err := h.changeUser(ctx, req.GetUserId(), "set database grants",
		func(q *db.Queries, u db.GetDatabaseUserRow, now time.Time) (string, map[string]string, error) {
			grants, err := checkGrants(ctx, q, u.AccountID, u.Engine, req.GetGrants())
			if err != nil {
				return "", nil, err
			}
			if err := q.DeleteUserGrants(ctx, u.ID); err != nil {
				return "", nil, err
			}
			if err := insertGrants(ctx, q, u.ID, grants); err != nil {
				return "", nil, err
			}
			if err := q.TouchDatabaseUsers(ctx, db.TouchDatabaseUsersParams{Ids: []uuid.UUID{u.ID}, Now: now}); err != nil {
				return "", nil, err
			}
			return audit.ActionDatabaseGrantsChanged, map[string]string{"grants": grantDetails(grants)}, nil
		})
	if err != nil {
		return nil, err
	}
	m, err := h.oneUser(ctx, accountID, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetDatabaseGrantsResponse{User: m}, nil
}

func (h databaseHandler) ResetDatabasePassword(ctx context.Context, req *hostingv1.ResetDatabasePasswordRequest) (*hostingv1.ResetDatabasePasswordResponse, error) {
	var password string
	accountID, id, err := h.changeUser(ctx, req.GetUserId(), "reset a database password",
		func(q *db.Queries, u db.GetDatabaseUserRow, now time.Time) (string, map[string]string, error) {
			password = database.GeneratePassword()
			verifier, err := database.Verifier(u.Engine, password)
			if err != nil {
				return "", nil, err
			}
			if _, err := q.SetDatabaseUserVerifier(ctx, db.SetDatabaseUserVerifierParams{ID: u.ID, Verifier: verifier, Now: now}); err != nil {
				return "", nil, err
			}
			return audit.ActionDatabasePasswordReset, map[string]string{}, nil
		})
	if err != nil {
		return nil, err
	}
	m, err := h.oneUser(ctx, accountID, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.ResetDatabasePasswordResponse{User: m, Password: password}, nil
}

func (h databaseHandler) RemoveDatabaseUser(ctx context.Context, req *hostingv1.RemoveDatabaseUserRequest) (*hostingv1.RemoveDatabaseUserResponse, error) {
	_, _, err := h.changeUser(ctx, req.GetId(), "remove database user",
		func(q *db.Queries, u db.GetDatabaseUserRow, now time.Time) (string, map[string]string, error) {
			if _, err := q.RemoveDatabaseUser(ctx, db.RemoveDatabaseUserParams{ID: u.ID, Now: now}); err != nil {
				return "", nil, err
			}
			return audit.ActionDatabaseUserRemoved, map[string]string{"engine": u.Engine}, nil
		})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveDatabaseUserResponse{}, nil
}

func (h databaseHandler) ReadDatabaseSizes(ctx context.Context, req *hostingv1.ReadDatabaseSizesRequest) (*hostingv1.ReadDatabaseSizesResponse, error) {
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	q := h.s.store.Queries()
	a, err := q.GetHostingAccount(ctx, accountID)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return nil, errNoProject
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the project", err)
	}
	dbs, err := q.ListDatabases(ctx, accountID)
	if err != nil {
		return nil, h.s.fail(ctx, "list databases", err)
	}
	out := &hostingv1.ReadDatabaseSizesResponse{}
	if len(dbs) == 0 {
		out.ReadAt = timestamppb.New(h.s.cfg.Now())
		return out, nil
	}
	resp, err := h.s.nodes.Ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadDatabaseSizes{
		ReadDatabaseSizes: &agentv1.ReadDatabaseSizesRequest{Account: a.Name},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server for database sizes", resp, err); err != nil {
		return nil, err
	}
	out.Sizes = matchSizes(dbs, resp.GetReadDatabaseSizes().GetSizes())
	out.ReadAt = timestamppb.New(h.s.cfg.Now())
	return out, nil
}

// FindDatabaseUses returns which of a project's sites have which of its databases in their settings, as its server
// reads there (ADR-0082).
func (h databaseHandler) FindDatabaseUses(ctx context.Context, req *hostingv1.FindDatabaseUsesRequest) (*hostingv1.FindDatabaseUsesResponse, error) {
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	q := h.s.store.Queries()
	a, err := q.GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return nil, errNoProject
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the project", err)
	}
	dbs, err := q.ListDatabases(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "list databases", err)
	}
	sites, err := q.ListSites(ctx, &id)
	if err != nil {
		return nil, h.s.fail(ctx, "list sites", err)
	}
	out := &hostingv1.FindDatabaseUsesResponse{}
	if len(dbs) == 0 || len(sites) == 0 {
		return out, nil
	}
	ask := &agentv1.FindDatabaseUsesRequest{Account: a.Name, Uid: uint32(a.Uid)} //nolint:gosec // from the reserved range
	for _, d := range dbs[:min(len(dbs), mostUsed)] {
		ask.Databases = append(ask.Databases, d.Name)
	}
	resp, err := h.s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_FindDatabaseUses{FindDatabaseUses: ask}}, fileTimeout)
	if err := h.s.askError(ctx, "ask the server which site uses which database", resp, err); err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, s := range sites {
		ids[s.Name] = s.ID.String()
	}
	for _, d := range dbs {
		use := &hostingv1.DatabaseUse{DatabaseId: d.ID.String()}
		for _, u := range resp.GetFindDatabaseUses().GetUses() {
			if site := ids[u.GetSite()]; u.GetDatabase() == d.Name && site != "" {
				use.SiteIds = append(use.SiteIds, site)
			}
		}
		if len(use.SiteIds) > 0 {
			out.Uses = append(out.Uses, use)
		}
	}
	return out, nil
}

// mostUsed is for how many databases a server looks at once.
const mostUsed = 500

func (h databaseHandler) OpenDatabaseTool(ctx context.Context, req *hostingv1.OpenDatabaseToolRequest) (*hostingv1.OpenDatabaseToolResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	accountID, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	engine, err := engineOf(req.GetEngine())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	a, err := q.GetHostingAccount(ctx, accountID)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return nil, errNoProject
	}
	if err != nil {
		return nil, s.fail(ctx, "read the project", err)
	}
	dbs, err := q.ListDatabases(ctx, accountID)
	if err != nil {
		return nil, s.fail(ctx, "list databases", err)
	}
	if !slices.ContainsFunc(dbs, func(d db.ListDatabasesRow) bool { return d.Engine == engine }) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the project has no "+engineName(engine)+" database yet")
	}
	ipv4, _, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the server's address", err)
	}
	host := database.ToolsHost(ipv4)
	if host == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			"the server has no public IPv4 address in the settings, which names the database tools' host")
	}
	resp, err := s.nodes.Ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_OpenDatabaseTool{
		OpenDatabaseTool: &agentv1.OpenDatabaseToolRequest{Account: a.Name, Engine: engine},
	}}, 0)
	if err := s.askError(ctx, "ask the server for a database tool's sign-on", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetOpenDatabaseTool()
	if got.GetTicket() == "" {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no ticket")
	}
	// Signing in to a tool gives the caller every privilege on the
	// project's databases: it is audited.
	ip := auth.PeerAddr(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.InsertDatabaseToolSession(ctx, db.InsertDatabaseToolSessionParams{
			AccountID: accountID, UserID: p.UserID, SessionID: p.SessionID, Engine: engine, ToolUser: got.GetUser(), EndsAt: got.GetSessionExpiresAt().AsTime(),
		}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionDatabaseToolOpened, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: accountID.String(),
			Details: map[string]string{
				"project": a.Name, "engine": engine, "tool": database.ToolName(engine), "user": got.GetUser(),
				"until": got.GetSessionExpiresAt().AsTime().UTC().Format(time.RFC3339),
			},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "record the sign-on", err)
	}
	return &hostingv1.OpenDatabaseToolResponse{
		Url: "https://" + host + database.ToolPath(engine), Ticket: got.GetTicket(),
		TicketExpiresAt: got.GetTicketExpiresAt(), SessionExpiresAt: got.GetSessionExpiresAt(),
	}, nil
}

// toolsEvery is how often Run looks whether the people who have database tools
// open may still manage the projects.
const toolsEvery = 30 * time.Second

// Run closes the database tools, and the mailboxes in webmail, of people whose access to the project ended,
// or who signed out (ADR-0034, decision 8), and looks where the zones' domains
// lead, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { s.watchZones(ctx) })
	wg.Go(func() { s.watchMail(ctx) })
	wg.Go(func() { s.watchFetches(ctx) })
	wg.Go(func() { s.watchNewSites(ctx) })
	wg.Go(func() { s.watchClaims(ctx) })
	wg.Go(func() { s.watchTries(ctx) })
	wg.Go(func() { s.watchHoles(ctx) })
	t := time.NewTicker(toolsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.closeTools(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look at the open database tools", "error", err)
		}
		if err := s.closeMailboxes(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look at the mailboxes that are open from the panel", "error", err)
		}
	}
}

func (s *Service) closeTools(ctx context.Context) error {
	q := s.store.Queries()
	open, err := q.ListDatabaseToolSessions(ctx)
	if err != nil {
		return err
	}
	for _, t := range open {
		// The server drops the tool's user by itself when its hour is over.
		if s.cfg.Now().Before(t.EndsAt) {
			p := &auth.Principal{UserID: t.UserID, SessionID: t.SessionID}
			ok, err := s.cfg.Access.Still(ctx, p, auth.InProject(t.AccountID), auth.PermHostingManage)
			if err != nil {
				return err
			}
			if ok {
				continue
			}
			resp, err := s.ask(ctx, t.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CloseDatabaseTool{
				CloseDatabaseTool: &agentv1.CloseDatabaseToolRequest{Account: t.AccountName, Engine: t.Engine, User: t.ToolUser},
			}}, 0)
			if err == nil && resp.GetError() != nil {
				err = errors.New(resp.GetError().GetMessage())
			}
			if err != nil {
				// It is tried again; at the latest, it is over within the hour.
				s.log.WarnContext(ctx, "could not close a database tool of somebody who has no access any longer", "project", t.AccountName, "error", err)
				continue
			}
			s.log.InfoContext(ctx, "closed a database tool of somebody who has no access any longer", "project", t.AccountName, "engine", t.Engine)
		}
		if err := q.DeleteDatabaseToolSession(ctx, t.ID); err != nil {
			return err
		}
	}
	return nil
}

// matchSizes gives the sizes an agent sent to the project's databases by
// ID. A name that is not one of the project's databases is left out,
// whatever the agent sent.
func matchSizes(dbs []db.ListDatabasesRow, sizes []*agentv1.DatabaseSize) []*hostingv1.DatabaseSize {
	type key struct{ engine, name string }
	ids := make(map[key]string, len(dbs))
	for _, d := range dbs {
		ids[key{d.Engine, d.Name}] = d.ID.String()
	}
	var out []*hostingv1.DatabaseSize
	for _, sz := range sizes {
		if id, ok := ids[key{sz.GetEngine(), sz.GetName()}]; ok {
			out = append(out, &hostingv1.DatabaseSize{DatabaseId: id, Bytes: sz.GetBytes()})
		}
	}
	return out
}

// syncDatabase writes a database's spec into its project's server's
// desired state, or a tombstone once it is removed (ADR-0013).
func (s *Service) syncDatabase(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a database event without an ID", "subject", e.Subject)
		return nil
	}
	var node uuid.UUID
	err := s.syncObject(ctx, database.Kind, id, func(q *db.Queries) (placement, error) {
		d, err := q.GetDatabase(ctx, id)
		if err != nil {
			return placement{}, err
		}
		node = d.NodeID
		return placement{
			node: d.NodeID, generation: d.Generation, removed: d.RemovedAt != nil, deleted: d.DeletedAt != nil,
			spec: &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Database{Database: &agentv1.DatabaseSpec{
				Account: d.AccountName, Engine: d.Engine, Name: d.Name,
			}}},
			markDeleted: func() error {
				_, err := q.MarkDatabaseDeleted(ctx, db.MarkDatabaseDeletedParams{ID: id, Now: s.cfg.Now()})
				return err
			},
		}, nil
	})
	if err != nil || node == uuid.Nil {
		return err
	}
	// A server's first database brings the tools, its last takes them.
	return s.syncDatabaseTools(ctx, node)
}

// syncDatabaseTools places a server's database tools object while the
// server has databases and the installation a public IPv4 address, which
// names the tools' host, and a tombstone otherwise (ADR-0023, decision 7).
// It writes only when that changes.
func (s *Service) syncDatabaseTools(ctx context.Context, node uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, node)
		if err != nil || removed {
			return err
		}
		n, err := q.CountNodeDatabases(ctx, node)
		if err != nil {
			return err
		}
		ipv4, _, err := setup.PublicAddresses(ctx, q)
		if err != nil {
			return err
		}
		host := database.ToolsHost(ipv4)
		want := &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_DatabaseTools{DatabaseTools: &agentv1.DatabaseToolsSpec{Host: host}}}
		row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: database.ToolsKind, ObjectID: node})
		placed := err == nil
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		obj := nodes.Object{Kind: database.ToolsKind, ID: node, Generation: 1, Spec: want}
		if placed {
			obj.Generation = row.Generation + 1
			have := &agentv1.DesiredObject{}
			if err := proto.Unmarshal(row.Spec, have); err != nil {
				return err
			}
			if n > 0 && host != "" && !row.Deleted && proto.Equal(have, want) {
				return nil
			}
			obj.Spec = have
		}
		if n == 0 || host == "" {
			if !placed || row.Deleted {
				return nil
			}
			obj.Deleted = true
		} else {
			obj.Spec = want
		}
		changed, err = nodes.Put(ctx, q, node, obj)
		return err
	})
	if err != nil {
		return fmt.Errorf("the database tools of server %s: %w", node, err)
	}
	if changed {
		s.nodes.Notify(node)
	}
	return nil
}

// syncAllDatabaseTools brings every server's tools up to date, after the
// setup's answers changed: the public address names their host.
func (s *Service) syncAllDatabaseTools(ctx context.Context, _ jobs.Event) error {
	servers, err := s.store.Queries().ListNodes(ctx, false)
	if err != nil {
		return err
	}
	for _, n := range servers {
		if err := s.syncDatabaseTools(ctx, n.ID); err != nil {
			return err
		}
	}
	return nil
}

// syncDatabaseUser writes a user's spec, with its verifier and grants.
func (s *Service) syncDatabaseUser(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a database user event without an ID", "subject", e.Subject)
		return nil
	}
	return s.syncObject(ctx, database.UserKind, id, func(q *db.Queries) (placement, error) {
		u, err := q.GetDatabaseUser(ctx, id)
		if err != nil {
			return placement{}, err
		}
		grants, err := q.ListDatabaseGrants(ctx, []uuid.UUID{id})
		if err != nil {
			return placement{}, err
		}
		spec := &agentv1.DatabaseUserSpec{
			Account: u.AccountName, Engine: u.Engine, Name: u.Name, Verifier: u.Verifier,
			ConnectionLimit: uint32(u.ConnectionLimit), //nolint:gosec // 1 to 1000, checked by the database
		}
		for _, g := range grants {
			spec.Grants = append(spec.Grants, &agentv1.DatabaseGrantSpec{Database: g.DatabaseName, Preset: g.Preset})
		}
		return placement{
			node: u.NodeID, generation: u.Generation, removed: u.RemovedAt != nil, deleted: u.DeletedAt != nil,
			spec: &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_DatabaseUser{DatabaseUser: spec}},
			markDeleted: func() error {
				_, err := q.MarkDatabaseUserDeleted(ctx, db.MarkDatabaseUserDeletedParams{ID: id, Now: s.cfg.Now()})
				return err
			},
		}, nil
	})
}

// placement is what syncObject needs to know of an object.
type placement struct {
	node             uuid.UUID
	generation       int64
	removed, deleted bool
	spec             *agentv1.DesiredObject
	markDeleted      func() error
	// tombstone, if set, adds to the last spec of a removed object what its
	// removal needs.
	tombstone func(last *agentv1.DesiredObject)
}

// syncObject places an object on its project's server, or a tombstone once
// it is removed. An object that never reached its server, or whose server
// was removed, is marked deleted at once: nothing on a server holds it. It
// reads the object under the server's lock, so a repeated or late event
// changes nothing.
func (s *Service) syncObject(ctx context.Context, kind string, id uuid.UUID, read func(q *db.Queries) (placement, error)) error {
	first, err := read(s.store.Queries())
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s %s: %w", kind, id, err)
	}
	changed := false
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		removedNode, err := nodes.LockNode(ctx, q, first.node)
		if err != nil {
			return err
		}
		o, err := read(q)
		if err != nil || o.deleted {
			return err
		}
		if o.removed {
			row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: o.node, Kind: kind, ObjectID: id})
			if store.IsNotFound(err) || (err == nil && removedNode) {
				return o.markDeleted()
			}
			if err != nil {
				return err
			}
			last := &agentv1.DesiredObject{}
			if err := proto.Unmarshal(row.Spec, last); err != nil {
				return err
			}
			if o.tombstone != nil {
				o.tombstone(last)
			}
			o.spec = last
		} else if removedNode {
			return nil
		}
		changed, err = nodes.Put(ctx, q, o.node, nodes.Object{
			Kind: kind, ID: id, Generation: o.generation, Deleted: o.removed, Spec: o.spec,
		})
		return err
	})
	if err != nil {
		return err
	}
	if changed {
		s.nodes.Notify(first.node)
	}
	return nil
}

// databaseDeleted and databaseUserDeleted run when the server confirms that
// it dropped one: its name is free again.
func (s *Service) databaseDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	_, err := q.MarkDatabaseDeleted(ctx, db.MarkDatabaseDeletedParams{ID: id, Now: now})
	return err
}

func (s *Service) databaseUserDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	_, err := q.MarkDatabaseUserDeleted(ctx, db.MarkDatabaseUserDeletedParams{ID: id, Now: now})
	return err
}

// removeAccountDatabases removes the databases and users of an account
// that is being removed, in its transaction.
func (s *Service) removeAccountDatabases(ctx context.Context, tx pgx.Tx, q *db.Queries, accountID uuid.UUID, now time.Time) error {
	dbs, err := q.RemoveAccountDatabases(ctx, db.RemoveAccountDatabasesParams{AccountID: accountID, Now: now})
	if err != nil {
		return err
	}
	users, err := q.RemoveAccountDatabaseUsers(ctx, db.RemoveAccountDatabaseUsersParams{AccountID: accountID, Now: now})
	if err != nil {
		return err
	}
	events := make([]jobs.Event, 0, len(dbs)+len(users))
	for _, id := range dbs {
		events = append(events, jobs.Event{Type: EventDatabaseChanged, Subject: id.String()})
	}
	for _, id := range users {
		events = append(events, jobs.Event{Type: EventDatabaseUserChanged, Subject: id.String()})
	}
	return publishAll(ctx, s.events, tx, events)
}
