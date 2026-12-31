// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/lately/latelytest"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type noEvents struct{}

func (noEvents) Publish(context.Context, pgx.Tx, jobs.Event) error { return nil }

// bed is a control plane with one server, whose agent is made up.
type bed struct {
	t     *testing.T
	st    *store.Store
	s     *Service
	now   time.Time
	node  uuid.UUID
	owner context.Context
	id    uuid.UUID
	// archives are what the server has, by name.
	archives map[string]cpmovetest.Account
	// off is a server that does not answer, forgets one that begins anew, behind one that has
	// not heard of the last changes, and keeps one that is still to remove what nobody wants.
	off, forgets, behind, keeps bool
	// looked and moved are what it was asked for; filled is what came of the last
	// move, nil while it goes on.
	looks  map[string]string
	asked  *agentv1.StartMoveRequest
	result *agentv1.MoveResult
	refuse *agentv1.AgentError
	filled int
	// old is what the made-up old server is like (oldservers_test.go).
	old oldBed
	// both is what the server says of comparisons (compare_test.go).
	both bothBed
	// over is what happens on the old server (switches_test.go).
	over overBed
	// dns is what the internet says of domains, and letters are what was sent, to whom.
	dns      madeUpDNS
	letters  []string
	language string
	noEmails bool
	// uploads are what customers sent, by its ID (bring_test.go).
	uploads map[string][]byte
}

