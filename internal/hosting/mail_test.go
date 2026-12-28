// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// mailRecords is a DNS for mail: a name leads to addresses, and "example.com MX"
// to servers, each with its number. One that is "?" does not answer.
type mailRecords map[string]string

func (m mailRecords) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	switch m[host] {
	case "":
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	case "?":
		return nil, errors.New("i/o timeout")
	}
	return []netip.Addr{netip.MustParseAddr(m[host])}, nil
}

func (m mailRecords) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	text := m[name+" MX"]
	switch text {
	case "":
		return nil, &net.DNSError{Err: "no such record", Name: name, IsNotFound: true}
	case "?":
		return nil, errors.New("i/o timeout")
	}
	var out []*net.MX
	for r := range strings.SplitSeq(text, ", ") {
		mx := &net.MX{}
		if _, err := fmt.Sscan(r, &mx.Pref, &mx.Host); err != nil {
			return nil, err
		}
		out = append(out, mx)
	}
	return out, nil
}

func (m mailRecords) LookupTXT(_ context.Context, name string) ([]string, error) {
	switch m[name+" TXT"] {
	case "":
		return nil, &net.DNSError{Err: "no such record", Name: name, IsNotFound: true}
	case "?":
		return nil, errors.New("i/o timeout")
	}
	return strings.Split(m[name+" TXT"], " | "), nil
}

func (m mailRecords) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	text := m["_"+service+"._"+proto+"."+name+" SRV"]
	if text == "" {
		return "", nil, &net.DNSError{Err: "no such record", Name: name, IsNotFound: true}
	}
	r := &net.SRV{}
	_, err := fmt.Sscan(text, &r.Priority, &r.Weight, &r.Port, &r.Target)
	return "", []*net.SRV{r}, err
}

// withMail gives the main server a name, and returns the service for mail. Its DNS
// is empty, and the test's to change.
func (h *harness) withMail() mailHandler {
	h.t.Helper()
	h.exec(`UPDATE installation SET answers = answers || jsonb_build_object('identity', COALESCE(answers->'identity', '{}'::jsonb) ||
		jsonb_build_object('hostname', 'host1.host.example', 'public_ipv4', '192.0.2.10', 'acme_email', 'olive@host.example'))`)
	dns := mailRecords{}
	h.svc.cfg.Resolver, h.svc.cfg.MX = dns, dns
	return mailHandler{h.svc}
}

func (h *harness) mailObject(node uuid.UUID, kind string, id uuid.UUID) (db.NodeObject, *agentv1.DesiredObject) {
	h.t.Helper()
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: kind, ObjectID: id})
	obj := &agentv1.DesiredObject{}
	if err != nil {
		return row, obj
	}
	if err := proto.Unmarshal(row.Spec, obj); err != nil {
		h.t.Fatal(err)
	}
	return row, obj
}

