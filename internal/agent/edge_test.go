// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

type fakeEdge struct {
	got   []edgeapi.Settings
	err   error
	certs []edgeapi.Certificate
	wants []edgeapi.Challenge
}

func (f *fakeEdge) PutSettings(_ context.Context, s edgeapi.Settings) error {
	f.got = append(f.got, s)
	return f.err
}

func (f *fakeEdge) Status(context.Context) (edgeapi.Status, error) {
	return edgeapi.Status{Hosts: 2, Issuing: true}, nil
}

func (f *fakeEdge) Certificates(context.Context) ([]edgeapi.Certificate, error) { return f.certs, nil }

func (f *fakeEdge) Challenges(context.Context) ([]edgeapi.Challenge, error) { return f.wants, nil }

func TestEdgeReconciler(t *testing.T) {
	edgeObj := func(email string) *agentv1.DesiredObject {
		return &agentv1.DesiredObject{
			Kind: edgeapi.Kind, Id: "n1", Generation: 1,
			Spec: &agentv1.DesiredObject_Edge{Edge: &agentv1.EdgeSpec{AcmeEmail: email}},
		}
	}
	for _, tc := range []struct {
		name   string
		obj    *agentv1.DesiredObject
		err    error
		state  agentv1.ObjectState
		reason string
		sent   bool
	}{
		{"with an email", edgeObj("admin@example.com"), nil, agentv1.ObjectState_OBJECT_STATE_READY, "", true},
		{"without one", edgeObj(""), nil, agentv1.ObjectState_OBJECT_STATE_READY, "", true},
		{"a bad email", edgeObj("not an address"), nil, agentv1.ObjectState_OBJECT_STATE_FAILED, "BadSpec", false},
		{"no spec", &agentv1.DesiredObject{Kind: edgeapi.Kind, Id: "n1"}, nil, agentv1.ObjectState_OBJECT_STATE_FAILED, "BadSpec", false},
		{"edge not running", edgeObj("admin@example.com"), edgeapi.ErrNotRunning, agentv1.ObjectState_OBJECT_STATE_FAILED, "EdgeNotRunning", true},
		{"edge refuses", edgeObj("admin@example.com"), errors.New("no"), agentv1.ObjectState_OBJECT_STATE_FAILED, "EdgeRefused", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeEdge{err: tc.err}
			r := (&edge{client: f}).Apply(context.Background(), tc.obj)
			if r.State != tc.state || r.Reason != tc.reason {
				t.Errorf("Apply = %v %q (%s), want %v %q", r.State, r.Reason, r.Message, tc.state, tc.reason)
			}
			if sent := len(f.got) == 1; sent != tc.sent {
				t.Errorf("settings sent: %v, want %v", sent, tc.sent)
			}
		})
	}
	// The report says what the edge has, its certificates capped.
	certs := make([]edgeapi.Certificate, 150)
	for i := range certs {
		certs[i] = edgeapi.Certificate{Host: fmt.Sprintf("h%d.test", i), Issuer: "Test CA", NotAfter: time.Unix(int64(i), 0)}
	}
	r := (&edge{client: &fakeEdge{certs: certs}}).Apply(context.Background(), edgeObj("admin@example.com"))
	if rep := r.Edge; rep == nil || rep.GetHosts() != 2 || !rep.GetIssuing() || rep.GetCertificatesTotal() != 150 ||
		len(rep.GetCertificates()) != maxReportCertificates || rep.GetCertificates()[0].GetHost() != "h0.test" {
		t.Errorf("report = %v", r.Edge)
	}
	if r := (&edge{client: &fakeEdge{}}).Delete(context.Background(), edgeObj("")); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED {
		t.Errorf("Delete = %v", r.State)
	}
}

// TestEdgeCertificates: a certificate that comes later is reported soon, and
// not only at the next look at everything.
func TestEdgeCertificates(t *testing.T) {
	f := &fakeEdge{}
	e := &edge{client: f}
	asked := 0
	e.useRequeue(func(kind, id string) {
		if kind != edgeapi.Kind || id != "n1" {
			t.Errorf("asked for %s %s", kind, id)
		}
		asked++
	})
	obj := &agentv1.DesiredObject{Kind: edgeapi.Kind, Id: "n1", Spec: &agentv1.DesiredObject_Edge{Edge: &agentv1.EdgeSpec{}}}
	if e.look(t.Context()); asked != 0 {
		t.Error("asked before there is an object")
	}
	e.Apply(t.Context(), obj)
	if e.look(t.Context()); asked != 0 {
		t.Error("asked for nothing")
	}
	f.certs = []edgeapi.Certificate{{Host: "shop.test", Issuer: "Test CA", NotAfter: time.Unix(100, 0)}}
	if e.look(t.Context()); asked != 1 {
		t.Error("the new certificate was not seen")
	}
	if r := e.Apply(t.Context(), obj); len(r.Edge.GetCertificates()) != 1 {
		t.Errorf("reported %v", r.Edge)
	}
	if e.look(t.Context()); asked != 1 {
		t.Error("asked for what is reported")
	}
	f.certs = []edgeapi.Certificate{{Host: "shop.test", Issuer: "Test CA", NotAfter: time.Unix(200, 0)}} // renewed
	if e.look(t.Context()); asked != 2 {
		t.Error("the renewed certificate was not seen")
	}
	e.Apply(t.Context(), obj)
	// A record that the certificate authority wants to see is reported soon, too,
	// and that it does not want to see it any more.
	f.wants = []edgeapi.Challenge{{Name: "_acme-challenge.shop.test", Value: "abc"}}
	if e.look(t.Context()); asked != 3 {
		t.Error("the record that is wanted was not seen")
	}
	if r := e.Apply(t.Context(), obj); len(r.Edge.GetChallenges()) != 1 || r.Edge.GetChallenges()[0].GetName() != "_acme-challenge.shop.test" || r.Edge.GetChallenges()[0].GetValue() != "abc" {
		t.Errorf("reported %v", r.Edge)
	}
	if e.look(t.Context()); asked != 3 {
		t.Error("asked for the same record")
	}
	f.wants = nil
	if e.look(t.Context()); asked != 4 {
		t.Error("a record that is not wanted any more was not seen")
	}
	obj.GetEdge().Wildcards = []string{"*.a.test", "*.b.test"}
	if e.Apply(t.Context(), obj); len(f.got[len(f.got)-1].Wildcards) != 2 {
		t.Errorf("the edge got %+v", f.got[len(f.got)-1])
	}
	e.Delete(t.Context(), obj)
	if e.look(t.Context()); asked != 4 {
		t.Error("asked after the object was gone")
	}
}
