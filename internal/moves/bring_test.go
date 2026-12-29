// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/netip"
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
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// bringAgent answers for archives that customers uploaded. Any other request is nil.
func (b *bed) bringAgent(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	switch {
	case req.GetUploadArchive() != nil:
		q := req.GetUploadArchive()
		if at := uint64(len(b.uploads[q.GetId()])); len(q.GetData()) > 0 && q.GetOffset() == at {
			b.uploads[q.GetId()] = append(b.uploads[q.GetId()], q.GetData()...)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_UploadArchive{UploadArchive: &agentv1.UploadArchiveResponse{Have: uint64(len(b.uploads[q.GetId()]))}}}
	case req.GetDeleteArrival().GetUploaded() != "":
		delete(b.uploads, req.GetDeleteArrival().GetUploaded())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}
	case req.GetStartLook().GetUploaded() != "":
		b.looks[req.GetStartLook().GetId()] = "uploaded " + req.GetStartLook().GetUploaded()
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartLook{StartLook: &agentv1.StartLookResponse{}}}
	case req.GetReadLook() != nil:
		id, ok := strings.CutPrefix(b.looks[req.GetReadLook().GetId()], "uploaded ")
		if !ok {
			return nil
		}
		out := &agentv1.ReadLookResponse{Done: true, Bytes: 7}
		m, c, err := func() (*cpmove.Manifest, *cpmove.Contents, error) {
			a, err := cpmove.Stream(bytes.NewReader(b.uploads[id]))
			if err != nil {
				return nil, nil, err
			}
			return a.ReadAll(cpmove.Limits{})
		}()
		switch {
		case err != nil:
			out.Problem = err.Error()
		case req.GetReadLook().GetContents():
			out.Contents = zipped(c)
		default:
			out.Manifest = zipped(m)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadLook{ReadLook: out}}
	}
	return nil
}

// bringBed is a customer, Tina, with a project from an order.
type bringBed struct {
	*bed
	s        bringing
	tina     context.Context
	customer uuid.UUID
	plan     uuid.UUID
	project  string
	upload   string
	file     []byte
}

func newBringBed(t *testing.T) *bringBed {
	t.Helper()
	b := &bringBed{bed: newBed(t)}
	b.s = bringing{Service: b.bed.s, seen: &seenDomains{}}
	b.customer = uuid.MustParse(b.text(`INSERT INTO organizations (name, kind, created_at) VALUES ('Tina', 'customer', now()) RETURNING id::text`))
	id := uuid.MustParse(b.text(`INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('tina@example.com', 'Tina', 'h2', now()) RETURNING id::text`))
	b.tina = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, Name: "Tina"})
	b.plan = uuid.MustParse(b.text(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Small', now(), now()) RETURNING id::text`))
	b.dns["example.com"], b.dns["example.net"] = "@ A 198.51.100.7\nwww A 198.51.100.7\nshop A 198.51.100.7", "@ A 198.51.100.7"
	// The usual case: they order with the domain that they bring.
	b.project = b.ordered("example.com")
	b.exec(`UPDATE hosting_accounts SET name = 'bakery'`)
	var f bytes.Buffer
	if err := anna().Write(&f, "backup-12.29.2026_10-00-00_anna", true); err != nil {
		t.Fatal(err)
	}
	b.file = f.Bytes()
	return b
}

// ordered makes a project as an order does.
func (b *bringBed) ordered(domain string) string {
	b.t.Helper()
	var made hosting.MadeSite
	if err := b.st.TxPgx(b.t.Context(), func(tx pgx.Tx, q *db.Queries) (err error) {
		made, err = b.s.cfg.Projects.MakeSold(b.tina, tx, q, hosting.Sold{Customer: b.customer, Plan: b.plan, Domain: domain, By: b.id, IP: netip.MustParseAddr("192.0.2.1")}, b.now)
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
	return made.Project.String()
}

func (b *bringBed) begin(ctx context.Context, name string, file []byte) (uint64, error) {
	sum := sha256.Sum256(file[:min(len(file), 1<<20)])
	res, err := b.s.BeginUpload(ctx, &movesv1.BeginUploadRequest{ProjectId: b.project, Name: name, Size: uint64(len(file)), Beginning: sum[:]})
	if err == nil {
		b.upload = res.GetUploadId()
	}
	return res.GetHave(), err
}

func (b *bringBed) part(at uint64, data []byte) (uint64, error) {
	res, err := b.s.UploadPart(b.tina, &movesv1.UploadPartRequest{ProjectId: b.project, UploadId: b.upload, Offset: at, Data: data})
	return res.GetHave(), err
}

func (b *bringBed) read(c *movesv1.BringChoices) *movesv1.ReadBringingResponse {
	b.t.Helper()
	res, err := b.s.ReadBringing(b.tina, &movesv1.ReadBringingRequest{ProjectId: b.project, Choices: c})
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

// uploaded brings the archive, and has the server look into it.
func (b *bringBed) uploaded() {
	b.t.Helper()
	if _, err := b.begin(b.tina, "backup-12.29.2026_10-00-00_anna.tar.gz", b.file); err != nil {
		b.t.Fatal(err)
	}
	if n, err := b.part(0, b.file); err != nil || n != uint64(len(b.file)) {
		b.t.Fatalf("%d bytes, %v", n, err)
	}
	b.steps(2)
	if got := b.read(nil); got.GetState() != movesv1.BringState_BRING_STATE_LOOKED {
		b.t.Fatalf("%v", got)
	}
}

func (b *bringBed) filled(c *movesv1.BringChoices) {
	b.t.Helper()
	if _, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project, Choices: c}); err != nil {
		b.t.Fatal(err)
	}
	b.steps(1)
	b.result = &agentv1.MoveResult{Files: 12, Names: []*agentv1.MovedName{{From: "anna_shop", Count: 1, Files: []string{"public_html/config.php"}}}}
	b.steps(2)
}

func wantNo(t *testing.T, what string, err error, code connect.Code, says string) {
	t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), says) {
		t.Errorf("%s: %v", what, err)
	}
}

