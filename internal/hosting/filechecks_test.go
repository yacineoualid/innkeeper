// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestFileChecks(t *testing.T) {
	h := newHarness(t)
	checks := fileCheckHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	shop := h.mustCreate("shop", "")
	h.sync()
	get := func() *hostingv1.GetFileCheckResponse {
		return must[*hostingv1.GetFileCheckResponse](h)(checks.GetFileCheck(h.owner, &hostingv1.GetFileCheckRequest{ProjectId: shop.GetId()}))
	}
	if r := get(); r.GetLookedAt() != nil || r.GetRunning() || len(r.GetFound()) != 0 {
		t.Errorf("before the first look: %v", r)
	}
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	report := func(sum string) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.FileCheckReport{
			LookedAt: timestamppb.New(h.now), Files: 20,
			Findings: []*agentv1.FileFinding{
				{Path: "sites/a/public/index.php", Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_CHANGED, Of: "WordPress 7.1", Sha256: two, Original: true},
				{Path: "sites/a/public/x.php", Kind: agentv1.FileFindingKind_FILE_FINDING_KIND_HARMFUL, Signs: []agentv1.FileSign{agentv1.FileSign_FILE_SIGN_RUNS_HIDDEN}, Sha256: sum},
			},
			Items: []*agentv1.PublishedItem{
				{Kind: agentv1.PublishedKind_PUBLISHED_KIND_WORDPRESS, Version: "7.1"},
				{Kind: agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN, Slug: "tulip", Title: "Tulip", Version: "1", Compared: true},
				{Kind: agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN, Slug: "sold", Title: "Sold", Version: "3"},
				{Kind: agentv1.PublishedKind_PUBLISHED_KIND_PLUGIN, Slug: "sold", Title: "Sold", Version: "3"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: 1, State: "ready", Now: h.now, NodeID: node, Kind: nodes.KindAccount, ObjectID: uuid.MustParse(shop.GetId()), Report: b,
		}); err != nil {
			t.Fatal(err)
		}
	}
	report(one)
	r := get()
	if len(r.GetFound()) != 2 || r.GetFound()[0].GetPath() != "sites/a/public/x.php" || r.GetFound()[0].GetSigns()[0] != hostingv1.FoundFileSign_FOUND_FILE_SIGN_RUNS_HIDDEN ||
		!r.GetFound()[1].GetOriginal() || r.GetFiles() != 20 || len(r.GetUnknown()) != 1 || r.GetUnknown()[0] != "Sold 3" {
		t.Errorf("found %v", r)
	}

	// What belongs there is off the list until it changes.
	accept := func(path, sum string) error {
		_, err := checks.AcceptFile(h.owner, &hostingv1.AcceptFileRequest{ProjectId: shop.GetId(), Path: path, Sha256: sum})
		return err
	}
	for _, c := range []struct {
		path, sum string
		want      connect.Code
	}{
		{"sites/a/public/x.php", two, connect.CodeFailedPrecondition},
		{"other", one, connect.CodeFailedPrecondition},
		{"../x", one, connect.CodeInvalidArgument},
		{"/etc/passwd", one, connect.CodeInvalidArgument},
		{"", one, connect.CodeInvalidArgument},
		{"x", "1", connect.CodeInvalidArgument},
	} {
		if err := accept(c.path, c.sum); code(err) != c.want {
			t.Errorf("%q with %s: %v", c.path, c.sum, err)
		}
	}
	if err := accept("sites/a/public/x.php", one); err != nil {
		t.Fatal(err)
	}
	if r := get(); len(r.GetFound()) != 1 || len(r.GetAccepted()) != 1 || r.GetAccepted()[0].GetBy() == "" {
		t.Errorf("with one that belongs there: %v", r)
	}
	if d := h.auditDetails(audit.ActionFileAccepted, "hosting_account"); d["path"] != "sites/a/public/x.php" || d["name"] != "shop" {
		t.Errorf("audited %v", d)
	}
	report(two)
	if r := get(); len(r.GetFound()) != 2 {
		t.Errorf("once it changed: %v", r)
	}
	unaccept := &hostingv1.UnacceptFileRequest{ProjectId: shop.GetId(), Path: "sites/a/public/x.php"}
	if _, err := checks.UnacceptFile(h.owner, unaccept); err != nil {
		t.Fatal(err)
	}
	if _, err := checks.UnacceptFile(h.owner, unaccept); code(err) != connect.CodeNotFound {
		t.Errorf("twice: %v", err)
	}

	// The server does the rest.
	var asked *agentv1.AgentRequest
	var answer agentv1.AgentResponse
	var problem error
	h.svc.ask = func(_ context.Context, n uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if asked = req; n != node {
			t.Errorf("server %s was asked", n)
		}
		return &answer, problem
	}
	if _, err := checks.StartFileCheck(h.owner, &hostingv1.StartFileCheckRequest{ProjectId: shop.GetId()}); err != nil || asked.GetStartFileCheck().GetAccount() != "shop" {
		t.Errorf("look now: %v, %v", asked, err)
	}
	if _, err := checks.SetFileAside(h.owner, &hostingv1.SetFileAsideRequest{ProjectId: shop.GetId(), Path: "a/x.php", Sha256: one}); err != nil || asked.GetSetFileAside().GetPath() != "a/x.php" || asked.GetSetFileAside().GetSha256() != one {
		t.Errorf("set aside: %v, %v", asked, err)
	}
	if d := h.auditDetails(audit.ActionFileSetAside, "hosting_account"); d["path"] != "a/x.php" {
		t.Errorf("audited %v", d)
	}
	if _, err := checks.PutOriginalBack(h.owner, &hostingv1.PutOriginalBackRequest{ProjectId: shop.GetId(), Path: "a/x.php", Sha256: one}); err != nil || asked.GetPutOriginalBack().GetPath() != "a/x.php" {
		t.Errorf("the original: %v, %v", asked, err)
	}
	// The list has it no more, though the server has not reported yet. A file of that name that is
	// another one by now stays on it.
	report(one)
	for i, c := range []struct {
		path, sum string
		original  bool
		left      int
	}{{"sites/a/public/x.php", two, false, 2}, {"sites/a/public/x.php", one, false, 1}, {"sites/a/public/index.php", two, true, 0}} {
		var err error
		if c.original {
			_, err = checks.PutOriginalBack(h.owner, &hostingv1.PutOriginalBackRequest{ProjectId: shop.GetId(), Path: c.path, Sha256: c.sum})
		} else {
			_, err = checks.SetFileAside(h.owner, &hostingv1.SetFileAsideRequest{ProjectId: shop.GetId(), Path: c.path, Sha256: c.sum})
		}
		if r := get(); err != nil || len(r.GetFound()) != c.left || r.GetFiles() != 20 || r.GetLookedAt() == nil {
			t.Errorf("%d: %v, %v", i, r, err)
		}
	}
	problem = context.DeadlineExceeded
	report(one)
	if _, err := checks.SetFileAside(h.owner, &hostingv1.SetFileAsideRequest{ProjectId: shop.GetId(), Path: "sites/a/public/x.php", Sha256: one}); err == nil || len(get().GetFound()) != 2 {
		t.Errorf("a server that did not do it: %v", err)
	}
	problem = nil
	id := uuid.NewString()
	answer.Result = &agentv1.AgentResponse_ListFilesAside{ListFilesAside: &agentv1.ListFilesAsideResponse{Files: []*agentv1.FileAside{{Id: id, Path: "a/x.php"}}}}
	if l, err := checks.ListFilesAside(h.owner, &hostingv1.ListFilesAsideRequest{ProjectId: shop.GetId()}); err != nil || l.GetFiles()[0].GetId() != id {
		t.Errorf("aside: %v, %v", l, err)
	}
	answer.Result = &agentv1.AgentResponse_PutFileBack{PutFileBack: &agentv1.PutFileBackResponse{Path: "a/x.php"}}
	if b, err := checks.PutFileBack(h.owner, &hostingv1.PutFileBackRequest{ProjectId: shop.GetId(), FileId: id}); err != nil || b.GetPath() != "a/x.php" || asked.GetPutFileBack().GetId() != id {
		t.Errorf("put back: %v, %v", asked, err)
	}
	if d := h.auditDetails(audit.ActionFilePutBack, "hosting_account"); d["path"] != "a/x.php" {
		t.Errorf("audited %v", d)
	}
	problem = nodes.ErrOffline
	if _, err := checks.SetFileAside(h.owner, &hostingv1.SetFileAsideRequest{ProjectId: shop.GetId(), Path: "a/y.php", Sha256: one}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("a server that is away: %v", err)
	}
	if _, err := checks.GetFileCheck(h.owner, &hostingv1.GetFileCheckRequest{ProjectId: uuid.NewString()}); code(err) != connect.CodeNotFound {
		t.Errorf("no project: %v", err)
	}
}

