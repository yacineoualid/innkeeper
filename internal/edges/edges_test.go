// SPDX-License-Identifier: AGPL-3.0-only

package edges

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/answers"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

type notifier struct{ woken []uuid.UUID }

func (n *notifier) Notify(id uuid.UUID) { n.woken = append(n.woken, id) }

func addNode(t *testing.T, q *db.Queries, name string, roles ...string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	now := time.Now()
	if _, err := q.InsertNode(bg, db.InsertNodeParams{
		ID: id, Name: name, Roles: roles, Now: now, CertSerial: id.String(), CertExpiresAt: now.Add(time.Hour),
		AgentVersion: "dev", Facts: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func setEmail(t *testing.T, q *db.Queries, email string) {
	t.Helper()
	b, err := protojson.Marshal(&setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{AcmeEmail: email}})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: b, Profile: "", Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// object returns the node's edge object: its generation, whether it is a
// tombstone and its email; generation 0 if there is none.
func object(t *testing.T, q *db.Queries, id uuid.UUID) (gen int64, deleted bool, email string) {
	t.Helper()
	row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: id, Kind: Kind, ObjectID: id})
	if store.IsNotFound(err) {
		return 0, false, ""
	}
	if err != nil {
		t.Fatal(err)
	}
	o := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, o); err != nil {
		t.Fatal(err)
	}
	return row.Generation, row.Deleted, o.GetEdge().GetAcmeEmail()
}

