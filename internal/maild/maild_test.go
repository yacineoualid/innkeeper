// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
)

func newKey(t *testing.T) (private, public string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	b, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	p, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b})), "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(p)
}

func world(key string) World {
	return World{
		Host: "mail.host.example", Contact: "admin@host.example", Seal: []byte("0123456789abcdef"),
		Projects: []Project{{Name: "shop", UID: 100000, Hourly: 500}, {Name: "blog", UID: 100001, Hourly: 500}},
		Domains: []Domain{
			{
				Name: "shop.example", Project: "shop", Receives: true, Boxes: []string{"anna", "o'neil", "both"}, Rest: "anna@shop.example", Selector: "ik1", Key: key,
				Forwards: []Forward{{"info", []string{"anna@shop.example"}}, {"team", []string{"anna@shop.example", "x@far.example"}}, {"both", []string{"x@far.example", "anna@shop.example"}}},
			},
			{Name: "blog.example", Project: "blog", Receives: true, Boxes: []string{"bert"}, Forwards: []Forward{{"anna", []string{"anna@shop.example"}}}},
			{Name: "moving.example", Project: "shop", Boxes: []string{"anna"}, Rest: "anna@moving.example"},
		},
	}
}

func mustView(t *testing.T, w World) *view {
	t.Helper()
	v, err := newView(w)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTables(t *testing.T) {
	v := mustView(t, world(""))
	for q, want := range map[string]string{
		"domains shop.example":                     "OK",
		"domains SHOP.example":                     "OK",
		"domains moving.example":                   "-", // it leads elsewhere yet
		"domains mail.host.example":                "OK",
		"domains far.example":                      "-",
		"boxes anna@shop.example":                  "OK",
		"boxes Anna+news@Shop.example":             "OK",
		"boxes info@shop.example":                  "-",
		"boxes anna@moving.example":                "-",
		"boxes shop.example":                       "-",
		"addresses anna+news@shop.example":         "anna+news@shop.example",
		"addresses info@shop.example":              "anna@shop.example",
		"addresses team@shop.example":              "anna@shop.example,x@far.example",
		"addresses both@shop.example":              "both@shop.example,x@far.example,anna@shop.example",
		"addresses both+x@shop.example":            "both+x@shop.example,x@far.example,anna@shop.example",
		"boxes both@shop.example":                  "OK",
		"addresses nobody@shop.example":            "anna@shop.example",
		"addresses nobody@blog.example":            "-",
		"addresses postmaster@blog.example":        "admin@host.example",
		"addresses abuse@blog.example":             "admin@host.example",
		"addresses webmaster@blog.example":         "-",
		"addresses root@mail.host.example":         "admin@host.example",
		"addresses nobody@mail.host.example":       "-",
		"addresses anna@moving.example":            "-",
		"addresses x@far.example":                  "-",
		"addresses shop.example":                   "-",
		"addresses @shop.example":                  "anna@shop.example",
		"awaited anna@moving.example":              "451 4.3.0 The mail of this domain is on its way here: please come again",
		"awaited moving.example":                   "451 4.3.0 The mail of this domain is on its way here: please come again",
		"awaited anna@shop.example":                "-",
		"awaited far.example":                      "-",
		"forwarded stranger@far.example":           ForwardedTo,
		"forwarded anna@shop.example":              "-",
		"forwarded anna@moving.example":            "-",
		"forwarded <>":                             "-",
		"forwarded ":                               "-",
		"forwarded MAILER-DAEMON":                  "-",
		"forwarded srs0=x=y=z=a@mail.host.example": "-",
		"senders ": "-",
	} {
		table, key, _ := strings.Cut(q, " ")
		got, found, err := v.ask(table, key)
		if !found {
			got = "-"
		}
		if err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", q, got, err, want)
		}
	}
	if _, _, err := v.ask("other", "x"); err == nil {
		t.Error("a table that there is not has an answer")
	}
}

