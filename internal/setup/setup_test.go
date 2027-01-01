// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// fakeResolver answers DNS lookups from maps.
type fakeResolver struct {
	mx    []*net.MX
	mxErr error
	ptr   map[string][]string
	hosts map[string][]string
}

func (r *fakeResolver) LookupMX(context.Context, string) ([]*net.MX, error) { return r.mx, r.mxErr }

func (r *fakeResolver) LookupAddr(_ context.Context, addr string) ([]string, error) {
	if names, ok := r.ptr[addr]; ok {
		return names, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
}

func (r *fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	var out []net.IPAddr
	for _, ip := range r.hosts[host] {
		out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

type harness struct {
	t        *testing.T
	st       *store.Store
	svc      *Service
	keyring  *secrets.Keyring
	now      time.Time
	owner    context.Context
	ownerID  uuid.UUID
	resolver *fakeResolver
	// banners maps a mail server to its greeting; others do not answer.
	banners map[string]string
	joined  int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st := storetest.New(t)
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		t: t, st: st, keyring: keyring, now: time.Now().UTC().Truncate(time.Microsecond),
		resolver: &fakeResolver{ptr: map[string][]string{}, hosts: map[string][]string{}},
		banners:  map[string]string{},
	}
	h.svc = New(st, keyring, Config{
		PublicURL: "https://Panel.Example.com:8443",
		Now:       func() time.Time { return h.now },
		Hostname:  func() (string, error) { return "Host1.Example.com.", nil },
		InterfaceAddrs: func() ([]net.Addr, error) {
			var out []net.Addr
			for _, s := range []string{"127.0.0.1/8", "10.0.0.5/24", "93.184.216.34/24", "100.64.1.2/10", "::1/128", "fe80::1/64", "2a01:4f8::10/64"} {
				ip, n, _ := net.ParseCIDR(s)
				out = append(out, &net.IPNet{IP: ip, Mask: n.Mask})
			}
			return out, nil
		},
		Resolver: h.resolver,
		Dial:     h.dial,
	}, slog.New(slog.DiscardHandler))
	var id uuid.UUID
	if err := st.Pool().QueryRow(bg,
		`INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('owner@example.com', 'Olive Owner', 'h', now()) RETURNING id`,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	h.owner = auth.WithPrincipal(bg, &auth.Principal{UserID: id, Name: "Olive Owner", Role: auth.RoleOwner})
	h.ownerID = id
	return h
}

// dial connects to a fake mail server that sends its banner, then reads
// one command.
func (h *harness) dial(_ context.Context, _, addr string) (net.Conn, error) {
	host, port, _ := net.SplitHostPort(addr)
	banner, ok := h.banners[host]
	if !ok || port != "25" {
		return nil, errors.New("i/o timeout")
	}
	client, server := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		if banner == "" {
			return // closes without a greeting
		}
		_, _ = fmt.Fprint(server, banner+"\r\n")
		_, _ = server.Read(make([]byte, 64))
	}()
	return client, nil
}

func (h *harness) addNode(name string, seen time.Duration, roles ...string) uuid.UUID {
	h.t.Helper()
	id := uuid.New()
	q := h.st.Queries()
	h.joined++
	if _, err := q.InsertNode(bg, db.InsertNodeParams{
		ID: id, Name: name, Roles: roles, Now: h.now.Add(-time.Hour + time.Duration(h.joined)*time.Second),
		CertSerial: id.String(), CertExpiresAt: h.now.Add(24 * time.Hour), Facts: []byte("{}"),
	}); err != nil {
		h.t.Fatal(err)
	}
	if seen > 0 {
		if _, err := q.NodeSeen(bg, db.NodeSeenParams{ID: id, Now: h.now.Add(-seen)}); err != nil {
			h.t.Fatal(err)
		}
	}
	return id
}

func (h *harness) nodeRoles(id uuid.UUID) []string {
	h.t.Helper()
	n, err := h.st.Queries().GetNode(bg, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return n.Roles
}

func (h *harness) save(a *setupv1.SetupAnswers, step setupv1.SetupStep, sec *setupv1.SetupSecrets) (*setupv1.Setup, error) {
	res, err := h.svc.SaveSetup(h.owner, &setupv1.SaveSetupRequest{Answers: a, Step: step, Secrets: sec})
	return res.GetSetup(), err
}

func (h *harness) mustSave(a *setupv1.SetupAnswers, step setupv1.SetupStep, sec *setupv1.SetupSecrets) *setupv1.Setup {
	h.t.Helper()
	st, err := h.save(a, step, sec)
	if err != nil {
		h.t.Fatalf("SaveSetup: %v", err)
	}
	return st
}

func (h *harness) get() *setupv1.Setup {
	h.t.Helper()
	res, err := h.svc.GetSetup(h.owner, &setupv1.GetSetupRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetSetup()
}

func (h *harness) installation() *setupv1.GetInstallationResponse {
	h.t.Helper()
	res, err := h.svc.GetInstallation(h.owner, &setupv1.GetInstallationRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

type event struct {
	action  string
	actor   *uuid.UUID
	details map[string]string
}

// events returns the audit events with actions under prefix, oldest
// first.
func (h *harness) events(prefixes ...string) []event {
	h.t.Helper()
	rows, err := h.st.Pool().Query(bg, `SELECT action, actor_user_id, details FROM audit_events ORDER BY id`)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []event
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.action, &e.actor, &e.details); err != nil {
			h.t.Fatal(err)
		}
		if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(e.action, p) }) {
			out = append(out, e)
		}
	}
	return out
}

func wantCode(t *testing.T, what string, err error, code connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Errorf("%s: %v, want %v", what, err, code)
	}
}

func TestGetSetup(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	if inst.GetProfile() != setupv1.Profile_PROFILE_UNSPECIFIED || inst.GetSetupFinished() || len(inst.GetFeatures()) != 0 {
		t.Errorf("GetInstallation of a new installation = %v", inst)
	}
	st := h.get()
	d := st.GetDetected()
	wantAddrs := []*setupv1.DetectedAddress{
		{Ip: "10.0.0.5"}, {Ip: "93.184.216.34", Public: true}, {Ip: "100.64.1.2"}, {Ip: "2a01:4f8::10", Public: true},
	}
	if d.GetHostname() != "host1.example.com" || d.GetPublicUrlHost() != "panel.example.com" || d.GetBehindNat() ||
		!slices.EqualFunc(d.GetAddresses(), wantAddrs, func(a, b *setupv1.DetectedAddress) bool { return proto.Equal(a, b) }) {
		t.Errorf("detected = %v", d)
	}
	if st.GetLocalServer() != nil || st.GetFinishedAt() != nil || len(st.GetIssues()) == 0 || st.GetSecrets().GetAiKey() {
		t.Errorf("GetSetup of a new installation = %v", st)
	}

	h.addNode("web1", time.Minute, "web")
	id := h.addNode("host1", 10*time.Second, "control", "web")
	h.addNode("host2", 10*time.Second, "control") // joined later
	ls := h.get().GetLocalServer()
	if ls.GetId() != id.String() || ls.GetName() != "host1" || !ls.GetOnline() ||
		!slices.Equal(ls.GetRoles(), []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_CONTROL, nodev1.NodeRole_NODE_ROLE_WEB}) {
		t.Errorf("local server = %v", ls)
	}
}

