// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"encoding/hex"
	"path"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// fileCheckHandler implements innkeeper.hosting.v1.FileCheckService (ADR-0041). What was
// found is in the report of the project's object on its server, which keeps what was set
// aside. What people accepted is in the database.
type fileCheckHandler struct{ s *Service }

const (
	// maxAcceptedFiles is how many files of a project somebody may say belong there.
	maxAcceptedFiles = 500
	// originalWithin is how long a server may take to get a file from its makers: a whole
	// WordPress comes with it.
	originalWithin = 58 * time.Second
)

// project reads the project that a request is about.
func (h fileCheckHandler) project(ctx context.Context, rawID string) (db.HostingAccount, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.HostingAccount{}, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	a, err := h.s.store.Queries().GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return db.HostingAccount{}, errNoProject
	}
	if err != nil {
		return db.HostingAccount{}, h.s.fail(ctx, "read the project", err)
	}
	return a, nil
}

// GetFileCheck returns what the last look through a project's files found.
func (h fileCheckHandler) GetFileCheck(ctx context.Context, req *hostingv1.GetFileCheckRequest) (*hostingv1.GetFileCheckResponse, error) {
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	q := h.s.store.Queries()
	r, err := fileCheckReport(ctx, q, a.ID)
	if err != nil {
		return nil, h.s.fail(ctx, "read what was found in the project's files", err)
	}
	accepted, err := q.ListAcceptedFiles(ctx, a.ID)
	if err != nil {
		return nil, h.s.fail(ctx, "list the files that belong there", err)
	}
	out := &hostingv1.GetFileCheckResponse{LookedAt: r.GetLookedAt(), Running: r.GetRunning(), Problem: r.GetProblem(), Files: r.GetFiles(), Partial: r.GetPartial(), More: r.GetMore()}
	sums := map[string]string{}
	for _, f := range accepted {
		sums[f.Path] = f.Sha256
		out.Accepted = append(out.Accepted, &hostingv1.AcceptedFile{Path: f.Path, Sha256: f.Sha256, At: timestamppb.New(f.At), By: f.ByName})
	}
	for _, f := range r.GetFindings() {
		if sums[f.GetPath()] != f.GetSha256() {
			out.Found = append(out.Found, foundFile(f))
		}
	}
	slices.SortStableFunc(out.Found, func(a, b *hostingv1.FoundFile) int { return cmp.Compare(harm(a), harm(b)) })
	for _, i := range r.GetItems() {
		if name := strings.TrimSpace(cmp.Or(i.GetTitle(), i.GetSlug()) + " " + i.GetVersion()); !i.GetCompared() && i.GetKind() != agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS && !slices.Contains(out.Unknown, name) {
			out.Unknown = append(out.Unknown, name)
		}
	}
	return out, nil
}

// fileCheckReport reads what a project's server reported; an empty report before it did.
func fileCheckReport(ctx context.Context, q *db.Queries, project uuid.UUID) (*agentv1.FileCheckReport, error) {
	r := &agentv1.FileCheckReport{}
	b, err := q.GetFileCheck(ctx, project)
	if store.IsNotFound(err) || err == nil && len(b) == 0 {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return r, proto.Unmarshal(b, r)
}

func foundFile(f *agentv1.FileFinding) *hostingv1.FoundFile {
	out := &hostingv1.FoundFile{
		Path: f.GetPath(), Kind: hostingv1.FoundFileKind(f.GetKind()), Of: f.GetOf(), Virus: f.GetVirus(), Sha256: f.GetSha256(),
		SizeBytes: f.GetSizeBytes(), ChangedAt: f.GetChangedAt(), Original: f.GetOriginal(),
	}
	for _, s := range f.GetSigns() {
		out.Signs = append(out.Signs, hostingv1.FoundFileSign(s))
	}
	return out
}

// harm orders files: first those that nothing explains but a break-in.
func harm(f *hostingv1.FoundFile) int {
	switch {
	case len(f.GetSigns()) > 0 || f.GetVirus() != "":
		return 0
	case f.GetKind() == hostingv1.FoundFileKind_FOUND_FILE_KIND_OUT_OF_PLACE:
		return 1
	case f.GetKind() == hostingv1.FoundFileKind_FOUND_FILE_KIND_ADDED:
		return 2
	}
	return 3
}

// StartFileCheck has a project's server look now.
func (h fileCheckHandler) StartFileCheck(ctx context.Context, req *hostingv1.StartFileCheckRequest) (*hostingv1.StartFileCheckResponse, error) {
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartFileCheck{StartFileCheck: &agentv1.StartFileCheckRequest{Account: a.Name}}}, 0)
	if err := h.s.askError(ctx, "ask a server to look through files", resp, err); err != nil {
		return nil, err
	}
	return &hostingv1.StartFileCheckResponse{}, nil
}