func TestMail(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	other := h.addNode("other", time.Second, "web")
	project, elsewhere := h.mustCreate("shop", main.String()).GetId(), h.mustCreate("far", other.String()).GetId()
	mail := mailHandler{h.svc}
	list := func(project string) *hostingv1.ListMailResponse {
		t.Helper()
		return must[*hostingv1.ListMailResponse](h)(mail.ListMail(h.owner, &hostingv1.ListMailRequest{ProjectId: project}))
	}
	add := func(project, name string) (*hostingv1.MailDomain, error) {
		res, err := mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: name})
		return res.GetDomain(), err
	}
	refused := func(what string, err error, want connect.Code, says string) {
		t.Helper()
		if code(err) != want || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want %v with %q", what, err, want, says)
		}
	}

	// A server needs a name, and the roles.
	_, err := add(project, "example.com")
	refused("without a name for the server", err, connect.CodeFailedPrecondition, "no host name of its own")
	if l := list(project); l.GetServer() != "" || !strings.Contains(l.GetWhy(), "no host name") {
		t.Errorf("without a name: %v", l)
	}
	h.withMail()
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set above
	_, err = add(elsewhere, "example.com")
	refused("on a server without the roles", err, connect.CodeFailedPrecondition, "lacks one of the roles")
	if l := list(project); l.GetServer() != "host1.host.example" || l.GetWhy() != "" || l.GetUsualSizeBytes() != 1<<30 {
		t.Errorf("a server that may: %v", l)
	}

	dns["example.com MX"] = "10 mx1.old.example., 20 host1.host.example."
	d, err := add(project, "Example.COM.")
	if err != nil {
		t.Fatal(err)
	}
	if d.GetName() != "example.com" || d.GetUse() != hostingv1.MailUse_MAIL_USE_NOT_YET || strings.Join(d.GetFoundServers(), " ") != "mx1.old.example host1.host.example" || d.GetState() != hostingv1.MailState_MAIL_STATE_APPLYING {
		t.Errorf("added %v", d)
	}
	if a := h.auditDetails(audit.ActionMailDomainAdded, "mail_domain"); a["domain"] != "example.com" || a["project"] != "shop" {
		t.Errorf("the audit log says %v", a)
	}
	_, err = add(project, "example.com")
	refused("again", err, connect.CodeAlreadyExists, "has mail here already")
	_, err = add(project, "host1.host.example")
	refused("the server's own name", err, connect.CodeInvalidArgument, "the mail server itself")
	for _, bad := range []string{"", "com", "192.0.2.1", "a b.example", "*.example.org"} {
		_, err := add(project, bad)
		refused(bad, err, connect.CodeInvalidArgument, "domain: ")
	}

	// A mailbox, with a password that Innkeeper makes, and one that somebody types.
	create := func(req *hostingv1.CreateMailboxRequest) (*hostingv1.CreateMailboxResponse, error) {
		if req.GetDomainId() == "" {
			req.DomainId = d.GetId()
		}
		return mail.CreateMailbox(h.owner, req)
	}
	anna, err := create(&hostingv1.CreateMailboxRequest{Name: "Anna"})
	if err != nil {
		t.Fatal(err)
	}
	if b := anna.GetMailbox(); b.GetAddress() != "anna@example.com" || b.GetSizeBytes() != 1<<30 || len(b.GetPasswords()) != 1 || b.GetPasswords()[0].GetName() != "First password" || len(anna.GetPassword()) != 23 {
		t.Errorf("created %v", anna)
	}
	bert, err := create(&hostingv1.CreateMailboxRequest{Name: "bert", SizeBytes: 50 << 20, PasswordName: " Bert's   phone ", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	if b := bert.GetMailbox(); bert.GetPassword() != "" || b.GetSizeBytes() != 50<<20 || b.GetPasswords()[0].GetName() != "Bert's phone" {
		t.Errorf("created %v", bert)
	}
	for _, tc := range []struct {
		req  *hostingv1.CreateMailboxRequest
		code connect.Code
		says string
	}{
		{&hostingv1.CreateMailboxRequest{Name: "anna"}, connect.CodeAlreadyExists, "a mailbox anna@example.com already"},
		{&hostingv1.CreateMailboxRequest{Name: "a b"}, connect.CodeInvalidArgument, "name: "},
		{&hostingv1.CreateMailboxRequest{Name: "carl", SizeBytes: 5}, connect.CodeInvalidArgument, "10 MiB"},
		{&hostingv1.CreateMailboxRequest{Name: "carl", Password: "short"}, connect.CodeInvalidArgument, "at least 12"},
		{&hostingv1.CreateMailboxRequest{Name: "carl", PasswordName: strings.Repeat("x", 61)}, connect.CodeInvalidArgument, "at most 60"},
		{&hostingv1.CreateMailboxRequest{Name: "carl", DomainId: uuid.NewString()}, connect.CodeNotFound, "no domain with mail"},
	} {
		_, err := create(tc.req)
		refused(tc.req.String(), err, tc.code, tc.says)
	}

	// Addresses that lead to others.
	save := func(name string, to ...string) (*hostingv1.MailAddress, error) {
		res, err := mail.SaveMailAddress(h.owner, &hostingv1.SaveMailAddressRequest{DomainId: d.GetId(), Name: name, To: to})
		return res.GetAddress(), err
	}
	info, err := save("info", "anna@example.com", "Bert@far.example", "ANNA@example.com")
	if err != nil || info.GetAddress() != "info@example.com" || strings.Join(info.GetTo(), " ") != "anna@example.com Bert@far.example" {
		t.Fatalf("saved %v, %v", info, err)
	}
	if again, err := save("info", "bert@example.com"); err != nil || again.GetId() != info.GetId() || strings.Join(again.GetTo(), " ") != "bert@example.com" {
		t.Errorf("changed %v, %v", again, err)
	}
	must[*hostingv1.MailAddress](h)(save("sales", "info@example.com"))
	_, err = save("info", "x@far.example", "sales+eu@example.com")
	refused("one that leads round", err, connect.CodeInvalidArgument, "info@example.com would lead back to itself")
	_, err = save("me", "me@example.com")
	refused("one that leads to itself", err, connect.CodeInvalidArgument, "would lead back to itself")
	_, err = save("anna", "Anna@example.com")
	refused("a mailbox's that leads to itself", err, connect.CodeInvalidArgument, "the mailbox gets its mail anyway")
	_, err = save("x")
	refused("to nowhere", err, connect.CodeInvalidArgument, "from 1 to 50")
	_, err = save("x", "nobody")
	refused("to nonsense", err, connect.CodeInvalidArgument, "is not an address")
	// A mailbox may have copies of its mail sent on, whichever of the two was first.
	copies, err := save("anna", "anna@example.com", "x@far.example")
	if err != nil || strings.Join(copies.GetTo(), " ") != "x@far.example" {
		t.Errorf("copies: %v, %v", copies, err)
	}
	_, err = save("bert", "sales@example.com")
	refused("copies that come back", err, connect.CodeInvalidArgument, "bert@example.com would lead back to itself")
	if _, err := mail.RemoveMailAddress(h.owner, &hostingv1.RemoveMailAddressRequest{DomainId: d.GetId(), AddressId: copies.GetId()}); err != nil {
		t.Error(err)
	}

	rest := func(to string) (*hostingv1.MailDomain, error) {
		res, err := mail.SetRest(h.owner, &hostingv1.SetRestRequest{DomainId: d.GetId(), To: to})
		return res.GetDomain(), err
	}
	if got, err := rest("anna@example.com"); err != nil || got.GetRest() != "anna@example.com" {
		t.Errorf("the rest: %v, %v", got, err)
	}
	_, err = rest("nobody@example.com")
	refused("the rest to nobody", err, connect.CodeInvalidArgument, "there is no mailbox and no address nobody@example.com")

	// All of it is on the server, which knows it by its hashes. Until the domain's
	// mail leads here, it is kept from being used.
	h.sync()
	row, obj := h.mailObject(main, post.DomainKind, uuid.MustParse(d.GetId()))
	spec := obj.GetMailDomain()
	if spec.GetName() != "example.com" || spec.GetAccount() != "shop" || spec.GetUid() < 100000 || spec.GetReceives() || spec.GetRest() != "anna@example.com" || len(spec.GetMailboxes()) != 2 || len(spec.GetAddresses()) != 2 || !strings.HasPrefix(spec.GetSelector(), "ik20") {
		t.Fatalf("on the server: %v", spec)
	}
	hash := strings.TrimPrefix(spec.GetMailboxes()[1].GetPasswordHashes()[0], "{BLF-CRYPT}")
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("correct horse battery")) != nil {
		t.Errorf("Bert's hash is %q", hash)
	}
	if hash := strings.TrimPrefix(spec.GetMailboxes()[0].GetPasswordHashes()[0], "{BLF-CRYPT}"); bcrypt.CompareHashAndPassword([]byte(hash), []byte(anna.GetPassword())) != nil {
		t.Error("Anna's hash is not of the password that was shown")
	}
	key, err := h.keyring.Open(spec.GetKey().GetSealed(), spec.GetKey().GetAad())
	if err != nil || !strings.HasPrefix(string(key), "-----BEGIN PRIVATE KEY-----") || spec.GetKey().GetValue() != "" {
		t.Errorf("the key: %v", err)
	}
	_, obj = h.mailObject(main, post.ServerKind, main)
	server := obj.GetMailServer()
	if server.GetHost() != "host1.host.example" || server.GetContact() != "olive@host.example" || len(server.GetProjects()) != 1 || server.GetProjects()[0].GetAccount() != "shop" || server.GetRelay() != nil {
		t.Errorf("the mail server: %v", server)
	}
	if seal, err := h.keyring.Open(server.GetSeal().GetSealed(), server.GetSeal().GetAad()); err != nil || len(seal) < 26 {
		t.Errorf("the seal: %v", err)
	}
	if err := h.svc.SyncMail(bg, main); err != nil {
		t.Fatal(err)
	}
	if again, _ := h.mailObject(main, post.DomainKind, uuid.MustParse(d.GetId())); again.Revision != row.Revision {
		t.Error("the same again is something new")
	}

	// What the server says.
	h.exec(`UPDATE node_objects SET state = 'ready', observed_generation = generation WHERE kind IN ('mail_domain', 'mail_server')`)
	report, _ := proto.Marshal(&agentv1.MailDomainReport{Mailboxes: []*agentv1.MailboxUse{{Id: bert.GetMailbox().GetId(), Bytes: 4711, Messages: 3}}})
	h.exec(`UPDATE node_objects SET report = $1 WHERE kind = 'mail_domain'`, report)
	h.exec(`UPDATE node_objects SET state = 'degraded', message = 'no certificate yet' WHERE kind = 'mail_server'`)
	l := list(project)
	if l.GetDomains()[0].GetState() != hostingv1.MailState_MAIL_STATE_READY || l.GetServerState() != hostingv1.MailState_MAIL_STATE_READY || l.GetServerMessage() != "no certificate yet" {
		t.Errorf("listed %v", l)
	}
	if b := l.GetMailboxes(); len(b) != 2 || b[0].GetUsedBytes() != 0 || b[1].GetUsedBytes() != 4711 || b[1].GetMessages() != 3 {
		t.Errorf("mailboxes %v", b)
	}
	if a := l.GetAddresses(); len(a) != 2 || a[0].GetAddress() != "info@example.com" || a[1].GetTo()[0] != "info@example.com" {
		t.Errorf("addresses %v", a)
	}

	// When passwords were used, as far as the server knows.
	if p := l.GetMailboxes()[1].GetPasswords()[0]; p.GetLastUsedOn() != "" || p.GetUnusedSince() != "" {
		t.Errorf("a server that says nothing of passwords: %v", p)
	}
	var berts string
	if err := h.st.Pool().QueryRow(bg, `SELECT hash FROM mail_passwords WHERE mailbox_id = $1`, bert.GetMailbox().GetId()).Scan(&berts); err != nil {
		t.Fatal(err)
	}
	report, _ = proto.Marshal(&agentv1.MailDomainReport{WatchedSince: "2020-01-01", Mailboxes: []*agentv1.MailboxUse{
		{Id: anna.GetMailbox().GetId(), Passwords: []*agentv1.PasswordUse{{Password: post.PasswordKey(berts), Day: "2026-01-01"}}},
		{Id: bert.GetMailbox().GetId(), Bytes: 4711, Messages: 3, Passwords: []*agentv1.PasswordUse{{Password: post.PasswordKey(berts), Day: "2026-12-28"}}},
	}})
	h.exec(`UPDATE node_objects SET report = $1 WHERE kind = 'mail_domain'`, report)
	b := list(project).GetMailboxes()
	if p := b[1].GetPasswords()[0]; p.GetLastUsedOn() != "2026-12-28" || p.GetUnusedSince() != "" {
		t.Errorf("a password that was used: %v", p)
	}
	if p := b[0].GetPasswords()[0]; p.GetLastUsedOn() != "" || p.GetUnusedSince() != p.GetCreatedAt().AsTime().Format(time.DateOnly) {
		t.Errorf("one that was not: %v", p)
	}

	// More passwords, up to ten, and fewer.
	addPassword := func(name string) (*hostingv1.AddMailPasswordResponse, error) {
		return mail.AddMailPassword(h.owner, &hostingv1.AddMailPasswordRequest{MailboxId: bert.GetMailbox().GetId(), Name: name})
	}
	_, err = addPassword(" ")
	refused("a password for nothing", err, connect.CodeInvalidArgument, "say what the password is for")
	var last *hostingv1.AddMailPasswordResponse
	for n := range 9 {
		h.now = h.now.Add(time.Second)
		if last, err = addPassword(fmt.Sprint("device ", n)); err != nil || last.GetPassword() == "" {
			t.Fatalf("password %d: %v", n, err)
		}
	}
	_, err = addPassword("one more")
	refused("an eleventh password", err, connect.CodeResourceExhausted, "at most 10 passwords")
	if len(last.GetMailbox().GetPasswords()) != 10 {
		t.Errorf("%d passwords", len(last.GetMailbox().GetPasswords()))
	}
	first := last.GetMailbox().GetPasswords()[0].GetId()
	removePassword := func(mailbox, id string) (*hostingv1.RemoveMailPasswordResponse, error) {
		return mail.RemoveMailPassword(h.owner, &hostingv1.RemoveMailPasswordRequest{MailboxId: mailbox, PasswordId: id})
	}
	_, err = removePassword(anna.GetMailbox().GetId(), first)
	refused("another mailbox's password", err, connect.CodeNotFound, "no password with this ID")
	if res, err := removePassword(bert.GetMailbox().GetId(), first); err != nil || len(res.GetMailbox().GetPasswords()) != 9 {
		t.Errorf("removed: %v, %v", res, err)
	}
	if a := h.auditDetails(audit.ActionMailPasswordRemoved, "mailbox"); a["name"] != "Bert's phone" || a["address"] != "bert@example.com" || a["domain"] != "example.com" {
		t.Errorf("the audit log says %v", a)
	}
	if res, err := mail.UpdateMailbox(h.owner, &hostingv1.UpdateMailboxRequest{MailboxId: bert.GetMailbox().GetId(), SizeBytes: 2 << 30}); err != nil || res.GetMailbox().GetSizeBytes() != 2<<30 {
		t.Errorf("a larger mailbox: %v, %v", res, err)
	}
	h.sync()
	if _, obj = h.mailObject(main, post.DomainKind, uuid.MustParse(d.GetId())); obj.GetMailDomain().GetMailboxes()[1].GetSizeBytes() != 2<<30 || len(obj.GetMailDomain().GetMailboxes()[1].GetPasswordHashes()) != 9 {
		t.Errorf("on the server: %v", obj)
	}

	// How it is sorted.
	filter := func(level hostingv1.SpamLevel, allow, block []string) (*hostingv1.MailFilter, error) {
		res, err := mail.SetMailboxFilter(h.owner, &hostingv1.SetMailboxFilterRequest{
			MailboxId: bert.GetMailbox().GetId(), Filter: &hostingv1.MailFilter{Level: level, Allow: allow, Block: block},
		})
		return res.GetMailbox().GetFilter(), err
	}
	const strict = hostingv1.SpamLevel_SPAM_LEVEL_STRICT
	if f := list(project).GetMailboxes()[1].GetFilter(); f.GetLevel() != hostingv1.SpamLevel_SPAM_LEVEL_NORMAL || len(f.GetAllow())+len(f.GetBlock()) != 0 || !list(project).GetLooksForSpam() {
		t.Errorf("at first: %v", f)
	}
	for says, list := range map[string][2][]string{
		`"nobody" is neither an address`:    {{"nobody"}, nil},
		"example.org is in both lists":      {{"@Example.org"}, {"x@example.org", "*.example.org"}},
		"at most 200 senders whose mail ne": {nil, manySenders(201)},
	} {
		_, err := filter(strict, list[0], list[1])
		refused(says, err, connect.CodeInvalidArgument, says)
	}
	_, err = filter(0, nil, nil)
	refused("without a level", err, connect.CodeInvalidArgument, "how strict")
	f, err := filter(strict, []string{"X@Example.org ", "example.net", "example.net"}, []string{"pest.example"})
	if err != nil || f.GetLevel() != strict || strings.Join(f.GetAllow(), " ") != "example.net x@example.org" || strings.Join(f.GetBlock(), " ") != "pest.example" {
		t.Errorf("sorted by %v, %v", f, err)
	}
	if a := h.auditDetails(audit.ActionMailboxChanged, "mailbox"); a["spam"] != "strict" || a["always_from"] != "2" || a["never_from"] != "1" {
		t.Errorf("the audit log says %v", a)
	}
	h.sync()
	if _, obj = h.mailObject(main, post.DomainKind, uuid.MustParse(d.GetId())); true {
		one, two := obj.GetMailDomain().GetMailboxes()[0], obj.GetMailDomain().GetMailboxes()[1]
		if one.GetJunkFrom() != 6 || len(one.GetBlock()) != 0 || two.GetJunkFrom() != 4 || strings.Join(two.GetAllow(), " ") != "example.net x@example.org" || strings.Join(two.GetBlock(), " ") != "pest.example" {
			t.Errorf("the server sorts by %v and %v", one, two)
		}
	}

	// The staff can have a server look for no spam at all.
	servers := mailServerHandler{h.svc}
	get := func() *hostingv1.GetMailServerResponse {
		t.Helper()
		return must[*hostingv1.GetMailServerResponse](h)(servers.GetMailServer(h.owner, &hostingv1.GetMailServerRequest{NodeId: main.String()}))
	}
	if s := get(); s.GetHost() != "host1.host.example" || s.GetState() != hostingv1.MailState_MAIL_STATE_READY || s.GetMessage() != "no certificate yet" || !s.GetLooksForSpam() || s.GetLearnedEnough() != 200 {
		t.Errorf("the mail server: %v", s)
	}
	for _, on := range []bool{false, false, true} {
		if _, err := servers.SetSpamFilter(h.owner, &hostingv1.SetSpamFilterRequest{NodeId: main.String(), On: on}); err != nil {
			t.Fatal(err)
		}
		if _, obj = h.mailObject(main, post.ServerKind, main); obj.GetMailServer().GetLookForSpam() != on || get().GetLooksForSpam() != on || list(project).GetLooksForSpam() != on {
			t.Errorf("turned to %t: %v", on, obj)
		}
	}
	if a := h.auditDetails(audit.ActionSpamFilterChanged, "node"); a["on"] != "true" || a["name"] != "main" {
		t.Errorf("the audit log says %v", a)
	}
	if s := must[*hostingv1.GetMailServerResponse](h)(servers.GetMailServer(h.owner, &hostingv1.GetMailServerRequest{NodeId: other.String()})); s.GetHost() != "" || !strings.Contains(s.GetWhy(), "lacks one of the roles") || s.GetState() != 0 {
		t.Errorf("a server without mail: %v", s)
	}
	_, err = servers.GetMailServer(h.owner, &hostingv1.GetMailServerRequest{NodeId: project})
	refused("no server", err, connect.CodeNotFound, "no server has this ID")

	// The MX record leads here.
	look := func() *hostingv1.MailDomain {
		t.Helper()
		h.now = h.now.Add(time.Minute)
		res, err := mail.LookAtMailDomain(h.owner, &hostingv1.LookAtMailDomainRequest{DomainId: d.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetDomain()
	}
	dns["example.com MX"] = "10 HOST1.host.example."
	if got := look(); got.GetUse() != hostingv1.MailUse_MAIL_USE_USED {
		t.Errorf("leads here: %v", got)
	}
	h.sync()
	if _, obj = h.mailObject(main, post.DomainKind, uuid.MustParse(d.GetId())); !obj.GetMailDomain().GetReceives() {
		t.Error("the server does not take its mail")
	}
	dns["example.com MX"] = "?"
	h.now = h.now.Add(time.Minute)
	_, err = mail.LookAtMailDomain(h.owner, &hostingv1.LookAtMailDomainRequest{DomainId: d.GetId()})
	refused("a DNS that is silent", err, connect.CodeFailedPrecondition, "Try again")
	if l := list(project); l.GetDomains()[0].GetUse() != hostingv1.MailUse_MAIL_USE_USED {
		t.Error("a DNS that is silent changes something")
	}
	dns["example.com MX"] = "10 mx1.old.example."
	if got := look(); got.GetUse() != hostingv1.MailUse_MAIL_USE_NO_LONGER {
		t.Errorf("leads elsewhere again: %v", got)
	}
	h.sync()
	if _, obj = h.mailObject(main, post.DomainKind, uuid.MustParse(d.GetId())); obj.GetMailDomain().GetReceives() {
		t.Error("the server still takes its mail")
	}

	// Away again.
	if _, err := mail.RemoveMailAddress(h.owner, &hostingv1.RemoveMailAddressRequest{DomainId: d.GetId(), AddressId: info.GetId()}); err != nil {
		t.Error(err)
	}
	_, err = mail.RemoveMailAddress(h.owner, &hostingv1.RemoveMailAddressRequest{DomainId: d.GetId(), AddressId: info.GetId()})
	refused("an address that is gone", err, connect.CodeNotFound, "no address with this ID")
	if _, err := mail.RemoveMailbox(h.owner, &hostingv1.RemoveMailboxRequest{MailboxId: bert.GetMailbox().GetId()}); err != nil {
		t.Error(err)
	}
	_, err = mail.UpdateMailbox(h.owner, &hostingv1.UpdateMailboxRequest{MailboxId: bert.GetMailbox().GetId(), SizeBytes: 1 << 30})
	refused("a mailbox that is gone", err, connect.CodeNotFound, "no mailbox has this ID")
	if l := list(project); len(l.GetMailboxes()) != 1 || len(l.GetAddresses()) != 1 {
		t.Errorf("left %v", l)
	}
	if _, err := mail.RemoveMailDomain(h.owner, &hostingv1.RemoveMailDomainRequest{DomainId: d.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	for kind, id := range map[string]uuid.UUID{post.DomainKind: uuid.MustParse(d.GetId()), post.ServerKind: main} {
		if row, _ := h.mailObject(main, kind, id); !row.Deleted {
			t.Errorf("the server still has the %s", kind)
		}
	}
	h.confirmAll()
	var deleted bool
	if err := h.st.Pool().QueryRow(bg, `SELECT deleted_at IS NOT NULL FROM mail_domains WHERE id = $1`, d.GetId()).Scan(&deleted); err != nil || !deleted {
		t.Errorf("removed for good: %v, %v", deleted, err)
	}
	if _, err := add(project, "example.com"); err != nil {
		t.Errorf("the name is not free: %v", err)
	}
}

func TestWhereMailLeads(t *testing.T) {
	h := newHarness(t)
	h.withMail()
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set above
	dns["here.example"], dns["mail.example.net"], dns["mx.far.example"] = "192.0.2.10", "192.0.2.10", "198.51.100.1"
	for mx, want := range map[string]string{
		"10 host1.host.example.": "true host1.host.example",
		// Another name of this server is as good.
		"10 mail.example.net.": "true mail.example.net",
		// Only the first choice counts.
		"20 mail.example.net., 10 mx.far.example.": "false mx.far.example mail.example.net",
		"10 mx.far.example., 10 mail.example.net.": "true mx.far.example mail.example.net",
		// No mail at all (RFC 7505).
		"0 .":               "false ",
		"10 gone.example.":  "false gone.example",
		"10 weird.example.": "error",
		"?":                 "error",
	} {
		dns["example.com MX"], dns["weird.example"] = mx, "?"
		here, servers, err := h.svc.mailLeads(bg, "example.com", "host1.host.example")
		got := fmt.Sprint(here, " ", strings.Join(servers, " "))
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("%s: %s, want %s (%v)", mx, got, want, err)
		}
	}
	// Without an MX record, mail goes to the domain's own address.
	if here, servers, err := h.svc.mailLeads(bg, "here.example", "host1.host.example"); !here || len(servers) != 0 || err != nil {
		t.Errorf("without a record: %v %v %v", here, servers, err)
	}
	if here, _, err := h.svc.mailLeads(bg, "nothing.example", "host1.host.example"); here || err != nil {
		t.Errorf("without anything: %v %v", here, err)
	}
}

// Domains are looked at again: soon while they are not used, and else each hour.
func TestWatchMail(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	project := h.mustCreate("shop", main.String()).GetId()
	mail := h.withMail()
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set above
	for _, name := range []string{"one.example", "two.example"} {
		must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: name}))
	}
	h.sync()
	uses := func() string {
		t.Helper()
		if err := h.svc.lookAtAllMail(bg); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range must[*hostingv1.ListMailResponse](h)(mail.ListMail(h.owner, &hostingv1.ListMailRequest{ProjectId: project})).GetDomains() {
			out = append(out, strings.TrimPrefix(d.GetUse().String(), "MAIL_USE_"))
		}
		return strings.Join(out, " ")
	}
	dns["one.example MX"] = "10 host1.host.example."
	if got := uses(); got != "NOT_YET NOT_YET" {
		t.Errorf("at once: %s", got)
	}
	h.now = h.now.Add(6 * time.Minute)
	if got := uses(); got != "USED NOT_YET" {
		t.Errorf("after six minutes: %s", got)
	}
	if e := h.events.take(); len(e) != 1 || e[0].Type != EventMailChanged {
		t.Errorf("events %v", e)
	}
	dns["one.example MX"], dns["two.example"] = "10 far.example.", "192.0.2.10"
	h.now = h.now.Add(6 * time.Minute)
	if got := uses(); got != "USED USED" {
		t.Errorf("after twelve: %s", got)
	}
	h.now = h.now.Add(time.Hour)
	if got := uses(); got != "NO_LONGER USED" {
		t.Errorf("after an hour: %s", got)
	}
}