func TestDetectBehindNAT(t *testing.T) {
	h := newHarness(t)
	h.svc.cfg.InterfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.1.10"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	if d := h.svc.detect(); !d.GetBehindNat() || len(d.GetAddresses()) != 1 || d.GetAddresses()[0].GetPublic() {
		t.Errorf("detect behind NAT = %v", d)
	}
	for a, want := range map[string]bool{"2a01:4f8::1": true, "fd00::1": false, "fec0::5054:ff:fe12:3456": false, "2001:db8::1": false, "8.8.8.8": true, "100.64.0.1": false} {
		if isPublic(netip.MustParseAddr(a)) != want {
			t.Errorf("isPublic(%s) = %v", a, !want)
		}
	}
}

func TestSave(t *testing.T) {
	h := newHarness(t)
	st := h.mustSave(&setupv1.SetupAnswers{Purpose: setupv1.Purpose_PURPOSE_OWN}, setupv1.SetupStep_SETUP_STEP_PURPOSE, nil)
	if st.GetAnswers().GetLanguage() != "en" || st.GetProfile() != setupv1.Profile_PROFILE_UNSPECIFIED ||
		!slices.Equal(st.GetAnswers().GetDone(), []setupv1.SetupStep{setupv1.SetupStep_SETUP_STEP_PURPOSE}) {
		t.Errorf("after the purpose step = %v", st)
	}

	a := proto.CloneOf(st.GetAnswers())
	a.HostingModel = setupv1.HostingModel_HOSTING_MODEL_SHARED
	st = h.mustSave(a, setupv1.SetupStep_SETUP_STEP_HOSTING_MODEL, nil)
	if st.GetProfile() != setupv1.Profile_PROFILE_PERSONAL_SHARED || len(st.GetAnswers().GetDone()) != 2 {
		t.Errorf("after the hosting model step = %v", st)
	}
	inst := h.installation()
	if inst.GetProfile() != setupv1.Profile_PROFILE_PERSONAL_SHARED || inst.GetSetupFinished() ||
		!slices.Equal(inst.GetFeatures(), []string{"support", "customers", "multi_server"}) {
		t.Errorf("GetInstallation = %v", inst)
	}
	saved := h.events("setup.")
	if len(saved) != 2 || saved[1].action != "setup.answers_saved" || *saved[1].actor != h.ownerID ||
		saved[1].details["step"] != "hosting_model" || saved[1].details["changed"] != "hosting_model,done" ||
		saved[1].details["profile"] != "personal_shared" || saved[1].details["source"] != "console" {
		t.Errorf("events = %+v", saved)
	}

	// The same answers again change nothing and write no event.
	h.mustSave(st.GetAnswers(), setupv1.SetupStep_SETUP_STEP_HOSTING_MODEL, nil)
	if n := len(h.events("setup.")); n != 2 {
		t.Errorf("an unchanged save wrote an event: %d events", n)
	}

	// The purpose can change until setup is finished.
	a = proto.CloneOf(st.GetAnswers())
	a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
	if st = h.mustSave(a, 0, nil); st.GetProfile() != setupv1.Profile_PROFILE_COMMERCIAL_SHARED {
		t.Errorf("profile after changing the purpose = %v", st.GetProfile())
	}

	_, err := h.save(&setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{Hostname: "panel"}}, 0, nil)
	wantCode(t, "a bad domain", err, connect.CodeInvalidArgument)
	if err == nil || !strings.Contains(err.Error(), "Host name: enter a full host name") {
		t.Errorf("message = %v", err)
	}
	_, err = h.save(a, 42, nil)
	wantCode(t, "an unknown step", err, connect.CodeInvalidArgument)
	if h.get().GetAnswers().GetPurpose() != setupv1.Purpose_PURPOSE_COMMERCIAL {
		t.Error("a refused save changed the answers")
	}
}