// fileAsked checks which file a request is about.
func fileAsked(name, sum string) error {
	if name == "" || len(name) > 1024 || path.IsAbs(name) || path.Clean(name) != name || strings.HasPrefix(name, "../") || name == ".." || name == "." {
		return connect.NewError(connect.CodeInvalidArgument, "the path is not valid")
	}
	if b, err := hex.DecodeString(sum); err != nil || len(b) != 32 || strings.ToLower(sum) != sum {
		return connect.NewError(connect.CodeInvalidArgument, "the file's sum is not valid")
	}
	return nil
}

// SetFileAside takes a file out of a project.
func (h fileCheckHandler) SetFileAside(ctx context.Context, req *hostingv1.SetFileAsideRequest) (*hostingv1.SetFileAsideResponse, error) {
	if err := fileAsked(req.GetPath(), req.GetSha256()); err != nil {
		return nil, err
	}
	err := h.act(ctx, req.GetProjectId(), audit.ActionFileSetAside, req.GetPath(), req.GetSha256(), 0, func(acct string) *agentv1.AgentRequest {
		return &agentv1.AgentRequest{Body: &agentv1.AgentRequest_SetFileAside{SetFileAside: &agentv1.SetFileAsideRequest{Account: acct, Path: req.GetPath(), Sha256: req.GetSha256()}}}
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetFileAsideResponse{}, nil
}

// PutOriginalBack replaces a file with its makers'.
func (h fileCheckHandler) PutOriginalBack(ctx context.Context, req *hostingv1.PutOriginalBackRequest) (*hostingv1.PutOriginalBackResponse, error) {
	if err := fileAsked(req.GetPath(), req.GetSha256()); err != nil {
		return nil, err
	}
	err := h.act(ctx, req.GetProjectId(), audit.ActionFileOriginalBack, req.GetPath(), req.GetSha256(), originalWithin, func(acct string) *agentv1.AgentRequest {
		return &agentv1.AgentRequest{Body: &agentv1.AgentRequest_PutOriginalBack{PutOriginalBack: &agentv1.PutOriginalBackRequest{Account: acct, Path: req.GetPath(), Sha256: req.GetSha256()}}}
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.PutOriginalBackResponse{}, nil
}

// act has a project's server take away a file that it found, and records who wanted it.
func (h fileCheckHandler) act(ctx context.Context, project, action, name, sum string, within time.Duration, what func(acct string) *agentv1.AgentRequest) error {
	_, err := h.actOn(ctx, project, action, within, what, func(ctx context.Context, q *db.Queries, a db.HostingAccount, _ *agentv1.AgentResponse) (string, error) {
		return name, notFoundAnyMore(ctx, q, a.ID, name, sum)
	})
	return err
}

// notFoundAnyMore takes a file off the list that is gone. The server says so itself, with its next
// report. But that comes a moment after its answer, and whoever reads the list in between would see
// the file there, and nothing would tell them to look again.
func notFoundAnyMore(ctx context.Context, q *db.Queries, project uuid.UUID, name, sum string) error {
	b, err := q.LockFileCheck(ctx, project)
	if store.IsNotFound(err) || err == nil && len(b) == 0 {
		return nil
	} else if err != nil {
		return err
	}
	r := &agentv1.FileCheckReport{}
	if err := proto.Unmarshal(b, r); err != nil {
		return err
	}
	n := len(r.GetFindings())
	r.Findings = slices.DeleteFunc(r.Findings, func(f *agentv1.FileFinding) bool { return f.GetPath() == name && f.GetSha256() == sum })
	if len(r.GetFindings()) == n {
		return nil // its report was faster
	}
	if b, err = proto.Marshal(r); err != nil {
		return err
	}
	return q.SetFileCheck(ctx, db.SetFileCheckParams{AccountID: project, Report: b})
}

// actOn has a project's server do something with a file. After it did, done writes down what follows,
// and returns the file's name for the audit log.
func (h fileCheckHandler) actOn(ctx context.Context, project, action string, within time.Duration, what func(acct string) *agentv1.AgentRequest,
	done func(ctx context.Context, q *db.Queries, a db.HostingAccount, r *agentv1.AgentResponse) (string, error),
) (*agentv1.AgentResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	a, err := h.project(ctx, project)
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, a.NodeID, what(a.Name), within)
	if err := h.s.askError(ctx, "ask a server about a file", resp, err); err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	// The server has done it: this is written down though the caller may be gone.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		name, err := done(ctx, q, a, resp)
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: a.ID.String(),
			Details: map[string]string{"name": a.Name, "path": name},
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "record what was done with a file", err)
	}
	return resp, nil
}

// AcceptFile takes a file off the list until it changes.
func (h fileCheckHandler) AcceptFile(ctx context.Context, req *hostingv1.AcceptFileRequest) (*hostingv1.AcceptFileResponse, error) {
	if err := fileAsked(req.GetPath(), req.GetSha256()); err != nil {
		return nil, err
	}
	err := h.change(ctx, req.GetProjectId(), audit.ActionFileAccepted, req.GetPath(), func(q *db.Queries, a db.HostingAccount, by uuid.UUID) error {
		r, err := fileCheckReport(ctx, q, a.ID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(r.GetFindings(), func(f *agentv1.FileFinding) bool {
			return f.GetPath() == req.GetPath() && f.GetSha256() == req.GetSha256()
		}) {
			return connect.NewError(connect.CodeFailedPrecondition, "this file is not on the list any more")
		}
		if n, err := q.CountAcceptedFiles(ctx, a.ID); err != nil {
			return err
		} else if n >= maxAcceptedFiles {
			return connect.NewError(connect.CodeResourceExhausted, "there are 500 files already that belong there: take some away first")
		}
		return q.AcceptFile(ctx, db.AcceptFileParams{AccountID: a.ID, Path: req.GetPath(), Sha256: req.GetSha256(), At: h.s.cfg.Now(), UserID: &by})
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.AcceptFileResponse{}, nil
}

// UnacceptFile puts it on the list again.
func (h fileCheckHandler) UnacceptFile(ctx context.Context, req *hostingv1.UnacceptFileRequest) (*hostingv1.UnacceptFileResponse, error) {
	err := h.change(ctx, req.GetProjectId(), audit.ActionFileUnaccepted, req.GetPath(), func(q *db.Queries, a db.HostingAccount, _ uuid.UUID) error {
		n, err := q.UnacceptFile(ctx, db.UnacceptFileParams{AccountID: a.ID, Path: req.GetPath()})
		if err == nil && n == 0 {
			return connect.NewError(connect.CodeNotFound, "nobody said that this file belongs there")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.UnacceptFileResponse{}, nil
}

func (h fileCheckHandler) change(ctx context.Context, project, action, name string, do func(q *db.Queries, a db.HostingAccount, by uuid.UUID) error) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(project)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		a, err := lockProject(ctx, q, id)
		if err != nil {
			return err
		}
		if err := do(q, a, p.UserID); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: a.ID.String(),
			Details: map[string]string{"name": a.Name, "path": name},
		})
		return err
	})
	if err != nil {
		return h.s.fail(ctx, "change which files belong in a project", err)
	}
	return nil
}

// ListFilesAside returns the files of a project that its server keeps aside.
func (h fileCheckHandler) ListFilesAside(ctx context.Context, req *hostingv1.ListFilesAsideRequest) (*hostingv1.ListFilesAsideResponse, error) {
	a, err := h.project(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListFilesAside{ListFilesAside: &agentv1.ListFilesAsideRequest{Account: a.Name}}}, 0)
	if err := h.s.askError(ctx, "ask a server for the files that it keeps aside", resp, err); err != nil {
		return nil, err
	}
	out := &hostingv1.ListFilesAsideResponse{}
	for _, f := range resp.GetListFilesAside().GetFiles() {
		out.Files = append(out.Files, &hostingv1.FileAside{Id: f.GetId(), Path: f.GetPath(), Sha256: f.GetSha256(), SizeBytes: f.GetSizeBytes(), At: f.GetAt(), DeletedAt: f.GetDeletedAt()})
	}
	return out, nil
}

// PutFileBack puts one back where it was.
func (h fileCheckHandler) PutFileBack(ctx context.Context, req *hostingv1.PutFileBackRequest) (*hostingv1.PutFileBackResponse, error) {
	if _, err := uuid.Parse(req.GetFileId()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the file's ID is not valid")
	}
	resp, err := h.actOn(ctx, req.GetProjectId(), audit.ActionFilePutBack, 0, func(acct string) *agentv1.AgentRequest {
		return &agentv1.AgentRequest{Body: &agentv1.AgentRequest_PutFileBack{PutFileBack: &agentv1.PutFileBackRequest{Account: acct, Id: req.GetFileId()}}}
	}, func(_ context.Context, _ *db.Queries, _ db.HostingAccount, r *agentv1.AgentResponse) (string, error) {
		return r.GetPutFileBack().GetPath(), nil
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.PutFileBackResponse{Path: resp.GetPutFileBack().GetPath()}, nil
}
