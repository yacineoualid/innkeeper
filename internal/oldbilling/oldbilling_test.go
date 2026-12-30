// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t      *testing.T
	st     *store.Store
	s      *Service
	ctx    context.Context
	now    time.Time
	dir    string
	seller uuid.UUID
	// Only in a harness of moves.
	sales   *sales.Service
	billing *billing.Service
	with    billing.Config
	log     *slog.Logger
	// The host's account at a registrar: until when each domain is registered, and for which it does not answer.
	registrar uuid.UUID
	accounts  map[string]time.Time
	silent    map[string]error
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC), dir: filepath.Join(t.TempDir(), "arrivals")}
	h.s = New(h.st, Config{
		Dir: h.dir, Now: func() time.Time { return h.now },
		Read: func(_ context.Context, name string, bills bool) (What, error) {
			var out bytes.Buffer
			err := Read(name, bills, &out)
			if errors.Is(err, os.ErrNotExist) {
				return What{}, err
			}
			if err != nil {
				return What{}, unreadable{err.Error()}
			}
			return parted(out.Bytes())
		},
		Emails: func(context.Context, *db.Queries) (bool, error) { return false, nil },
	}, slog.New(slog.DiscardHandler))
	h.exec(`UPDATE installation SET profile = 'commercial_shared', setup_finished_at = now()`)
	h.exec(`UPDATE sellers SET legal_name = 'Ada Hosting GmbH', address_lines = '{Musterstraße 1}', postcode = '10115', city = 'Berlin', country = 'DE', currency = 'EUR'`)
	h.seller = h.one(`SELECT seller_id FROM brands WHERE host IS NULL`)
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('ada@example.com', 'Ada', 'a') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: "Ada", Role: auth.RoleBilling})
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
}

func (h *harness) one(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) number(sql string, args ...any) (n int) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (h *harness) ok(what string, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("%s: %v", what, err)
	}
}

func (h *harness) code(what string, err error, want connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != want || err == nil || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, and not %s with %q", what, err, want, words)
	}
}

func (h *harness) read() *oldbillingv1.ReadOldBillingResponse {
	h.t.Helper()
	r, err := h.s.ReadOldBilling(h.ctx, &oldbillingv1.ReadOldBillingRequest{})
	h.ok("read", err)
	return r
}

func begin(name string, file []byte) *oldbillingv1.BeginOldBillingUploadRequest {
	sum := sha256.Sum256(file[:min(len(file), 1<<20)])
	return &oldbillingv1.BeginOldBillingUploadRequest{Name: name, Size: uint64(len(file)), Beginning: sum[:]}
}

// upload brings a file here in parts, and has it read.
func (h *harness) upload(file []byte) {
	h.t.Helper()
	b, err := h.s.BeginOldBillingUpload(h.ctx, begin("whmcs.sql", file))
	h.ok("begin to upload", err)
	for at := b.GetHave(); at < uint64(len(file)); {
		r, err := h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Offset: at, Data: file[at:min(uint64(len(file)), at+maxPart)]})
		h.ok("upload a part", err)
		at = r.GetHave()
	}
	if !h.read().GetReading() {
		h.t.Fatal("it is not read")
	}
	h.ok("a round", h.s.Round(h.t.Context()))
}

func (h *harness) dump(host *whmcstest.Host) []byte {
	h.t.Helper()
	var out bytes.Buffer
	h.ok("write a dump", host.Write(&out, whmcstest.MySQLDump))
	return out.Bytes()
}

// files are the dumps that lie here.
func (h *harness) files() (out []string) {
	all, _ := os.ReadDir(h.dir)
	for _, f := range all {
		out = append(out, f.Name())
	}
	return out
}

func usual(seed int64, clients int) *whmcstest.Host {
	return whmcstest.MakeUp(rand.New(rand.NewSource(seed)), "9.0.11", today, clients) //nolint:gosec // made up
}