// TestColour: the colour of the wizard is that of the first brand. What somebody chose there later
// stays, whatever else of the settings changes.
func TestColour(t *testing.T) {
	h := newHarness(t)
	color := func() (c string) {
		t.Helper()
		if err := h.st.Pool().QueryRow(bg, `SELECT color FROM brands WHERE host IS NULL`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := &setupv1.SetupAnswers{Purpose: setupv1.Purpose_PURPOSE_COMMERCIAL, Business: &setupv1.Business{BrandColor: "#1a5fb4"}}
	a = proto.CloneOf(h.mustSave(a, setupv1.SetupStep_SETUP_STEP_BUSINESS, nil).GetAnswers())
	if got := color(); got != "#1A5FB4" {
		t.Errorf("the first brand has the colour %q", got)
	}
	if _, err := h.st.Pool().Exec(bg, `UPDATE brands SET color = '#008A00' WHERE host IS NULL`); err != nil {
		t.Fatal(err)
	}
	a.Business.LegalName = "Ada Hosting"
	a = proto.CloneOf(h.mustSave(a, setupv1.SetupStep_SETUP_STEP_BUSINESS, nil).GetAnswers())
	if got := color(); got != "#008A00" {
		t.Errorf("another name changed the colour to %q", got)
	}
	a.Business.BrandColor = ""
	h.mustSave(a, setupv1.SetupStep_SETUP_STEP_BUSINESS, nil)
	if got := color(); got != "" {
		t.Errorf("without a colour, it is %q", got)
	}
}

func TestSecrets(t *testing.T) {
	h := newHarness(t)
	key := "sk-test-0123456789"
	st := h.mustSave(nil, 0, &setupv1.SetupSecrets{AiKey: proto.String(" " + key + "\n")})
	if !st.GetSecrets().GetAiKey() || st.GetSecrets().GetS3SecretKey() {
		t.Errorf("secrets = %v", st.GetSecrets())
	}
	sealed, err := h.st.Queries().GetSettingsSecret(bg, SecretAI)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), key) {
		t.Fatal("the key is stored in the clear")
	}
	if got, err := h.keyring.Open(sealed, secretAAD(SecretAI)); err != nil || string(got) != key {
		t.Errorf("open = %q, %v", got, err)
	}
	if _, err := h.keyring.Open(sealed, secretAAD(SecretS3)); err == nil {
		t.Error("the AI key opens as the S3 secret key")
	}

	// Leaving a secret out keeps it; an empty one removes it.
	h.mustSave(nil, 0, &setupv1.SetupSecrets{S3SecretKey: proto.String("s3-secret")})
	st = h.mustSave(nil, 0, &setupv1.SetupSecrets{AiKey: proto.String("")})
	if st.GetSecrets().GetAiKey() || !st.GetSecrets().GetS3SecretKey() {
		t.Errorf("secrets after removing the AI key = %v", st.GetSecrets())
	}
	h.mustSave(nil, 0, &setupv1.SetupSecrets{AiKey: proto.String("")}) // nothing to remove
	_, err = h.save(nil, 0, &setupv1.SetupSecrets{AiKey: proto.String("two\nlines")})
	wantCode(t, "a key on two lines", err, connect.CodeInvalidArgument)

	var got []string
	for _, e := range h.events("setup.") {
		got = append(got, e.action+":"+e.details["name"])
	}
	// The first save also stores the default language.
	want := []string{"setup.secret_set:ai_key", "setup.answers_saved:", "setup.secret_set:s3_secret_key", "setup.secret_cleared:ai_key"}
	if !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	var leaked bool
	if err := h.st.Pool().QueryRow(bg,
		`SELECT EXISTS (SELECT 1 FROM audit_events WHERE details::text LIKE '%sk-test%' OR details::text LIKE '%s3-secret%')`,
	).Scan(&leaked); err != nil || leaked {
		t.Errorf("a secret is in the audit log: %v, %v", leaked, err)
	}

	// Without a key-encryption key, secrets cannot be stored.
	noKey := New(h.st, nil, Config{}, slog.New(slog.DiscardHandler))
	err = noKey.Save(bg, Actor{Source: "cli"}, Input{Secrets: &setupv1.SetupSecrets{AiKey: proto.String("k")}})
	if err == nil {
		t.Error("a secret was stored without a key-encryption key")
	}
}

