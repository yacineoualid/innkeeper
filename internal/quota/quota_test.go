// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	quotav1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/quota/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func TestQuotas(t *testing.T) {
	bg, st, now := t.Context(), storetest.New(t), time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	node, user, woken := uuid.New(), uuid.UUID{}, 0
	svc := New(st, func(uuid.UUID) { woken++ }, func() time.Time { return now }, slog.New(slog.DiscardHandler))
	if _, err := st.Queries().InsertNode(bg, db.InsertNodeParams{ID: node, Name: "web-1", Roles: []string{"web"}, Now: now, CertSerial: "1", CertExpiresAt: now, Facts: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(bg, "INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('ada@example.com', 'Ada', 'x', now()) RETURNING id").Scan(&user); err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithPrincipal(bg, &auth.Principal{UserID: user, Role: auth.RoleOwner})
	get := func() *quotav1.GetQuotasResponse {
		t.Helper()
		out, err := svc.GetQuotas(ctx, &quotav1.GetQuotasRequest{NodeId: node.String()})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	object := func() (db.NodeObject, bool) {
		t.Helper()
		row, err := st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: Kind, ObjectID: node})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return row, o.GetQuotas().GetOn()
	}
	report := func(state, reason, message string, r *agentv1.QuotasReport) {
		t.Helper()
		row, _ := object()
		b, err := proto.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: row.Generation, State: state, Reason: reason, Message: message, Report: b, Now: now, NodeID: node, Kind: Kind, ObjectID: node,
		}); err != nil {
			t.Fatal(err)
		}
	}

	if got := get(); got.GetState() != quotav1.QuotaState_QUOTA_STATE_APPLYING {
		t.Errorf("before it connected: %v", got)
	}
	for range 2 { // once is enough
		if err := svc.Sync(bg, node); err != nil {
			t.Fatal(err)
		}
	}
	if row, on := object(); on || row.Generation != 1 || woken != 1 {
		t.Errorf("a new server: %t, generation %d, woken %d times", on, row.Generation, woken)
	}

	disk := func(r *agentv1.QuotasReport) *agentv1.QuotasReport {
		r.FileSystem, r.Mount, r.Boot = "ext4", "/", "b1"
		return r
	}
	for _, tt := range []struct {
		state, reason, message string
		report                 *agentv1.QuotasReport
		want                   quotav1.QuotaState
		says                   string
	}{
		{"ready", "", "", &agentv1.QuotasReport{}, quotav1.QuotaState_QUOTA_STATE_OFF, ""},
		{"ready", "", "", &agentv1.QuotasReport{Restart: true}, quotav1.QuotaState_QUOTA_STATE_RESTART_TO_TURN_ON, ""},
		{"ready", "", "", &agentv1.QuotasReport{On: true}, quotav1.QuotaState_QUOTA_STATE_ON, ""},
		{"ready", "", "", &agentv1.QuotasReport{On: true, Restart: true}, quotav1.QuotaState_QUOTA_STATE_RESTART_TO_TURN_OFF, ""},
		{"ready", "", "", &agentv1.QuotasReport{Impossible: "It is a container."}, quotav1.QuotaState_QUOTA_STATE_IMPOSSIBLE, "It is a container."},
		{"failed", "SystemError", "no space", &agentv1.QuotasReport{}, quotav1.QuotaState_QUOTA_STATE_FAILED, "no space"},
		{"failed", "UnknownKind", "this agent does not know it", &agentv1.QuotasReport{}, quotav1.QuotaState_QUOTA_STATE_FAILED, "The server's agent is older than the control plane: update innkeeper-agent there."},
	} {
		report(tt.state, tt.reason, tt.message, disk(tt.report))
		if got := get(); got.GetState() != tt.want || got.GetMessage() != tt.says || got.GetFileSystem() != "ext4" || got.GetMount() != "/" || got.GetBoot() != "b1" {
			t.Errorf("%v: %v", tt.report, got)
		}
	}
	report("ready", "", "", disk(&agentv1.QuotasReport{Restart: true, KernelsWithout: []string{"6.8.0"}, LastStart: "It did not work."}))
	if got := get(); len(got.GetKernelsWithout()) != 1 || got.GetLastStart() != "It did not work." {
		t.Errorf("%v", got)
	}

	// Somebody chooses, and what the server said last is about the time before.
	set := func(on bool) error {
		_, err := svc.SetQuotas(ctx, &quotav1.SetQuotasRequest{NodeId: node.String(), On: on})
		return err
	}
	for range 2 {
		if err := set(true); err != nil {
			t.Fatal(err)
		}
	}
	if row, on := object(); !on || row.Generation != 2 || woken != 2 {
		t.Errorf("turned on: %t, generation %d, woken %d times", on, row.Generation, woken)
	}
	if got := get(); got.GetState() != quotav1.QuotaState_QUOTA_STATE_APPLYING || got.GetFileSystem() != "ext4" || got.GetLastStart() != "" {
		t.Errorf("%v", got)
	}
	events, err := st.Queries().ListAuditEvents(bg, db.ListAuditEventsParams{MaxCount: 10})
	if err != nil {
		t.Fatal(err)
	}
	var details map[string]string
	if len(events) != 1 || events[0].Action != audit.ActionQuotasChanged || events[0].TargetID != node.String() || json.Unmarshal(events[0].Details, &details) != nil || details["on"] != "true" || details["name"] != "web-1" {
		t.Errorf("audit log: %+v, %v", events, details)
	}

	for id, want := range map[string]connect.Code{"": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := svc.SetQuotas(ctx, &quotav1.SetQuotasRequest{NodeId: id}); connect.CodeOf(err) != want {
			t.Errorf("server %q: %v", id, err)
		}
	}
	if _, err := svc.SetQuotas(context.Background(), &quotav1.SetQuotasRequest{NodeId: node.String()}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("nobody: %v", err)
	}
}
