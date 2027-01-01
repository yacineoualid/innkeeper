// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventFTPChanged is published when FTP is turned on or off for a server, whose ID is the
// subject. Its edge gets a certificate for the server's name then.
const EventFTPChanged = "hosting.ftp_changed"

// ftpHandler implements innkeeper.hosting.v1.FtpService (ADR-0062). A project's accounts
// travel in its account's object in the desired state, as its SSH keys do.
type ftpHandler struct{ s *Service }

var errNoFTPAccount = connect.NewError(connect.CodeNotFound, "no FTP account has this ID")

func (h ftpHandler) project(ctx context.Context, raw string) (db.HostingAccount, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.HostingAccount{}, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	a, err := h.s.store.Queries().GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return a, errNoProject
	}
	if err != nil {
		return a, h.s.fail(ctx, "read the project", err)
	}
	return a, nil
}

// ftpState is how it is with a server's FTP.
type ftpState struct {
	on, applying bool
	problem      string
	report       *agentv1.FtpServerReport
}

func (s *Service) ftpState(ctx context.Context, q *db.Queries, node uuid.UUID) (ftpState, error) {
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: ftp.ServerKind, ObjectID: node})
	if store.IsNotFound(err) || err == nil && row.Deleted {
		return ftpState{}, nil
	}
	if err != nil {
		return ftpState{}, err
	}
	out := ftpState{on: true, report: &agentv1.FtpServerReport{}}
	if err := proto.Unmarshal(row.Report, out.report); err != nil {
		return out, err
	}
	switch {
	case row.ObservedGeneration < row.Generation || row.State == "":
		out.applying = true
	case row.Reason == "UnknownKind":
		out.problem = "The server's agent is older than the control plane: update innkeeper-agent there."
	case row.State != "ready":
		out.problem = sentenceOf(row.Message)
	}
	return out, nil
}

func (h ftpHandler) ListFtpAccounts(ctx context.Context, req *hostingv1.ListFtpAccountsRequest) (*hostingv1.ListFtpAccountsResponse, error) {
	s, q := h.s, h.s.store.Queries()
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	state, err := s.ftpState(ctx, q, a.NodeID)
	if err != nil {
		return nil, s.fail(ctx, "read whether a server has FTP", err)
	}
	out := &hostingv1.ListFtpAccountsResponse{On: state.on, Problem: state.problem, Most: ftp.MaxAccounts, WatchedSince: state.report.GetWatchedSince(), Connection: &hostingv1.FtpConnectionSettings{Port: ftp.Port, ImplicitPort: ftp.PortTLS}}
	if state.on {
		if out.Connection.Host, err = serverHost(ctx, q, a.NodeID); err != nil {
			return nil, s.fail(ctx, "read the server's name", err)
		}
	}
	rows, err := q.ListFtpAccounts(ctx, a.ID)
	if err != nil {
		return nil, s.fail(ctx, "list FTP accounts", err)
	}
	days := map[string]string{}
	for _, u := range state.report.GetUses() {
		days[u.GetId()] = u.GetDay()
	}
	for _, r := range rows {
		f := r.FtpAccount
		m := &hostingv1.FtpAccount{
			Id: f.ID.String(), ProjectId: a.ID.String(), Login: f.Login, Folder: f.Folder, ReadOnly: f.ReadOnly, HasPassword: f.Hash != "",
			CreatedAt: timestamppb.New(f.CreatedAt), CreatedBy: r.CreatedByName, LastUsed: days[f.ID.String()],
		}
		switch {
		case r.Taken:
			m.Problem = "Another project has this login."
		case f.Hash == "":
			m.Problem = "It has no password yet."
		}
		out.Accounts = append(out.Accounts, m)
	}
	return out, nil
}

// one is an account as the list has it.
func (h ftpHandler) one(ctx context.Context, project, id uuid.UUID) (*hostingv1.FtpAccount, error) {
	list, err := h.ListFtpAccounts(ctx, &hostingv1.ListFtpAccountsRequest{ProjectId: project.String()})
	if err != nil {
		return nil, err
	}
	for _, a := range list.GetAccounts() {
		if a.GetId() == id.String() {
			return a, nil
		}
	}
	return nil, errNoFTPAccount
}

// ftpPassword returns the hash of a password that somebody chose, or of one that is made.
func ftpPassword(chosen, login string) (hash, made string, err error) {
	if chosen == "" {
		made = post.NewPassword()
		chosen = made
	} else if err := post.CheckPassword(chosen, login); err != nil {
		return "", "", connect.NewError(connect.CodeInvalidArgument, "password: "+err.Error())
	}
	hash, err = ftp.HashPassword(chosen)
	return hash, made, err
}

func checkFTPFolder(folder string) (string, error) {
	folder, err := ftp.CheckFolder(folder)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, "folder: "+err.Error())
	}
	return folder, nil
}