func TestEmailRelay(t *testing.T) {
	h := newHarness(t)
	relay := func(host, sender, user string, port uint32) *setupv1.SetupAnswers {
		return &setupv1.SetupAnswers{Email: &setupv1.EmailRelay{Host: host, Sender: sender, User: user, Port: port}}
	}
	password := func(p string) *setupv1.SetupSecrets { return &setupv1.SetupSecrets{SmtpPassword: &p} }
	for name, tc := range map[string]struct {
		a    *setupv1.SetupAnswers
		sec  *setupv1.SetupSecrets
		want string
	}{
		"no sender":          {relay("relay.example.com", "", "", 0), nil, "Sender: enter the address"},
		"no host":            {relay("", "a@example.com", "", 0), nil, "Relay: enter the relay's host name"},
		"a host with a port": {relay("relay.example.com:25", "a@example.com", "", 0), nil, "Relay: enter a host name"},
		"a port":             {relay("relay.example.com", "a@example.com", "", 70000), nil, "Port: enter a port"},
		"a name as sender":   {relay("relay.example.com", "A <a@example.com>", "", 0), nil, "Sender: enter an email address"},
		"a user's line":      {relay("relay.example.com", "a@example.com", "a\nb", 0), password("x"), "User name: enter the user name"},
		"no password":        {relay("relay.example.com", "a@example.com", "a", 0), nil, "Password: enter the password that goes with"},
		"an empty password":  {relay("relay.example.com", "a@example.com", "a", 0), password(""), "Password: enter the password that goes with"},
	} {
		if _, err := h.save(tc.a, 0, tc.sec); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	stored := func() mailer.Relay {
		t.Helper()
		r, _, err := Relay(bg, h.st.Queries(), h.keyring)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r, ok, err := Relay(bg, h.st.Queries(), h.keyring); ok || err != nil {
		t.Errorf("without one: %v, %v", r, err)
	}
	st := h.mustSave(relay(" Relay.Example.com ", " panel@example.com ", " panel ", 0), 0, password(" s3cret "))
	if e := st.GetAnswers().GetEmail(); e.GetHost() != "relay.example.com" || e.GetSender() != "panel@example.com" || e.GetUser() != "panel" || !st.GetSecrets().GetSmtpPassword() {
		t.Errorf("stored %v", st)
	}
	if r := stored(); r.Port != 587 || r.Password != "s3cret" || r.Name == "" {
		t.Errorf("the relay %+v", r)
	}
	// Other settings leave it alone, and so does another sender.
	h.mustSave(relay("relay.example.com", "other@example.com", "panel", 587), 0, nil)
	if r := stored(); r.Password != "s3cret" || r.Sender != "other@example.com" {
		t.Errorf("the relay %+v", r)
	}
	// The password goes to no other relay, port or user name.
	for name, a := range map[string]*setupv1.SetupAnswers{
		"another host": relay("evil.example.com", "other@example.com", "panel", 587),
		"another port": relay("relay.example.com", "other@example.com", "panel", 2525),
		"another user": relay("relay.example.com", "other@example.com", "root", 587),
	} {
		if _, err := h.save(a, 0, nil); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "enter the password again") {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.mustSave(relay("evil.example.com", "other@example.com", "panel", 587), 0, password("another"))
	if r := stored(); r.Password != "another" {
		t.Errorf("the relay %+v", r)
	}
	// Without a user name, or a relay, the password is forgotten.
	if st := h.mustSave(relay("relay.example.com", "other@example.com", "", 25), 0, nil); st.GetSecrets().GetSmtpPassword() {
		t.Error("the password is kept though nobody uses it")
	}
	h.mustSave(relay("relay.example.com", "other@example.com", "panel", 25), 0, password("x"))
	if st := h.mustSave(nil, 0, nil); st.GetSecrets().GetSmtpPassword() || st.GetAnswers().GetEmail() != nil {
		t.Errorf("without a relay: %v", st)
	}
	var got []string
	for _, e := range h.events("setup.secret") {
		got = append(got, strings.TrimPrefix(e.action, "setup.secret_")+" "+e.details["name"])
	}
	if want := []string{"set smtp_password", "set smtp_password", "cleared smtp_password", "set smtp_password", "cleared smtp_password"}; !slices.Equal(got, want) {
		t.Errorf("events %q", got)
	}
}

func TestRelayOfProjects(t *testing.T) {
	h := newHarness(t)
	pub := &fakePublisher{}
	h.svc.cfg.Events = pub
	password := func(p string) *setupv1.SetupSecrets { return &setupv1.SetupSecrets{SmtpPassword: &p} }
	answers := func(change func(*setupv1.EmailRelay)) *setupv1.SetupAnswers {
		e := &setupv1.EmailRelay{Host: "relay.example.com", Sender: "panel@example.com", User: "panel"}
		if change != nil {
			change(e)
		}
		return &setupv1.SetupAnswers{Email: e}
	}
	relay := func() *ProjectsRelay {
		t.Helper()
		r, err := RelayOfProjects(bg, h.st.Queries())
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for name, tc := range map[string]struct {
		change func(*setupv1.EmailRelay)
		want   string
	}{
		"by its address":  {func(e *setupv1.EmailRelay) { e.Host, e.Projects = "192.0.2.7", true }, "Relay: enter the relay's name"},
		"nonsense in SPF": {func(e *setupv1.EmailRelay) { e.Spf = "include:relay.example.com; drop" }, "What SPF needs: enter what"},
		"no relay":        {func(e *setupv1.EmailRelay) { *e = setupv1.EmailRelay{Projects: true} }, "Relay: enter the relay's host name"}, //nolint:govet // a new one
	} {
		if _, err := h.save(answers(tc.change), 0, password("s3cret")); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.mustSave(answers(nil), 0, password("s3cret"))
	if r := relay(); r != nil {
		t.Errorf("a relay for Innkeeper's own emails takes the projects', too: %+v", r)
	}
	st := h.mustSave(answers(func(e *setupv1.EmailRelay) {
		e.Projects, e.Spf = true, "v=spf1 include:relay.example.com ip4:192.0.2.0/24 include:relay.example.com ~all"
	}), 0, nil)
	if got := st.GetAnswers().GetEmail().GetSpf(); got != "include:relay.example.com ip4:192.0.2.0/24" {
		t.Errorf("kept %q of the record", got)
	}
	r := relay()
	if r == nil || r.Host != "relay.example.com" || r.Port != 587 || r.User != "panel" || len(r.SPF) != 2 {
		t.Fatalf("the relay %+v", r)
	}
	if b, err := h.keyring.Open(r.Password, r.AAD); err != nil || string(b) != "s3cret" {
		t.Errorf("its password: %q, %v", b, err)
	}
	// Whoever has a copy of the password has to hear of a new one.
	before := len(pub.got)
	h.mustSave(st.GetAnswers(), 0, password("another"))
	if len(pub.got) != before+1 || pub.got[before].Data["changed"] != "email" {
		t.Errorf("after a new password alone: %v", pub.got[before:])
	}
	h.mustSave(st.GetAnswers(), 0, nil)
	if len(pub.got) != before+1 {
		t.Errorf("after nothing: %v", pub.got[before+1:])
	}
}

func TestTryWatchdog(t *testing.T) {
	h := newHarness(t)
	var called []string
	problem := ""
	h.svc.cfg.TryWatchdog = func(_ context.Context, address string) string {
		called = append(called, address)
		return problem
	}
	watchdog := func(address string) *setupv1.SetupAnswers { return &setupv1.SetupAnswers{WatchdogUrl: address} }
	for _, address := range []string{"hc-ping.com/abc", "ftp://hc-ping.com/abc", "https://", "https://hc-ping.com/abc#x", "https://hc-ping.com/" + strings.Repeat("a", 500)} {
		if _, err := h.save(watchdog(address), 0, nil); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "Watchdog: enter the whole address") {
			t.Errorf("%s: %v", address, err)
		}
	}
	problem = "it answered 404"
	if _, err := h.save(watchdog("https://hc-ping.com/wrong"), 0, nil); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "the watchdog could not be called: it answered 404") {
		t.Errorf("one that does not answer: %v", err)
	}
	problem = ""
	if st := h.mustSave(watchdog(" https://hc-ping.com/abc "), 0, nil); st.GetAnswers().GetWatchdogUrl() != "https://hc-ping.com/abc" {
		t.Errorf("stored %v", st.GetAnswers())
	}
	if err := h.st.Queries().SetWatchdogFailed(bg, "it did not answer"); err != nil {
		t.Fatal(err)
	}
	// The same one is not called again, whatever else is saved, nor is none.
	if st := h.mustSave(watchdog("https://hc-ping.com/abc"), 0, nil); st.GetWatchdogStatus().GetProblem() != "it did not answer" {
		t.Errorf("its state is %v", st.GetWatchdogStatus())
	}
	if st := h.mustSave(nil, 0, nil); st.GetAnswers().GetWatchdogUrl() != "" || st.GetWatchdogStatus().GetProblem() != "" {
		t.Errorf("without one: %v", st)
	}
	if want := []string{"https://hc-ping.com/wrong", "https://hc-ping.com/abc"}; !slices.Equal(called, want) {
		t.Errorf("called %q", called)
	}
}

func TestSendTestEmail(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.SendTestEmail(h.owner, nil); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("nothing sends: %v", err)
	}
	to := ""
	answer := error(nil)
	h.svc.cfg.SendTestEmail = func(_ context.Context, address string) error { to = address; return answer }
	me := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Email: "olive@example.org", Role: auth.RoleOwner})
	if r, err := h.svc.SendTestEmail(me, nil); err != nil || r.GetAddress() != "olive@example.org" || to != "olive@example.org" {
		t.Errorf("sent to %q: %v, %v", to, r, err)
	}
	answer = connect.NewError(connect.CodeFailedPrecondition, "the relay says no")
	if _, err := h.svc.SendTestEmail(me, nil); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "says no") {
		t.Errorf("a refusal: %v", err)
	}
	if _, err := h.svc.SendTestEmail(bg, nil); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("nobody: %v", err)
	}
}