func TestSeal(t *testing.T) {
	clock := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	v := mustView(t, world(""))
	for _, first := range []string{"stranger@far.example", "a=b+c@far.example", "bounce-12.x@news.far.example"} {
		to := v.resend(first)
		if !strings.HasPrefix(to, "SRS0=") || !strings.HasSuffix(to, "@mail.host.example") || len(to)-len("@mail.host.example") > 64 {
			t.Errorf("%s goes on as %s", first, to)
		}
		// Postfix asks in lower case.
		if back := v.leads(strings.ToLower(to)); len(back) != 1 || back[0] != first {
			t.Errorf("%s leads to %v", to, back)
		}
		other := world("")
		other.Seal = []byte("fedcba9876543210")
		if back := mustView(t, other).leads(to); back != nil {
			t.Errorf("with another's seal, %s leads to %v", to, back)
		}
		clock = clock.Add(20 * 24 * time.Hour)
		if v.leads(to) == nil {
			t.Error("a report after 20 days does not find the way back")
		}
		clock = clock.Add(3 * 24 * time.Hour)
		if back := v.leads(to); back != nil {
			t.Errorf("after 23 days it leads to %v", back)
		}
	}
	long := v.resend(strings.Repeat("x", 60) + "@far.example")
	if long != "forwarded@mail.host.example" || v.leads(long) != nil {
		t.Errorf("a long sender goes on as %s", long)
	}
	for _, bad := range []string{"srs0=@mail.host.example", "srs0=a=b=c@mail.host.example", "srs0=a=zz=far.example=x@mail.host.example", "srs0==1==@mail.host.example"} {
		if back := v.leads(bad); back != nil {
			t.Errorf("%s leads to %v", bad, back)
		}
	}
}

func TestMay(t *testing.T) {
	v := mustView(t, world(""))
	for _, tc := range []struct {
		box, as string
		want    bool
	}{
		{"anna@shop.example", "anna@shop.example", true},
		{"anna@shop.example", "Anna+tag@SHOP.example", true},
		{"anna@shop.example", "info@shop.example", true},
		{"anna@shop.example", "team@shop.example", true},
		{"anna@shop.example", "anything@shop.example", true}, // the rest is hers
		{"anna@shop.example", "o'neil@shop.example", false},
		{"anna@shop.example", "both@shop.example", false}, // a mailbox that sends her copies
		{"anna@shop.example", "anna@blog.example", false}, // a stranger's address that leads to her
		{"anna@shop.example", "bert@blog.example", false},
		{"anna@shop.example", "x@far.example", false},
		{"bert@blog.example", "nobody@blog.example", false},
		{"bert@blog.example", "bert", false},
	} {
		if got := v.may(tc.box, tc.as); got != tc.want {
			t.Errorf("%s as %s: %v", tc.box, tc.as, got)
		}
	}
}

// postfix speaks as Postfix does.
type postfix struct {
	t *testing.T
	c net.Conn
}

func (p postfix) say(cmd byte, data string) {
	p.t.Helper()
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)+1)) //nolint:gosec // short
	if _, err := p.c.Write(append(append(b, cmd), data...)); err != nil {
		p.t.Fatal(err)
	}
}