func (h ftpHandler) CreateFtpAccount(ctx context.Context, req *hostingv1.CreateFtpAccountRequest) (*hostingv1.CreateFtpAccountResponse, error) {
	s := h.s
	name, err := ftp.CheckName(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	folder, err := checkFTPFolder(req.GetFolder())
	if err != nil {
		return nil, err
	}
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	login := ftp.Login(name, a.Name)
	hash, made, err := ftpPassword(req.GetPassword(), login)
	if err != nil {
		return nil, s.fail(ctx, "make a password", err)
	}
	var id uuid.UUID
	err = h.change(ctx, "create an FTP account", a.ID, func(c ftpChange) (audit.Event, error) {
		n, err := c.q.CountFtpAccounts(ctx, a.ID)
		if err != nil {
			return audit.Event{}, err
		}
		if n >= ftp.MaxAccounts {
			return audit.Event{}, connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("a project can have at most %d FTP accounts: remove one first", ftp.MaxAccounts))
		}
		f, err := c.q.InsertFtpAccount(ctx, db.InsertFtpAccountParams{AccountID: a.ID, Login: login, Folder: folder, ReadOnly: req.GetReadOnly(), Hash: hash, CreatedBy: &c.by, Now: c.now})
		if store.IsUniqueViolation(err) {
			return audit.Event{}, connect.NewError(connect.CodeAlreadyExists, "the project has an account "+login+" already")
		}
		if err != nil {
			return audit.Event{}, err
		}
		id = f.ID
		return ftpEvent(audit.ActionFTPAccountCreated, f), nil
	})
	if err != nil {
		return nil, err
	}
	m, err := h.one(ctx, a.ID, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateFtpAccountResponse{Account: m, Password: made}, nil
}

func ftpEvent(action string, f db.FtpAccount) audit.Event {
	return audit.Event{Action: action, TargetType: "ftp_account", TargetID: f.ID.String(), Details: map[string]string{
		"login": f.Login, "folder": "/" + f.Folder, "read_only": strconv.FormatBool(f.ReadOnly),
	}}
}

// ftpChange is what a change of an account needs to know.
type ftpChange struct {
	q       *db.Queries
	by      uuid.UUID
	now     time.Time
	project db.HostingAccount
}

// change runs a change, writes it down, and has the project's server get it.
func (h ftpHandler) change(ctx context.Context, what string, project uuid.UUID, do func(ftpChange) (audit.Event, error)) error {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, project)
		if err != nil {
			return err
		}
		e, err := do(ftpChange{q: q, by: p.UserID, now: now, project: a})
		if err != nil || e.Action == "" {
			return err // or nothing changed
		}
		e.ActorUserID, e.ActorIP = &p.UserID, &ip
		e.Details["project"] = a.Name
		if _, err := audit.Append(ctx, q, now, e); err != nil {
			return err
		}
		return sshKeyHandler{s}.accountChanged(ctx, tx, q, a.ID, now)
	})
	if err != nil {
		return s.fail(ctx, what, err)
	}
	return nil
}

// changeOne is change for an account that is there.
func (h ftpHandler) changeOne(ctx context.Context, what, raw string, do func(ftpChange, db.FtpAccount) (audit.Event, error)) (db.FtpAccount, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.FtpAccount{}, connect.NewError(connect.CodeInvalidArgument, "the FTP account ID is not valid")
	}
	f, err := h.s.store.Queries().GetFtpAccount(ctx, id)
	if store.IsNotFound(err) {
		return f, errNoFTPAccount
	}
	if err != nil {
		return f, h.s.fail(ctx, what, err)
	}
	return f, h.change(ctx, what, f.AccountID, func(c ftpChange) (audit.Event, error) {
		// Again, now that nobody else can change it.
		f, err := c.q.GetFtpAccount(ctx, id)
		if store.IsNotFound(err) {
			return audit.Event{}, errNoFTPAccount
		}
		if err != nil {
			return audit.Event{}, err
		}
		return do(c, f)
	})
}