func TestSync(t *testing.T) {
	st := storetest.New(t)
	q := st.Queries()
	edge := addNode(t, q, "main", "control", "edge", "web")
	web := addNode(t, q, "web1", "web")
	n := &notifier{}
	svc := New(st, n, nil, slog.New(slog.DiscardHandler))

	// Before setup has an email, the edge gets an empty one.
	if err := svc.SyncAll(bg); err != nil {
		t.Fatal(err)
	}
	if gen, del, email := object(t, q, edge); gen != 1 || del || email != "" {
		t.Errorf("edge before setup: generation %d, deleted %v, email %q", gen, del, email)
	}
	if gen, _, _ := object(t, q, web); gen != 0 {
		t.Errorf("a server without the edge role got an edge object (generation %d)", gen)
	}

	setEmail(t, q, "admin@example.com")
	n.woken = nil
	for range 2 { // the second time changes nothing
		if err := svc.SyncAll(bg); err != nil {
			t.Fatal(err)
		}
	}
	if gen, del, email := object(t, q, edge); gen != 2 || del || email != "admin@example.com" {
		t.Errorf("edge after setup: generation %d, deleted %v, email %q", gen, del, email)
	}
	if len(n.woken) != 1 || n.woken[0] != edge {
		t.Errorf("woken = %v, want the edge's server once", n.woken)
	}

	// The server loses the edge role: the object is taken off it, once.
	if err := q.SetNodeRoles(bg, db.SetNodeRolesParams{ID: edge, Roles: []string{"control", "web"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := svc.Sync(bg, edge); err != nil {
			t.Fatal(err)
		}
	}
	if gen, del, email := object(t, q, edge); gen != 3 || !del || email != "admin@example.com" {
		t.Errorf("after the role went: generation %d, deleted %v, email %q", gen, del, email)
	}

	// It gets the role back: the object is placed again.
	if err := q.SetNodeRoles(bg, db.SetNodeRolesParams{ID: edge, Roles: []string{"control", "edge", "web"}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(bg, edge); err != nil {
		t.Fatal(err)
	}
	if gen, del, _ := object(t, q, edge); gen != 4 || del {
		t.Errorf("after the role came back: generation %d, deleted %v", gen, del)
	}

	// A removed server is left alone.
	if _, err := q.RemoveNode(bg, db.RemoveNodeParams{ID: web, Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(bg, web); err != nil {
		t.Errorf("Sync of a removed server: %v", err)
	}
}

// TestStatusURL: the edge hears where the status page is, for the page of a site that does not answer.
func TestStatusURL(t *testing.T) {
	st := storetest.New(t)
	q := st.Queries()
	node := addNode(t, q, "main", "control", "edge")
	at := ""
	svc := New(st, &notifier{}, func(context.Context, *db.Queries) (string, error) { return at, nil }, slog.New(slog.DiscardHandler))
	if !slices.Contains(svc.Subscribers()[0].Types, answers.EventStatusMoved) {
		t.Error("nobody hears of another address")
	}
	for i, address := range []string{"", "https://panel.example.com/status/", "https://status.example.com/index.html", ""} {
		at = address
		if err := svc.SyncAll(bg); err != nil {
			t.Fatal(err)
		}
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: Kind, ObjectID: node})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		if o.GetEdge().GetStatusUrl() != address || row.Generation != int64(i+1) {
			t.Errorf("%q: %v, generation %d", address, o, row.Generation)
		}
	}
}

// The edge has a certificate for the mail server's name, once there is mail.
// TestPanels: every edge hears of the addresses of brands, sorted, and of their going.
func TestPanels(t *testing.T) {
	st := storetest.New(t)
	q := st.Queries()
	edge := addNode(t, q, "main", "control", "edge", "web")
	n := &notifier{}
	svc := New(st, n, nil, slog.New(slog.DiscardHandler))
	handle := svc.Subscribers()
	sync := func() []string {
		t.Helper()
		for _, s := range handle {
			if slices.Contains(s.Types, brands.EventChanged) {
				if err := s.Handle(bg, jobs.Event{Type: brands.EventChanged}); err != nil {
					t.Fatal(err)
				}
			}
		}
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: edge, Kind: Kind, ObjectID: edge})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return o.GetEdge().GetPanels()
	}
	if got := sync(); len(got) != 0 {
		t.Errorf("without a brand: %q", got)
	}
	var red uuid.UUID
	first, err := q.SellerOfBrand(bg, brands.First)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"panel.red.example", "my.blue.example"} {
		var err error
		if red, err = q.InsertBrand(bg, db.InsertBrandParams{SellerID: first.ID, Name: host, Host: host, Now: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if got := sync(); !slices.Equal(got, []string{"my.blue.example", "panel.red.example"}) {
		t.Errorf("with two: %q", got)
	}
	if err := q.RemoveBrand(bg, db.RemoveBrandParams{ID: red, Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := sync(); !slices.Equal(got, []string{"panel.red.example"}) || len(n.woken) != 3 {
		t.Errorf("once one is gone: %q, woken %d times", got, len(n.woken))
	}
}

func TestMailHost(t *testing.T) {
	st := storetest.New(t)
	q := st.Queries()
	node := addNode(t, q, "main", "control", "edge", "web", "mail-mx", "mail-store", "mail-out")
	svc := New(st, &notifier{}, nil, slog.New(slog.DiscardHandler))
	names := func() string {
		t.Helper()
		if err := svc.SyncAll(bg); err != nil {
			t.Fatal(err)
		}
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: Kind, ObjectID: node})
		if err != nil {
			t.Fatal(err)
		}
		obj := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, obj); err != nil {
			t.Fatal(err)
		}
		return strings.Join(obj.GetEdge().GetNames(), " ")
	}
	if _, err := st.Pool().Exec(bg, `UPDATE installation SET answers = '{"identity": {"hostname": "host1.example.net"}}'`); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "" {
		t.Errorf("without mail: %s", got)
	}
	// FTP needs one, too, for the same name.
	turn := func(off bool) {
		t.Helper()
		if _, err := st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, deleted) VALUES ($1, 'ftp_server', $1, 1, '', 1, $2)
			ON CONFLICT (node_id, kind, object_id) DO UPDATE SET deleted = excluded.deleted`, node, off); err != nil {
			t.Fatal(err)
		}
	}
	turn(false)
	if got := names(); got != "host1.example.net" {
		t.Errorf("with FTP: %s", got)
	}
	turn(true)
	if got := names(); got != "" {
		t.Errorf("with FTP off again: %s", got)
	}
	if _, err := st.Pool().Exec(bg, `WITH a AS (INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at)
		VALUES ('shop', $1, 100, 1073741824, 100, now(), now()) RETURNING id)
		INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) SELECT id, 'example.com', 'ik1', 'p', 'x', now(), now() FROM a`, node); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "host1.example.net" {
		t.Errorf("with mail: %s", got)
	}
}

// TestNewSites: the edge gets the domain for new sites once its DNS is here, and hears of each
// change (ADR-0051, decision 22).
func TestNewSites(t *testing.T) {
	st := storetest.New(t)
	q := st.Queries()
	edge := addNode(t, q, "main", "control", "edge", "web")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(bg, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO new_sites (seller_id, domain, leads_here, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'sites.example.com', true, now())`)
	account := uuid.New()
	exec(`INSERT INTO hosting_accounts (id, name, node_id, cpu_percent, memory_bytes, processes, disk_bytes, created_at, updated_at) VALUES ($1, 'host', $2, 100, 1073741824, 100, 1073741824, now(), now())`, account, edge)
	exec(`INSERT INTO zones (account_id, name, leads, serial, version, created_at, updated_at) VALUES ($1, 'example.com', 'used', 1, 1, now(), now())`, account)
	sub := New(st, nil, nil, slog.New(slog.DiscardHandler)).Subscribers()[0]
	if !slices.Contains(sub.Types, hosting.EventNewSitesChanged) {
		t.Errorf("it hears of %v", sub.Types)
	}
	wildcards := func() []string {
		t.Helper()
		if err := sub.Handle(bg, jobs.Event{Type: hosting.EventNewSitesChanged}); err != nil {
			t.Fatal(err)
		}
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: edge, Kind: Kind, ObjectID: edge})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return o.GetEdge().GetWildcards()
	}
	if got := wildcards(); !slices.Equal(got, []string{"*.sites.example.com"}) {
		t.Errorf("the edge gets %v", got)
	}
	exec(`UPDATE new_sites SET leads_here = false`)
	if got := wildcards(); len(got) != 0 {
		t.Errorf("once it leads elsewhere, the edge gets %v", got)
	}
}