// TestBring: a customer brings their site into the project from their order.
func TestBring(t *testing.T) {
	b := newBringBed(t)
	if got := b.read(nil); got.GetNotPossible() != "" || len(got.GetInTheWay()) != 0 || got.GetMostBytes() != mostBrought || got.GetArchive() != nil || got.GetState() != 0 {
		t.Errorf("before it: %v", got)
	}
	const name = "backup-12.29.2026_10-00-00_anna.tar.gz"
	if have, err := b.begin(b.tina, `C:\fakepath\`+name, b.file); err != nil || have != 0 {
		t.Fatalf("%d, %v", have, err)
	}
	if n, err := b.part(0, b.file[:1000]); err != nil || n != 1000 {
		t.Errorf("%d, %v", n, err)
	}
	if n, err := b.part(500, b.file[500:900]); err != nil || n != 1000 {
		t.Errorf("a part that is there: %d, %v", n, err)
	}
	if a := b.read(nil).GetArchive(); a.GetName() != name || a.GetHave() != 1000 || a.GetSize() != uint64(len(b.file)) || !a.GetDeletedOn().AsTime().Equal(b.now.Add(keptUnused)) || a.GetGoing() {
		t.Errorf("%v", a)
	}
	// Another day, in another browser.
	b.now = b.now.Add(30 * time.Hour)
	if have, err := b.begin(b.tina, name, b.file); err != nil || have != 1000 {
		t.Fatalf("going on: %d, %v", have, err)
	}
	_, err := b.begin(b.tina, name, slices.Concat([]byte("x"), b.file[1:]))
	wantNo(t, "another file of that size", err, connect.CodeFailedPrecondition, "another archive is there")
	b.off = true
	_, err = b.part(1000, b.file[1000:2000])
	wantNo(t, "a server that is off", err, connect.CodeUnavailable, "what is there stays")
	b.off = false
	if n, err := b.part(1000, b.file[1000:]); err != nil || n != uint64(len(b.file)) {
		t.Fatalf("%d, %v", n, err)
	}
	b.steps(2)

	got := b.read(nil)
	list := lines(&movesv1.GetMoveResponse{Lines: got.GetLines()})
	if got.GetState() != movesv1.BringState_BRING_STATE_LOOKED || got.GetUndecided() || got.GetAccountName() != "anna" || got.GetDomain() != "example.com" ||
		!strings.Contains(list, "anna_shop: It is bakery_shop here, and the settings of its site are changed to that.") {
		t.Errorf("%v\n%s", got.GetState(), list)
	}
	b.filled(&movesv1.BringChoices{TimeZone: "Europe/Paris"})
	q := b.asked
	if q.GetUploaded() == "" || q.GetName() != "" || q.GetAccount() != "bakery" || len(q.GetDatabases()) != 2 || len(q.GetNames()) != 4 {
		t.Errorf("the server was asked for %v", q)
	}
	// It is the project that it was, with all that the account has.
	b.is("projects", `SELECT string_agg(name || ' ' || (customer_id IS NOT NULL) || ' ' || held || ' ' || old_home, ', ') FROM hosting_accounts`, "bakery true false /home2/anna")
	b.is("sites", `SELECT string_agg(s.name || ' ' || (s.lock_sha256 IS NOT NULL) || ' ' || (SELECT string_agg(d.name, '+' ORDER BY d.name) FROM site_domains d WHERE d.site_id = s.id), ', ' ORDER BY s.name) FROM sites s WHERE s.removed_at IS NULL`,
		"example-com true example.com+www.example.com, example-net true example.net+www.example.net, shop-example-com true shop.example.com+www.shop.example.com")
	b.is("databases", `SELECT string_agg(name, ' ' ORDER BY name COLLATE "C") FROM databases WHERE removed_at IS NULL`, "bakery_Old-1 bakery_shop")
	b.is("jobs", `SELECT string_agg(name || ' ' || time_zone || ' ' || stopped, ', ') FROM processes WHERE removed_at IS NULL`, "cron Europe/Paris true")
	b.is("whose the domains are", `SELECT string_agg(DISTINCT state, ' ') FROM domain_claims WHERE name LIKE 'example.%'`, "open")
	got = b.read(nil)
	if got.GetState() != movesv1.BringState_BRING_STATE_FILLED || got.GetReport().GetFiles() != 12 || len(got.GetReport().GetNames()) != 2 || got.GetChoices().GetTimeZone() != "Europe/Paris" || len(got.GetInTheWay()) != 0 {
		t.Errorf("%v", got)
	}
	if len(b.letters) != 1 || !strings.HasPrefix(b.letters[0], b.customer.String()+"\nYour site is here: example.com") || !strings.Contains(b.letters[0], "https://panel.host.example/panel/projects/"+b.project+"/bring") {
		t.Errorf("%q", b.letters)
	}
	// Then it is compared with where the domain leads, whatever the archive says.
	b.now = b.now.Add(sitesWait)
	b.steps(1)
	if len(b.both.asked) != 1 || b.both.asked[0].GetOldAddress() != "198.51.100.7" {
		t.Errorf("compared: %v", b.both.asked)
	}

	if _, err := b.s.OpenProject(b.tina, &movesv1.OpenProjectRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	b.is("closed sites and stopped jobs", `SELECT ((SELECT count(*) FROM sites WHERE removed_at IS NULL AND lock_sha256 IS NOT NULL) + (SELECT count(*) FROM processes WHERE stopped))::text`, "0")
	if got = b.read(nil); got.GetState() != movesv1.BringState_BRING_STATE_OPEN || !got.GetArchive().GetDeletedOn().AsTime().Equal(b.now.Add(keptOpen)) {
		t.Errorf("%v", got)
	}
	// It has passwords, and goes by itself.
	b.steps(1)
	if len(b.uploads) != 1 {
		t.Error("the archive is gone already")
	}
	b.now = b.now.Add(keptOpen)
	b.steps(1)
	if got = b.read(nil); len(b.uploads) != 0 || got.GetArchive() != nil || got.GetState() != movesv1.BringState_BRING_STATE_OPEN {
		t.Errorf("%d archives, %v", len(b.uploads), got)
	}
	_, err = b.begin(b.tina, name, b.file)
	wantNo(t, "into a project that has it all", err, connect.CodeFailedPrecondition, "the project has to be empty for that, and has 2 more sites, 2 databases, 2 database users, a process or a job and 2 FTP accounts")
	b.is("the audit log", `SELECT string_agg(action, ' ' ORDER BY id) FROM audit_events WHERE action LIKE 'moves.%'`, "moves.archive_brought moves.started moves.went_live")
}

// TestBroughtDomainsLead: a customer reads what to change in their DNS, wherever that is.
func TestBroughtDomainsLead(t *testing.T) {
	b := newBringBed(t)
	b.mails("control,web")
	b.exec(`UPDATE installation SET answers = answers || '{"identity": {"hostname": "host1.host.example", "publicIpv4": "192.0.2.10"}}'`)
	b.dns["example.com NS"], b.dns["example.net NS"] = "ns1.old.example ns2.old.example", "ns1.else.example"
	b.dns["old.example"] = "ns1 A 198.51.100.7\nns2 A 198.51.100.8"
	b.dns["example.com"] = "@ A 198.51.100.7\nwww A 198.51.100.7\nshop A 203.0.113.9\nmail A 198.51.100.7\n@ MX 0 mail.example.com.\n@ TXT v=spf1 ip4:198.51.100.7 ~all"
	b.dns["example.net"] = "@ A 192.0.2.10"
	list := func(again bool) *movesv1.ListBroughtDomainsResponse {
		t.Helper()
		res, err := b.s.ListBroughtDomains(b.tina, &movesv1.ListBroughtDomainsRequest{ProjectId: b.project, Again: again})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	_, err := b.s.ListBroughtDomains(b.tina, &movesv1.ListBroughtDomainsRequest{ProjectId: b.project})
	wantNo(t, "before anything came", err, connect.CodeNotFound, "nothing was uploaded")
	b.uploaded()
	b.filled(nil)
	says := func(d *movesv1.BroughtDomain) string {
		out := fmt.Sprintf("web %s, mail %v %s, servers %s", d.GetWeb(), d.GetHasMail(), d.GetMail(), d.GetServers())
		for _, r := range d.GetRecords() {
			then, _, _ := strings.Cut(r.GetAfter(), "; k=rsa")
			out += fmt.Sprintf("\n%s %s: %s > %s", r.GetType(), r.GetName(), r.GetBefore(), then)
		}
		return strings.ReplaceAll(out, "DOMAIN_PLACE_", "")
	}
	got := list(false)
	if len(got.GetDomains()) != 2 {
		t.Fatalf("%v", got)
	}
	const key = "\nTXT default._domainkey.example.com:  > v=DKIM1"
	if s := says(got.GetDomains()[0]); s != "web OLD, mail true OLD, servers OLD\nA example.com: 198.51.100.7 > 192.0.2.10\nA www.example.com: 198.51.100.7 > 192.0.2.10"+
		"\nA mail.example.com: 198.51.100.7 > 192.0.2.10\nTXT example.com: v=spf1 ip4:198.51.100.7 ~all > v=spf1 ip4:192.0.2.10 ip4:198.51.100.7 ~all"+key {
		t.Errorf("example.com: %s", s)
	}
	if s := says(got.GetDomains()[1]); s != "web HERE, mail false UNSPECIFIED, servers ELSE" {
		t.Errorf("example.net: %s", s)
	}
	// Somebody changes it, and does not wait for ten minutes.
	b.dns["example.com"] = "@ A 192.0.2.10"
	if again := list(true); again != got {
		t.Error("the DNS is asked again within a minute")
	}
	b.now = b.now.Add(2 * time.Minute)
	if s := list(false); s != got {
		t.Error("the DNS is asked again although nobody wanted that")
	}
	if s := says(list(true).GetDomains()[0]); s != "web HERE, mail true HERE, servers ELSE"+key {
		t.Errorf("afterwards: %s", s)
	}
}

// TestGiveUpBringing: whoever gives it up has an empty project again, as it was.
func TestGiveUpBringing(t *testing.T) {
	b := newBringBed(t)
	giveUp := func() {
		t.Helper()
		if _, err := b.s.GiveUpBringing(b.tina, &movesv1.GiveUpBringingRequest{ProjectId: b.project}); err != nil {
			t.Fatal(err)
		}
	}
	const siteAsItWas = `SELECT string_agg(s.name || ' ' || s.kind || ' ' || (SELECT string_agg(d.name, '+' ORDER BY d.name) FROM site_domains d WHERE d.site_id = s.id), ', ') FROM sites s WHERE s.removed_at IS NULL`
	before := b.text(siteAsItWas)
	// Half of an upload, and one that was only looked into.
	if _, err := b.begin(b.tina, "a.tar.gz", b.file); err != nil {
		t.Fatal(err)
	}
	if _, err := b.part(0, b.file[:10]); err != nil {
		t.Fatal(err)
	}
	giveUp()
	b.steps(1)
	if got := b.read(nil); len(b.uploads) != 0 || got.GetArchive() != nil {
		t.Errorf("%d archives, %v", len(b.uploads), got)
	}
	b.uploaded()
	giveUp()
	b.steps(1)
	if got := b.read(nil); len(b.uploads) != 0 || got.GetArchive() != nil || got.GetState() != 0 {
		t.Errorf("%d archives, %v", len(b.uploads), got)
	}
	b.is("the site", siteAsItWas, before)

	// One that filled the project.
	b.uploaded()
	b.filled(nil)
	b.exec(`INSERT INTO ssh_keys (account_id, name, type, public_key, fingerprint, created_at) SELECT id, 'before', 'ssh-ed25519', '\x01', 'f', now() - interval '1 day' FROM hosting_accounts`)
	b.asked, b.result, b.keeps = nil, nil, true
	giveUp()
	giveUp() // twice is once
	b.is("what is left at once", `SELECT ((SELECT count(*) FROM sites WHERE removed_at IS NULL) + (SELECT count(*) FROM databases WHERE removed_at IS NULL) + (SELECT count(*) FROM database_users WHERE removed_at IS NULL)
		+ (SELECT count(*) FROM processes WHERE removed_at IS NULL) + (SELECT count(*) FROM mail_domains WHERE removed_at IS NULL) + (SELECT count(*) FROM ftp_accounts))::text`, "0")
	b.is("held", `SELECT held::text FROM hosting_accounts`, "true")
	b.steps(1)
	if got := b.read(nil).GetState(); got != movesv1.BringState_BRING_STATE_EMPTYING || !b.asked.GetNothing() || b.asked.GetUploaded() != "" {
		t.Errorf("%v, and the server was asked for %v", got, b.asked)
	}
	// It is not done before the names of the databases are free again.
	b.result = &agentv1.MoveResult{}
	b.steps(2)
	if got := b.read(nil).GetState(); got != movesv1.BringState_BRING_STATE_EMPTYING {
		t.Errorf("%v, and the server still has the databases", got)
	}
	b.keeps = false
	b.steps(2)
	b.is("the site afterwards", siteAsItWas, before)
	b.is("held afterwards", `SELECT held::text FROM hosting_accounts`, "false")
	b.is("keys", `SELECT string_agg(name, ' ') FROM ssh_keys`, "before")
	if got := b.read(nil); got.GetState() != 0 || got.GetArchive() != nil || len(got.GetInTheWay()) != 0 || len(b.uploads) != 0 {
		t.Errorf("%v", got)
	}
	// Whoever tries again at once: with what the server knew before, it would fill the databases
	// of the first try, which are about to go.
	b.behind, b.asked, b.result = true, nil, nil
	b.uploaded()
	if _, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	b.steps(2)
	if got := b.read(nil); b.asked != nil || got.GetState() != movesv1.BringState_BRING_STATE_FILLING || got.GetAt() != "waiting" {
		t.Errorf("%v, and the server was asked for %v", got, b.asked)
	}
	if got := b.read(nil).GetRefused(); len(got) > 0 && got[0].GetPart() == movesv1.MovePart_MOVE_PART_DATABASES {
		t.Errorf("it comes without %v", got)
	}
	b.behind = false
	b.steps(1)
	if b.asked.GetUploaded() == "" {
		t.Errorf("the server was asked for %v", b.asked)
	}
	b.result = &agentv1.MoveResult{}
	b.steps(1)
	b.asked, b.result = nil, nil
	giveUp()
	b.steps(1)
	b.result = &agentv1.MoveResult{}
	b.steps(2)

	// A project without any site gets none afterwards.
	b.now = b.now.Add(25 * time.Hour) // five archives are the most for a day
	b.exec(`UPDATE sites SET removed_at = now() WHERE removed_at IS NULL`)
	b.exec(`DELETE FROM site_domains`)
	b.result = nil
	b.uploaded()
	b.filled(nil)
	b.asked, b.result = nil, nil
	giveUp()
	b.steps(1)
	b.result = &agentv1.MoveResult{}
	b.steps(2)
	b.is("sites of a project that had none", `SELECT count(*)::text FROM sites WHERE removed_at IS NULL`, "0")
	// So it can begin anew.
	b.result = nil
	b.uploaded()
	b.filled(nil)
	if _, err := b.s.OpenProject(b.tina, &movesv1.OpenProjectRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	// What is open stays. Only the archive goes.
	giveUp()
	b.steps(1)
	b.is("sites", `SELECT count(*)::text FROM sites WHERE removed_at IS NULL`, "3")
	if got := b.read(nil); got.GetState() != movesv1.BringState_BRING_STATE_OPEN || got.GetArchive() != nil {
		t.Errorf("%v", got)
	}
}

// TestBringingFails: it breaks off, and can be tried again.
func TestBringingFails(t *testing.T) {
	b := newBringBed(t)
	b.language = "de"
	b.uploaded()
	if _, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	b.steps(1)
	b.result = &agentv1.MoveResult{Problem: "The disk is full."}
	b.steps(1)
	got := b.read(nil)
	if got.GetState() != movesv1.BringState_BRING_STATE_FAILED || got.GetProblem() != "The disk is full." || got.GetArchive().GetDeletedOn() == nil {
		t.Errorf("%v", got)
	}
	if len(b.letters) != 1 || !strings.Contains(b.letters[0], "ist abgebrochen: example.com") || !strings.Contains(b.letters[0], "The disk is full.") {
		t.Errorf("%q", b.letters)
	}
	if _, err := b.s.OpenProject(b.tina, &movesv1.OpenProjectRequest{ProjectId: b.project}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("opened: %v", err)
	}
	b.result = nil
	if _, err := b.s.FillAgain(b.tina, &movesv1.FillAgainRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	if got := b.read(nil); got.GetState() != movesv1.BringState_BRING_STATE_FILLING || got.GetArchive().GetDeletedOn() != nil {
		t.Errorf("%v", got)
	}
	b.steps(1)
	b.result = &agentv1.MoveResult{Files: 1}
	b.steps(1)
	if got := b.read(nil).GetState(); got != movesv1.BringState_BRING_STATE_FILLED {
		t.Errorf("%v", got)
	}

	// What is no archive is said, and nothing is filled from it.
	b = newBringBed(t)
	b.file = []byte("PK\x03\x04 a zip file with another name")
	if _, err := b.begin(b.tina, "site.tar.gz", b.file); err != nil {
		t.Fatal(err)
	}
	if _, err := b.part(0, b.file); err != nil {
		t.Fatal(err)
	}
	b.steps(2)
	if got := b.read(nil); got.GetState() != movesv1.BringState_BRING_STATE_UNUSABLE || !strings.Contains(got.GetProblem(), "Not a cPanel account archive") {
		t.Errorf("%v", got)
	}
	_, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project})
	wantNo(t, "filled from it", err, connect.CodeFailedPrecondition, "the list of this archive is not there")
}

// TestBringingBounds: what a customer cannot do.
func TestBringingBounds(t *testing.T) {
	b := newBringBed(t)
	for name, says := range map[string]string{"wordpress.zip": "not a full backup of cPanel", "shop.sql.gz": "not a full backup", "": "choose the file again", "a\x00b": "choose the file again", strings.Repeat("é", 201): "choose the file again"} {
		_, err := b.begin(b.tina, name, b.file)
		wantNo(t, fmt.Sprintf("%.20q", name), err, connect.CodeInvalidArgument, says)
	}
	b.exec(`INSERT INTO plan_limits (plan_id, kind, most) VALUES ($1, 'disk_space', 1000)`, b.plan)
	_, err := b.begin(b.tina, "a.tar.gz", b.file)
	wantNo(t, "larger than the plan", err, connect.CodeInvalidArgument, "this project can take one of")
	b.exec(`DELETE FROM plan_limits`)
	_, err = b.part(0, []byte("x"))
	wantNo(t, "a part of nothing", err, connect.CodeNotFound, "nothing was uploaded")

	// The host says no. What is there stays, and the staff can do it.
	if _, err := b.s.SetBringSettings(b.owner, &movesv1.SetBringSettingsRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := b.read(nil).GetNotPossible(); got != "Sites are brought here by your host. Ask them." {
		t.Errorf("%q", got)
	}
	_, err = b.begin(b.tina, "a.tar.gz", b.file)
	wantNo(t, "where the host says no", err, connect.CodeFailedPrecondition, "brought here by your host")
	if _, err := b.begin(b.owner, "a.tar.gz", b.file); err != nil {
		t.Errorf("the staff: %v", err)
	}
	if _, err := b.s.SetBringSettings(b.owner, &movesv1.SetBringSettingsRequest{Customers: true}); err != nil {
		t.Fatal(err)
	}
	if set, err := b.s.ReadBringSettings(b.owner, nil); err != nil || !set.GetCustomers() {
		t.Errorf("%v, %v", set, err)
	}

	// One at a time, and five in a day.
	first := b.project
	b.project = b.ordered("second.example")
	_, err = b.begin(b.tina, "a.tar.gz", b.file)
	wantNo(t, "two at a time", err, connect.CodeFailedPrecondition, "you bring another site just now")
	b.project = first
	for range broughtADay - 1 {
		if _, err := b.s.GiveUpBringing(b.tina, &movesv1.GiveUpBringingRequest{ProjectId: b.project}); err != nil {
			t.Fatal(err)
		}
		if !b.read(nil).GetArchive().GetGoing() {
			t.Error("nobody can see that it is being deleted")
		}
		_, err = b.begin(b.tina, "a.tar.gz", b.file)
		wantNo(t, "before the server deleted it", err, connect.CodeFailedPrecondition, "try again in a moment")
		b.steps(1)
		if _, err := b.begin(b.tina, "a.tar.gz", b.file); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.s.GiveUpBringing(b.tina, &movesv1.GiveUpBringingRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	b.steps(1)
	_, err = b.begin(b.tina, "a.tar.gz", b.file)
	wantNo(t, "a sixth in a day", err, connect.CodeResourceExhausted, "go on tomorrow")
	b.now = b.now.Add(25 * time.Hour)

	// Something came into the project after the archive was looked into.
	b.uploaded()
	b.exec(`INSERT INTO databases (account_id, engine, name, created_at, updated_at) SELECT id, 'mariadb', 'bakery_x', now(), now() FROM hosting_accounts WHERE name = 'bakery'`)
	if got := b.read(nil).GetInTheWay(); !slices.Equal(got, []string{"a database"}) {
		t.Errorf("%q", got)
	}
	_, err = b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project})
	wantNo(t, "a project that is not empty", err, connect.CodeFailedPrecondition, "has a database: remove that first")
	b.exec(`UPDATE databases SET removed_at = now()`)
	b.exec(`INSERT INTO suspensions (account_id, kind, at, reason) SELECT id, 'staff', now(), 'x' FROM hosting_accounts WHERE name = 'bakery'`)
	_, err = b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project})
	wantNo(t, "a project that is suspended", err, connect.CodeFailedPrecondition, "the project is suspended")
}

// TestBroughtDomains: a domain that somebody here has does not come, and nobody reads who that is.
func TestBroughtDomains(t *testing.T) {
	b := newBringBed(t)
	b.exec(`DELETE FROM site_domains`)
	b.archives["cpmove-anna.tar.gz"] = anna()
	m := b.look("cpmove-anna.tar.gz")
	if _, err := b.bed.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId(), Choices: &movesv1.MoveChoices{ProjectName: "secretproject"}}); err != nil {
		t.Fatal(err)
	}
	b.steps(1)
	b.result = &agentv1.MoveResult{Files: 1}
	b.steps(2)
	b.uploaded()
	got := b.read(nil)
	list := lines(&movesv1.GetMoveResponse{Lines: got.GetLines()})
	if !got.GetUndecided() || !strings.Contains(list, "Somebody else here has it, or a name beside it: ask your host if it is yours. Or leave it out.") || strings.Contains(list, "secretproject") {
		t.Errorf("undecided %v\n%s", got.GetUndecided(), list)
	}
	_, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project})
	wantNo(t, "with domains of others", err, connect.CodeFailedPrecondition, "")
	if err != nil && strings.Contains(err.Error(), "secretproject") {
		t.Errorf("it says who has it: %v", err)
	}
	// Without them, the rest can come. What is theirs in another project is said by its name.
	b.exec(`UPDATE sites SET removed_at = now() WHERE name = 'example-com'`)
	b.exec(`DELETE FROM site_domains WHERE name LIKE '%example.com'`)
	b.exec(`UPDATE mail_domains SET removed_at = now()`)
	other := b.project
	b.project = b.ordered("example.com")
	b.exec(`UPDATE hosting_accounts SET name = 'second' WHERE id = $1`, b.project)
	b.project = other
	list = lines(&movesv1.GetMoveResponse{Lines: b.read(nil).GetLines()})
	if !strings.Contains(list, "Your project second has it: take it from there first. Or leave it out.") {
		t.Errorf("%s", list)
	}
	if got := b.read(&movesv1.BringChoices{LeaveOut: []string{"example.com", "example.net", "shop.example.com"}}); got.GetUndecided() {
		t.Errorf("without them: %s", lines(&movesv1.GetMoveResponse{Lines: got.GetLines()}))
	}
	// The staff read who has it.
	res, err := b.s.ReadBringing(b.owner, &movesv1.ReadBringingRequest{ProjectId: b.project})
	if err != nil || !strings.Contains(lines(&movesv1.GetMoveResponse{Lines: res.GetLines()}), "secretproject") {
		t.Errorf("%v, %v", res, err)
	}
}

// TestBroughtForStaff: the staff see what customers bring, and can give it up, but not take it.
func TestBroughtForStaff(t *testing.T) {
	b := newBringBed(t)
	b.uploaded()
	all, err := b.bed.s.ListMoves(b.owner, &movesv1.ListMovesRequest{})
	if err != nil || len(all.GetMoves()) != 1 {
		t.Fatalf("%v, %v", all, err)
	}
	m := all.GetMoves()[0]
	if !m.GetBrought() || m.GetArchive() != "backup-12.29.2026_10-00-00_anna.tar.gz" || m.GetProjectName() != "bakery" || m.GetProjectId() != b.project {
		t.Errorf("%v", m)
	}
	if got := b.get(m.GetId(), nil); !got.GetMove().GetBrought() || !strings.Contains(lines(got), "bakery_shop") {
		t.Errorf("%v", got)
	}
	_, err = b.bed.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()})
	wantNo(t, "moved by the staff", err, connect.CodeFailedPrecondition, "a customer brings this account")
	b.filled(nil)
	_, err = b.bed.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: m.GetId()})
	wantNo(t, "opened by the staff", err, connect.CodeFailedPrecondition, "a customer brings this account")
	b.result = nil
	if _, err := b.bed.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	b.is("the project", `SELECT count(*)::text FROM hosting_accounts WHERE removed_at IS NULL`, "1")
	b.steps(1)
	b.result = &agentv1.MoveResult{}
	b.steps(2)
	b.is("the move", `SELECT state FROM moves`, "given_up")
	_, err = b.bed.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: m.GetId()})
	wantNo(t, "once more", err, connect.CodeFailedPrecondition, "")
}

// TestStaffFirst: an archive of the staff's goes before those of customers.
func TestStaffFirst(t *testing.T) {
	b := newBringBed(t)
	b.uploaded()
	for _, name := range []string{"adam", "bert"} {
		other := anna()
		other.User, other.Domain, other.Addons, other.Subs, other.Databases = name, name+".example", nil, nil, nil
		b.archives["cpmove-"+name+".tar.gz"] = other
		m := b.look("cpmove-" + name + ".tar.gz")
		if _, err := b.bed.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: m.GetId()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	b.steps(2)
	const asked = `SELECT (asked_at IS NOT NULL)::text FROM moves WHERE brought_id IS NOT NULL`
	if at := b.read(nil).GetAt(); at != "waiting" {
		t.Errorf("beside two of the staff's, it is at %q", at)
	}
	b.is("asked beside two of the staff's", asked, "false")
	b.exec(`UPDATE moves SET state = 'moved' WHERE account_name = 'bert'`)
	b.steps(1)
	b.is("asked beside one", asked, "true")
}

// TestBroughtPassword: a password that was found in the settings is that of the user here.
func TestBroughtPassword(t *testing.T) {
	b := newBringBed(t)
	b.uploaded()
	if _, err := b.s.FillProject(b.tina, &movesv1.FillProjectRequest{ProjectId: b.project}); err != nil {
		t.Fatal(err)
	}
	b.steps(1)
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	b.result = &agentv1.MoveResult{Files: 1, Passwords: []*agentv1.MovedPassword{{User: "anna_shop", Verifier: verifier}}}
	b.steps(1)
	b.is("bakery_shop", `SELECT (verifier = '`+verifier+`')::text FROM database_users WHERE name = 'bakery_shop'`, "true")
}