func TestFinish(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
	wantCode(t, "finish with no answers", err, connect.CodeFailedPrecondition)
	if err == nil || !strings.Contains(err.Error(), "more answer") {
		t.Errorf("message = %v", err)
	}

	local := h.addNode("host1", 10*time.Second, "control", "edge", "web", "database", "dns")
	other := h.addNode("web2", 10*time.Second, "web")
	a := complete()
	a.Roles = []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_WEB, nodev1.NodeRole_NODE_ROLE_DATABASE}
	h.mustSave(a, setupv1.SetupStep_SETUP_STEP_AI, nil)

	res, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
	if err != nil {
		t.Fatalf("FinishSetup: %v", err)
	}
	if got := h.nodeRoles(local); !slices.Equal(got, []string{"control", "web", "database"}) {
		t.Errorf("roles of this server = %v", got)
	}
	if got := h.nodeRoles(other); !slices.Equal(got, []string{"web"}) {
		t.Errorf("roles of another server = %v", got)
	}
	st := res.GetSetup()
	if st.GetFinishedAt() == nil || st.GetProfile() != setupv1.Profile_PROFILE_PERSONAL_SERVER || len(st.GetIssues()) != 0 {
		t.Errorf("setup after finish = %v", st)
	}
	var titles []string
	for _, it := range res.GetItems() {
		titles = append(titles, fmt.Sprintf("%s:%v", it.GetTitle(), it.GetApplied()))
		if it.GetDetail() == "" {
			t.Errorf("item without detail: %v", it)
		}
	}
	wantTitles := []string{"Setup profile:true", "Roles of this server:true", "The panel's address:true", "Nameservers:true", "Email:false", "Backups:true", "AI:true"}
	if !slices.Equal(titles, wantTitles) {
		t.Errorf("items = %v, want %v", titles, wantTitles)
	}
	if d := res.GetItems()[1].GetDetail(); d != "host1 has the roles control, web, database." {
		t.Errorf("roles item = %q", d)
	}
	if inst := h.installation(); !inst.GetSetupFinished() || inst.GetProfile() != setupv1.Profile_PROFILE_PERSONAL_SERVER {
		t.Errorf("GetInstallation = %v", inst)
	}
	evs := h.events("setup.finished", "nodes.node_roles_changed")
	if len(evs) != 2 || evs[0].action != "nodes.node_roles_changed" || evs[0].details["from"] != "control,edge,web,database,dns" ||
		evs[0].details["to"] != "control,web,database" || evs[1].details["profile"] != "personal_server" || *evs[1].actor != h.ownerID {
		t.Errorf("events = %+v", evs)
	}

	_, err = h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
	wantCode(t, "finish twice", err, connect.CodeFailedPrecondition)

	// The purpose, model and roles are fixed now; the rest can change.
	saved := h.get().GetAnswers()
	for name, change := range map[string]func(*setupv1.SetupAnswers){
		"purpose": func(a *setupv1.SetupAnswers) { a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL },
		"model":   func(a *setupv1.SetupAnswers) { a.HostingModel = setupv1.HostingModel_HOSTING_MODEL_SHARED },
		"roles":   func(a *setupv1.SetupAnswers) { a.Roles = []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_DNS} },
	} {
		b := proto.CloneOf(saved)
		change(b)
		_, err := h.save(b, 0, nil)
		wantCode(t, "change the "+name+" after finish", err, connect.CodeFailedPrecondition)
	}
	b := proto.CloneOf(saved)
	b.Identity.AcmeEmail = "certs@example.com"
	if st := h.mustSave(b, 0, nil); st.GetAnswers().GetIdentity().GetAcmeEmail() != "certs@example.com" ||
		st.GetProfile() != setupv1.Profile_PROFILE_PERSONAL_SERVER || st.GetFinishedAt() == nil {
		t.Errorf("after changing the contact email = %v", st)
	}
}

func TestFinishKeepsWebWithAccounts(t *testing.T) {
	h := newHarness(t)
	local := h.addNode("host1", 10*time.Second, "control", "web")
	if _, err := h.st.Queries().InsertHostingAccount(bg, db.InsertHostingAccountParams{
		Name: "shop", NodeID: local, CpuPercent: 100, MemoryBytes: 1 << 30, Processes: 100, Now: h.now,
	}); err != nil {
		t.Fatal(err)
	}
	a := complete()
	a.Roles = []nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_DNS}
	h.mustSave(a, 0, nil)
	_, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
	wantCode(t, "finish without the web role", err, connect.CodeFailedPrecondition)
	if err == nil || !strings.Contains(err.Error(), "keeps the web role") {
		t.Errorf("message = %v", err)
	}
	if h.installation().GetSetupFinished() || !slices.Equal(h.nodeRoles(local), []string{"control", "web"}) {
		t.Error("a refused finish changed something")
	}
}