func newBed(t *testing.T) *bed {
	t.Helper()
	b := &bed{t: t, st: storetest.New(t), now: time.Now().UTC().Truncate(time.Microsecond), node: uuid.New(), looks: map[string]string{}, archives: map[string]cpmovetest.Account{}, uploads: map[string][]byte{}}
	latelytest.Watch(t, b.st)
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	log, clock := slog.New(slog.NewTextHandler(t.Output(), nil)), func() time.Time { return b.now }
	nodeSvc, err := nodes.New(t.Context(), b.st, keyring, nodes.Config{AgentAddress: "localhost:8444", Now: clock}, log)
	if err != nil {
		t.Fatal(err)
	}
	b.dns = madeUpDNS{}
	projects := hosting.New(b.st, nodeSvc, noEvents{}, hosting.Config{Now: clock, Keyring: keyring, Resolver: b.dns, MX: b.dns, Domains: b.dns}, log)
	b.s = New(b.st, Config{
		Keyring: keyring, Ask: b.agent, Projects: projects, Filled: func() { b.filled++ }, Now: clock, PublicURL: "https://panel.host.example", Location: time.UTC,
		Emails: func(context.Context, *db.Queries) (bool, error) { return !b.noEmails, nil },
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
			b.letters = append(b.letters, customer.String()+"\n"+subject+"\n\n"+text)
			return true, nil
		},
		TellStaff: func(_ context.Context, _ pgx.Tx, _ *db.Queries, user uuid.UUID, subject, text string) (bool, error) {
			b.letters = append(b.letters, user.String()+"\n"+subject+"\n\n"+text)
			return true, nil
		},
		Host: func(context.Context, *db.Queries, uuid.UUID) (suspend.Host, error) {
			return suspend.Host{Name: "Blue Host", Email: "help@host.example", Language: b.language}, nil
		},
	}, log)
	if err := b.st.Pool().QueryRow(t.Context(), `INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('owner@example.com', 'Olive Owner', 'h', now()) RETURNING id`).Scan(&b.id); err != nil {
		t.Fatal(err)
	}
	b.owner = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: b.id, Name: "Olive Owner", Role: auth.RoleOwner})
	b.exec(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, agent_version, facts, last_seen_at)
		VALUES ($1, 'main', '{web}', now(), 'x', now() + interval '1 year', '1', '{}', now())`, b.node)
	return b
}

func (b *bed) exec(sql string, args ...any) {
	b.t.Helper()
	if _, err := b.st.Pool().Exec(b.t.Context(), sql, args...); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bed) text(sql string, args ...any) string {
	b.t.Helper()
	var out string
	if err := b.st.Pool().QueryRow(b.t.Context(), sql, args...).Scan(&out); err != nil {
		b.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func zipped(v any) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_ = json.NewEncoder(z).Encode(v)
	_ = z.Close()
	return b.Bytes()
}

func no(code agentv1.AgentError_Code, why string) *agentv1.AgentResponse {
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: code, Message: why}}}
}

// agent answers as a server's agent does.
func (b *bed) agent(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
	if b.off || node != b.node {
		return nil, nodes.ErrOffline
	}
	if resp := b.oldAgent(req); resp != nil {
		return resp, nil
	}
	if resp := b.compareAgent(req); resp != nil {
		return resp, nil
	}
	if resp := b.taskAgent(req); resp != nil {
		return resp, nil
	}
	if resp := b.bringAgent(req); resp != nil {
		return resp, nil
	}
	switch {
	case req.GetListArrivals() != nil:
		out := &agentv1.ListArrivalsResponse{Folder: "/var/lib/innkeeper/agent/arrivals"}
		for name := range b.archives {
			out.Arrivals = append(out.Arrivals, &agentv1.Arrival{Name: name, Bytes: 7})
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListArrivals{ListArrivals: out}}, nil
	case req.GetDeleteArrival() != nil:
		delete(b.archives, req.GetDeleteArrival().GetName())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}, nil
	case req.GetStartLook() != nil:
		q := req.GetStartLook()
		if _, ok := b.archives[q.GetName()]; !ok {
			return no(agentv1.AgentError_CODE_NOT_FOUND, q.GetName()+" is not in the folder"), nil
		}
		b.looks[q.GetId()] = q.GetName()
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartLook{StartLook: &agentv1.StartLookResponse{}}}, nil
	case req.GetReadLook() != nil:
		name, ok := b.looks[req.GetReadLook().GetId()]
		if !ok || b.forgets {
			b.forgets, b.looks = false, map[string]string{}
			return no(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this look"), nil
		}
		out := &agentv1.ReadLookResponse{Done: true, Bytes: 7}
		if name == "broken.tar" {
			out.Problem = "not a cPanel account archive"
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadLook{ReadLook: out}}, nil
		}
		var f bytes.Buffer
		if err := b.archives[name].Write(&f, "x", false); err != nil {
			b.t.Fatal(err)
		}
		a, err := cpmove.Stream(&f)
		if err != nil {
			b.t.Fatal(err)
		}
		m, c, err := a.ReadAll(cpmove.Limits{})
		if err != nil {
			b.t.Fatal(err)
		}
		if req.GetReadLook().GetContents() {
			out.Contents = zipped(c)
		} else {
			out.Manifest = zipped(m)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadLook{ReadLook: out}}, nil
	case req.GetStartMove() != nil:
		if b.refuse != nil {
			return no(b.refuse.GetCode(), b.refuse.GetMessage()), nil
		}
		b.asked = req.GetStartMove()
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartMove{StartMove: &agentv1.StartMoveResponse{}}}, nil
	case req.GetReadMove() != nil:
		if b.asked.GetId() != req.GetReadMove().GetId() || b.asked.GetAccount() != req.GetReadMove().GetAccount() {
			return no(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this move"), nil
		}
		out := &agentv1.ReadMoveResponse{Result: b.result}
		if b.result == nil {
			out.At, out.BytesRead, out.Bytes = "files", 3, 7
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadMove{ReadMove: out}}, nil
	}
	return no(agentv1.AgentError_CODE_UNSUPPORTED, "unknown"), nil
}

func (b *bed) step() {
	b.t.Helper()
	if !b.behind {
		b.exec(`UPDATE nodes SET acked_revision = desired_revision`)
	}
	if !b.behind && !b.keeps {
		for _, table := range []string{"databases", "database_users", "processes"} {
			b.exec(`UPDATE ` + table + ` SET deleted_at = now() WHERE removed_at IS NOT NULL AND deleted_at IS NULL`)
		}
	}
	if _, err := b.s.step(b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bed) look(name string) *movesv1.Move {
	b.t.Helper()
	res, err := b.s.LookIntoArchive(b.owner, &movesv1.LookIntoArchiveRequest{NodeId: b.node.String(), Archive: name})
	if err != nil {
		b.t.Fatal(err)
	}
	b.step()
	b.step()
	return b.get(res.GetMove().GetId(), nil).GetMove()
}

func (b *bed) get(id string, c *movesv1.MoveChoices) *movesv1.GetMoveResponse {
	b.t.Helper()
	res, err := b.s.GetMove(b.owner, &movesv1.GetMoveRequest{Id: id, Choices: c})
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

func lines(r *movesv1.GetMoveResponse) string {
	var b strings.Builder
	for _, l := range r.GetLines() {
		b.WriteString(l.GetWord().String() + " " + l.GetName() + ": " + l.GetText() + "\n")
	}
	return b.String()
}

func anna() cpmovetest.Account {
	return cpmovetest.Account{
		User: "anna", Domain: "example.com", Addons: []string{"example.net"}, Subs: []string{"shop"}, PHP: "ea-php82", Home: "/home2/anna", MySQL8: true,
		Contact: "anna@example.org", Plan: "small", Owner: "root", Since: time.Unix(1600000000, 0), Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 2}},
		Databases: []cpmovetest.Database{{Name: "shop", Password: "secret", Rows: 3}, {Name: "Old-1", Password: "nowhere", Rows: 1}},
		Jobs:      []string{"*/5 * * * * php /home2/anna/cron.php"}, FTP: []string{"web"},
	}
}

func TestMove(t *testing.T) {
	b := newBed(t)
	b.archives["cpmove-anna.tar.gz"] = anna()
	res, err := b.s.ListMoves(b.owner, &movesv1.ListMovesRequest{})
	if err != nil || len(res.GetFolders()) != 1 || res.GetFolders()[0].GetArchives()[0].GetName() != "cpmove-anna.tar.gz" || len(res.GetMoves()) != 0 {
		t.Fatalf("%v, %v", res, err)
	}
	m := b.look("cpmove-anna.tar.gz")
	if m.GetState() != movesv1.MoveState_MOVE_STATE_LOOKED || m.GetAccountName() != "anna" || m.GetDomain() != "example.com" {
		t.Fatalf("%v", m)
	}
	list := b.get(m.GetId(), nil)
	if list.GetUndecided() || list.GetChoices().GetProjectName() != "anna" || !strings.Contains(lines(list), "MOVE_WORD_COMES example.com: In public_html, with PHP 8.2.") {
		t.Errorf("undecided %v\n%s", list.GetUndecided(), lines(list))
	}
	// What is secret is sealed.
	if raw := b.text(`SELECT encode(contents_sealed, 'escape') FROM moves`); strings.Contains(raw, "cron.php") || strings.Contains(raw, "caching") {
		t.Error("the crontab or a hash is in the database as it is")
	}

	started, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId(), Choices: &movesv1.MoveChoices{TimeZone: "Europe/Paris"}})
	if err != nil {
		t.Fatal(err)
	}
	m = started.GetMove()
	if m.GetState() != movesv1.MoveState_MOVE_STATE_MOVING || m.GetProjectName() != "anna" {
		t.Fatalf("%v", m)
	}
	// The project is there with all that it has, and held.
	if got := b.text(`SELECT held || ' ' || old_home FROM hosting_accounts WHERE name = 'anna'`); got != "true /home2/anna" {
		t.Errorf("the project: %s", got)
	}
	if got := b.text(`SELECT string_agg(s.name || ' ' || s.folder || ' ' || s.php_version || ' ' || (s.lock_sha256 IS NOT NULL), ', ' ORDER BY s.name) FROM sites s`); got !=
		"example-com public_html 8.2 true, example-net example.net 8.2 true, shop-example-com public_html/shop 8.2 true" {
		t.Errorf("sites: %s", got)
	}
	if got := b.text(`SELECT string_agg(name || coalesce('>' || redirect_to, ''), ' ' ORDER BY name) FROM site_domains`); got != "example.com example.net shop.example.com www.example.com www.example.net www.shop.example.com" {
		t.Errorf("domains: %s", got)
	}
	if got := b.text(`SELECT string_agg(name || ' ' || schedule || ' ' || time_zone || ' ' || stopped, ', ') FROM processes`); got != "cron */5 * * * * Europe/Paris true" {
		t.Errorf("jobs: %s", got)
	}
	if got := b.text(`SELECT string_agg(name, ' ' ORDER BY name COLLATE "C") FROM databases`); got != "anna_Old-1 anna_shop" {
		t.Errorf("databases: %s", got)
	}
	if got := b.text(`SELECT string_agg(login || ' /' || folder || ' ' || read_only || ' ' || left(hash, 3), ', ' ORDER BY login COLLATE "C") FROM ftp_accounts`); got != "anna / false $6$, web@example.com /public_html/web false $6$" {
		t.Errorf("FTP accounts: %s", got)
	}

	// The server hears of it once it answers.
	b.off = true
	b.step()
	b.off = false
	b.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY, Message: "the server does not know the project yet"}
	b.step()
	if got := b.get(m.GetId(), nil).GetMove(); got.GetState() != movesv1.MoveState_MOVE_STATE_MOVING || got.GetAt() != "waiting" {
		t.Errorf("%v", got)
	}
	b.refuse = nil
	b.step()
	q := b.asked
	if q.GetAccount() != "anna" || q.GetName() != "cpmove-anna.tar.gz" || q.GetOldHome() != "/home2/anna" || len(q.GetDatabases()) != 2 || len(q.GetPasswords()) != 2 || len(q.GetCertificates()) != 2 || q.GetBytes() == 0 || len(q.GetNames()) != 0 {
		t.Errorf("the server was asked for %v", q)
	}
	b.step()
	if got := b.get(m.GetId(), nil).GetMove(); got.GetAt() != "files" || got.GetBytesRead() != 3 || got.GetBytes() != 7 {
		t.Errorf("%v", got)
	}
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	b.result = &agentv1.MoveResult{
		Files: 12, Folders: 3, Bytes: 4000, Rewritten: 1, Left: []*agentv1.MoveLeft{{Reason: "It is cPanel's own.", Count: 2, Examples: []string{"logs"}}},
		Databases:    []*agentv1.MovedDatabase{{Engine: "mariadb", Name: "anna_shop", ExpectedTables: 1, Tables: 1}},
		Passwords:    []*agentv1.MovedPassword{{User: "anna_shop", Verifier: verifier, Files: []string{"public_html/config.php"}}, {User: "anna_Old-1", Files: []string{"x.php"}}},
		Certificates: []*agentv1.MovedCertificate{{Domain: "example.com"}, {Domain: "example.net", Problem: "x"}},
	}
	b.step()
	done := b.get(m.GetId(), nil)
	if done.GetMove().GetState() != movesv1.MoveState_MOVE_STATE_MOVED || b.filled != 1 || !strings.Contains(lines(done), "example.com") || done.GetChoices().GetTimeZone() != "Europe/Paris" {
		t.Fatalf("%v", done)
	}
	r := done.GetReport()
	if r.GetFiles() != 12 || len(r.GetUsers()) != 2 || !r.GetUsers()[0].GetFound() || r.GetUsers()[1].GetFound() || len(r.GetCertificates()) != 1 || len(r.GetDatabases()) != 1 {
		t.Errorf("the report: %v", r)
	}
	if strings.Contains(done.String(), verifier) {
		t.Error("the report has a password's hash")
	}
	if got := b.text(`SELECT verifier FROM database_users WHERE name = 'anna_shop'`); got != verifier {
		t.Errorf("anna_shop has %s", got)
	}
	if got := b.text(`SELECT held || ' ' || (SELECT count(*) FROM sites WHERE lock_sha256 IS NULL) || ' ' || (SELECT count(*) FROM processes WHERE NOT stopped) FROM hosting_accounts`); got != "false 0 0" {
		t.Errorf("held, open sites, running jobs: %s", got)
	}
	if got := b.text(`SELECT (contents_sealed IS NULL AND order_sealed IS NULL)::text FROM moves`); got != "true" {
		t.Error("the secrets of the archive are still there")
	}

	// Live. One site was opened before, and one job removed.
	b.exec(`UPDATE sites SET lock_sha256 = NULL, lock_key_sealed = NULL WHERE name = 'example-net'`)
	live, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: m.GetId()})
	if err != nil || live.GetMove().GetState() != movesv1.MoveState_MOVE_STATE_LIVE || live.GetMove().GetLiveAt() == nil {
		t.Fatalf("%v, %v", live, err)
	}
	if got := b.text(`SELECT (SELECT count(*) FROM sites WHERE lock_sha256 IS NOT NULL) || ' ' || (SELECT count(*) FROM processes WHERE stopped)`); got != "0 0" {
		t.Errorf("closed sites, stopped jobs: %s", got)
	}
	for _, do := range []func() error{
		func() error { _, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: m.GetId()}); return err },
		func() error { _, err := b.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: m.GetId()}); return err },
		func() error { _, err := b.s.TryAgain(b.owner, &movesv1.TryAgainRequest{Id: m.GetId()}); return err },
		func() error { _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); return err },
	} {
		if err := do(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("a move that is live: %v", err)
		}
	}
	if got := b.text(`SELECT string_agg(action, ' ' ORDER BY action) FROM audit_events WHERE action LIKE 'moves.%'`); got != "moves.archive_looked_into moves.started moves.went_live" {
		t.Errorf("the audit log has %s", got)
	}
}

// TestMoveMail makes the mailboxes of an account, with the passwords they had, and has
// the server fill them.
// TestNewNames: a project with another name has databases with other names, and the server
// changes that in the settings of the sites.
func TestNewNames(t *testing.T) {
	b := newBed(t)
	b.archives["cpmove-anna.tar.gz"] = anna()
	m := b.look("cpmove-anna.tar.gz")
	c := &movesv1.MoveChoices{ProjectName: "bakery"}
	if list := lines(b.get(m.GetId(), c)); !strings.Contains(list, "anna_shop: It is bakery_shop here, and the settings of its site are changed to that.") {
		t.Errorf("%s", list)
	}
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId(), Choices: c}); err != nil {
		t.Fatal(err)
	}
	b.step()
	var asked []string
	for _, n := range b.asked.GetNames() {
		asked = append(asked, fmt.Sprintf("%s>%s %t", n.GetFrom(), n.GetTo(), n.GetUser()))
	}
	if slices.Sort(asked); !slices.Equal(asked, []string{"anna_Old-1>bakery_Old-1 false", "anna_Old-1>bakery_Old-1 true", "anna_shop>bakery_shop false", "anna_shop>bakery_shop true"}) {
		t.Errorf("%q", asked)
	}
	b.step()
	b.result = &agentv1.MoveResult{Files: 1, Names: []*agentv1.MovedName{{From: "anna_shop", Count: 7, Files: []string{"public_html/config.php"}}}}
	b.step()
	var names []string
	for _, n := range b.get(m.GetId(), nil).GetReport().GetNames() {
		names = append(names, fmt.Sprint(n.GetFrom(), ">", n.GetTo(), " ", n.GetCount(), n.GetFiles()))
	}
	if slices.Sort(names); !slices.Equal(names, []string{"anna_Old-1>bakery_Old-1 0 []", "anna_shop>bakery_shop 7 [public_html/config.php]"}) {
		t.Errorf("the report: %q", names)
	}
}

func TestMoveMail(t *testing.T) {
	b := newBed(t)
	b.exec(`UPDATE nodes SET roles = '{web,mail-mx,mail-store,mail-out}', facts = '{"hostname":"host1.host.example"}'`)
	a := anna()
	a.Forwards = map[string]string{"*": "anna", "info@example.com": "anna@example.org", "sales@example.com": "info@example.com"}
	a.Files = map[string]string{"homedir/mail/cur/1.a": "x", "homedir/.autorespond/info@example.com": "Subject: Away\n\nBack in June\n"}
	b.archives["cpmove-anna.tar.gz"] = a
	m := b.look("cpmove-anna.tar.gz")
	if got := lines(b.get(m.GetId(), nil)); !strings.Contains(got, "MOVE_WORD_COMES info@example.com: 3 messages, with its password.") {
		t.Errorf("the list:\n%s", got)
	}
	if raw := b.text(`SELECT encode(contents_sealed, 'escape') || manifest::text FROM moves`); strings.Contains(raw, "inkpflaume") || strings.Contains(raw, "PRIVATE KEY") || strings.Contains(raw, "Back in June") {
		t.Error("a hash, a key or what somebody wrote is in the database as it is")
	}
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	if got := b.text(`SELECT d.name || ' ' || d.selector || ' ' || (d.public_key LIKE 'v=DKIM1; k=rsa; p=MII%') || ' ' || d.rest FROM mail_domains d`); got != "example.com default true anna@example.com" {
		t.Errorf("the domain: %s", got)
	}
	if got := b.text(`SELECT string_agg(b.name || ' ' || b.size_bytes || ' ' || coalesce(p.name || ' ' || left(p.hash, 21), 'no password'), ', ' ORDER BY b.name) FROM mailboxes b LEFT JOIN mail_passwords p ON p.mailbox_id = b.id`); got !=
		"anna 1073741824 no password, info 1073741824 From the old server {CRYPT}$6$inkpflaume$" {
		t.Errorf("mailboxes: %s", got)
	}
	if got := b.text(`SELECT string_agg(name || ' to ' || array_to_string(leads_to, ' '), ', ' ORDER BY name) FROM mail_addresses`); got != "info to anna@example.org, sales to info@example.com" {
		t.Errorf("addresses: %s", got)
	}
	if got := b.text(`SELECT string_agg(action || ' ' || (details->>'address'), ', ' ORDER BY id) FROM audit_events WHERE details ? 'address'`); got !=
		"mail.mailbox_created info@example.com, mail.mailbox_created anna@example.com, mail.address_saved info@example.com, mail.address_saved sales@example.com" {
		t.Errorf("the audit log: %s", got)
	}

	b.step()
	q := b.asked.GetMailboxes()
	if len(q) != 2 || q[0].GetName() != "example.com/info" || q[0].GetAddress() != "info@example.com" || !strings.Contains(q[0].GetRules(), "Back in June") || q[1].GetName() != "." || q[1].GetTo() != b.text(`SELECT id::text FROM mailboxes WHERE name = 'anna'`) {
		t.Errorf("the server was asked for %v", q)
	}
	b.result = &agentv1.MoveResult{Mailboxes: []*agentv1.MovedMailbox{{Address: "info@example.com", Messages: 3, Bytes: 500}, {Address: "anna@example.com", Problem: "x"}}}
	b.step()
	r := b.get(m.GetId(), nil).GetReport().GetMailboxes()
	if len(r) != 2 || r[0].GetMessages() != 3 || r[0].GetBytes() != 500 || r[1].GetProblem() != "x" {
		t.Errorf("the report: %v", r)
	}

	// The mail of a domain can be here once.
	b.archives["cpmove-again.tar.gz"] = func() cpmovetest.Account {
		x := anna()
		x.User, x.Databases = "again", nil
		return x
	}()
	m = b.look("cpmove-again.tar.gz")
	if got := b.get(m.GetId(), nil); !got.GetUndecided() || strings.Count(lines(got), "MOVE_WORD_DECIDE example.com: ") != 2 {
		t.Errorf("the second list:\n%s", lines(got))
	}
}

func TestMoveFails(t *testing.T) {
	b := newBed(t)
	b.archives["a.tar"] = anna()
	m := b.look("a.tar")
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.LookIntoArchive(b.owner, &movesv1.LookIntoArchiveRequest{NodeId: b.node.String(), Archive: "a.tar"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a look while it is moved: %v", err)
	}
	if _, err := b.s.DeleteArchive(b.owner, &movesv1.DeleteArchiveRequest{NodeId: b.node.String(), Archive: "a.tar"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("an archive went while it is moved: %v", err)
	}
	b.step()
	b.result = &agentv1.MoveResult{Problem: "The disk is full."}
	b.step()
	got := b.get(m.GetId(), nil).GetMove()
	if got.GetState() != movesv1.MoveState_MOVE_STATE_FAILED || got.GetProblem() != "The disk is full." || b.text(`SELECT held::text FROM hosting_accounts`) != "true" || b.filled != 0 {
		t.Fatalf("%v", got)
	}
	if _, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: m.GetId()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a project went live without its data: %v", err)
	}
	before := b.asked.GetId()
	if _, err := b.s.TryAgain(b.owner, &movesv1.TryAgainRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	b.result = &agentv1.MoveResult{Files: 1}
	b.step()
	b.step()
	if got := b.get(m.GetId(), nil).GetMove(); got.GetState() != movesv1.MoveState_MOVE_STATE_MOVED || got.GetProblem() != "" || b.asked.GetId() == before {
		t.Fatalf("%v", got)
	}
	// Given up, the project goes, and the archive can be looked into again.
	if _, err := b.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	if got := b.get(m.GetId(), nil).GetMove(); got.GetState() != movesv1.MoveState_MOVE_STATE_GIVEN_UP || !got.GetProjectRemoved() {
		t.Errorf("%v", got)
	}
	m = b.look("a.tar")
	if list := b.get(m.GetId(), nil); !list.GetUndecided() || !strings.Contains(lines(list), "There is a project of this name already") {
		t.Errorf("until the server removed it, its name is taken:\n%s", lines(list))
	}
	if list := b.get(m.GetId(), &movesv1.MoveChoices{ProjectName: "anna2"}); list.GetUndecided() || !strings.Contains(lines(list), "It is anna2_shop here") {
		t.Errorf("with another name:\n%s", lines(list))
	}
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("it began although something is undecided: %v", err)
	}
	if _, err := b.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.GetMove(b.owner, &movesv1.GetMoveRequest{Id: m.GetId()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a look that was forgotten: %v", err)
	}
	if _, err := b.s.DeleteArchive(b.owner, &movesv1.DeleteArchiveRequest{NodeId: b.node.String(), Archive: "a.tar"}); err != nil || len(b.archives) != 0 {
		t.Errorf("delete an archive: %v", err)
	}
}

func TestLooks(t *testing.T) {
	b := newBed(t)
	b.archives["broken.tar"], b.archives["a.tar"] = cpmovetest.Account{}, anna()
	if m := b.look("broken.tar"); m.GetState() != movesv1.MoveState_MOVE_STATE_UNUSABLE || m.GetProblem() != "Not a cPanel account archive." {
		t.Errorf("%v", m)
	}
	if m := b.look("gone.tar"); m.GetState() != movesv1.MoveState_MOVE_STATE_UNUSABLE || !strings.Contains(m.GetProblem(), "is not in the folder") {
		t.Errorf("%v", m)
	}
	// The agent begins anew in between.
	res, err := b.s.LookIntoArchive(b.owner, &movesv1.LookIntoArchiveRequest{NodeId: b.node.String(), Archive: "a.tar"})
	if err != nil {
		t.Fatal(err)
	}
	b.step()
	b.forgets = true
	for range 3 {
		b.step()
	}
	if m := b.get(res.GetMove().GetId(), nil).GetMove(); m.GetState() != movesv1.MoveState_MOVE_STATE_LOOKED {
		t.Errorf("%v", m)
	}
	// Another look takes its place.
	b.look("a.tar")
	if n := b.text(`SELECT count(*)::text FROM moves WHERE arrival = 'a.tar'`); n != "1" {
		t.Errorf("%s looks", n)
	}
	// A server that never answers.
	b.off = true
	res, err = b.s.LookIntoArchive(b.owner, &movesv1.LookIntoArchiveRequest{NodeId: b.node.String(), Archive: "a.tar"})
	if err != nil {
		t.Fatal(err)
	}
	b.step()
	b.now = b.now.Add(25 * time.Hour)
	b.step()
	if m := b.get(res.GetMove().GetId(), nil).GetMove(); m.GetState() != movesv1.MoveState_MOVE_STATE_UNUSABLE {
		t.Errorf("%v", m)
	}
	if l, err := b.s.ListMoves(b.owner, &movesv1.ListMovesRequest{}); err != nil || l.GetFolders()[0].GetProblem() != "The server is not connected." {
		t.Errorf("%v, %v", l, err)
	}
	for _, req := range []*movesv1.LookIntoArchiveRequest{{NodeId: b.node.String()}, {NodeId: "x", Archive: "a"}, {NodeId: uuid.NewString(), Archive: "a"}, {NodeId: b.node.String(), Archive: "../x"}} {
		if _, err := b.s.LookIntoArchive(b.owner, req); err == nil {
			t.Errorf("%v was taken", req)
		}
	}
}

// TestDecisions leaves out what others have, and keeps to a plan.
func TestDecisions(t *testing.T) {
	b := newBed(t)
	b.archives["a.tar"], b.archives["b.tar"] = anna(), cpmovetest.Account{
		User: "bobby", Domain: "example.net", PHP: "ea-php82", Contact: "b@example.org", Plan: "x", Owner: "root", Subs: []string{"a", "b"},
	}
	m := b.look("b.tar")
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	m = b.look("a.tar")
	list := b.get(m.GetId(), nil)
	if !list.GetUndecided() || !strings.Contains(lines(list), "MOVE_WORD_DECIDE example.net: The project bobby has it. Leave it out, or take it from there first.") {
		t.Errorf("%s", lines(list))
	}
	chose := &movesv1.MoveChoices{LeaveOut: []string{"example.net"}}
	if list = b.get(m.GetId(), chose); list.GetUndecided() {
		t.Errorf("%s", lines(list))
	}
	var small uuid.UUID
	if err := b.st.Pool().QueryRow(t.Context(), `INSERT INTO plans (name, created_at, updated_at) VALUES ('Small', now(), now()) RETURNING id`).Scan(&small); err != nil {
		t.Fatal(err)
	}
	b.exec(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'cpu', 100), ($1, 'memory', 1073741824), ($1, 'processes', 100), ($1, 'sites', 1), ($1, 'domains', 5), ($1, 'jobs', 0)`, small)
	chose.PlanId = small.String()
	if list = b.get(m.GetId(), chose); !list.GetUndecided() || !strings.Contains(lines(list), "The plan has room for 1 site, and the account has 2") || !strings.Contains(lines(list), "0 scheduled jobs") {
		t.Errorf("%s", lines(list))
	}
	b.exec(`UPDATE plan_limits SET most = 10 WHERE kind IN ('sites', 'jobs')`)
	b.exec(`UPDATE plan_limits SET most = 2 WHERE kind = 'domains'`) // www names are none of their own
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId(), Choices: chose}); err != nil {
		t.Fatal(err)
	}
	if got := b.text(`SELECT string_agg(s.name, ' ' ORDER BY s.name) FROM sites s JOIN hosting_accounts a ON a.id = s.account_id WHERE a.name = 'anna'`); got != "example-com shop-example-com" {
		t.Errorf("sites: %s", got)
	}
	for _, c := range []*movesv1.MoveChoices{{TimeZone: "Mars/Base"}, {PlanId: "x"}, {CustomerId: "x"}, {LeaveOut: slices.Repeat([]string{"a"}, 20000)}} {
		if _, err := choices(c); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%.80v: %v", c, err)
		}
	}
}

func TestSuspended(t *testing.T) {
	b := newBed(t)
	a := anna()
	a.Suspended = true
	b.archives["a.tar"] = a
	m := b.look("a.tar")
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	if got := b.text(`SELECT (suspended_at IS NOT NULL)::text FROM hosting_accounts`); got != "true" {
		t.Error("the project is not suspended")
	}
}
