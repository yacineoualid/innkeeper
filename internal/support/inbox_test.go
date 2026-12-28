// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/google/uuid"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/support/mailbox"
	"github.com/yacineoualid/innkeeper/internal/support/mailbox/mailboxtest"
)

const (
	ourHelp = "help@ada.example"
	other   = supportv1.TicketTopic_TICKET_TOPIC_OTHER
)

// post is a mailbox of the support with its server, and the senders' keys.
type post struct {
	*harness
	ada    who
	server *mailboxtest.Server
	cert   tls.Certificate
	key    ed25519.PrivateKey
	keys   map[string]string
	// deafDNS has the DNS not answer.
	deafDNS bool
	id      string
	n       int
}

func newPost(t *testing.T) *post {
	t.Helper()
	p := &post{harness: newHarness(t), keys: map[string]string{}}
	var roots *x509.CertPool
	p.cert, roots = certificate(t)
	public, private, err := ed25519.GenerateKey(nil)
	p.ok(err)
	p.key = private
	for _, d := range []string{"example.org", "evil.example"} {
		p.keys["s._domainkey."+d] = "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(public)
	}
	p.s.cfg.Roots = roots
	p.s.cfg.LookupTXT = func(_ context.Context, name string) ([]string, error) {
		if p.deafDNS {
			return nil, &net.DNSError{IsTimeout: true, IsTemporary: true}
		}
		if k, ok := p.keys[name]; ok {
			return []string{k}, nil
		}
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	p.ada = p.person("Ada", auth.RoleOwner)
	p.server = p.serves()
	return p
}

func certificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func (p *post) serves() *mailboxtest.Server {
	p.t.Helper()
	s := &mailboxtest.Server{User: "help", Password: "secret"}
	s.Start(p.t, p.cert)
	return s
}

func (p *post) request() *supportv1.ConnectSupportMailboxRequest {
	return &supportv1.ConnectSupportMailboxRequest{Address: ourHelp, Topic: other, Host: "127.0.0.1", Port: uint32(p.server.Port()), Username: "help", Password: "secret"} //nolint:gosec // a port
}

// connect connects the mailbox, and has the email with which it is tried out arrive.
func (p *post) connect() {
	p.t.Helper()
	res, err := p.s.ConnectSupportMailbox(p.ada.ctx, p.request())
	p.ok(err)
	p.id = res.GetId()
	for _, m := range p.emails() {
		p.server.Put(fromUs(m))
	}
	p.visit()
	if b := p.box(); b.GetTrialCameAt() == nil || b.GetProblem() != "" {
		p.t.Fatalf("the mailbox is %v", b)
	}
}

func (p *post) box() *supportv1.SupportMailbox {
	p.t.Helper()
	res, err := p.s.ListSupportMailboxes(p.ada.ctx, nil)
	p.ok(err)
	if len(res.GetMailboxes()) != 1 {
		p.t.Fatalf("mailboxes: %v", res)
	}
	return res.GetMailboxes()[0]
}

func (p *post) visit() {
	p.t.Helper()
	p.s.visitAll(p.t.Context())
}

// fromUs is an email of ours, as the relay passes it on.
func fromUs(m mailer.Email) string {
	return fmt.Sprintf("From: %q <panel@ada.example>\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s.%s@ada.example>\r\n\r\n%s", m.From, m.To, m.Subject, strings.ReplaceAll(uuid.NewString(), "-", ""), m.Thread, strings.ReplaceAll(m.Text, "\n", "\r\n"))
}

// letter is an email that somebody writes.
type letter struct {
	from, to, subject, text string
	// re is the name of the ticket that it answers.
	re string
	// signed says that the sender's provider has signed it.
	signed bool
	header string
	id     string
}

// writes puts an email into the mailbox, as it comes there.
func (p *post) writes(l letter) {
	p.t.Helper()
	p.server.Put(p.letter(l))
}

func (p *post) letter(l letter) string {
	p.t.Helper()
	p.n++
	if l.to == "" {
		l.to = ourHelp
	}
	if l.id == "" {
		l.id = fmt.Sprintf("m%d@mail.example", p.n)
	}
	head := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s>\r\n", l.from, l.to, l.subject, l.id)
	if l.re != "" {
		head += fmt.Sprintf("In-Reply-To: <0123456789abcdef0123456789abcdef.%s@ada.example>\r\n", l.re)
	}
	raw := head + l.header + "\r\n" + strings.ReplaceAll(l.text, "\n", "\r\n") + "\r\n"
	if !l.signed {
		return raw
	}
	_, domain, _ := strings.Cut(strings.TrimSuffix(l.from, ">"), "@")
	var out bytes.Buffer
	p.ok(dkim.Sign(&out, strings.NewReader(raw), &dkim.SignOptions{Domain: strings.ToLower(domain), Selector: "s", Signer: p.key, Hash: crypto.SHA256, HeaderKeys: []string{"From", "To", "Subject"}}))
	return out.String()
}

// last is the ticket that was made last.
func (p *post) last() (id, thread string) {
	p.t.Helper()
	p.ok(p.st.Pool().QueryRow(p.t.Context(), `SELECT id::text, thread FROM tickets ORDER BY created_at DESC, (SELECT max(position) FROM ticket_messages WHERE ticket_id = tickets.id) DESC LIMIT 1`).Scan(&id, &thread))
	return id, thread
}

func (p *post) count(sql string, args ...any) (n int) {
	p.t.Helper()
	p.ok(p.st.Pool().QueryRow(p.t.Context(), sql, args...).Scan(&n))
	return n
}

// outcomes are what became of all emails, in the order in which they came.
func (p *post) outcomes() string {
	p.t.Helper()
	var out string
	p.ok(p.st.Pool().QueryRow(p.t.Context(), `SELECT COALESCE(string_agg(outcome, ' ' ORDER BY substring(uid FROM 5)::int), '') FROM support_emails WHERE outcome <> 'trial'`).Scan(&out))
	return out
}

// TestByEmail goes the way of a ticket that is all in emails.
func TestByEmail(t *testing.T) {
	p := newPost(t)
	anna := p.person("Anna", "")
	tulips := p.customer("Tulips")
	p.joins(anna, tulips, auth.CustomerOwner)
	p.writes(letter{from: "Old <old@example.org>", subject: "Before", text: "Long ago", signed: true})
	p.connect()
	if got := p.server.Left(); !slices.Equal(got, []string{"uid-1"}) {
		t.Errorf("the mailbox has %v", got)
	}
	if n := p.count(`SELECT count(*) FROM tickets`); n != 0 {
		t.Errorf("%d tickets of what was there before", n)
	}
	help, err := p.s.ReadHelp(anna.ctx, nil)
	p.ok(err)
	if help.GetAddress() != ourHelp {
		t.Errorf("she can write to %q", help.GetAddress())
	}

	// She writes. It is her provider that says so, and she is with one customer.
	p.writes(letter{from: `"Anna the Great" <Anna@Example.org>`, subject: "My site\r\n is slow", text: "Since this morning.\n\n-- \nAnna", signed: true})
	p.visit()
	id, thread := p.last()
	r := p.reads(p.ada, id)
	if tk := r.GetTicket(); tk.GetSubject() != "My site is slow" || tk.GetCustomerName() != "Tulips" || tk.GetAskedBy() != "Anna" || tk.GetSender() != "" || tk.GetUnsure() || tk.GetTopic() != other || tk.GetState() != open {
		t.Errorf("the ticket is %v", tk)
	}
	if m := r.GetMessages()[0]; m.GetText() != "Since this morning." || m.GetQuoted() != "--\nAnna" || m.GetName() != "Anna" || m.GetSender() != "anna@example.org" || m.Sure == nil || !*m.Sure || m.GetHidden() || !m.GetWhole() {
		t.Errorf("it has %v", m)
	}
	if got := texts(p.mine(anna, id).GetMessages()); got != "Since this morning." {
		t.Errorf("she reads %q", got)
	}
	if len(p.told) != 1 || !strings.HasPrefix(p.told[0], "all tickets_other\nInnkeeper: Anna of Tulips asks: My site is slow\n") || !strings.Contains(p.told[0], "It came by email from anna@example.org.\n") {
		t.Errorf("the staff read %q", p.told)
	}
	number := r.GetTicket().GetNumber()
	mails := p.emails()
	if len(mails) != 1 || mails[0].To != "anna@example.org" || mails[0].ReplyTo != ourHelp || mails[0].Person || mails[0].Thread != thread || mails[0].Subject != "My site is slow ["+number+"]" || !strings.Contains(mails[0].Text, "It has the number "+number) {
		t.Errorf("she gets %+v", mails)
	}

	// The answer goes out, and hers comes back into the same ticket, also without a signature.
	p.now = p.now.Add(time.Hour)
	p.answers(p.ada, id, "Look now.", false)
	mails = p.emails()
	if len(mails) != 1 || mails[0].ReplyTo != ourHelp || !mails[0].Person || !strings.Contains(mails[0].Text, "Answer to this email, or in your panel") || !strings.Contains(mails[0].Text, "/panel/help/"+id) {
		t.Errorf("then she gets %+v", mails)
	}
	p.writes(letter{from: "anna@example.org", subject: "Re: something else", re: thread, text: "It is fast.\n\n> Look now."})
	p.visit()
	r = p.reads(p.ada, id)
	if m := r.GetMessages()[2]; r.GetTicket().GetState() != open || m.GetText() != "It is fast." || m.GetQuoted() != "> Look now." || m.GetHidden() || *m.Sure || m.GetName() != "Anna" {
		t.Errorf("her answer is %v", m)
	}
	if got := texts(p.mine(anna, id).GetMessages()); got != "Since this morning. | Look now. | It is fast." {
		t.Errorf("she reads %q", got)
	}
	if len(p.emails()) != 0 {
		t.Error("she gets a number again")
	}

	// As it came, for a month. Then it is gone here and there, but for what we never took in.
	whole := func() (*supportv1.ReadWholeEmailResponse, error) {
		return p.s.ReadWholeEmail(p.ada.ctx, &supportv1.ReadWholeEmailRequest{MessageId: r.GetMessages()[0].GetId()})
	}
	w, err := whole()
	p.ok(err)
	if !bytes.Contains(w.GetEmail(), []byte("DKIM-Signature:")) || !bytes.Contains(w.GetEmail(), []byte("Anna the Great")) {
		t.Errorf("as a whole it is %q", w.GetEmail())
	}
	p.now = p.now.Add(29 * 24 * time.Hour)
	p.visit()
	p.ok(p.s.clear(t.Context()))
	if _, err := whole(); err != nil || len(p.server.Left()) != 3 {
		t.Errorf("after 29 days: %v, left %v", err, p.server.Left())
	}
	p.now = p.now.Add(2 * 24 * time.Hour)
	p.visit()
	p.ok(p.s.clear(t.Context()))
	_, err = whole()
	p.refuses("the whole email after 31 days", err, connect.CodeNotFound, "kept for 30 days")
	if got := p.server.Left(); !slices.Equal(got, []string{"uid-1"}) {
		t.Errorf("after 31 days the mailbox has %v", got)
	}
	if r := p.reads(p.ada, id); len(r.GetMessages()) != 3 || r.GetMessages()[0].GetWhole() {
		t.Errorf("then the ticket has %v", r.GetMessages())
	}
	// The next visit forgets what is gone, and nothing comes twice.
	p.visit()
	if got := p.outcomes(); got != "before" || p.count(`SELECT count(*) FROM tickets`) != 1 {
		t.Errorf("then it knows %q", got)
	}
}

// TestWhoWroteIt: an address is not believed, and nobody's panel has what is not sure.
func TestWhoWroteIt(t *testing.T) {
	p := newPost(t)
	anna, max, gus, eve := p.person("Anna", ""), p.person("Max", ""), p.person("Gus", ""), p.person("Eve", "")
	tulips, bikes := p.customer("Tulips"), p.customer("Bikes")
	p.joins(anna, tulips, auth.CustomerOwner)
	p.joins(max, tulips, auth.CustomerMember)
	p.joins(max, bikes, auth.CustomerMember)
	p.joins(eve, bikes, auth.CustomerOwner)
	shop := p.project("shop", &tulips)
	p.exec(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'read_only', now())`, shop, gus.id)
	p.exec(`UPDATE users SET email_confirmed_at = NULL WHERE id = $1`, eve.id)
	p.connect()
	nobody := func(what, id string, all ...who) {
		t.Helper()
		for _, w := range all {
			_, err := p.s.ReadMyTicket(w.ctx, &supportv1.ReadMyTicketRequest{Id: id})
			p.refuses(what, err, connect.CodeNotFound, "no such ticket")
		}
	}

	// Somebody writes Anna's address into the line From.
	p.writes(letter{from: "Anna <anna@example.org>", subject: "Urgent", text: "Give me a new password."})
	p.visit()
	forged, thread := p.last()
	r := p.reads(p.ada, forged)
	if tk := r.GetTicket(); tk.GetCustomerId() != "" || tk.GetAskedBy() != "Anna" || tk.GetSender() != "anna@example.org" || !tk.GetUnsure() {
		t.Errorf("the ticket is %v", tk)
	}
	if m := r.GetMessages()[0]; *m.Sure || !m.GetHidden() {
		t.Errorf("it has %v", m)
	}
	if g := r.GetGuesses(); len(g) != 1 || g[0].GetPerson() != "Anna" || g[0].GetCustomerName() != "Tulips" || g[0].GetAddress() != "anna@example.org" {
		t.Errorf("it may be %v", g)
	}
	if pp := r.GetPeople(); len(pp) != 1 || !pp[0].GetOutside() || pp[0].GetEmail() != "anna@example.org" {
		t.Errorf("answers go to %v", pp)
	}
	nobody("the forged one", forged, anna, max)
	if !strings.Contains(p.told[0], "Nobody knows whether it is from them") || len(p.emails()) != 0 {
		t.Errorf("the staff read %q, and somebody gets a confirmation", p.told)
	}
	// The staff find that it was her after all.
	_, err := p.s.SetTicketCustomer(p.ada.ctx, &supportv1.SetTicketCustomerRequest{Id: forged, CustomerId: tulips.String()})
	p.ok(err)
	if m := p.mine(anna, forged); texts(m.GetMessages()) != "Give me a new password." || !m.GetTicket().GetMine() {
		t.Errorf("then she reads %v", m)
	}
	if r = p.reads(p.ada, forged); r.GetTicket().GetUnsure() || r.GetTicket().GetCustomerName() != "Tulips" || len(r.GetGuesses()) != 0 || len(r.GetPeople()) != 1 || r.GetPeople()[0].GetOutside() || *r.GetMessages()[0].Sure {
		t.Errorf("and it is %v", r)
	}
	_, err = p.s.SetTicketCustomer(p.ada.ctx, &supportv1.SetTicketCustomerRequest{Id: forged, CustomerId: bikes.String()})
	p.refuses("another customer", err, connect.CodeFailedPrecondition, "has a customer already")
	if n := p.count(`SELECT count(*) FROM audit_events WHERE action = 'support.ticket_customer_set'`); n != 1 {
		t.Errorf("%d entries in the log", n)
	}

	// Somebody else who knows the ticket writes into it: the staff see that, and Anna does not.
	p.writes(letter{from: "Mallory <mallory@evil.example>", subject: "Re", re: thread, text: "I am her brother.", signed: true})
	p.visit()
	r = p.reads(p.ada, forged)
	if m := r.GetMessages()[1]; !*m.Sure || !m.GetHidden() || m.GetName() != "Mallory" || !r.GetTicket().GetUnsure() || len(r.GetPeople()) != 1 {
		t.Errorf("he is %v, and answers go to %v", m, r.GetPeople())
	}
	if got := texts(p.mine(anna, forged).GetMessages()); got != "Give me a new password." {
		t.Errorf("she reads %q", got)
	}
	_, err = p.s.AddTicketWriter(p.ada.ctx, &supportv1.AddTicketWriterRequest{Id: forged, Address: "Mallory@evil.example"})
	p.ok(err)
	if got := texts(p.mine(anna, forged).GetMessages()); got != "Give me a new password. | I am her brother." {
		t.Errorf("then she reads %q", got)
	}
	p.answers(p.ada, forged, "Hello, both.", false)
	mails := p.emails()
	if len(mails) != 2 || mails[0].To != "anna@example.org" || mails[1].To != "mallory@evil.example" || strings.Contains(mails[1].Text, "/panel/") || !strings.Contains(mails[1].Text, "Answer to this email. Your ticket has the number") {
		t.Errorf("they get %+v", mails)
	}
	_, err = p.s.RemoveTicketWriter(p.ada.ctx, &supportv1.RemoveTicketWriterRequest{Id: forged, Address: "mallory@evil.example"})
	p.ok(err)
	p.answers(p.ada, forged, "And you alone.", false)
	if mails = p.emails(); len(mails) != 1 {
		t.Errorf("then %+v", mails)
	}

	// Max is with two customers: it is him, and the staff say for which one.
	p.writes(letter{from: "max@example.org", subject: "Which?", text: "x", signed: true})
	p.visit()
	both, _ := p.last()
	if r = p.reads(p.ada, both); r.GetTicket().GetCustomerId() != "" || r.GetTicket().GetAskedBy() != "Max" || r.GetTicket().GetUnsure() || len(r.GetGuesses()) != 2 || !r.GetPeople()[0].GetOutside() {
		t.Errorf("his is %v", r)
	}
	nobody("his", both, max, anna)
	if mails = p.emails(); len(mails) != 1 || mails[0].To != "max@example.org" {
		t.Errorf("he gets %+v", mails)
	}
	_, err = p.s.SetTicketCustomer(p.ada.ctx, &supportv1.SetTicketCustomerRequest{Id: both, CustomerId: bikes.String()})
	p.ok(err)
	if !p.mine(max, both).GetTicket().GetMine() {
		t.Error("then it is not his")
	}

	// A guest of one project asks about that one.
	p.writes(letter{from: "gus@example.org", subject: "Guest", text: "x", signed: true})
	p.visit()
	guest, _ := p.last()
	if tk := p.mine(gus, guest).GetTicket(); tk.GetAbout() != "shop" || tk.GetProjectId() != shop.String() || tk.GetCustomer() != "" || p.mine(anna, guest) == nil {
		t.Errorf("his is %v", tk)
	}

	// Eve has not confirmed that the address is hers.
	p.writes(letter{from: "eve@example.org", subject: "Eve", text: "x", signed: true})
	p.visit()
	hers, _ := p.last()
	if r = p.reads(p.ada, hers); r.GetTicket().GetCustomerId() != "" || len(r.GetGuesses()) != 0 || r.GetTicket().GetUnsure() {
		t.Errorf("hers is %v", r)
	}
	nobody("hers", hers, eve)

	// It can be found by its address.
	if got := p.list(p.ada, &supportv1.ListTicketsRequest{Text: "Eve@example.org"}); got != "Eve" {
		t.Errorf("found %q", got)
	}
}

// TestWhereItBelongs: the name in the emails counts, and the number only for those who take part.
func TestWhereItBelongs(t *testing.T) {
	p := newPost(t)
	olga, max := p.person("Olga", ""), p.person("Max", "")
	tulips := p.customer("Tulips")
	p.joins(olga, tulips, auth.CustomerOwner)
	p.joins(max, tulips, auth.CustomerMember)
	p.connect()
	id := p.asks(max, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "By Max", Text: "t"})
	_, thread := p.last()
	number := p.mine(max, id).GetTicket().GetNumber()
	for name, c := range map[string]struct {
		letter
		here, hidden bool
	}{
		"his, by its name":              {letter{from: "max@example.org", re: thread, signed: true}, true, false},
		"his, by its name, not signed":  {letter{from: "max@example.org", re: thread}, true, false},
		"his, by its number":            {letter{from: "max@example.org", subject: "Re: x [" + strings.ToLower(number) + "]", signed: true}, true, false},
		"his number, not signed":        {letter{from: "max@example.org", subject: number}, true, true},
		"an owner, by its name":         {letter{from: "olga@example.org", re: thread, signed: true}, true, false},
		"her address, by its name":      {letter{from: "olga@example.org", re: thread}, true, true},
		"a stranger with the number":    {letter{from: "x@evil.example", subject: number, signed: true}, false, false},
		"a stranger with the name":      {letter{from: "x@evil.example", re: thread, signed: true}, true, true},
		"another name":                  {letter{from: "max@example.org", re: strings.Repeat("ab", 20), signed: true}, false, false},
		"the name, as part of a longer": {letter{from: "max@example.org", re: "ab" + thread, signed: true}, false, false},
	} {
		tickets := p.count(`SELECT count(*) FROM tickets`)
		p.exec(`DELETE FROM ticket_people WHERE user_id = $1`, olga.id)
		p.exec(`DELETE FROM support_email_texts`) // so that there are never too many
		c.text = name
		p.writes(c.letter)
		p.visit()
		all := p.reads(p.ada, id).GetMessages()
		last := all[len(all)-1]
		if here := last.GetText() == name; here != c.here || here && last.GetHidden() != c.hidden || p.count(`SELECT count(*) FROM tickets`)-tickets != map[bool]int{true: 0, false: 1}[c.here] {
			t.Errorf("%s: %v, hidden %v", name, last, last.GetHidden())
		}
		if name == "an owner, by its name" && p.count(`SELECT count(*) FROM ticket_people WHERE user_id = $1`, olga.id) != 1 {
			t.Error("Olga does not take part after she has written")
		}
	}

	// After a month, it goes on in a new one. For somebody else, that knows nothing of the old one.
	p.answers(p.ada, id, "Done", true)
	p.now = p.now.Add(31 * 24 * time.Hour)
	p.writes(letter{from: "max@example.org", subject: "Again", re: thread, text: "It is back"})
	p.visit()
	after, _ := p.last()
	if m := p.mine(max, after); after == id || m.GetFollows().GetId() != id || m.GetTicket().GetCustomer() != "Tulips" || texts(m.GetMessages()) != "It is back" || m.GetTicket().GetTopic() != trouble {
		t.Errorf("it goes on in %v", m)
	}
	p.now = p.now.Add(time.Minute)
	p.writes(letter{from: "x@evil.example", subject: "Again", re: thread, text: "Me, too", signed: true})
	p.visit()
	if strange, _ := p.last(); p.reads(p.ada, strange).GetFollows() != nil || p.reads(p.ada, strange).GetTicket().GetCustomerId() != "" {
		t.Error("a stranger goes on with the customer's ticket")
	}
}

// TestNoTicketOf: machines, our own notices, what came twice, and whom the host refuses.
func TestNoTicketOf(t *testing.T) {
	p := newPost(t)
	max := p.person("Max", "")
	tulips := p.customer("Tulips")
	p.joins(max, tulips, auth.CustomerOwner)
	p.connect()
	id := p.asks(max, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "By Max", Text: "t"})
	_, thread := p.last()
	_, err := p.s.RefuseSender(p.ada.ctx, &supportv1.RefuseSenderRequest{Sender: "@Spam.example"})
	p.ok(err)
	_, err = p.s.RefuseSender(p.ada.ctx, &supportv1.RefuseSenderRequest{Sender: "One@evil.example"})
	p.ok(err)
	p.events, p.told = nil, nil
	for _, c := range []struct {
		letter
		want string
	}{
		{letter{from: "max@example.org", re: thread, header: "Auto-Submitted: auto-replied\r\n", signed: true}, outcomeAutomatic},
		{letter{from: "panel@ada.example", subject: "Innkeeper: somebody asks"}, outcomeOwn},
		{letter{from: "Help@ada.example"}, outcomeOwn},
		{letter{from: "a@spam.example"}, outcomeRefused},
		{letter{from: "a@mail.spam.example"}, outcomeRefused},
		{letter{from: "a@notspam.example"}, outcomeTaken},
		{letter{from: "one@evil.example"}, outcomeRefused},
		{letter{from: "two@evil.example", id: "same@x"}, outcomeTaken},
		{letter{from: "two@evil.example", id: "same@x"}, outcomeTwice},
		{letter{from: "three@evil.example", id: "same@x"}, outcomeTaken},
		{letter{from: "x@evil.example", header: "X-Spam-Flag: YES\r\n", signed: true}, outcomeSpam},
		{letter{from: "max@example.org", re: thread, header: "X-Spam-Flag: YES\r\n", signed: true}, outcomeTaken},
		{letter{from: "a@one.example, b@two.example"}, outcomeBroken},
		{letter{from: "news@shop.example", header: "Precedence: bulk\r\n", signed: false}, outcomeTaken},
	} {
		n := p.count(`SELECT count(*) FROM support_emails`)
		p.writes(c.letter)
		p.visit()
		got := strings.Fields(p.outcomes())
		if len(got) == 0 || got[len(got)-1] != c.want || p.count(`SELECT count(*) FROM support_emails`) != n+1 {
			t.Errorf("%s %q: %v, want %s", c.from, c.header, got, c.want)
		}
	}
	if mails := p.emails(); len(mails) != 0 {
		t.Errorf("machines and strangers get %+v", mails)
	}

	// An answer of ours did not arrive: the staff read that in the ticket.
	p.server.Put("From: MAILER-DAEMON@mx.example\r\nTo: help@ada.example\r\nSubject: Undelivered\r\nContent-Type: multipart/report; report-type=delivery-status; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nNo such user here\r\n--b\r\nContent-Type: message/rfc822\r\n\r\nMessage-ID: <00.\r\n" + thread + "@ada.example>\r\n\r\nx\r\n--b--\r\n")
	p.visit()
	all := p.reads(p.ada, id).GetMessages()
	if m := all[len(all)-1]; m.GetKind() != supportv1.TicketMessageKind_TICKET_MESSAGE_KIND_NOTE || m.GetName() != "Innkeeper" || !strings.HasSuffix(m.GetText(), "The mail server writes:\n\nNo such user here") {
		t.Errorf("the ticket says %v", m)
	}
}

// TestTooMany: whoever writes very often stands aside, and so do strangers if there are very many.
func TestTooMany(t *testing.T) {
	p := newPost(t)
	p.connect()
	for i := range fromOne + 2 {
		p.writes(letter{from: "busy@evil.example", subject: fmt.Sprint(i), text: "x", signed: true})
	}
	p.visit()
	if n := p.count(`SELECT count(*) FROM tickets`); n != fromOne {
		t.Errorf("%d tickets", n)
	}
	if len(p.emails()) != 1 {
		t.Error("they get more than one confirmation a day")
	}
	res, err := p.s.ListSetAside(p.ada.ctx, &supportv1.ListSetAsideRequest{})
	p.ok(err)
	if e := res.GetEmails(); len(e) != 2 || e[0].GetReason() != supportv1.SetAsideReason_SET_ASIDE_REASON_MANY || e[0].GetSender() != "busy@evil.example" || e[0].GetText() != "x" || !e[0].GetSure() || !e[0].GetHere() {
		t.Errorf("aside stand %v", e)
	}
	p.now = p.now.Add(61 * time.Minute)
	p.writes(letter{from: "busy@evil.example", subject: "later", text: "x", signed: true})
	p.visit()
	if n := p.count(`SELECT count(*) FROM tickets`); n != fromOne+1 {
		t.Errorf("an hour later: %d tickets", n)
	}

	p.now = p.now.Add(2 * time.Hour)
	for i := range fromStrangers + 1 {
		p.writes(letter{from: fmt.Sprintf("s%d@many.example", i), subject: "s", text: "x"})
	}
	p.writes(letter{from: "sure@evil.example", subject: "sure", text: "x", signed: true})
	for range 3 {
		p.visit() // a hundred at a time
	}
	if n := p.count(`SELECT count(*) FROM tickets WHERE subject = 's'`); n != fromStrangers {
		t.Errorf("%d tickets of strangers", n)
	}
	if n := p.count(`SELECT count(*) FROM tickets WHERE subject = 'sure'`); n != 1 {
		t.Error("one who is known waits because of the others")
	}
}

func TestSetAside(t *testing.T) {
	p := newPost(t)
	ben := p.person("Ben", auth.RoleSupport)
	p.connect()
	spam := "X-Spam-Flag: YES\r\n"
	p.writes(letter{from: "Eva <eva@evil.example>", subject: "No spam", text: "A question", header: spam, signed: true})
	p.writes(letter{from: "a@spam.example", header: spam})
	p.writes(letter{from: "a@mail.spam.example", header: spam})
	p.writes(letter{from: "a@notspam.example", header: spam})
	p.server.Put("no email at all")
	p.visit()
	list := func() map[string]*supportv1.SetAside {
		res, err := p.s.ListSetAside(ben.ctx, &supportv1.ListSetAsideRequest{})
		p.ok(err)
		out := map[string]*supportv1.SetAside{}
		for _, e := range res.GetEmails() {
			out[e.GetSender()] = e
		}
		return out
	}
	all := list()
	if len(all) != 5 || all["eva@evil.example"].GetReason() != supportv1.SetAsideReason_SET_ASIDE_REASON_SPAM || all[""].GetReason() != supportv1.SetAsideReason_SET_ASIDE_REASON_BROKEN {
		t.Fatalf("aside stand %v", all)
	}
	if n, err := p.s.CountTickets(ben.ctx, nil); err != nil || n.GetAside() != 5 || n.GetOpen() != 0 {
		t.Errorf("the count is %v, %v", n, err)
	}
	take := func(id string) (string, error) {
		res, err := p.s.TakeInEmail(ben.ctx, &supportv1.TakeInEmailRequest{Id: id})
		return res.GetTicketId(), err
	}
	eva := all["eva@evil.example"].GetId()
	id, err := take(eva)
	p.ok(err)
	r := p.reads(ben, id)
	if r.GetTicket().GetSubject() != "No spam" || texts(r.GetMessages()) != "A question" || !*r.GetMessages()[0].Sure || !r.GetMessages()[0].GetWhole() || len(p.emails()) != 1 {
		t.Errorf("it is %v", r)
	}
	_, err = take(eva)
	p.refuses("once more", err, connect.CodeNotFound, "no such email")
	_, err = take(all[""].GetId())
	p.refuses("one of nobody", err, connect.CodeFailedPrecondition, "does not say who wrote it")
	w, err := p.s.ReadWholeEmail(ben.ctx, &supportv1.ReadWholeEmailRequest{EmailId: all[""].GetId()})
	if err != nil || !strings.HasPrefix(string(w.GetEmail()), "no email at all") {
		t.Errorf("it is %q, %v", w.GetEmail(), err)
	}

	// Whom the staff refuse, of them nothing stands there any more.
	_, err = p.s.RefuseSender(ben.ctx, &supportv1.RefuseSenderRequest{Sender: "spam.example"})
	p.ok(err)
	if all = list(); len(all) != 2 || all["a@notspam.example"] == nil {
		t.Errorf("then aside stand %v", all)
	}
	refused, err := p.s.ListRefusedSenders(ben.ctx, nil)
	if err != nil || len(refused.GetSenders()) != 1 || refused.GetSenders()[0].GetSender() != "spam.example" {
		t.Errorf("refused are %v, %v", refused, err)
	}
	for _, bad := range []string{"", "x", "a b@c.example", "https://x.example", "%"} {
		_, err = p.s.RefuseSender(ben.ctx, &supportv1.RefuseSenderRequest{Sender: bad})
		p.refuses("refuse "+bad, err, connect.CodeInvalidArgument, "")
	}
	_, err = p.s.AcceptSender(ben.ctx, &supportv1.AcceptSenderRequest{Sender: "spam.example"})
	p.ok(err)
	p.writes(letter{from: "a@spam.example", subject: "Again"})
	p.visit()
	if last, _ := p.last(); p.reads(ben, last).GetTicket().GetSubject() != "Again" {
		t.Error("nothing comes from them, although they are not refused any more")
	}
	// After a month, nothing of it is left. If a ticket is deleted, its emails go at once.
	if n := p.count(`SELECT count(*) FROM support_email_texts WHERE ticket_id = $1`, id); n != 1 {
		t.Errorf("%d emails in the ticket", n)
	}
	_, err = p.s.DeleteTicket(p.ada.ctx, &supportv1.DeleteTicketRequest{Id: id})
	p.ok(err)
	if n := p.count(`SELECT count(*) FROM support_email_texts WHERE sender = 'eva@evil.example'`); n != 0 {
		t.Error("the email is there still")
	}
	p.visit()
	if n := p.count(`SELECT count(*) FROM tickets WHERE subject = 'No spam'`); n != 0 {
		t.Error("the deleted ticket has come back from the mailbox")
	}
	p.now = p.now.Add(31 * 24 * time.Hour)
	p.ok(p.s.clear(t.Context()))
	if len(list()) != 0 {
		t.Error("something stands aside after a month")
	}
}

// TestMailboxTrouble: the staff hear of it after an hour, once, and one email does not stop the others.
func TestMailboxTrouble(t *testing.T) {
	p := newPost(t)
	p.connect()
	p.server.Password = "another"
	for range 3 {
		p.visit()
		p.now = p.now.Add(25 * time.Minute)
	}
	if len(p.told) != 0 || !strings.Contains(p.box().GetProblem(), "did not let us in") {
		t.Errorf("after less than an hour: %q, %v", p.told, p.box())
	}
	for range 3 {
		p.visit()
		p.now = p.now.Add(25 * time.Minute)
	}
	if len(p.told) != 1 || !strings.HasPrefix(p.told[0], "all servers\nInnkeeper: emails to help@ada.example are not fetched\n") || !strings.Contains(p.told[0], "Invalid credentials") {
		t.Errorf("the staff read %q", p.told)
	}
	// With the new password, it goes on, and what is there already is not left out.
	p.writes(letter{from: "a@evil.example", subject: "Meanwhile", text: "x"})
	req := p.request()
	req.Password = "another"
	res, err := p.s.ConnectSupportMailbox(p.ada.ctx, req)
	p.ok(err)
	p.events = nil
	p.visit()
	if res.GetId() != p.id || res.GetBefore() != 0 || p.box().GetProblem() != "" || p.count(`SELECT count(*) FROM tickets`) != 1 {
		t.Errorf("then it is %v", p.box())
	}

	// One that the server does not hand out, one that is too large, and one after them.
	bad := p.server.Put("Subject: bad\r\n\r\nx")
	p.server.Put("From: big@evil.example\r\nSubject: Big\r\n\r\n" + strings.Repeat("y", mailbox.Largest))
	p.writes(letter{from: "b@evil.example", subject: "After", text: "x"})
	left := p.server.Left()
	n := slices.Index(left, bad) + 1
	p.server.Says = func(c string) string {
		if c == fmt.Sprintf("RETR %d", n) {
			return "-ERR broken\r\n"
		}
		return ""
	}
	p.visit()
	if p.count(`SELECT count(*) FROM tickets`) != 1 || !strings.Contains(p.box().GetProblem(), "did not send an email") {
		t.Errorf("at first it is %v", p.box())
	}
	for range tries {
		p.visit()
	}
	if got := p.outcomes(); got != "taken broken taken taken" || p.box().GetProblem() != "" {
		t.Errorf("then %q, %v", got, p.box())
	}
	last := p.one(`SELECT id FROM tickets WHERE subject = 'Big'`)
	if m := p.reads(p.ada, last.String()).GetMessages()[0]; !m.GetTooLarge() || m.GetText() != "" {
		t.Errorf("the large one is %v", m)
	}

	// Without an answer of the DNS, an email waits, but not for ever.
	p.deafDNS = true
	p.writes(letter{from: "c@example.org", subject: "Slow DNS", text: "x", signed: true})
	p.visit()
	p.visit()
	if p.count(`SELECT count(*) FROM tickets WHERE subject = 'Slow DNS'`) != 0 {
		t.Error("it is in a ticket before anybody knows who it is from")
	}
	p.visit()
	if id, _ := p.last(); !p.reads(p.ada, id).GetTicket().GetUnsure() {
		t.Error("without the DNS, it is believed")
	}
}

func TestConnectRefuses(t *testing.T) {
	p := newPost(t)
	for name, c := range map[string]struct {
		change func(*supportv1.ConnectSupportMailboxRequest)
		code   connect.Code
		want   string
	}{
		"no topic":       {func(r *supportv1.ConnectSupportMailboxRequest) { r.Topic = 0 }, connect.CodeInvalidArgument, "what it is about"},
		"no address":     {func(r *supportv1.ConnectSupportMailboxRequest) { r.Address = "Ada <a@b.example>" }, connect.CodeInvalidArgument, "no email address"},
		"no server":      {func(r *supportv1.ConnectSupportMailboxRequest) { r.Host = "https://x.example" }, connect.CodeInvalidArgument, "name of the server"},
		"no port":        {func(r *supportv1.ConnectSupportMailboxRequest) { r.Port = 70000 }, connect.CodeInvalidArgument, "up to 65535"},
		"no password":    {func(r *supportv1.ConnectSupportMailboxRequest) { r.Password = "" }, connect.CodeInvalidArgument, "enter the password"},
		"wrong password": {func(r *supportv1.ConnectSupportMailboxRequest) { r.Password = "x" }, connect.CodeFailedPrecondition, "did not let us in"},
	} {
		req := p.request()
		c.change(req)
		_, err := p.s.ConnectSupportMailbox(p.ada.ctx, req)
		p.refuses(name, err, c.code, c.want)
	}
	if n := p.count(`SELECT count(*) FROM support_mailboxes`); n != 0 {
		t.Errorf("%d mailboxes", n)
	}
	p.connect()
	var sealed []byte
	p.ok(p.st.Pool().QueryRow(t.Context(), `SELECT password_sealed FROM support_mailboxes`).Scan(&sealed))
	if bytes.Contains(sealed, []byte("secret")) {
		t.Error("the password is not sealed")
	}
	req := p.request()
	p.server.User = "other"
	req.Username = "other"
	_, err := p.s.ConnectSupportMailbox(p.ada.ctx, req)
	p.refuses("the address at another place", err, connect.CodeFailedPrecondition, "Disconnect it first")

	// Trying it out again, with and without a relay.
	_, err = p.s.TrySupportMailbox(p.ada.ctx, &supportv1.TrySupportMailboxRequest{Id: p.id})
	p.ok(err)
	if b := p.box(); b.GetTrialCameAt() != nil || len(p.emails()) != 1 {
		t.Errorf("it is %v", b)
	}
	p.relay = false
	_, err = p.s.TrySupportMailbox(p.ada.ctx, &supportv1.TrySupportMailboxRequest{Id: p.id})
	p.refuses("without a relay", err, connect.CodeFailedPrecondition, "no relay for emails")
	_, err = p.s.DisconnectSupportMailbox(p.ada.ctx, &supportv1.DisconnectSupportMailboxRequest{Id: p.id})
	p.ok(err)
	_, err = p.s.DisconnectSupportMailbox(p.ada.ctx, &supportv1.DisconnectSupportMailboxRequest{Id: p.id})
	p.refuses("twice", err, connect.CodeNotFound, "not connected")
}