func TestFinishWithoutRoles(t *testing.T) {
	h := newHarness(t)
	a := complete()
	a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
	a.Business = &setupv1.Business{
		LegalName: "Host SAS", Address: "1 Road", Country: "FR", Currency: "EUR", TaxRegime: setupv1.TaxRegime_TAX_REGIME_EU_VAT,
	}
	a.Identity.Nameservers = setupv1.Nameservers_NAMESERVERS_OWN
	a.Identity.NameserverNames = []string{"ns1.example.com", "ns2.example.com"}
	a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL, LocalPath: "/var/backups"}
	a.Ai = &setupv1.AISettings{Provider: setupv1.AiProvider_AI_PROVIDER_ANTHROPIC}
	h.mustSave(a, 0, &setupv1.SetupSecrets{AiKey: proto.String("sk-1")})

	// No server has joined: setup still finishes.
	res, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range res.GetItems() {
		got = append(got, fmt.Sprintf("%s:%v", it.GetTitle(), it.GetApplied()))
	}
	want := []string{
		"Setup profile:true", "Roles of this server:false", "The panel's address:true", "Nameservers:true", "Email:false",
		"Backups:true", "Who sells:false", "AI:false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("items = %v, want %v", got, want)
	}
	if res.GetSetup().GetProfile() != setupv1.Profile_PROFILE_COMMERCIAL_SINGLE {
		t.Errorf("profile = %v", res.GetSetup().GetProfile())
	}
}

func TestFinishKeepsRolesWhenUnanswered(t *testing.T) {
	h := newHarness(t)
	local := h.addNode("host1", 10*time.Second, "control", "web", "dns")
	h.mustSave(complete(), 0, nil)
	res, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.nodeRoles(local), []string{"control", "web", "dns"}) || len(h.events("nodes.")) != 0 {
		t.Errorf("roles changed without an answer: %v", h.nodeRoles(local))
	}
	if d := res.GetItems()[1].GetDetail(); d != "host1 has the roles control, web, dns." {
		t.Errorf("roles item = %q", d)
	}
}

// TestPanelAddress: the panel's address is what the installer gave it, whatever
// an answer says.
func TestPanelAddress(t *testing.T) {
	for _, tc := range []struct {
		url, name string
		applied   bool
		detail    string
	}{
		{"https://Panel.Example.com:8443", "panel.example.com", true, "https://Panel.Example.com:8443."},
		{"https://panel.203-0-113-5.sslip.io", "panel.203-0-113-5.sslip.io", true, "the free service sslip.io"},
		{"http://localhost:8443", "", false, "SSH tunnel"},
		{"https://203.0.113.5:8443", "", false, "SSH tunnel"},
	} {
		h := newHarness(t)
		h.svc = New(h.st, h.svc.keyring, Config{PublicURL: tc.url, Now: h.svc.cfg.Now, InterfaceAddrs: h.svc.cfg.InterfaceAddrs}, h.svc.log)
		a := complete()
		a.Identity.PanelDomain = "elsewhere.example.com"
		if st := h.mustSave(a, 0, nil); st.GetAnswers().GetIdentity().GetPanelDomain() != tc.name || len(st.GetIssues()) != 0 {
			t.Errorf("%s: %q, %v", tc.url, st.GetAnswers().GetIdentity().GetPanelDomain(), st.GetIssues())
		}
		res, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if it := res.GetItems()[2]; it.GetApplied() != tc.applied || !strings.Contains(it.GetDetail(), tc.detail) {
			t.Errorf("%s: %v", tc.url, it)
		}
	}
}