func (p postfix) hear() (byte, string) {
	p.t.Helper()
	var n uint32
	if err := binary.Read(p.c, binary.BigEndian, &n); err != nil {
		p.t.Fatal(err)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(p.c, b); err != nil {
		p.t.Fatal(err)
	}
	return b[0], string(b[1:])
}

func (p postfix) ask(cmd byte, data string) string {
	p.t.Helper()
	p.say(cmd, data)
	say, text := p.hear()
	return string(say) + strings.TrimSuffix(text, "\x00")
}

// again stands for the user of a message that Postfix brings back.
const again = "(again)"

type sent struct {
	client, user, from string
	to                 []string
	message            string
}

// send shows a message to the filter, and returns what it says, or the message as
// Postfix would send it, with its envelope's sender on top.
func (p postfix) send(m sent) string {
	p.t.Helper()
	ip, port, _ := net.SplitHostPort(m.client)
	n := 0
	_, _ = fmt.Sscan(port, &n)
	kind := "4"
	if strings.Contains(ip, ":") {
		kind = "6"
	}
	at := "25"
	if m.user == again {
		at, m.user = "10027", ""
	}
	p.say('D', "C{daemon_addr}\x00127.0.0.1\x00{daemon_port}\x00"+at+"\x00")
	if got := p.ask('C', "host\x00"+kind+string(binary.BigEndian.AppendUint16(nil, uint16(n)))+ip+"\x00"); got != "c" { //nolint:gosec // a port
		return got
	}
	if got := p.ask('H', "helo.far.example\x00"); got != "c" {
		return got
	}
	p.say('D', "M{auth_authen}\x00"+m.user+"\x00")
	switch got := p.ask('M', "<"+m.from+">\x00"); got {
	case "a":
		return "not looked at"
	case "c":
	default:
		return got
	}
	for _, to := range m.to {
		if got := p.ask('R', "<"+to+">\x00"); got != "c" {
			p.say('A', "")
			return got
		}
	}
	head, body, _ := strings.Cut(m.message, "\n\n")
	var headers []string
	for _, l := range strings.Split(head, "\n") {
		if strings.HasPrefix(l, "\t") {
			headers[len(headers)-1] += "\n" + l
		} else {
			headers = append(headers, l)
		}
	}
	for _, h := range headers {
		name, value, _ := strings.Cut(h, ": ")
		p.say('L', name+"\x00"+value+"\x00")
	}
	switch got := p.ask('N', ""); got {
	case "a":
		return "not looked at"
	case "d":
		return "thrown away"
	case "c":
	default:
		return got
	}
	if got := p.ask('B', strings.ReplaceAll(body, "\n", "\r\n")); got != "c" {
		return got
	}
	p.say('D', "Ei\x004XYZ\x00")
	p.say('E', "")
	from := m.from
	for {
		cmd, data := p.hear()
		at := 1
		if cmd == 'm' || cmd == 'i' {
			at, data = int(binary.BigEndian.Uint32([]byte(data))), data[4:]
		}
		f := strings.Split(strings.TrimSuffix(data, "\x00"), "\x00")
		switch cmd {
		case 'd':
			return "thrown away"
		case 'c':
			return "<" + from + ">\n" + strings.Join(headers, "\n") + "\n\n" + body
		case 'e':
			from = strings.Trim(f[0], "<>")
		case 'm':
			for i, h := range headers {
				if strings.HasPrefix(h, f[0]+": ") {
					if at--; at == 0 {
						headers[i] = f[0] + ": " + f[1]
						if f[1] == "" {
							headers = slices.Delete(headers, i, i+1)
						}
						break
					}
				}
			}
		case 'h':
			headers = append(headers, f[0]+": "+f[1])
		case 'i':
			headers = append([]string{f[0] + ": " + f[1]}, headers...)
		default:
			return string(cmd) + data
		}
	}
}

func connect(t *testing.T, f *filter) postfix {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = serveMilter(ln, f.begin, f.log) }()
	c, err := net.Dial("unix", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	p := postfix{t, c}
	p.say('O', string(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 6), 0x1ff), 0x1fffff)))
	if cmd, data := p.hear(); cmd != 'O' || len(data) != 12 {
		t.Fatalf("the filter begins with %q %x", cmd, data)
	}
	return p
}

func filterOf(t *testing.T, w World) *filter {
	t.Helper()
	file := filepath.Join(t.TempDir(), "known.json")
	b, _ := json.Marshal(w)
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return &filter{
		known: &store{file: file}, limits: &limits{}, judge: newJudge(filepath.Join(t.TempDir(), "nobody")), log: slog.New(slog.DiscardHandler),
		owner: func(_, client *net.TCPAddr) (uint32, error) {
			switch client.Port {
			case 1:
				return 100000, nil
			case 2:
				return 100001, nil
			case 3:
				return 0, nil
			case 4:
				return 100009, nil
			}
			return 0, errors.New("no such socket")
		},
		local: func(a netip.Addr) bool { return a.String() == "192.0.2.10" },
	}
}