// TestUpload brings a database here: in parts, with a break, wrong ones, and what comes of the file.
func TestUpload(t *testing.T) {
	h := newHarness(t)
	if r := h.read(); r.GetBook() != nil || r.GetUpload() != nil || r.GetReading() || r.GetMostBytes() == 0 || !slices.Contains(r.GetTables(), "tblclients") {
		t.Errorf("at first, there is %v", r)
	}
	_, err := h.s.ListOldClients(h.ctx, &oldbillingv1.ListOldClientsRequest{})
	h.code("clients of nothing", err, connect.CodeFailedPrecondition, "upload a dump of the database first")
	_, err = h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Data: []byte("x")})
	h.code("a part of nothing", err, connect.CodeFailedPrecondition, "choose the file again")

	file := h.dump(usual(1, 60))
	for what, bad := range map[string]*oldbillingv1.BeginOldBillingUploadRequest{
		"no name": {Size: 1, Beginning: make([]byte, 32)}, "no beginning": {Name: "a.sql", Size: 1}, "a line in its name": {Name: "a\nb", Size: 1, Beginning: make([]byte, 32)},
		"empty": {Name: "a.sql", Beginning: make([]byte, 32)}, "too large": {Name: "a.sql", Size: mostBytes + 1, Beginning: make([]byte, 32)},
	} {
		_, err := h.s.BeginOldBillingUpload(h.ctx, bad)
		h.code(what, err, connect.CodeInvalidArgument, "")
	}
	b, err := h.s.BeginOldBillingUpload(h.ctx, begin(`C:\backup\whmcs.sql`, file))
	h.ok("begin", err)
	if b.GetHave() != 0 {
		t.Errorf("%d bytes are there at first", b.GetHave())
	}
	part, err := h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Data: file[:1000]})
	h.ok("a part", err)
	if part.GetHave() != 1000 {
		t.Errorf("%d bytes are there", part.GetHave())
	}
	if part, err = h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Offset: 5000, Data: file[5000:6000]}); err != nil || part.GetHave() != 1000 {
		t.Errorf("a part that comes too early: %v, %v", part, err)
	}
	if r := h.read(); r.GetUpload().GetHave() != 1000 || r.GetUpload().GetName() != "whmcs.sql" || r.GetUpload().GetSize() != uint64(len(file)) {
		t.Errorf("under way is %v", r.GetUpload())
	}
	// The same file goes on, and another one begins anew.
	if b, err = h.s.BeginOldBillingUpload(h.ctx, begin("whmcs.sql", file)); err != nil || b.GetHave() != 1000 {
		t.Errorf("the same file: %v, %v", b, err)
	}
	if b, err = h.s.BeginOldBillingUpload(h.ctx, begin("whmcs.sql", file[:len(file)-1])); err != nil || b.GetHave() != 0 || len(h.files()) != 0 {
		t.Errorf("another file: %v, %v, and %v", b, err, h.files())
	}
	h.upload(file)
	if len(h.files()) != 0 {
		t.Errorf("the dump lies there still: %v", h.files())
	}
	r := h.read()
	if r.GetProblem() != "" || r.GetReading() || r.GetUpload() != nil || r.GetBook().GetClients() != 60 || r.GetBook().GetVersion() != "9.0.11" || r.GetBook().GetReadBy() != "Ada" || !r.GetBook().GetDay().AsTime().Equal(today) {
		t.Fatalf("it is %v", r)
	}

	// What cannot be read leaves what was read before.
	h.upload([]byte("this is a letter"))
	if r = h.read(); !strings.HasPrefix(r.GetProblem(), "Not a dump of a database") || r.GetBook().GetClients() != 60 || len(h.files()) != 0 {
		t.Errorf("after a letter: %q, %d clients, %v", r.GetProblem(), r.GetBook().GetClients(), h.files())
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'old_billing.uploaded'`); n != 4 {
		t.Errorf("%d uploads are in the audit log", n)
	}

	// More than was said does not come.
	_, err = h.s.BeginOldBillingUpload(h.ctx, begin("whmcs.sql", file[:10]))
	h.ok("begin with a short one", err)
	_, err = h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Data: file[:11]})
	h.code("more than it has", err, connect.CodeInvalidArgument, "more than the file has")
	_, err = h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Data: file[:4]})
	h.ok("a part of it", err)
	h.now = h.now.Add(25 * time.Hour)
	h.ok("a round", h.s.Round(t.Context()))
	if r = h.read(); r.GetProblem() != "The upload was never finished, and is gone." || r.GetUpload() != nil || r.GetBook() == nil || len(h.files()) != 0 {
		t.Errorf("a day later: %q, %v, %v", r.GetProblem(), r.GetUpload(), h.files())
	}
	// While it is read, nobody disturbs it. If the control plane ends meanwhile, it is read later.
	h.exec(`UPDATE old_billings SET file_name = 'x', file_size = 1, file_at = now(), reading_since = now()`)
	for what, err := range map[string]error{
		"begin": func() error { _, err := h.s.BeginOldBillingUpload(h.ctx, begin("whmcs.sql", file)); return err }(),
		"part": func() error {
			_, err := h.s.UploadOldBillingPart(h.ctx, &oldbillingv1.UploadOldBillingPartRequest{Data: file[:4]})
			return err
		}(),
		"away": func() error {
			_, err := h.s.ForgetOldBilling(h.ctx, &oldbillingv1.ForgetOldBillingRequest{})
			return err
		}(),
	} {
		h.code(what, err, connect.CodeFailedPrecondition, "just being read")
	}
	h.ok("a round", h.s.Round(t.Context()))
	if r = h.read(); r.GetProblem() != "The dump is not there any more. Upload it again." || r.GetReading() {
		t.Errorf("without its file: %v", r.GetProblem())
	}
	// A dump that belongs to nothing goes.
	h.ok("lay a file there", os.WriteFile(filepath.Join(h.dir, uuid.NewString()+".dump"), []byte("x"), 0o600))
	h.ok("a round", h.s.Round(t.Context()))
	if len(h.files()) != 0 {
		t.Errorf("a dump of nobody lies there still: %v", h.files())
	}

	// All of it goes after a while, or at once.
	h.now = h.now.Add(keptFor + time.Hour)
	h.ok("a round", h.s.Round(t.Context()))
	if h.read().GetBook() != nil || h.number(`SELECT count(*) FROM old_billings`) != 0 {
		t.Error("three months later, it is there still")
	}
	h.upload(file)
	_, err = h.s.ForgetOldBilling(h.ctx, &oldbillingv1.ForgetOldBillingRequest{})
	h.ok("forget it", err)
	if h.read().GetBook() != nil || h.number(`SELECT count(*) FROM audit_events WHERE action = 'old_billing.forgotten'`) != 1 {
		t.Error("it is there still")
	}
}

// world puts into Innkeeper what the made-up host has moved here already.
func (h *harness) world(host *whmcstest.Host) (program uuid.UUID) {
	h.t.Helper()
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, host.Products[0].Plan)
	server := h.one(`INSERT INTO old_servers (node_id, host, port, public_key, created_at) VALUES ($1, 'old.example', 22, 'k', now()) RETURNING id`, node)
	h.exec(`INSERT INTO old_server_packages (old_server_id, name, plan_id) VALUES ($1, $2, $3)`, server, strings.ToUpper(host.Products[1].Plan), plan)
	for i, s := range host.Services {
		if s.Status == "Terminated" || s.Status == "Cancelled" {
			continue
		}
		id := h.one(`INSERT INTO hosting_accounts (name, uid, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ($1, $2, $3, 100, 1, 1, now(), now()) RETURNING id`, s.User, 100000+i, node)
		site := h.one(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'main', 'static', now(), now()) RETURNING id`, id)
		h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ($1, $2, true, now())`, s.Domain, site)
	}
	return program
}

// TestTry goes the way of a host: it reads the list, decides what is open, and tries again another day.
func TestTry(t *testing.T) {
	h := newHarness(t)
	host := usual(2, 80)
	h.world(host)
	h.upload(h.dump(host))
	b := h.read().GetBook()
	if !b.GetTrust().GetKnown() || b.GetTrust().GetAgain().GetGood() != b.GetTrust().GetAgain().GetAll() || b.GetTrust().GetAgain().GetAll() < 50 || !b.GetTrust().GetRoundedPerLine() || len(b.GetTrust().GetMissing()) > 0 {
		t.Errorf("how far it can be believed: %v", b.GetTrust())
	}
	if b.GetComing() == 0 || b.GetComing() == b.GetClients() || b.GetWithNothing() == 0 || b.GetOver() == 0 || b.GetOthers()["tbltickets"] == 0 {
		t.Errorf("%d of %d clients come, %d have nothing, %d things are over", b.GetComing(), b.GetClients(), b.GetWithNothing(), b.GetOver())
	}
	if len(b.GetTotals()) != 2 || b.GetTotals()[0].GetCurrency() != "EUR" || b.GetTotals()[0].GetYearHere() == "" || b.GetTotals()[0].GetYearHere() == "0.00" || len(b.GetTotals()[0].GetDifferences()) == 0 {
		t.Errorf("the sums: %v", b.GetTotals())
	}

	// Products: one has the plan that its package has, one that was made of the package, and one asks.
	product := func(name string) *oldbillingv1.OldProduct {
		t.Helper()
		i := slices.IndexFunc(h.read().GetBook().GetProducts(), func(p *oldbillingv1.OldProduct) bool { return strings.HasPrefix(p.GetName(), name) })
		if i < 0 {
			t.Fatalf("there is no product %s", name)
		}
		return h.read().GetBook().GetProducts()[i]
	}
	for _, name := range []string{"Small", "Large"} {
		if p := product(name); p.GetWord() != oldbillingv1.OldWord_OLD_WORD_COMES || p.GetAnswer().GetPlanId() == "" || p.GetDecided() || !p.GetHosting() || p.GetModule() != "cpanel" {
			t.Errorf("%s: %v", name, p)
		}
	}
	p := product("Reseller")
	if p.GetWord() != oldbillingv1.OldWord_OLD_WORD_DECIDE || p.GetAnswer() != nil || b.GetOpen().GetProducts() != 1 {
		t.Errorf("for resellers: %v, open: %v", p, b.GetOpen())
	}
	answer := func(a *oldbillingv1.OldProductAnswer) error {
		_, err := h.s.DecideOldProduct(h.ctx, &oldbillingv1.DecideOldProductRequest{Key: p.GetKey(), Answer: a})
		return err
	}
	h.code("a plan that is none for resellers", answer(&oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_ResellerPlanId{ResellerPlanId: uuid.NewString()}}), connect.CodeInvalidArgument, "choose something else")
	reselling := h.one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) SELECT 'Resellers', id, now(), now() FROM plans LIMIT 1 RETURNING id`)
	_, err := h.s.DecideOldProduct(h.ctx, &oldbillingv1.DecideOldProductRequest{Key: product("Small").GetKey(), Answer: &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_ResellerPlanId{ResellerPlanId: reselling.String()}}})
	h.code("a plan for resellers for others", err, connect.CodeInvalidArgument, "choose something else")
	_, err = h.s.DecideOldProduct(h.ctx, &oldbillingv1.DecideOldProductRequest{Key: product("Care").GetKey(), Answer: product("Small").GetAnswer()})
	h.code("a plan for something else than hosting", err, connect.CodeInvalidArgument, "choose something else")
	// What a project gets besides its plan is nothing that WHMCS has.
	extra := h.one(`INSERT INTO products (name, kind, shelf, seller_id, created_at, updated_at) VALUES ('More space', 'extra', 'preparing', $1, now(), now()) RETURNING id`, h.seller)
	_, err = h.s.DecideOldProduct(h.ctx, &oldbillingv1.DecideOldProductRequest{Key: product("Care").GetKey(), Answer: &oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_ProductId{ProductId: extra.String()}}})
	h.code("an extra for a project", err, connect.CodeInvalidArgument, "choose something else")
	if slices.ContainsFunc(h.read().GetBook().GetHere(), func(c *oldbillingv1.OldChoice) bool { return c.GetId() == extra.String() }) {
		t.Error("an extra for a project is offered")
	}
	h.exec(`DELETE FROM products WHERE id = $1`, extra)
	h.ok("a plan for resellers", answer(&oldbillingv1.OldProductAnswer{Answer: &oldbillingv1.OldProductAnswer_ResellerPlanId{ResellerPlanId: reselling.String()}}))
	if p = product("Reseller"); p.GetWord() != oldbillingv1.OldWord_OLD_WORD_COMES || !p.GetDecided() || h.read().GetBook().GetOpen().GetProducts() != 0 {
		t.Errorf("after that: %v", p)
	}
	_, err = h.s.DecideOldProduct(h.ctx, &oldbillingv1.DecideOldProductRequest{Key: "999"})
	h.code("a product that is not there", err, connect.CodeNotFound, "no such product")

	// Clients, by page, by what they have, and one of them.
	seen := map[uint64]bool{}
	for after := uint64(0); ; {
		l, err := h.s.ListOldClients(h.ctx, &oldbillingv1.ListOldClientsRequest{After: after})
		h.ok("list clients", err)
		if l.GetAll() != 80 || len(l.GetClients()) > clientsOnPage {
			t.Fatalf("%d of %d clients", len(l.GetClients()), l.GetAll())
		}
		for _, c := range l.GetClients() {
			if seen[c.GetNumber()] || c.GetNumber() <= after {
				t.Errorf("client %d comes twice", c.GetNumber())
			}
			seen[c.GetNumber()] = true
		}
		if after = l.GetNext(); after == 0 {
			break
		}
	}
	if len(seen) != 80 {
		t.Errorf("%d clients", len(seen))
	}
	of := host.Services[slices.IndexFunc(host.Services, func(s whmcstest.Service) bool {
		return s.Status == "Active" && s.Product == 1 && s.Cycle == "Monthly" && host.Clients[s.Client-1].Status == "Active"
	})]
	l, err := h.s.ListOldClients(h.ctx, &oldbillingv1.ListOldClientsRequest{Search: strings.ToUpper(of.Domain)})
	h.ok("search", err)
	if len(l.GetClients()) != 1 || l.GetClients()[0].GetNumber() != uint64(of.Client) { //nolint:gosec // a small number
		t.Fatalf("who has %s: %v", of.Domain, l.GetClients())
	}
	number := l.GetClients()[0].GetNumber()
	one := func() *oldbillingv1.ReadOldClientResponse {
		t.Helper()
		c, err := h.s.ReadOldClient(h.ctx, &oldbillingv1.ReadOldClientRequest{Number: number})
		h.ok("read a client", err)
		return c
	}
	service := func() *oldbillingv1.OldThing {
		t.Helper()
		for _, x := range one().GetThings() {
			if x.GetKind() == oldbillingv1.OldThingKind_OLD_THING_KIND_SERVICE && x.GetNumber() == uint64(of.ID) { //nolint:gosec // a small number
				return x
			}
		}
		t.Fatal("the service is not there")
		return nil
	}
	if x := service(); x.GetWord() != oldbillingv1.OldWord_OLD_WORD_COMES || x.GetProjectName() != of.User || x.GetPrice() == "" || x.GetNext() == nil {
		t.Errorf("a service: %v", x)
	}
	if c := one().GetClient(); c.GetWord() != oldbillingv1.OldWord_OLD_WORD_COMES || c.GetText() != "They become a new customer." {
		t.Errorf("a client: %v", c)
	}

	// Its project belongs to somebody else: they are the same, or it is another project.
	brand := h.one(`SELECT id FROM brands WHERE host IS NULL`)
	other := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) VALUES ('Nora', 'customer', $1, now()) RETURNING id`, brand)
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE name = $2`, other, of.User)
	x := service()
	if x.GetWord() != oldbillingv1.OldWord_OLD_WORD_DECIDE || x.GetQuestion() != oldbillingv1.OldQuestion_OLD_QUESTION_PROJECT || len(x.GetProjects()) == 0 || x.GetProjects()[0].GetName() != of.User || one().GetClient().GetOpen() == 0 {
		t.Errorf("the project of somebody else: %v", x)
	}
	say := func(a *oldbillingv1.OldThingAnswer) error {
		_, err := h.s.DecideOldThing(h.ctx, &oldbillingv1.DecideOldThingRequest{Kind: x.GetKind(), Number: x.GetNumber(), Answer: a})
		return err
	}
	who := func(r *oldbillingv1.DecideOldClientRequest) error {
		r.Number = number
		_, err := h.s.DecideOldClient(h.ctx, r)
		return err
	}
	// A customer of another firm cannot be meant.
	second := h.one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, created_at, updated_at) VALUES ('Second', '{}', 'Berlin', 'DE', 'EUR', now(), now()) RETURNING id`)
	theirs := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) VALUES ('Paul', 'customer', $1, now()) RETURNING id`,
		h.one(`INSERT INTO brands (name, host, seller_id, created_at, updated_at) VALUES ('Second', 'second.example', $1, now(), now()) RETURNING id`, second))
	h.code("a customer of another firm", who(&oldbillingv1.DecideOldClientRequest{Answer: &oldbillingv1.DecideOldClientRequest_CustomerId{CustomerId: theirs.String()}}), connect.CodeNotFound, "no such customer")
	h.code("a customer that is none", who(&oldbillingv1.DecideOldClientRequest{Answer: &oldbillingv1.DecideOldClientRequest_CustomerId{CustomerId: uuid.NewString()}}), connect.CodeNotFound, "no such customer")
	h.ok("they are Nora", who(&oldbillingv1.DecideOldClientRequest{Answer: &oldbillingv1.DecideOldClientRequest_CustomerId{CustomerId: other.String()}}))
	if c := one(); c.GetClient().GetCustomerName() != "Nora" || service().GetWord() != oldbillingv1.OldWord_OLD_WORD_COMES || len(c.GetCustomers()) != 1 {
		t.Errorf("they are Nora: %v", c)
	}
	h.ok("as proposed", who(&oldbillingv1.DecideOldClientRequest{}))
	h.code("a project that is none", say(&oldbillingv1.OldThingAnswer{ProjectId: uuid.NewString()}), connect.CodeNotFound, "no such project")
	h.code("two answers", say(&oldbillingv1.OldThingAnswer{ProjectId: x.GetProjects()[0].GetId(), NoProject: true}), connect.CodeInvalidArgument, "only one")
	h.code("a day long ago", say(&oldbillingv1.OldThingAnswer{From: timestamppb.New(today.AddDate(-1, 0, 0))}), connect.CodeInvalidArgument, "within three years")
	h.ok("it has none", say(&oldbillingv1.OldThingAnswer{NoProject: true}))
	if x := service(); x.GetWord() != oldbillingv1.OldWord_OLD_WORD_COMES || !x.GetAnswer().GetNoProject() {
		t.Errorf("without a project: %v", x)
	}
	h.ok("nothing is said", say(nil))
	if x := service(); x.GetWord() != oldbillingv1.OldWord_OLD_WORD_DECIDE || x.GetAnswer() != nil {
		t.Errorf("without an answer: %v", x)
	}
	h.ok("it stays", say(&oldbillingv1.OldThingAnswer{Behind: true}))

	// What differs, what is not billed, and what does not add up.
	d, err := h.s.ListOldClients(h.ctx, &oldbillingv1.ListOldClientsRequest{Shown: oldbillingv1.OldClientsShown_OLD_CLIENTS_SHOWN_DIFFERENT, Reason: oldbillingv1.OldReason_OLD_REASON_LEFT})
	h.ok("those who differ", err)
	if !slices.ContainsFunc(d.GetClients(), func(c *oldbillingv1.OldClient) bool { return c.GetNumber() == number }) {
		t.Errorf("what stays behind is no difference: %v", d.GetClients())
	}
	for kind := range oldbillingv1.OldOddKind_name {
		o, err := h.s.ListOldOdds(h.ctx, &oldbillingv1.ListOldOddsRequest{Kind: oldbillingv1.OldOddKind(kind)})
		if kind == 0 {
			h.code("no kind", err, connect.CodeInvalidArgument, "")
			continue
		}
		h.ok("odds", err)
		if want := map[bool]uint32{true: h.read().GetBook().GetUnbilled()}[kind == int32(oldbillingv1.OldOddKind_OLD_ODD_KIND_UNBILLED)]; kind != int32(oldbillingv1.OldOddKind_OLD_ODD_KIND_LAST) && o.GetAll() != want {
			t.Errorf("%s: %d, and not %d", oldbillingv1.OldOddKind(kind), o.GetAll(), want)
		}
	}

	// The list as a file.
	f, err := h.s.SaveOldClients(h.ctx, &oldbillingv1.SaveOldClientsRequest{})
	h.ok("save the list", err)
	if f.GetFileName() != "clients-2026-12-29.csv" || bytes.Count(f.GetCsv(), []byte("\n")) != 81 {
		t.Errorf("%s has %d lines", f.GetFileName(), bytes.Count(f.GetCsv(), []byte("\n")))
	}

	// Everybody comes, and the next day all answers hold.
	_, err = h.s.SetOldClientsWanted(h.ctx, &oldbillingv1.SetOldClientsWantedRequest{Everybody: true})
	h.ok("everybody", err)
	host.Clients[3].First, host.Clients[3].Company = "=Eve", ""
	h.now = h.now.Add(24 * time.Hour)
	h.upload(h.dump(host))
	b = h.read().GetBook()
	if b.GetComing() != b.GetClients() || !b.GetEverybody() || !product("Reseller").GetDecided() || service().GetWord() != oldbillingv1.OldWord_OLD_WORD_BEHIND || !b.GetReadAt().AsTime().Equal(h.now) {
		t.Errorf("a day later: %d of %d come, and %v", b.GetComing(), b.GetClients(), service())
	}
	if f, err = h.s.SaveOldClients(h.ctx, &oldbillingv1.SaveOldClientsRequest{}); err != nil || !bytes.Contains(f.GetCsv(), []byte("\n4,'=Eve ")) {
		t.Errorf("a name that is a formula: %v", err)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'old_billing.decided'`); n != 7 {
		t.Errorf("%d decisions are in the audit log", n)
	}
	// Nothing of it has changed anything else.
	if n := h.number(`SELECT (SELECT count(*) FROM organizations WHERE kind = 'customer' AND name <> 'Paul') + (SELECT count(*) FROM subscriptions) + (SELECT count(*) FROM products) + (SELECT count(*) FROM invoices) + (SELECT count(*) FROM ledger_entries)`); n != 1 {
		t.Errorf("there are %d new things here, and not only Nora", n)
	}
}

// TestModuleKnowsThem: what the module for WHMCS has made here is found by its numbers.
func TestModuleKnowsThem(t *testing.T) {
	h := newHarness(t)
	host := usual(4, 30)
	h.world(host)
	s := host.Services[slices.IndexFunc(host.Services, func(s whmcstest.Service) bool {
		return s.Status == "Active" && s.Product < 4 && host.Clients[s.Client-1].Status == "Active"
	})]
	brand := h.one(`SELECT id FROM brands WHERE host IS NULL`)
	customer := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) VALUES ('Nora', 'customer', $1, now()) RETURNING id`, brand)
	project := h.one(`UPDATE hosting_accounts SET customer_id = $1, name = 'another' WHERE name = $2 RETURNING id`, customer, s.User)
	h.exec(`UPDATE site_domains SET name = 'changed.example' WHERE name = $1`, s.Domain)
	another := func(not string) (uuid.UUID, whmcstest.Service) {
		x := host.Services[slices.IndexFunc(host.Services, func(x whmcstest.Service) bool { return x.Status == "Active" && x.ID != s.ID && x.User != not })]
		return h.one(`SELECT id FROM hosting_accounts WHERE name = $1`, x.User), x
	}
	other, first := another("")
	third, second := another(first.User)
	more := second.ID
	for i, name := range []string{"Wrong", "WHMCS"} {
		p := h.one(`INSERT INTO users (email, name, webauthn_handle, program) VALUES ($1, $1, $2, true) RETURNING id`, name+"@program.invalid", name)
		h.exec(`INSERT INTO programs (id, may, created_at) VALUES ($1, '{}', now())`, p)
		h.exec(`INSERT INTO elsewhere_clients (program_id, number, customer_id, email, created_at) VALUES ($1, $2::integer::text, $3, '', now())`, p, s.Client, customer)
		// The first one knows one service of this database by chance, and the second one two.
		of := []uuid.UUID{other}
		if i == 1 {
			of = []uuid.UUID{project, third}
		}
		for n, x := range of {
			h.exec(`INSERT INTO elsewhere_services (project_id, program_id, number, client_number, created_at) VALUES ($1, $2, $3::integer::text, $4::integer::text, now())`, x, p, []int{s.ID, more}[n], s.Client)
		}
	}
	firm := db.Seller{ID: h.seller, Country: "DE", Currency: "EUR"}
	x, err := here(h.ctx, h.st.Queries(), firm, &whmcs.Book{}, h.now)
	h.ok("see what is here", err)
	if x.Lead != usualLead || len(x.Services) != 0 {
		t.Errorf("before anybody said when bills are written: %d days, %v", x.Lead, x.Services)
	}
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, lead_days, updated_at) VALUES ($1, 14, '', 21, now()) ON CONFLICT (seller_id) DO UPDATE SET lead_days = 21`, h.seller)
	x, err = here(h.ctx, h.st.Queries(), firm, &whmcs.Book{}, h.now)
	h.ok("see what is here", err)
	if x.Lead != 21 {
		t.Errorf("bills are written %d days before", x.Lead)
	}
	h.upload(h.dump(host))
	c, err := h.s.ReadOldClient(h.ctx, &oldbillingv1.ReadOldClientRequest{Number: uint64(s.Client)}) //nolint:gosec // a small number
	h.ok("read the client", err)
	if c.GetClient().GetCustomerId() != customer.String() || !strings.Contains(c.GetClient().GetText(), "The module for WHMCS made them.") {
		t.Errorf("the client: %v", c.GetClient())
	}
	if !slices.ContainsFunc(c.GetThings(), func(x *oldbillingv1.OldThing) bool {
		return x.GetProjectId() == project.String() && x.GetWord() == oldbillingv1.OldWord_OLD_WORD_COMES
	}) {
		t.Errorf("the service: %v", c.GetThings())
	}
}

// TestReadApart has another process read, which is this test's own program.
func TestReadApart(t *testing.T) {
	dir := t.TempDir()
	good, bad := filepath.Join(dir, "good"), filepath.Join(dir, "bad")
	var out bytes.Buffer
	host := usual(5, 40)
	if err := host.Write(&out, whmcstest.PHPMyAdmin); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(good, out.Bytes(), 0o600), os.WriteFile(bad, []byte("CREATE TABLE a (b int); INSERT INTO a VALUES (x"), 0o600)); err != nil {
		t.Fatal(err)
	}
	read, err := ReadApart(t.Context(), good, true)
	if err != nil {
		t.Fatal(err)
	}
	k, err := unpack(read.Kept)
	if err != nil || len(k.Book.Clients) != 40 || len(k.Book.Invoices) != 0 || !k.Findings.Known || len(k.Book.Renewing) == 0 {
		t.Errorf("it read %+v, %v", k, err)
	}
	// The old bills come only if somebody asks for them.
	count := func(packed []byte) (n int) {
		z, err := gzip.NewReader(bytes.NewReader(packed))
		if err != nil {
			t.Fatal(err)
		}
		for in := json.NewDecoder(z); ; n++ {
			var b whmcs.OldBill
			if err := in.Decode(&b); errors.Is(err, io.EOF) {
				return n
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	without, err := ReadApart(t.Context(), good, false)
	if err != nil || count(without.Bills) != 0 || count(read.Bills) != len(host.Invoices) {
		t.Errorf("there are %d old bills, and %d if nobody asks, %v", count(read.Bills), count(without.Bills), err)
	}
	for name, all := range map[string][]byte{"nothing": nil, "half of it": append([]byte{0, 0, 0, 0, 0, 0, 0, 9}, 1, 2), "too much": append([]byte{0, 0, 0, 0, 4, 0, 0, 1}, make([]byte, mostKept+1)...)} {
		if _, err := parted(all); err == nil {
			t.Errorf("%s is taken for whole", name)
		}
	}
	var u unreadable
	if _, err = ReadApart(t.Context(), bad, false); !errors.As(err, &u) || !strings.HasPrefix(u.why, "not a dump of a database") {
		t.Errorf("a damaged one: %v", err)
	}
	if _, err = ReadApart(t.Context(), filepath.Join(dir, "none"), false); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("one that is not there: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = ReadApart(ctx, good, false); err == nil {
		t.Error("it is read although everything ends")
	}
}

// TestMain is the control plane's command, too, for whoever starts this program with it.
func TestMain(m *testing.M) {
	if len(os.Args) >= 3 && os.Args[1] == ReadCommand {
		os.Exit(ReadHere(os.Args[2], len(os.Args) == 4 && os.Args[3] == WithBills, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// TestWhatIsHere: only what is the host's counts, and what is sold.
func TestWhatIsHere(t *testing.T) {
	h := newHarness(t)
	brand := h.one(`SELECT id FROM brands WHERE host IS NULL`)
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Small', now(), now()) RETURNING id`)
	reselling := h.one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) VALUES ('Resellers', $1, now(), now()) RETURNING id`, plan)
	customer := func(name string, reseller *uuid.UUID) uuid.UUID {
		return h.one(`INSERT INTO organizations (name, kind, brand_id, reseller_id, created_at) VALUES ($1, 'customer', $2, $3, now()) RETURNING id`, name, brand, reseller)
	}
	rosa := customer("Rosa", nil)
	h.exec(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now())`, rosa, reselling)
	carl := customer("Carl", &rosa)
	for i, x := range []struct {
		name string
		of   *uuid.UUID
		gone bool
	}{{"nobodys", nil, false}, {"rosas", &rosa, false}, {"carls", &carl, false}, {"over", &rosa, true}} {
		id := h.one(`INSERT INTO hosting_accounts (name, uid, node_id, customer_id, cpu_percent, memory_bytes, processes, created_at, updated_at, removed_at) VALUES ($1, $2, $3, $4, 100, 1, 1, now(), now(), CASE WHEN $5 THEN now() END) RETURNING id`, x.name, 100000+i, node, x.of, x.gone)
		h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ($1, $2, true, now())`, x.name+".example", h.one(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'main', 'static', now(), now()) RETURNING id`, id))
	}
	registrar := h.one(`INSERT INTO registrars (seller_id, kind, account_id, account_name, trial, username, secret_sealed, currency, balance, checked_at, connected_at) VALUES ($1, 'openprovider', 'a', 'a', false, 'a', 's', 'EUR', 0, now(), now()) RETURNING id`, h.seller)
	h.exec(`INSERT INTO unsold_domains (registrar_id, name, ends_at, found_at, own) VALUES ($1, 'sold.example', '2027-05-06 23:59:00Z', now(), false), ($1, 'hosts.example', now(), now(), true)`, registrar)
	product := func(name, kind, shelf string) uuid.UUID {
		return h.one(`INSERT INTO products (name, kind, shelf, seller_id, created_at, updated_at) VALUES ($1, $2, $3, $4, now(), now()) RETURNING id`, name, kind, shelf, h.seller)
	}
	for i, x := range []struct{ name, shelf string }{{"com", "on_sale"}, {"net", "retired"}} {
		h.exec(`INSERT INTO domain_endings (product_id, name, registrar_id, place, looked_at) VALUES ($1, $2, $3, $4, now())`, product("."+x.name, "domain", x.shelf), x.name, registrar, i)
	}
	product("Help", "other", "on_sale")
	product("Old help", "other", "retired")

	got, err := here(h.ctx, h.st.Queries(), db.Seller{ID: h.seller, Country: "DE", Currency: "EUR"}, &whmcs.Book{}, h.now)
	h.ok("see what is here", err)
	var customers, projects, products []string
	for _, c := range got.Customers {
		customers = append(customers, c.Name)
	}
	for _, p := range got.Projects {
		projects = append(projects, p.Name+" "+strings.Join(p.Domains, " "))
	}
	for _, p := range got.Products {
		products = append(products, p.Name)
	}
	for what, x := range map[string][2][]string{
		"customers": {customers, {"Rosa"}}, "projects": {projects, {"nobodys nobodys.example", "rosas rosas.example"}}, "products": {products, {".com", "Help"}},
		"domains": {slices.Sorted(maps.Keys(got.Accounts)), {"sold.example"}}, "endings": {slices.Sorted(maps.Keys(got.Endings)), {"com"}},
	} {
		if !slices.Equal(x[0], x[1]) {
			t.Errorf("%s are %v, and not %v", what, x[0], x[1])
		}
	}
	if end := got.Accounts["sold.example"]; !end.Equal(time.Date(2027, 5, 6, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("the year of sold.example ends on %s", end)
	}
	if len(got.Plans) != 1 || len(got.Reselling) != 1 || got.Tax == nil {
		t.Errorf("plans are %v and %v", got.Plans, got.Reselling)
	}
}