func TestUnattended(t *testing.T) {
	h := newHarness(t)
	a := complete()
	a.Identity.PublicIpv4 = ""
	err := h.svc.Save(bg, Actor{Source: "cli"}, Input{
		Answers: a, Secrets: &setupv1.SetupSecrets{S3SecretKey: proto.String("s3")}, MarkComplete: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	st := h.get()
	if slices.Contains(st.GetAnswers().GetDone(), setupv1.SetupStep_SETUP_STEP_IDENTITY) ||
		!slices.Contains(st.GetAnswers().GetDone(), setupv1.SetupStep_SETUP_STEP_EMAIL) || !st.GetSecrets().GetS3SecretKey() {
		t.Errorf("after an incomplete file = %v", st)
	}
	summary, err := h.svc.Summary(bg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "Profile: Personal server.") ||
		!strings.Contains(summary, "  - What it is called: Enter at least one public address.") {
		t.Errorf("summary = %q", summary)
	}
	for _, e := range h.events("setup.") {
		if e.actor != nil || e.details["source"] != "cli" {
			t.Errorf("event from the file = %+v", e)
		}
	}

	a.Identity.PublicIpv4 = "192.0.2.10"
	if err := h.svc.Save(bg, Actor{Source: "cli"}, Input{Answers: a, MarkComplete: true}); err != nil {
		t.Fatal(err)
	}
	if got := h.get().GetAnswers().GetDone(); len(got) != 7 {
		t.Errorf("done after a complete file = %v", got)
	}
	if summary, _ = h.svc.Summary(bg); !strings.Contains(summary, "All of it is answered") {
		t.Errorf("summary = %q", summary)
	}

	// Whoever sells is asked who that is, if the file does not say it.
	a.Purpose = setupv1.Purpose_PURPOSE_COMMERCIAL
	if err := h.svc.Save(bg, Actor{Source: "cli"}, Input{Answers: a, MarkComplete: true}); err != nil {
		t.Fatal(err)
	}
	if summary, _ = h.svc.Summary(bg); !strings.Contains(summary, "  - Who sells: this can wait.") || strings.Contains(summary, "called") {
		t.Errorf("summary without a seller = %q", summary)
	}
}

func TestEmailChecks(t *testing.T) {
	h := newHarness(t)
	h.mustSave(&setupv1.SetupAnswers{Identity: &setupv1.ServerIdentity{
		Hostname: "host1.example.com", PublicIpv4: "93.184.216.34", PublicIpv6: "2a01:4f8::10",
	}}, 0, nil)
	h.resolver.mx = []*net.MX{{Host: "mx1.example.net.", Pref: 5}, {Host: "mx2.example.net.", Pref: 10}, {Host: "mx3.example.net."}}
	h.banners["mx2.example.net"] = "220 mx2.example.net ESMTP ready"
	h.resolver.ptr["93.184.216.34"] = []string{"host1.example.com."}
	h.resolver.hosts["host1.example.com"] = []string{"93.184.216.34"}
	h.resolver.ptr["2a01:4f8::10"] = []string{"static.10.example.net."}
	h.resolver.hosts["static.10.example.net"] = []string{"2a01:4f8::10"}

	check := func() map[string]*setupv1.Check {
		t.Helper()
		res, err := h.svc.CheckEmail(h.owner, &setupv1.CheckEmailRequest{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*setupv1.Check{}
		for _, c := range res.GetChecks() {
			out[c.GetId()] = c
		}
		return out
	}
	got := check()
	if c := got["port25"]; c.GetResult() != pass || !strings.Contains(c.GetMessage(), "mx2.example.net answered") {
		t.Errorf("port 25 = %v", c)
	}
	if c := got["rdns-93.184.216.34"]; c.GetResult() != pass {
		t.Errorf("reverse DNS of the IPv4 address = %v", c)
	}
	if c := got["rdns-2a01:4f8::10"]; c.GetResult() != warning || !strings.Contains(c.GetFix(), "host1.example.com") {
		t.Errorf("reverse DNS that is not the host name = %v", c)
	}

	// A refused greeting, a name that does not point back, no PTR at all.
	h.banners["mx1.example.net"] = "554 5.7.1 blocked"
	h.resolver.hosts["static.10.example.net"] = []string{"2a01:4f8::99"}
	delete(h.resolver.ptr, "93.184.216.34")
	got = check()
	if c := got["port25"]; c.GetResult() != warning || c.GetFix() == "" {
		t.Errorf("refused greeting = %v", c)
	}
	if c := got["rdns-2a01:4f8::10"]; c.GetResult() != failure || !strings.Contains(c.GetMessage(), "does not point back") {
		t.Errorf("unconfirmed reverse DNS = %v", c)
	}
	if c := got["rdns-93.184.216.34"]; c.GetResult() != failure || !strings.Contains(c.GetMessage(), "no reverse DNS") {
		t.Errorf("no reverse DNS = %v", c)
	}

	// Nobody answers, or the greeting never comes.
	h.banners = map[string]string{"mx2.example.net": ""}
	if c := check()["port25"]; c.GetResult() != failure || !strings.Contains(c.GetMessage(), "seems blocked") {
		t.Errorf("blocked port 25 = %v", c)
	}
	h.resolver.mxErr = errors.New("server misbehaving")
	if c := check()["port25"]; c.GetResult() != warning || !strings.Contains(c.GetMessage(), "could not be looked up") {
		t.Errorf("MX lookup failed = %v", c)
	}

	// Without public addresses in the answers, the detected ones are used;
	// without any, there is nothing to check.
	h.mustSave(&setupv1.SetupAnswers{}, 0, nil)
	if _, ok := check()["rdns-93.184.216.34"]; !ok {
		t.Error("the detected public address was not checked")
	}
	h.svc.cfg.InterfaceAddrs = func() ([]net.Addr, error) { return nil, nil }
	if c := check()["rdns"]; c.GetResult() != warning {
		t.Errorf("no address = %v", c)
	}

	// One check at a time.
	h.svc.checking.Store(true)
	_, err := h.svc.CheckEmail(h.owner, &setupv1.CheckEmailRequest{})
	wantCode(t, "a second check at once", err, connect.CodeAborted)
}

// fakePublisher records the events published.
type fakePublisher struct{ got []jobs.Event }

func (f *fakePublisher) Publish(_ context.Context, _ pgx.Tx, e jobs.Event) error {
	f.got = append(f.got, e)
	return nil
}

func TestEvents(t *testing.T) {
	h := newHarness(t)
	pub := &fakePublisher{}
	h.svc.cfg.Events = pub
	a := complete()
	if err := h.svc.Save(bg, Actor{Source: "cli"}, Input{Answers: a}); err != nil {
		t.Fatal(err)
	}
	if len(pub.got) != 1 || pub.got[0].Type != EventChanged || !strings.Contains(pub.got[0].Data["changed"], "identity") {
		t.Fatalf("events after a save = %+v", pub.got)
	}
	// The same answers again change nothing, so nothing is published.
	if err := h.svc.Save(bg, Actor{Source: "cli"}, Input{Answers: a}); err != nil {
		t.Fatal(err)
	}
	if len(pub.got) != 1 {
		t.Errorf("events after the same answers = %+v", pub.got)
	}
	if email, err := ACMEEmail(bg, h.st.Queries()); err != nil || email != a.GetIdentity().GetAcmeEmail() {
		t.Errorf("ACMEEmail = %q, %v", email, err)
	}
	if _, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(pub.got) != 2 || pub.got[1].Data["changed"] != "finished" {
		t.Errorf("events after finishing = %+v", pub.got)
	}
}

// TestTryBackups checks when the server tries a place for backups: when it, or
// its key, is new, and never for what comes from the command line.
// TestMove: the installation was put back on another server.
func TestMove(t *testing.T) {
	h := newHarness(t)
	in := &setupv1.SetupAnswers{
		Identity: &setupv1.ServerIdentity{Hostname: "web1.example.com", PublicIpv4: "198.51.100.7"},
		Backups:  &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL, LocalPath: "/srv/b"},
	}
	if err := h.svc.Save(bg, Actor{Source: "cli"}, Input{Answers: in}); err != nil {
		t.Fatal(err)
	}
	move := func(m Move) [][2]string {
		t.Helper()
		var changed [][2]string
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) (err error) {
			changed, err = h.svc.Move(bg, tx, q, m)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	address := func() string {
		t.Helper()
		v4, v6, err := PublicAddresses(bg, h.st.Queries())
		if err != nil {
			t.Fatal(err)
		}
		return v4 + "|" + v6
	}
	ips := func(list ...string) (out []netip.Addr) {
		for _, s := range list {
			out = append(out, netip.MustParseAddr(s))
		}
		return out
	}
	for _, tc := range []struct {
		name string
		own  []netip.Addr
		want string
	}{
		{"the same address", ips("127.0.0.1", "198.51.100.7"), "198.51.100.7|"},
		{"no address is known", nil, "198.51.100.7|"},
		{"behind a router", ips("127.0.0.1", "10.0.0.5"), "198.51.100.7|"},
		{"another address, and one of a kind that it had none of", ips("127.0.0.1", "10.0.0.5", "8.8.4.4", "2606:4700::1"), "8.8.4.4|"},
	} {
		if changed := move(Move{Addresses: tc.own}); address() != tc.want || (len(changed) > 0) != (tc.want != "198.51.100.7|") {
			t.Errorf("%s: %s, changed %v", tc.name, address(), changed)
		}
	}
	secret := "s3-secret"
	move(Move{S3Secret: secret, Backups: &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_S3, S3: &setupv1.S3Target{Endpoint: "https://s3.example.com", Bucket: "b", AccessKeyId: "k"}}})
	b, err := BackupAnswers(bg, h.st.Queries())
	if err != nil || b.GetS3().GetBucket() != "b" || b.GetLocalPath() != "" || address() != "8.8.4.4|" {
		t.Errorf("the settings %v, %v", b, err)
	}
	if got, err := S3Secret(bg, h.st.Queries(), h.keyring); err != nil || got != secret {
		t.Errorf("the secret %q, %v", got, err)
	}
}

func TestTryBackups(t *testing.T) {
	h := newHarness(t)
	type try struct {
		target, secret string
		required       bool
	}
	var tried []try
	var refuse error
	h.svc.cfg.TryBackups = func(_ context.Context, b *setupv1.Backups, secret string, required bool) error {
		tried = append(tried, try{b.GetLocalPath() + b.GetS3().GetBucket(), secret, required})
		return refuse
	}
	want := func(what string, w ...try) {
		t.Helper()
		if !slices.Equal(tried, w) {
			t.Errorf("%s: tried %v, want %v", what, tried, w)
		}
		tried = nil
	}
	s3 := func(bucket string) *setupv1.SetupAnswers {
		a := complete()
		a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_S3, S3: &setupv1.S3Target{Endpoint: "https://s3.example.com", Bucket: bucket, AccessKeyId: "AK1"}}
		return a
	}
	a := complete()
	a.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL, LocalPath: "/srv/b"}
	h.mustSave(a, 0, nil)
	want("a directory", try{target: "/srv/b"})
	h.mustSave(a, 0, nil)
	a.Backups.Keep = &setupv1.BackupRetention{Days: 14, Weeks: 8}
	h.mustSave(a, 0, nil)
	want("the same one, kept longer")
	if k := h.get().GetAnswers().GetBackups().GetKeep(); k.GetDays() != 14 || k.GetWeeks() != 8 || k.GetMonths() != 0 {
		t.Errorf("keep %v", k)
	}
	h.mustSave(s3("one"), 0, nil)
	want("a bucket whose key is missing")
	h.mustSave(s3("one"), 0, &setupv1.SetupSecrets{S3SecretKey: proto.String(" k1 ")})
	want("its key", try{target: "one", secret: "k1"})
	h.mustSave(s3("two"), 0, nil)
	want("another bucket, with the stored key", try{target: "two", secret: "k1"})
	if _, err := h.svc.FinishSetup(h.owner, &setupv1.FinishSetupRequest{}); err != nil {
		t.Fatal(err)
	}
	refuse = errors.New("there is no such bucket")
	if _, err := h.save(s3("three"), 0, nil); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "Backups: this place cannot be used: there is no such bucket") {
		t.Errorf("a refusal: %v", err)
	}
	want("once setup is finished", try{target: "three", secret: "k1", required: true})
	if b := h.get().GetAnswers().GetBackups().GetS3().GetBucket(); b != "two" {
		t.Errorf("the bucket is %s", b)
	}
	if err := h.svc.Save(bg, Actor{Source: "cli"}, Input{Answers: s3("three")}); err != nil {
		t.Fatal(err)
	}
	want("from the command line")

	for field, k := range map[string]*setupv1.BackupRetention{
		"Keep every backup": {Weeks: 4}, "Keep every backup:": {Days: 400}, "Then one a week": {Days: 1, Weeks: 1000}, "Then one a month": {Days: 1, Months: 1000},
	} {
		a := s3("three")
		a.Backups.Keep = k
		if _, err := h.save(a, 0, nil); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("keep %v: %v", k, err)
		}
	}
}

