// SPDX-License-Identifier: AGPL-3.0-only

package plan

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

// written is what comes of the mail, a line for each thing.
func (d MailDomain) written() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s rest=%s\n", d.Name, d.Rest)
	for _, x := range d.Boxes {
		fmt.Fprintf(&b, "box %s %d MB from %s hash=%v rules=%v\n", x.Name, x.Size>>20, x.From, strings.HasPrefix(x.Hash, "{CRYPT}$6$"), x.Rules != "")
	}
	for _, a := range d.Addresses {
		fmt.Fprintf(&b, "address %s to %s\n", a.Name, strings.Join(a.To, " "))
	}
	return b.String()
}

func TestMail(t *testing.T) {
	a := anna()
	a.Mailboxes = []cpmovetest.Mailbox{{Name: "info", Messages: 2}, {Name: "bert", Messages: 1, Quota: 300 << 20}, {Name: "tiny", Quota: 1 << 20}}
	a.Forwards = map[string]string{
		"*":                  "anna",
		"info@example.com":   "info@example.com, Anna@Far.example",
		"sales@example.com":  `info@example.com, "|/home2/anna/ticket.php secret"`,
		"tool@example.com":   `"|/home2/anna/ticket.php secret"`,
		"gone@example.com":   ":blackhole:",
		"no@example.com":     `:fail: "no such person"`,
		"own@example.com":    "anna",
		"round@example.com":  "about@example.com, x@far.example",
		"about@example.com":  "round+x@example.com",
		"away@example.com":   `"|/usr/local/cpanel/bin/autorespond away@example.com /home2/anna/.autorespond"`,
		"a b@example.com":    "x@far.example",
		"other@example.net":  "bert@example.com",
		"stray@elsewhere.de": "bert@example.com",
	}
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	a.Files = map[string]string{
		"homedir/mail/cur/1.M1P1.source,S=4:2,S": "mail", "homedir/mail/new/2.M1P1.source,S=4": "mail",
		"homedir/.autorespond/bert@example.com":      "From: \"Bert\" <bert@example.com>\nContent-type: text/plain; charset=utf-8\nSubject: Away: %subject%\n\nI am \"away\" until June.\n\nBert\n",
		"homedir/.autorespond/bert@example.com.json": `{"start":1780000000,"stop":1790000000.0,"interval":8}`,
		"homedir/.autorespond/info@example.com":      "Subject: old\n\nOver\n",
		"homedir/.autorespond/info@example.com.conf": "start: 1000\nstop: 2000\n",
		"homedir/.autorespond/away@example.com":      "Subject: x\n\ny\n",
		"homedir/.autorespond/tiny@example.com":      "Subject: x\n\n",
		"va/example.net":                             "other@example.net: bert@example.com\n*: :fail: no\n",
	}
	m, c := read(t, a)
	f := facts()
	f.Now, f.Disk = now, 100<<30
	p := Make(m, c, Choices{}, f)
	if p.Undecided() || p.Check() != nil || len(p.Mail) != 2 {
		t.Fatalf("%d domains with mail\n%s", len(p.Mail), p.lines(Mail))
	}
	com, net := p.Mail[0], p.Mail[1]
	if got, want := com.written(), `example.com rest=anna@example.com
box bert 300 MB from example.com/bert hash=true rules=true
box info 1024 MB from example.com/info hash=true rules=false
box tiny 10 MB from example.com/tiny hash=true rules=false
box anna 1024 MB from . hash=false rules=false
address info to Anna@far.example
address own to anna@example.com
address round to x@far.example
address sales to info@example.com
`; !strings.EqualFold(got, want) {
		t.Errorf("example.com:\n%s\nnot\n%s", got, want)
	}
	if got := net.written(); got != "example.net rest=\naddress other to bert@example.com\n" {
		t.Errorf("example.net:\n%s", got)
	}
	if com.Key == nil || com.Key.Selector != "default" || !strings.HasPrefix(com.Key.Record, "v=DKIM1; k=rsa; p=MIIBIjAN") || !strings.Contains(com.Key.Private, "BEGIN PRIVATE KEY") {
		t.Errorf("the key: %+v", com.Key)
	}
	want(t, "mail", p.lines(Mail),
		"comes info@example.com: 3 messages, with its password.", "comes bert@example.com: 2 messages, with its password.", "comes tiny@example.com: 1 message, with its password.",
		"changes anna@example.com: The account's own mailbox, with 2 messages. It has no password here",
		"comes info@example.com: Copies of its mail go to anna@far.example.",
		"changes sales@example.com: It leads to info@example.com. It also led to a program, which addresses here cannot.",
		"stays tool@example.com: It led to a program", "stays gone@example.com: Its mail was thrown away or refused.", "stays no@example.com: ",
		"stays about@example.com: It leads to round+x@example.com, which leads back to it.", "stays elsewhere.de: 0 mailboxes and 1 address that leads to others. The account does not have this domain.",
		"changes bert@example.com: It answers mail by itself. Everybody who writes gets the answer once in 3 days here.",
		"stays away@example.com: It answers mail by itself, and has no mailbox.", "stays tiny@example.com: It answers mail by itself. That cannot be taken over: it has no text.",
		"comes all others at example.com: Mail to addresses that do not exist goes to anna@example.com.", "comes all others at example.net: Mail to addresses that do not exist is refused.",
		"The key that signs its mail comes along.")
	if strings.Contains(p.lines(Mail), "secret") {
		t.Error("the list has what is written to a program")
	}
	var rules string
	for _, b := range com.Boxes {
		rules += b.Rules
	}
	if want := `require ["vacation","date","relational"];
# rule:[Away]
if allof (currentdate :zone "+0000" :value "ge" "iso8601" "2026-05-28T20:26:40Z", currentdate :zone "+0000" :value "le" "iso8601" "2026-09-21T14:13:20Z")
{
	vacation :days 3 :subject "Away" "I am \"away\" until June.

Bert";
}
`; rules != want {
		t.Errorf("the answer:\n%s\nnot\n%s", rules, want)
	}

	// What stands in the way of a domain, and of all.
	f.WhoseMail = func(d string) string {
		if d == "example.com" {
			return "The mail of example.com is here already"
		}
		return ""
	}
	p = Make(m, c, Choices{}, f)
	if !p.Undecided() {
		t.Error("nothing is to be decided")
	}
	want(t, "taken", p.lines(Mail), "decide example.com: The mail of example.com is here already.")
	f.NoMail = "the server main takes no mail"
	p = Make(m, c, Choices{}, f)
	if len(p.Mail) != 0 || p.Undecided() {
		t.Errorf("%+v", p.Mail)
	}
	want(t, "no mail", p.lines(Mail), "stays example.com: 4 mailboxes and 4 addresses that lead to others. There can be no mail here: the server main takes no mail.")
	f.NoMail, f.WhoseMail, f.Limits = "", nil, map[Part]uint64{Mail: 2, MailDomains: 1}
	p = Make(m, c, Choices{}, f)
	if !p.Undecided() || !strings.Contains(p.lines(Account), "2 mailboxes") {
		t.Errorf("beyond the plan:\n%s", p.lines(Account))
	}
	f.Limits = nil
	p = Make(m, c, Choices{LeaveOut: []string{"example.net"}}, f)
	want(t, "left out", p.lines(Mail), "stays example.net: 0 mailboxes and 1 address that leads to others. You left the domain out.")
}