func (h ftpHandler) UpdateFtpAccount(ctx context.Context, req *hostingv1.UpdateFtpAccountRequest) (*hostingv1.UpdateFtpAccountResponse, error) {
	folder, err := checkFTPFolder(req.GetFolder())
	if err != nil {
		return nil, err
	}
	f, err := h.changeOne(ctx, "change an FTP account", req.GetId(), func(c ftpChange, f db.FtpAccount) (audit.Event, error) {
		if f.Folder == folder && f.ReadOnly == req.GetReadOnly() {
			return audit.Event{}, nil
		}
		f.Folder, f.ReadOnly = folder, req.GetReadOnly()
		return ftpEvent(audit.ActionFTPAccountChanged, f), c.q.UpdateFtpAccount(ctx, db.UpdateFtpAccountParams{ID: f.ID, Folder: f.Folder, ReadOnly: f.ReadOnly})
	})
	if err != nil {
		return nil, err
	}
	m, err := h.one(ctx, f.AccountID, f.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpdateFtpAccountResponse{Account: m}, nil
}

func (h ftpHandler) SetFtpPassword(ctx context.Context, req *hostingv1.SetFtpPasswordRequest) (*hostingv1.SetFtpPasswordResponse, error) {
	var made string
	f, err := h.changeOne(ctx, "set an FTP password", req.GetId(), func(c ftpChange, f db.FtpAccount) (audit.Event, error) {
		hash, own, err := ftpPassword(req.GetPassword(), f.Login)
		if err != nil {
			return audit.Event{}, err
		}
		made = own
		return ftpEvent(audit.ActionFTPPasswordSet, f), c.q.SetFtpPassword(ctx, db.SetFtpPasswordParams{ID: f.ID, Hash: hash})
	})
	if err != nil {
		return nil, err
	}
	m, err := h.one(ctx, f.AccountID, f.ID)
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetFtpPasswordResponse{Account: m, Password: made}, nil
}

func (h ftpHandler) RemoveFtpAccount(ctx context.Context, req *hostingv1.RemoveFtpAccountRequest) (*hostingv1.RemoveFtpAccountResponse, error) {
	_, err := h.changeOne(ctx, "remove an FTP account", req.GetId(), func(c ftpChange, f db.FtpAccount) (audit.Event, error) {
		return ftpEvent(audit.ActionFTPAccountRemoved, f), c.q.DeleteFtpAccount(ctx, f.ID)
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveFtpAccountResponse{}, nil
}

var ftpDoing = map[string]hostingv1.FtpDoing{ftp.Uploads: hostingv1.FtpDoing_FTP_DOING_UPLOADS, ftp.Downloads: hostingv1.FtpDoing_FTP_DOING_DOWNLOADS}

func (h ftpHandler) ListFtpConnections(ctx context.Context, req *hostingv1.ListFtpConnectionsRequest) (*hostingv1.ListFtpConnectionsResponse, error) {
	s := h.s
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	out := &hostingv1.ListFtpConnectionsResponse{}
	on, err := s.store.Queries().FtpOnNode(ctx, a.NodeID)
	if err != nil {
		return nil, s.fail(ctx, "read whether a server has FTP", err)
	}
	if !on {
		return out, nil
	}
	resp, err := s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListFtpSessions{ListFtpSessions: &agentv1.ListFtpSessionsRequest{Account: a.Name}}}, 0)
	if err := s.askError(ctx, "ask the server who is connected", resp, err); err != nil {
		return nil, err
	}
	for _, x := range resp.GetListFtpSessions().GetSessions() {
		if x.GetAccount() != a.Name {
			continue // which no agent says
		}
		out.Connections = append(out.Connections, &hostingv1.FtpConnection{
			Id: x.GetId(), FtpAccountId: x.GetFtpAccountId(), Address: x.GetAddress(), Since: x.GetSince(),
			Doing: ftpDoing[x.GetDoing()], File: x.GetFile(), Bytes: x.GetBytes(),
		})
	}
	return out, nil
}

func (h ftpHandler) EndFtpConnection(ctx context.Context, req *hostingv1.EndFtpConnectionRequest) (*hostingv1.EndFtpConnectionResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	resp, err := s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EndFtpSession{EndFtpSession: &agentv1.EndFtpSessionRequest{Account: a.Name, SessionId: req.GetConnectionId()}}}, 0)
	if err := s.askError(ctx, "ask the server to end a connection", resp, err); err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionFTPConnectionEnded, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: a.ID.String(),
			Details: map[string]string{"project": a.Name},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "record the end of a connection", err)
	}
	return &hostingv1.EndFtpConnectionResponse{}, nil
}

// accountFTP is what the project's server needs of its accounts.
func accountFTP(rows []db.ListFtpAccountsRow) []*agentv1.FtpAccountSpec {
	var out []*agentv1.FtpAccountSpec
	for _, r := range rows {
		f := r.FtpAccount
		if r.Taken || f.Hash == "" {
			continue // nobody could sign in
		}
		out = append(out, &agentv1.FtpAccountSpec{Id: f.ID.String(), Login: f.Login, Folder: f.Folder, ReadOnly: f.ReadOnly, PasswordHash: f.Hash})
	}
	return out
}