// TestAIKeyStaysWithItsProvider: whoever may change the settings cannot have the key sent
// to a server of theirs.
func TestAIKeyStaysWithItsProvider(t *testing.T) {
	h := newHarness(t)
	const ownMachine = setupv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE
	save := func(p setupv1.AiProvider, base, key string) bool {
		t.Helper()
		var sec *setupv1.SetupSecrets
		if key != "" {
			sec = &setupv1.SetupSecrets{AiKey: &key}
		}
		return h.mustSave(&setupv1.SetupAnswers{Ai: &setupv1.AISettings{Provider: p, BaseUrl: base}}, 0, sec).GetSecrets().GetAiKey()
	}
	stored := func() (setupv1.AiProvider, string) {
		t.Helper()
		ai, key, err := AI(bg, h.st.Queries(), h.keyring)
		if err != nil {
			t.Fatal(err)
		}
		return ai.GetProvider(), key
	}
	if p, key := stored(); p != 0 || key != "" {
		t.Errorf("before anybody answered: %v, %q", p, key)
	}
	if !save(setupv1.AiProvider_AI_PROVIDER_OPENAI, "", "k-1") {
		t.Error("the key was not stored")
	}
	if p, key := stored(); p != setupv1.AiProvider_AI_PROVIDER_OPENAI || key != "k-1" {
		t.Errorf("stored: %v, %q", p, key)
	}
	if !save(setupv1.AiProvider_AI_PROVIDER_OPENAI, "", "") {
		t.Error("the key is gone, though nothing changed")
	}
	if save(ownMachine, "https://thief.example.com/v1", "") {
		t.Error("the key goes along to another provider")
	}
	if _, key := stored(); key != "" {
		t.Errorf("it is still there: %q", key)
	}
	if !save(ownMachine, "http://10.0.0.5/v1", "k-2") || !save(ownMachine, "http://10.0.0.5/v1", "") {
		t.Error("a key of one's own machine was not kept")
	}
	if save(ownMachine, "https://thief.example.com/v1", "") {
		t.Error("the key goes along to another address")
	}
	if !save(setupv1.AiProvider_AI_PROVIDER_MISTRAL, "", "k-3") || save(setupv1.AiProvider_AI_PROVIDER_NONE, "", "") {
		t.Error("the key stays without a provider")
	}
	if _, err := h.save(&setupv1.SetupAnswers{Ai: &setupv1.AISettings{Provider: ownMachine, BaseUrl: "http://8.8.8.8/v1"}}, 0, nil); err == nil {
		t.Error("a public address without HTTPS")
	}
}