// TestMailElsewhere leaves mailboxes alone that get no mail any more.
func TestMailElsewhere(t *testing.T) {
	zone := func(records string) (*Plan, string) {
		a := anna()
		a.Files = map[string]string{"dnszones/example.com.db": "example.com. 60 IN A " + cpmovetest.IP + "\n" + records}
		m, c := read(t, a)
		p := Make(m, c, Choices{}, facts())
		return p, p.lines(Mail)
	}
	for _, elsewhere := range []string{"@ 60 IN MX 10 aspmx.example.net.\n", "@ 60 IN MX 10 mx\nmx 60 IN A 203.0.113.9\n"} {
		if p, got := zone(elsewhere); len(p.Mail) != 0 || !strings.Contains(got, "stays example.com: 1 mailbox and 0 addresses that lead to others. Its mail goes to ") || len(p.Zones) == 0 {
			t.Errorf("%s: %s", elsewhere, got)
		}
	}
	for _, here := range []string{"", "@ 60 IN MX 0 example.com.\n", "@ 60 IN MX 5 backup.example.net.\n@ 60 IN MX 0 a\na 60 IN CNAME b\nb 60 IN CNAME example.com.\n"} {
		if p, got := zone(here); len(p.Mail) != 1 {
			t.Errorf("%s: %s", here, got)
		}
	}
	if p, got := zone("@ 60 IN MX 0 a\na 60 IN CNAME b\nb 60 IN CNAME a\n"); len(p.Mail) != 0 {
		t.Errorf("a circle: %s", got)
	}
}