func (h ftpHandler) GetFtpServer(ctx context.Context, req *hostingv1.GetFtpServerRequest) (*hostingv1.GetFtpServerResponse, error) {
	s, q := h.s, h.s.store.Queries()
	n, err := fileCheckHandler{s}.server(ctx, req.GetNodeId())
	if err != nil {
		return nil, err
	}
	state, err := s.ftpState(ctx, q, n.ID)
	if err != nil {
		return nil, s.fail(ctx, "read whether a server has FTP", err)
	}
	out := &hostingv1.GetFtpServerResponse{On: state.on, Applying: state.applying, Problem: state.problem}
	if out.Host, err = serverHost(ctx, q, n.ID); err != nil {
		return nil, s.fail(ctx, "read the server's name", err)
	}
	count, err := q.CountFtpAccountsOnNode(ctx, n.ID)
	if err != nil {
		return nil, s.fail(ctx, "count FTP accounts", err)
	}
	out.Accounts = uint32(count) //nolint:gosec // a count
	return out, nil
}

func (h ftpHandler) SetFtpServer(ctx context.Context, req *hostingv1.SetFtpServerRequest) (*hostingv1.SetFtpServerResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	n, err := fileCheckHandler{s}.server(ctx, req.GetNodeId())
	if err != nil {
		return nil, err
	}
	ip, changed := auth.PeerAddr(ctx), false
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		changed = false
		removed, err := nodes.LockNode(ctx, q, n.ID)
		if err != nil {
			return err
		}
		if removed {
			return connect.NewError(connect.CodeNotFound, "this server was removed")
		}
		var want *agentv1.DesiredObject
		if req.GetOn() {
			if want, err = ftpServerSpec(ctx, q, n.ID); err != nil {
				return err
			}
			if want.GetFtpServer().GetHost() == "" {
				return connect.NewError(connect.CodeFailedPrecondition, "the server has no host name of its own, such as host1.example.com, which FTP programs connect to: give it one in Settings, at “This server's addresses”")
			}
		}
		if changed, err = s.putObject(ctx, q, n.ID, ftp.ServerKind, n.ID, 1, want); err != nil || !changed {
			return err
		}
		if _, err = audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionFTPServerChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
			Details: map[string]string{"name": n.Name, "on": strconv.FormatBool(req.GetOn())},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventFTPChanged, Subject: n.ID.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change whether a server has FTP", err)
	}
	if changed {
		s.nodes.Notify(n.ID)
	}
	return &hostingv1.SetFtpServerResponse{}, nil
}

// serverHost is the name that others know a server by; empty if it has none of its own.
func serverHost(ctx context.Context, q *db.Queries, node uuid.UUID) (string, error) {
	n, err := q.GetNode(ctx, node)
	if err != nil {
		return "", err
	}
	var host string
	if slices.Contains(n.Roles, "control") {
		if host, err = setup.Hostname(ctx, q); err != nil {
			return "", err
		}
	} else {
		facts := &nodev1.NodeFacts{}
		_ = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(n.Facts, facts) // as nodes does
		host = facts.GetHostname()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !isDomain(host) {
		return "", nil
	}
	return host, nil
}

func ftpServerSpec(ctx context.Context, q *db.Queries, node uuid.UUID) (*agentv1.DesiredObject, error) {
	host, err := serverHost(ctx, q, node)
	if err != nil {
		return nil, err
	}
	n, err := q.GetNode(ctx, node)
	if err != nil {
		return nil, err
	}
	spec := &agentv1.FtpServerSpec{Host: host}
	if slices.Contains(n.Roles, "control") { // whose address the settings have
		if spec.PublicIpv4, _, err = setup.PublicAddresses(ctx, q); err != nil {
			return nil, err
		}
	}
	return &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_FtpServer{FtpServer: spec}}, nil
}

// FTPHost is the name of a server that has FTP, for its certificate; empty for one that
// does not.
func FTPHost(ctx context.Context, q *db.Queries, node uuid.UUID) (string, error) {
	on, err := q.FtpOnNode(ctx, node)
	if err != nil || !on {
		return "", err
	}
	return serverHost(ctx, q, node)
}

// SyncFTP tells a server that has FTP by which name and address others know it.
func (s *Service) SyncFTP(ctx context.Context, node uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		changed = false
		if removed, err := nodes.LockNode(ctx, q, node); err != nil || removed {
			return err
		}
		on, err := q.FtpOnNode(ctx, node)
		if err != nil || !on {
			return err
		}
		want, err := ftpServerSpec(ctx, q, node)
		if err != nil {
			return err
		}
		changed, err = s.putObject(ctx, q, node, ftp.ServerKind, node, 1, want)
		return err
	})
	if err != nil {
		return fmt.Errorf("bring FTP on server %s up to date: %w", node, err)
	}
	if changed {
		s.nodes.Notify(node)
	}
	return nil
}

func (s *Service) syncAllFTP(ctx context.Context, _ jobs.Event) error {
	list, err := s.store.Queries().ListNodes(ctx, false)
	if err != nil {
		return err
	}
	for _, n := range list {
		if err := s.SyncFTP(ctx, n.ID); err != nil {
			return err
		}
	}
	return nil
}