func TestFilter(t *testing.T) {
	key, public := newKey(t)
	p := connect(t, filterOf(t, world(key)))
	const mine = "From: Anna <anna@shop.example>\nTo: x@far.example\nSubject: hello\n\ttwice\n\nHello,\n\nAnna\n"
	verify := func(what, message string) string {
		t.Helper()
		_, message, _ = strings.Cut(message, "\n")
		v, err := dkim.VerifyWithOptions(strings.NewReader(strings.ReplaceAll(message, "\n", "\r\n")), &dkim.VerifyOptions{LookupTXT: func(name string) ([]string, error) {
			if name != "ik1._domainkey.shop.example" {
				return nil, errors.New("no such record: " + name)
			}
			return []string{public}, nil
		}})
		if err != nil || len(v) != 1 || v[0].Err != nil {
			t.Errorf("%s: %v, %+v of\n%s", what, err, v, message)
			return ""
		}
		return v[0].Domain
	}

	for _, tc := range []struct {
		name string
		m    sent
		want string // what is said, or parts of the message, one on each line
		sign string
	}{
		{"a mailbox as itself", sent{"203.0.113.5:4000", "anna@shop.example", "anna@shop.example", []string{"x@far.example"}, mine}, "<anna@shop.example>\nFrom: Anna <anna@shop.example>", "shop.example"},
		{"by an address that leads to it", sent{"203.0.113.5:4000", "Anna@shop.example", "info@shop.example", nil, strings.Replace(mine, "anna@", "info@", 1)}, "<info@shop.example>\nFrom: Anna <info@shop.example>", "shop.example"},
		{"in another's name", sent{"203.0.113.5:4000", "anna@shop.example", "bert@blog.example", nil, mine}, "y553 5.7.1 anna@shop.example may not send as bert@blog.example", ""},
		{"with another's From", sent{"203.0.113.5:4000", "anna@shop.example", "anna@shop.example", nil, strings.Replace(mine, "anna@", "o'neil@", 1)}, "y550 5.7.1 anna@shop.example may not send as o'neil@shop.example", ""},
		{"with its own and another's From", sent{"203.0.113.5:4000", "anna@shop.example", "anna@shop.example", nil, strings.Replace(mine, "From: Anna <anna@shop.example>", "From: anna@shop.example, boss@far.example", 1)}, "y550 5.7.1 anna@shop.example may not send as boss@far.example", ""},
		{"with two From", sent{"203.0.113.5:4000", "anna@shop.example", "anna@shop.example", nil, "From: anna@shop.example\n" + mine}, "y550 5.6.0 The message has more than one From", ""},
		{"with nonsense for a From", sent{"203.0.113.5:4000", "anna@shop.example", "anna@shop.example", nil, "From: @@\nTo: x\n\nhi\n"}, "y550 5.6.0 The From of the message cannot be read", ""},
		{"without a From", sent{"203.0.113.5:4000", "anna@shop.example", "anna@shop.example", nil, "To: x@far.example\n\nhi\n"}, "From: anna@shop.example", "shop.example"},
		{"a mailbox that is gone", sent{"203.0.113.5:4000", "old@shop.example", "old@shop.example", nil, mine}, "y550 5.7.1 There is no mailbox old@shop.example", ""},
		{"from elsewhere", sent{"203.0.113.5:4000", "", "x@far.example", nil, mine}, "From: Anna <anna@shop.example>", ""},
		{"from elsewhere, over IPv6", sent{"[2001:db8::5]:4000", "", "x@far.example", nil, mine}, "From: Anna <anna@shop.example>", ""},
		{"a report of failure from elsewhere", sent{"203.0.113.5:4000", "", "", nil, mine}, "From: Anna <anna@shop.example>", ""},

		{"a project's site", sent{"127.0.0.1:1", "", "wordpress@shop.example", nil, "From: Shop <wordpress@shop.example>\nTo: x@far.example\n\nhi\n"}, "<wordpress@shop.example>\nFrom: Shop <wordpress@shop.example>", "shop.example"},
		{"by the server's own address", sent{"192.0.2.10:1", "", "wordpress@shop.example", nil, "From: Shop <wordpress@shop.example>\n\nhi\n"}, "<wordpress@shop.example>", "shop.example"},
		{
			"a contact form",
			sent{"127.0.0.1:1", "", "wordpress@shop.example", nil, "From: \"Carla Guest\" <carla@gmail.example>\nTo: anna@shop.example\n\nhi\n"},
			"<wordpress@shop.example>\nFrom: \"Carla Guest via shop.example\" <wordpress@shop.example>\nReply-To: \"Carla Guest\" <carla@gmail.example>", "shop.example",
		},
		{
			"a contact form with a stranger for a sender, too",
			sent{"127.0.0.1:1", "", "carla@gmail.example", nil, "From: carla@gmail.example\nReply-To: other@gmail.example\n\nhi\n"},
			"<shop@moving.example>\nFrom: \"carla@gmail.example via moving.example\" <shop@moving.example>\nReply-To: other@gmail.example", "",
		},
		{
			"a name that is encoded",
			sent{"127.0.0.1:1", "", "wordpress@shop.example", nil, "From: =?utf-8?q?Zo=C3=AB?= <zoe@gmail.example>\n\nhi\n"},
			"From: =?utf-8?b?Wm/DqyB2aWEgc2hvcC5leGFtcGxl?= <wordpress@shop.example>\nReply-To: =?utf-8?q?Zo=C3=AB?= <zoe@gmail.example>", "shop.example",
		},
		{"as the user of the machine", sent{"127.0.0.1:1", "", "shop@web1", nil, "To: x@far.example\n\nhi\n"}, "<shop@moving.example>\nFrom: <shop@moving.example>", ""},
		{"in the name of another project", sent{"127.0.0.1:2", "", "anna@shop.example", nil, mine}, "<blog@blog.example>\nFrom: \"Anna via blog.example\" <blog@blog.example>\nReply-To: \"Anna\" <anna@shop.example>", ""},
		{"a project that is not known", sent{"127.0.0.1:4", "", "x@shop.example", nil, mine}, "y550 5.7.1 This project may not send mail", ""},
		{"the server itself", sent{"127.0.0.1:3", "", "root@mail.host.example", nil, "From: root\nTo: root\n\ncron\n"}, "y550 5.6.0 The From of the message cannot be read", ""},
		{"the server itself, with an address", sent{"127.0.0.1:3", "", "root@mail.host.example", nil, "From: root@mail.host.example\nTo: root\n\ncron\n"}, "<root@mail.host.example>\nFrom: root@mail.host.example", ""},
		{"a program that is gone again", sent{"127.0.0.1:9", "", "x@shop.example", nil, mine}, "t", ""},
	} {
		got := p.send(tc.m)
		for _, part := range strings.Split(tc.want, "\n") {
			if !slices.Contains(strings.Split(got, "\n"), part) && got != tc.want {
				t.Errorf("%s: %q lacks %q", tc.name, got, part)
			}
		}
		if tc.sign != "" {
			if d := verify(tc.name, got); d != tc.sign {
				t.Errorf("%s is signed for %q", tc.name, d)
			}
		} else if strings.Contains(got, "DKIM-Signature") {
			t.Errorf("%s is signed: %s", tc.name, got)
		}
		if strings.Count(got, "\nReply-To:") > 1 {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
}

func TestLimit(t *testing.T) {
	w := world("")
	w.Projects[0].Hourly = 3
	f := filterOf(t, w)
	clock := time.Now()
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	p := connect(t, f)
	m := sent{"127.0.0.1:1", "", "a@shop.example", []string{"1@far.example", "2@far.example"}, "From: a@shop.example\n\nhi\n"}
	if got := p.send(m); !strings.HasPrefix(got, "<a@") {
		t.Errorf("the first: %s", got)
	}
	if got := p.send(m); !strings.HasPrefix(got, "y450 4.7.1 shop has written to 3 in an hour") {
		t.Errorf("the second: %s", got)
	}
	m.client = "127.0.0.1:2"
	if got := p.send(m); !strings.HasPrefix(got, "<blog@") {
		t.Errorf("another project: %s", got)
	}
	clock = clock.Add(time.Hour)
	m.client = "127.0.0.1:1"
	if got := p.send(m); !strings.HasPrefix(got, "<a@") {
		t.Errorf("an hour later: %s", got)
	}
}

// TestTogether: all mailboxes and programs of a new customer's project share what they may write
// (ADR-0052, decision 10).
func TestTogether(t *testing.T) {
	w := world("")
	w.Projects[0].Together = 3
	f := filterOf(t, w)
	clock := time.Now()
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	p := connect(t, f)
	program := sent{"127.0.0.1:1", "", "a@shop.example", []string{"1@far.example", "2@far.example"}, "From: a@shop.example\n\nhi\n"}
	anna := sent{"192.0.2.1:5", "anna@shop.example", "anna@shop.example", []string{"1@far.example"}, "From: anna@shop.example\n\nhi\n"}
	other := sent{"192.0.2.1:5", "o'neil@shop.example", "o'neil@shop.example", []string{"1@far.example"}, "From: o'neil@shop.example\n\nhi\n"}
	if got := p.send(program); !strings.HasPrefix(got, "<a@") {
		t.Errorf("the program: %s", got)
	}
	if got := p.send(anna); !strings.HasPrefix(got, "<anna@") {
		t.Errorf("a mailbox: %s", got)
	}
	for _, m := range []sent{anna, other, program} {
		if got := p.send(m); !strings.HasPrefix(got, "y450 4.7.1 shop has written to 3 in an hour with all of its mailboxes") {
			t.Errorf("%s, after all of them: %s", m.from, got)
		}
	}
	blog := program
	blog.client = "127.0.0.1:2"
	if got := p.send(blog); !strings.HasPrefix(got, "<blog@") {
		t.Errorf("another project: %s", got)
	}
	clock = clock.Add(time.Hour)
	if got := p.send(other); !strings.HasPrefix(got, "<o'neil@") {
		t.Errorf("an hour later: %s", got)
	}
}

// TestRun speaks with ik-mail over its sockets, as Postfix does.
func TestRun(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "known.json")
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- Run(ctx, Config{File: file, Dir: dir, Log: slog.New(slog.DiscardHandler)}) }()
	var c net.Conn
	var err error
	for range 100 {
		if c, err = net.Dial("unix", filepath.Join(dir, TablesSocket)); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	ask := func(q string) string {
		t.Helper()
		if _, err := fmt.Fprintf(c, "%d:%s,", len(q), q); err != nil {
			t.Fatal(err)
		}
		var n int
		var b bytes.Buffer
		one := make([]byte, 1)
		for {
			if _, err := io.ReadFull(c, one); err != nil {
				t.Fatal(err)
			}
			if one[0] == ':' {
				break
			}
			b.WriteByte(one[0])
		}
		_, _ = fmt.Sscan(b.String(), &n)
		reply := make([]byte, n+1)
		if _, err := io.ReadFull(c, reply); err != nil {
			t.Fatal(err)
		}
		return string(reply[:n])
	}
	if got := ask("domains shop.example"); got != "TEMP Innkeeper cannot say" {
		t.Errorf("before the agent wrote anything: %q", got)
	}
	write := func(w World) {
		b, _ := json.Marshal(w)
		if err := os.WriteFile(file+".new", b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".new", file); err != nil {
			t.Fatal(err)
		}
	}
	w := world("")
	write(w)
	if got := ask("addresses info@shop.example"); got != "OK anna@shop.example" {
		t.Errorf("an address: %q", got)
	}
	w.Domains = w.Domains[:1]
	write(w)
	if got := ask("domains blog.example"); got != "NOTFOUND " {
		t.Errorf("a domain that is gone: %q", got)
	}
	// What cannot be read leaves what is known.
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ask("domains shop.example"); got != "OK OK" {
		t.Errorf("with a broken file: %q", got)
	}
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
