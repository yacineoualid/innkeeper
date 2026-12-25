// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// TestEdgeInList: a server with the edge role shows its edge, applying until
// its agent reports on the latest settings, then what the agent reported.
func TestEdgeInList(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	main := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_EDGE, nodev1.NodeRole_NODE_ROLE_WEB), "main")
	h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-2")
	edgeOf := func(name string) *nodev1.NodeEdge {
		t.Helper()
		list, err := h.console.ListNodes(h.owner, &nodev1.ListNodesRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range list.GetNodes() {
			if n.GetName() == name {
				return n.GetEdge()
			}
		}
		t.Fatalf("no server %s", name)
		return nil
	}
	if e := edgeOf("main"); e.GetState() != nodev1.EdgeState_EDGE_STATE_APPLYING {
		t.Errorf("edge before its object = %v", e)
	}
	if e := edgeOf("web-2"); e != nil {
		t.Errorf("a server without the edge role has an edge: %v", e)
	}

	h.put(main.id, Object{Kind: edgeapi.Kind, ID: main.id, Generation: 1, Spec: &agentv1.DesiredObject{
		Spec: &agentv1.DesiredObject_Edge{Edge: &agentv1.EdgeSpec{AcmeEmail: "admin@example.com"}},
	}})
	conn := h.connectAt(main, 0)
	conn.desired()
	notAfter := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	conn.send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_ObjectStatus{ObjectStatus: &agentv1.ObjectStatus{
		Kind: edgeapi.Kind, Id: main.id.String(), Generation: 1, State: agentv1.ObjectState_OBJECT_STATE_READY,
		Report: &agentv1.ObjectStatus_Edge{Edge: &agentv1.EdgeReport{
			Hosts: 3, Issuing: true, CertificatesTotal: 1,
			Certificates: []*nodev1.EdgeCertificate{{Host: "a.example.com", Issuer: "R11", NotAfter: timestamppb.New(notAfter)}},
		}},
	}}})
	var e *nodev1.NodeEdge
	for range 200 {
		if e = edgeOf("main"); e.GetState() == nodev1.EdgeState_EDGE_STATE_READY {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if e.GetState() != nodev1.EdgeState_EDGE_STATE_READY || e.GetHosts() != 3 || !e.GetIssuing() ||
		e.GetCertificatesTotal() != 1 || len(e.GetCertificates()) != 1 ||
		e.GetCertificates()[0].GetHost() != "a.example.com" || !e.GetCertificates()[0].GetNotAfter().AsTime().Equal(notAfter) ||
		e.GetReportedAt() == nil {
		t.Errorf("edge after its report = %v", e)
	}

	// New settings: applying again, with the last report kept.
	h.put(main.id, Object{Kind: edgeapi.Kind, ID: main.id, Generation: 2, Spec: &agentv1.DesiredObject{
		Spec: &agentv1.DesiredObject_Edge{Edge: &agentv1.EdgeSpec{AcmeEmail: "ops@example.com"}},
	}})
	if e := edgeOf("main"); e.GetState() != nodev1.EdgeState_EDGE_STATE_APPLYING || e.GetHosts() != 3 {
		t.Errorf("edge while new settings are on their way = %v", e)
	}
}

func TestReportBytes(t *testing.T) {
	big := &agentv1.EdgeReport{}
	for range 2000 {
		big.Certificates = append(big.Certificates, &nodev1.EdgeCertificate{Host: strings.Repeat("a", 60) + ".example.com"})
	}
	if b := reportBytes(&agentv1.ObjectStatus{Report: &agentv1.ObjectStatus_Edge{Edge: big}}); b != nil {
		t.Errorf("a report of %d certificates was kept", len(big.Certificates))
	}
	if b := reportBytes(&agentv1.ObjectStatus{}); b != nil {
		t.Error("a status without a report has one")
	}
	small := &agentv1.ObjectStatus{Report: &agentv1.ObjectStatus_Edge{Edge: &agentv1.EdgeReport{Hosts: 1}}}
	if b := reportBytes(small); len(b) == 0 {
		t.Error("a small report was dropped")
	}
	app := &agentv1.ContainerAppReport{Services: []*agentv1.ContainerServiceStatus{{Name: "web", State: agentv1.ContainerServiceStatus_STATE_RUNNING}}}
	got := &agentv1.ContainerAppReport{}
	if err := proto.Unmarshal(reportBytes(&agentv1.ObjectStatus{Report: &agentv1.ObjectStatus_ContainerApp{ContainerApp: app}}), got); err != nil || !proto.Equal(got, app) {
		t.Errorf("a container app's report: %v, %v", got, err)
	}
}