func TestVirusScanner(t *testing.T) {
	h := newHarness(t)
	checks := fileCheckHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	get := func() *hostingv1.GetVirusScannerResponse {
		return must[*hostingv1.GetVirusScannerResponse](h)(checks.GetVirusScanner(h.owner, &hostingv1.GetVirusScannerRequest{NodeId: node.String()}))
	}
	set := func(on bool) error {
		_, err := checks.SetVirusScanner(h.owner, &hostingv1.SetVirusScannerRequest{NodeId: node.String(), On: on})
		return err
	}
	memory := func(json string) {
		t.Helper()
		if _, err := h.st.Pool().Exec(bg, "UPDATE nodes SET facts = $1 WHERE id = $2", json, node); err != nil {
			t.Fatal(err)
		}
	}
	memory(`{"memoryBytes":"2000000000"}`)
	if err := set(true); code(err) != connect.CodeFailedPrecondition || get().GetPossible() {
		t.Errorf("on a small server: %v", err)
	}
	memory(`{"memoryBytes":"8000000000"}`)
	if s := get(); s.GetOn() || !s.GetPossible() {
		t.Errorf("before: %v", s)
	}
	for range 2 {
		if err := set(true); err != nil {
			t.Fatal(err)
		}
	}
	if s := get(); !s.GetOn() || !s.GetApplying() {
		t.Errorf("on: %v", s)
	}
	if d := h.auditDetails(audit.ActionVirusScannerChanged, "node"); d["on"] != "true" || d["name"] != "main" {
		t.Errorf("audited %v", d)
	}
	at := timestamppb.New(h.now)
	b, err := proto.Marshal(&agentv1.VirusScannerReport{SignaturesAt: at})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ state, message, want string }{{"ready", "", ""}, {"degraded", "no way there", "no way there"}} {
		if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: 1, State: c.state, Message: c.message, Report: b, Now: h.now, NodeID: node, Kind: virusScannerKind, ObjectID: node,
		}); err != nil {
			t.Fatal(err)
		}
		if s := get(); s.GetApplying() || s.GetProblem() != c.want || !s.GetSignaturesAt().AsTime().Equal(at.AsTime()) {
			t.Errorf("%s: %v", c.state, s)
		}
	}
	if err := set(false); err != nil {
		t.Fatal(err)
	}
	if s := get(); s.GetOn() || s.GetSignaturesAt() != nil {
		t.Errorf("off: %v", s)
	}
	if err := set(true); err != nil || !get().GetApplying() {
		t.Errorf("on again: %v", err)
	}
}