// Mail counts like sites and zones for whose a domain is, and goes and comes with
// its project.
func TestMailAndItsProject(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	anna, bert := h.customer("Anna"), h.customer("Bert")
	project := func(name, customer string) string {
		id := h.mustCreate(name, main.String()).GetId()
		h.exec(`UPDATE hosting_accounts SET customer_id = $2 WHERE id = $1`, id, customer)
		return id
	}
	annas, berts := project("annas", anna), project("berts", bert)
	mail := h.withMail()
	add := func(p, name string, beside bool) (string, error) {
		res, err := mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: p, Name: name, BesideOthers: beside})
		return res.GetDomain().GetId(), err
	}
	id, err := add(annas, "example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := add(berts, "mail.example.com", false); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "is below example.com") {
		t.Errorf("below somebody else's: %v", err)
	}
	site := must[*hostingv1.CreateSiteResponse](h)(siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: berts, Name: "bikes"})).GetSite().GetId()
	if _, err := (siteHandler{h.svc}).AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: site, Domain: "www.example.com"}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("a site below somebody else's mail: %v", err)
	}
	if _, err := add(berts, "shop.example.com", true); err != nil {
		t.Errorf("staff allow it: %v", err)
	}
	box := must[*hostingv1.CreateMailboxResponse](h)(mail.CreateMailbox(h.owner, &hostingv1.CreateMailboxRequest{DomainId: id, Name: "anna"})).GetMailbox().GetId()
	h.sync()
	before := h.configuration(annas)
	names := slices.Sorted(func(yield func(string) bool) {
		for k := range before {
			if strings.HasPrefix(k, "mail") && !yield(strings.Fields(k)[0]) {
				return
			}
		}
	})
	if strings.Join(names, " ") != "mail_domains mail_passwords mailboxes" {
		t.Errorf("the configuration has %v", names)
	}

	// Another server name, or another project, is news for the mail server.
	h.mustCreate("third", main.String())
	h.exec(`UPDATE installation SET answers = jsonb_set(answers, '{identity,hostname}', '"new.host.example"')`)
	for _, e := range h.events.take() {
		if err := h.svc.syncMailServers(bg, e); err != nil {
			t.Fatal(err)
		}
	}
	if _, obj := h.mailObject(main, post.ServerKind, main); obj.GetMailServer().GetHost() != "new.host.example" || len(obj.GetMailServer().GetProjects()) != 3 {
		t.Errorf("the mail server: %v", obj)
	}
	h.exec(`UPDATE installation SET answers = jsonb_set(answers, '{identity,hostname}', '"host1.host.example"')`)
	if err := h.svc.SyncMail(bg, main); err != nil {
		t.Fatal(err)
	}

	h.backedUp(annas)
	h.remove(&hostingv1.RemoveAccountRequest{Id: annas, SkipLastBackup: true})
	h.sync()
	if row, _ := h.mailObject(main, post.DomainKind, uuid.MustParse(id)); !row.Deleted {
		t.Error("the server still has a removed project's mail")
	}
	// Bert cannot have what comes back with Anna's project.
	if _, err := add(berts, "example.com", false); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("a removed project's domain: %v", err)
	}
	h.confirmAll()
	if left, err := h.revive(annas); err != nil || len(left) != 0 {
		t.Fatalf("back: %v, %v", left, err)
	}
	h.sync()
	if _, obj := h.mailObject(main, post.DomainKind, uuid.MustParse(id)); len(obj.GetMailDomain().GetMailboxes()) != 1 || obj.GetMailDomain().GetMailboxes()[0].GetId() != box {
		t.Errorf("came back as %v", obj)
	}

	// If staff gave the domain to somebody else meanwhile, it stays theirs.
	h.remove(&hostingv1.RemoveAccountRequest{Id: annas, SkipLastBackup: true})
	if _, err := add(berts, "example.com", true); err != nil {
		t.Fatal(err)
	}
	h.sync()
	h.confirmAll()
	if left, err := h.revive(annas); err != nil || strings.Join(left, " ") != "The mail of example.com does not come back: somebody else has it here now." {
		t.Errorf("left out: %v, %v", left, err)
	}
}