// TestMailKinds goes on without what cannot be read: hashes, and messages that are
// kept in another way.
func TestMailKinds(t *testing.T) {
	a := anna()
	a.Mailboxes = append(a.Mailboxes, cpmovetest.Mailbox{Name: "locked"}, cpmovetest.Mailbox{Name: "old"}, cpmovetest.Mailbox{Name: "big", Quota: 20 << 20})
	m, c := read(t, a)
	c.Mailboxes["locked@example.com"], c.Mailboxes["old@example.com"] = "!!", "abJnggxhB/yWI"
	for i := range m.Mail.Accounts {
		switch b := &m.Mail.Accounts[i]; b.Address {
		case "locked@example.com":
			b.PasswordScheme = "locked"
		case "big@example.com":
			b.MailboxBytes = 30 << 20
		}
	}
	c.DKIM["example.com"] = "nonsense"
	p := Make(m, c, Choices{}, facts())
	want(t, "mail", p.lines(Mail), "changes locked@example.com: 1 message. Nobody could sign in to it there", "changes old@example.com: 1 message. Its password cannot be taken over",
		"changes big@example.com: 1 message, with its password. It holds 30 MB, and has room for 20 MB here")
	if p.Mail[0].Key != nil || strings.Contains(p.lines(Mail), "The key that signs") {
		t.Error("a key that is none came along")
	}
	m.Mail.Format = "mdbox"
	p = Make(m, c, Choices{}, facts())
	for _, b := range p.Mail[0].Boxes {
		if b.From != "" {
			t.Errorf("%+v", b)
		}
	}
	want(t, "mdbox", p.lines(Mail), "changes messages: The old server keeps messages in another way (mdbox)")
}

func TestAnswerRules(t *testing.T) {
	for _, tc := range []struct{ text, settings, want, err string }{
		{"Hello", "", `vacation :days 3 "Hello";`, ""},
		{"Subject: a\r\n  b\r\n\r\nx\r\ny\r\n", "", `vacation :days 3 :subject "a b" "x` + "\ny\";", ""},
		{"Subject: =?UTF-8?Q?x\nContent-Type: text/html\nContent-Transfer-Encoding: quoted-printable\n\n<style>p{}</style><p>A =26 B</p><br>\\ \"c\" &lt;d&gt;", "stop=x", "A & B\n\n\\\\ \\\"c\\\" <d>", ""},
		{"Subject: x\n\n\x00\x07", "", "", "no text"},
		{"Subject: x\n\n" + strings.Repeat("a", maxAnswer+1), "", "", "too long"},
	} {
		got, _, err := answerRules(cpmove.Answer{Text: tc.text, Settings: tc.settings})
		if tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) || tc.err == "" && (err != nil || !strings.Contains(got, tc.want)) {
			t.Errorf("%.60q: %v\n%s\nnot %s", tc.text, err, got, tc.want)
		}
	}
}

// TestMadeUpMail makes the mail of many accounts: whatever is in them, what comes out
// can be made here.
func TestMadeUpMail(t *testing.T) {
	r := rand.New(rand.NewSource(5)) //nolint:gosec // a test's
	for i := range 200 {
		m, c := read(t, cpmovetest.MakeUp(r))
		p := Make(m, c, Choices{}, facts())
		if p.Undecided() || len(p.Mail) != 1 {
			t.Fatalf("account %d: %d domains with mail\n%s", i, len(p.Mail), p.lines(Mail))
		}
		d := p.Mail[0]
		if len(d.Boxes) < len(m.Mail.Accounts) || d.Key == nil {
			t.Errorf("account %d: %s", i, d.written())
		}
		for _, b := range d.Boxes {
			if n, err := post.CheckName(b.Name); err != nil || n != b.Name || b.Size < post.MinSize || b.Size > post.MaxSize {
				t.Errorf("mailbox %+v", b)
			}
		}
		for _, a := range d.Addresses {
			for _, to := range a.To {
				if _, err := post.CheckAddress(to); err != nil || len(a.To) == 0 {
					t.Errorf("address %+v", a)
				}
			}
		}
	}
}

func TestTakesHash(t *testing.T) {
	bcrypt := "N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	for h, want := range map[string]bool{
		"$6$inkpflaume$woMTlE9pnaJpLbTRiKtAAbK.k.ynhTlLVN7WQ": true, "$5$rounds=5000$salt$abcdefghijk": true, "$1$salt$abcdefghijklmnopqrstuv": true,
		"$2y$10$" + bcrypt: true, "$2b$13$" + bcrypt: true, "$2y$14$" + bcrypt: false, "$2y$31$" + bcrypt: false, "$2y$" + bcrypt: false,
		"$6$rounds=200001$salt$abcdefghijk": false, "$6$rounds=999999999$salt$abcdefghijk": false, "$6$rounds=9999999999$salt$abcdefghijk": false,
		"": false, "!!": false, "*": false, "abJnggxhB/yWI": false, "$y$j9T$abcdefghijk$abc": false, "$6$salt$abc:def\nroot::0:0": false, "{PLAIN}secret": false,
	} {
		if got := takesHash(h); got != want {
			t.Errorf("%s: %v", h, got)
		}
	}
}