// zoneHas is what a zone on a server has of some types, one rrset on each line.
func (h *harness) zoneHas(node uuid.UUID, zone string, types ...string) string {
	h.t.Helper()
	_, all := h.zoneOn(node, zone)
	var out []string
	for l := range strings.Lines(all) {
		if f := strings.Fields(l); slices.Contains(types, f[1]) {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return strings.Join(out, "\n")
}

// deliverMail has the zones follow what happened to mail, as the jobs do, until
// nothing more happens.
func (h *harness) deliverMail() {
	h.t.Helper()
	for range 5 {
		events := h.events.take()
		if len(events) == 0 {
			return
		}
		for _, e := range events {
			if e.Type != EventMailChanged {
				continue
			}
			if err := h.svc.syncMailZones(bg, e); err != nil {
				h.t.Fatal(err)
			}
		}
		h.events.events = append(events, h.events.take()...)
		h.sync()
	}
	h.t.Fatal("there is no end to what happens")
}

func TestMailRecords(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "dns", "mail-mx", "mail-store", "mail-out")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	mail := h.withMail()
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set above
	zones := zoneHandler{h.svc}
	project := h.mustCreate("shop", main.String()).GetId()
	z := must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com", Records: []*hostingv1.Record{
		record("@", "A", "192.0.2.10"), record("@", "MX", "10 mx.old.example."), record("@", "TXT", "v=spf1 include:old.example ~all"), record("@", "TXT", "proof=1"),
	}})).GetZone()
	d := must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "example.com"})).GetDomain()
	h.deliverMail()

	// One's own records come first, and all others are there by themselves.
	if got := h.zoneHas(main, z.GetId(), "MX", "SRV", "CNAME"); got != `example.com. MX 10 mx.old.example.
_imaps._tcp.example.com. SRV 0 1 993 host1.host.example.
_pop3s._tcp.example.com. SRV 10 1 995 host1.host.example.
_submissions._tcp.example.com. SRV 0 1 465 host1.host.example.
autoconfig.example.com. CNAME host1.host.example.
webmail.example.com. CNAME host1.host.example.` {
		t.Errorf("the zone has\n%s", got)
	}
	if got := h.zoneHas(main, z.GetId(), "TXT"); !strings.Contains(got, `_dmarc.example.com. TXT "v=DMARC1; p=none; rua=mailto:mail-reports@example.com"`) || !strings.Contains(got, `_smtp._tls.example.com. TXT "v=TLSRPTv1; rua=mailto:mail-reports@example.com"`) || !strings.Contains(got, `._domainkey.example.com. TXT "v=DKIM1; k=rsa; p=MIIB`) || strings.Contains(got, "host1") {
		t.Errorf("the zone has\n%s", got)
	}
	got := must[*hostingv1.GetZoneResponse](h)(zones.GetZone(h.owner, &hostingv1.GetZoneRequest{ZoneId: z.GetId()}))
	if len(got.GetRecords()) != 4 || len(got.GetMailRecords()) != 8 {
		t.Errorf("shown %v and %v", got.GetRecords(), got.GetMailRecords())
	}
	file := must[*hostingv1.WriteZoneFileResponse](h)(zones.WriteZoneFile(h.owner, &hostingv1.WriteZoneFileRequest{ZoneId: z.GetId()})).GetFile()
	if !strings.Contains(file, "_dmarc") {
		t.Errorf("the file lacks the records for mail:\n%s", file)
	}

	// What is to be done, and what others see.
	type line = map[hostingv1.MailRecordPurpose]*hostingv1.MailRecord
	list := func() (line, *hostingv1.ListMailRecordsResponse) {
		t.Helper()
		res := must[*hostingv1.ListMailRecordsResponse](h)(mail.ListMailRecords(h.owner, &hostingv1.ListMailRecordsRequest{DomainId: d.GetId()}))
		out := line{}
		for _, r := range res.GetRecords() {
			out[r.GetPurpose()] = r
		}
		return out, res
	}
	const reports, webmail = hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_TLS_REPORTS, hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_WEBMAIL
	const mx, spf, dkim, dmarc, imap, settings = hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_MX, hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_SPF,
		hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_DKIM, hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_DMARC, hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_IMAP, hostingv1.MailRecordPurpose_MAIL_RECORD_PURPOSE_SETTINGS
	const there, missing, another = recordThere, recordMissing, recordOther
	dns["example.com MX"], dns["example.com TXT"], dns["old.example TXT"] = "10 mx.old.example.", "proof=1 | v=spf1 include:old.example ~all", "v=spf1 ip4:198.51.100.1 -all"
	r, res := list()
	if len(r) != 10 || res.GetZone() != "example.com" || res.GetZoneUsed() {
		t.Fatalf("records %v", res)
	}
	if m := r[mx]; m.GetState() != another || strings.Join(m.GetFound(), " ") != "mx.old.example" || m.GetByItself() || strings.Join(m.GetInTheWay(), ", ") != "MX 10 mx.old.example." || m.GetData() != "10 host1.host.example." {
		t.Errorf("MX: %v", m)
	}
	if m := r[spf]; m.GetState() != another || m.GetData() != "v=spf1 include:old.example a:host1.host.example ~all" || len(m.GetInTheWay()) != 1 {
		t.Errorf("SPF: %v", m)
	}
	for _, p := range []hostingv1.MailRecordPurpose{dkim, dmarc, imap, settings, reports, webmail} {
		if m := r[p]; m.GetState() != missing || !m.GetByItself() || len(m.GetInTheWay()) != 0 {
			t.Errorf("%v: %v", p, m)
		}
	}
	// As others see it once the domain leads here.
	h.exec(`UPDATE zones SET leads = 'used' WHERE id = $1`, z.GetId())
	dns["_dmarc.example.com TXT"], dns[r[dkim].GetName()+" TXT"] = "v=DMARC1; p=reject", r[dkim].GetData()
	dns["_smtp._tls.example.com TXT"] = "v=TLSRPTv1; rua=mailto:x@far.example"
	dns["_imaps._tcp.example.com SRV"], dns["autoconfig.example.com"] = "0 1 993 host1.host.example.", "192.0.2.10"
	dns["webmail.example.com"] = "192.0.2.10"
	dns["host1.host.example"] = "192.0.2.10"
	if _, err := mail.ChangeMailRecords(h.owner, &hostingv1.ChangeMailRecordsRequest{DomainId: d.GetId(), Spf: true}); err != nil {
		t.Fatal(err)
	}
	h.deliverMail()
	if got := h.zoneHas(main, z.GetId(), "MX", "TXT"); !strings.Contains(got, "MX 10 mx.old.example.") || !strings.Contains(got, `"proof=1", "v=spf1 include:old.example a:host1.host.example ~all"`) {
		t.Errorf("after the change of SPF\n%s", got)
	}
	if _, err := mail.ChangeMailRecords(h.owner, &hostingv1.ChangeMailRecordsRequest{DomainId: d.GetId(), Mx: true}); err != nil {
		t.Fatal(err)
	}
	h.deliverMail()
	if got := h.zoneHas(main, z.GetId(), "MX"); got != "example.com. MX 10 host1.host.example." {
		t.Errorf("after the change of MX: %s", got)
	}
	if a := h.auditDetails(audit.ActionZoneChanged, "zone"); a["for"] != "the mail of example.com" || a["version"] != "3" {
		t.Errorf("the audit log says %v", a)
	}
	dns["example.com MX"], dns["example.com TXT"] = "10 host1.host.example.", "proof=1 | v=spf1 include:old.example a:host1.host.example ~all"
	r, res = list()
	if !res.GetZoneUsed() {
		t.Error("the zone is not used")
	}
	for _, p := range []hostingv1.MailRecordPurpose{mx, spf, dkim, dmarc, imap, settings, reports, webmail} {
		if m := r[p]; m.GetState() != there || p != spf && !m.GetByItself() {
			t.Errorf("%v: %v", p, m)
		}
	}
	// Others are asked to refuse fakes: the record is another one then.
	if _, err := mail.SetMailFakes(h.owner, &hostingv1.SetMailFakesRequest{DomainId: d.GetId(), Refuse: true}); err != nil {
		t.Fatal(err)
	}
	h.deliverMail()
	if got := h.zoneHas(main, z.GetId(), "TXT"); !strings.Contains(got, `_dmarc.example.com. TXT "v=DMARC1; p=reject; rua=mailto:mail-reports@example.com"`) {
		t.Errorf("with fakes refused, the zone has\n%s", got)
	}
	if r, _ = list(); r[dmarc].GetState() != there {
		t.Errorf("DMARC: %v", r[dmarc])
	}
	dns["_dmarc.example.com TXT"] = "v=DMARC1; p=none"
	if r, _ = list(); r[dmarc].GetState() != another {
		t.Errorf("DMARC that lets fakes in: %v", r[dmarc])
	}
	if a := h.auditDetails(audit.ActionMailDomainChanged, "mail_domain"); a["refuse_fakes"] != "true" {
		t.Errorf("the audit log says %v", a)
	}
	dns["example.com TXT"] = "?"
	if r, _ = list(); r[spf].GetState() != 0 {
		t.Errorf("a DNS that is silent: %v", r[spf])
	}

	// A site at the name of the settings has it, and a name server of one's own has
	// all below it.
	site := must[*hostingv1.CreateSiteResponse](h)(siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "auto"})).GetSite().GetId()
	must[*hostingv1.AddDomainResponse](h)(siteHandler{h.svc}.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: site, Domain: "autoconfig.example.com"}))
	h.sync()
	h.sync()
	if got := h.zoneHas(main, z.GetId(), "CNAME"); got != "webmail.example.com. CNAME host1.host.example." {
		t.Errorf("a site has the name of the settings, and the zone has %s", got)
	}

	// Mail goes, and its records with it.
	must[*hostingv1.RemoveMailDomainResponse](h)(mail.RemoveMailDomain(h.owner, &hostingv1.RemoveMailDomainRequest{DomainId: d.GetId()}))
	h.deliverMail()
	if got := h.zoneHas(main, z.GetId(), "MX", "SRV", "CNAME"); got != "" {
		t.Errorf("without mail the zone has\n%s", got)
	}

	// Elsewhere, there is nothing to change here.
	far := must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "far.example"})).GetDomain()
	if _, err := mail.ChangeMailRecords(h.owner, &hostingv1.ChangeMailRecordsRequest{DomainId: far.GetId(), Mx: true}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "is not here") {
		t.Errorf("a domain with its DNS elsewhere: %v", err)
	}
	d = far
	if r, res = list(); res.GetZone() != "" || r[mx].GetState() != missing || r[spf].GetData() != "v=spf1 a:host1.host.example ~all" {
		t.Errorf("elsewhere: %v", res)
	}
}

func manySenders(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("x%d@example.org", i)
	}
	return out
}
