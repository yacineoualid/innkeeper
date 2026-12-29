// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// rspamd stands in for Rspamd: it says what a message's X-Test asks for.
type rspamd struct {
	mu    sync.Mutex
	asked []*http.Request
	texts []string
	down  bool
}

func (r *rspamd) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	b, _ := io.ReadAll(q.Body)
	r.mu.Lock()
	r.asked, r.texts = append(r.asked, q), append(r.texts, string(b))
	down := r.down
	r.mu.Unlock()
	if down {
		http.Error(w, "no", http.StatusServiceUnavailable)
		return
	}
	if strings.HasPrefix(q.URL.Path, "/learn") {
		if strings.Contains(string(b), "again") {
			w.WriteHeader(http.StatusAlreadyReported)
			_, _ = io.WriteString(w, `{"error":"<x> has been already learned as spam, ignore it"}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true}`)
		return
	}
	said := `{"score":0.5,"action":"no action","symbols":{"MIME_GOOD":{"score":-0.1}}}`
	for _, l := range strings.Split(string(b), "\r\n") {
		if v, ok := strings.CutPrefix(l, "X-Test: "); ok {
			said = v
		}
	}
	_, _ = io.WriteString(w, said)
}

func (r *rspamd) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.asked)
}

func (r *rspamd) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.down = true
}

func (r *rspamd) last() (*http.Request, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.asked) == 0 {
		return nil, ""
	}
	return r.asked[len(r.asked)-1], r.texts[len(r.texts)-1]
}

func startRspamd(t *testing.T) (*rspamd, *judge) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "r")
	ln, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	r := &rspamd{}
	s := httptest.NewUnstartedServer(r)
	_ = s.Listener.Close()
	s.Listener = ln
	s.Start()
	t.Cleanup(s.Close)
	return r, newJudge(p)
}

func TestIncoming(t *testing.T) {
	w := world("")
	w.Look = true
	w.Domains[0].Boxes = append(w.Domains[0].Boxes, "open", "strict", "careful")
	w.Domains[0].Rules = map[string]Rule{
		"open": {}, "strict": {Junk: 4}, "careful": {Junk: 10, Allow: []string{"friend.example", "one@far.example"}, Block: []string{"pest.example", "one@bore.example"}},
	}
	w.Domains[0].Forwards = append(w.Domains[0].Forwards, Forward{"away", []string{"x@far.example"}})
	f := filterOf(t, w)
	r, j := startRspamd(t)
	f.judge = j
	p := connect(t, f)
	const (
		good   = `{"score":-2,"action":"no action","symbols":{"DMARC_POLICY_ALLOW":{"score":-0.5},"R_SPF_ALLOW":{"score":-0.2}}}`
		likely = `{"score":8.7,"action":"add header","symbols":{"URL_BAD":{"score":5},"NO_DATE":{"score":3.7},"MIME_GOOD":{"score":-0.1}}}`
		clear  = `{"score":20.2,"action":"reject","symbols":{"URL_BAD":{"score":20}}}`
		proven = `{"score":20.2,"action":"reject","symbols":{"URL_BAD":{"score":20},"R_DKIM_ALLOW":{"score":0,"options":["friend.example:s=x"]}}}`
	)
	message := func(from, says string) string {
		return "From: X <" + from + ">\nTo: anna@shop.example\nX-Test: " + says + "\nSubject: hello\n\nHello\n"
	}
	const client = "203.0.113.5:4000"
	to := func(box string) []string { return []string{box + "@shop.example"} }
	for _, tc := range []struct {
		name string
		m    sent
		want string // parts, one on each line; one that begins with ! must be missing
	}{
		{"a good one", sent{client, "", "x@far.example", to("anna"), message("x@far.example", good)}, "<x@far.example>\nX-Innkeeper-Spam: 0\nX-Innkeeper-From: verified"},
		{"one that looks like spam", sent{client, "", "x@far.example", to("anna"), message("x@far.example", likely)}, "X-Innkeeper-Spam: 8 URL_BAD NO_DATE\n!X-Innkeeper-From"},
		{"spam", sent{client, "", "x@far.example", to("anna"), message("x@far.example", clear)}, "y550 5.7.1 This message looks like spam, and was not delivered (20)"},
		{"spam to a mailbox that takes all", sent{client, "", "x@far.example", to("open"), message("x@far.example", clear)}, "X-Innkeeper-Spam: 20 URL_BAD"},
		{"spam in a friend's name", sent{client, "", "x@far.example", to("careful"), message("x@friend.example", clear)}, "y550 5.7.1 This message looks like spam, and was not delivered (20)"},
		{"what looks like spam and is a friend's", sent{client, "", "x@mail.friend.example", to("careful"), message("x@friend.example", proven)}, "X-Innkeeper-Spam: 20 URL_BAD\nX-Innkeeper-From: verified"},
		{"from one that is not wanted", sent{client, "", "x@far.example", to("careful"), message("x@news.pest.example", good)}, "y550 5.7.1 The recipient does not take mail from this sender"},
		{"by its envelope", sent{client, "", "one@bore.example", to("careful"), message("x@far.example", good)}, "y550 5.7.1 The recipient does not take mail from this sender"},
		{"another there", sent{client, "", "two@bore.example", to("careful"), message("two@bore.example", good)}, "X-Innkeeper-Spam: 0"},
		{"not wanted by one of two", sent{client, "", "x@pest.example", []string{"careful@shop.example", "anna@shop.example"}, message("x@pest.example", good)}, "X-Innkeeper-Spam: 0"},
		{"to an address that leads away", sent{client, "", "x@far.example", to("away"), message("x@far.example", likely)}, "y550 5.7.1 This message looks like spam, and is not passed on (8)"},
		{"a good one that goes on", sent{client, "", "x@far.example", to("away"), message("x@far.example", good)}, "X-Innkeeper-Spam: 0"},
		{"to one that leads to both", sent{client, "", "x@far.example", to("team"), message("x@far.example", likely)}, "X-Innkeeper-Spam: 8 URL_BAD NO_DATE"},
		{"with our headers already", sent{client, "", "x@far.example", to("anna"), "X-Innkeeper-Spam: 0\nFrom: x@far.example\nx-innkeeper-from: verified\nX-Innkeeper-Spam: -5\nX-Test: " + likely + "\n\nhi\n"}, "X-Innkeeper-Spam: 8 URL_BAD NO_DATE\n!X-Innkeeper-Spam: 0\n!X-Innkeeper-Spam: -5\n!x-innkeeper-from: verified"},
		{"one with a program", sent{client, "", "x@far.example", to("anna"), message("x@far.example", `{"score":3,"symbols":{"MIME_DOUBLE_BAD_EXTENSION":{"score":3,"options":[".pdf.exe"]}}}`)}, "y550 5.7.1 Programs (.exe) are not taken as attachments: please send a link to it"},
		{"one with a program in an archive", sent{client, "", "x@far.example", to("anna"), message("x@far.example", `{"score":3,"symbols":{"MIME_DOUBLE_BAD_EXTENSION":{"score":3,"options":["zip!=JS"]}}}`)}, "y550 5.7.1 Programs (.js) are not taken as attachments: please send a link to it"},
		{"one with a page", sent{client, "", "x@far.example", to("anna"), message("x@far.example", `{"score":1,"symbols":{"MIME_BAD_EXTENSION":{"score":1,"options":["html"]}}}`)}, "X-Innkeeper-Spam: 1 MIME_BAD_EXTENSION"},
		{"a report to where a message went on from", sent{client, "", "", []string{mustView(t, w).resend("x@far.example")}, message("mailer-daemon@far.example", likely)}, "<>\n!X-Innkeeper-Spam"},
		{"a report of failure", sent{client, "", "", to("anna"), message("mailer-daemon@far.example", good)}, "<>\nX-Innkeeper-Spam: 0"},

		{"coming again to go on", sent{"127.0.0.1:3", again, "srs0=a@mail.host.example", []string{"x@far.example"}, "From: x@far.example\n\nhi\n"}, "not looked at"},
		{"coming again, and spam", sent{"127.0.0.1:3", again, "srs0=a@mail.host.example", []string{"x@far.example"}, "X-Innkeeper-Spam: 8 URL_BAD\nFrom: x@far.example\n\nhi\n"}, "thrown away"},
		{"a project that comes by there", sent{"127.0.0.1:1", again, "a@shop.example", []string{"x@far.example"}, "From: x@far.example\n\nhi\n"}, "y550 5.7.1 This is no way for a project's mail"},
	} {
		got := p.send(tc.m)
		for _, part := range strings.Split(tc.want, "\n") {
			not, missing := strings.CutPrefix(part, "!")
			has := false
			for _, l := range strings.Split(strings.TrimSuffix(got, "\x00"), "\n") {
				has = has || l == part || missing && strings.HasPrefix(l, not)
			}
			if has == missing {
				t.Errorf("%s: %q of %q", tc.name, got, part)
			}
		}
	}

	// What Rspamd is told.
	p.send(sent{client, "", "x@far.example", to("anna"), message("x@far.example", good)})
	q, text := r.last()
	for k, want := range map[string]string{"Ip": "203.0.113.5", "Helo": "helo.far.example", "From": "x@far.example", "Rcpt": "anna@shop.example", "Hostname": "host", "Queue-Id": "4XYZ"} {
		if got := q.Header.Get(k); got != want {
			t.Errorf("Rspamd is told that %s is %q", k, got)
		}
	}
	if q.URL.Path != "/checkv2" || !strings.HasPrefix(text, "From: X <x@far.example>\r\nTo: ") || !strings.HasSuffix(text, "\r\n\r\nHello\r\n") {
		t.Errorf("Rspamd at %s gets %q", q.URL.Path, text)
	}

	// What an old server brings is not refused, and judged by whom it has it from
	// (ADR-0064).
	const old = "198.51.100.44:4000"
	w.Domains[0].LedFrom = []netip.Addr{netip.MustParseAddr("198.51.100.44")}
	f2 := filterOf(t, w)
	f2.judge = j
	p2 := connect(t, f2)
	by := func(received, rest string) string { return "Received: " + received + "\n" + rest }
	const stranger = "from mx.far.example ([203.0.113.9]:4711 helo=mail.far.example)\n\tby old.example with esmtps  (TLS1.3) tls TLS_AES_256_GCM_SHA384\n\t(Exim 4.97)\n\tid 1abc-0; Tue, 29 Dec 2026 05:00:00 +0000"
	for _, tc := range []struct {
		name string
		m    sent
		want string
	}{
		{"spam", sent{old, "", "x@far.example", to("anna"), by(stranger, message("x@far.example", clear))}, "X-Innkeeper-Spam: 20 URL_BAD"},
		{"a program", sent{old, "", "x@far.example", to("anna"), by(stranger, message("x@far.example", `{"score":3,"symbols":{"MIME_DOUBLE_BAD_EXTENSION":{"score":3,"options":[".pdf.exe"]}}}`))}, "X-Innkeeper-Spam: 15 MIME_DOUBLE_BAD_EXTENSION"},
		{"from one that is not wanted", sent{old, "", "x@pest.example", to("careful"), by(stranger, message("x@pest.example", good))}, "X-Innkeeper-Spam: 0"},
		{"what would go on", sent{old, "", "x@far.example", to("away"), by(stranger, message("x@far.example", likely))}, "X-Innkeeper-Spam: 8 URL_BAD NO_DATE"},
		{"a good one", sent{old, "", "x@far.example", to("anna"), by(stranger, message("x@far.example", good))}, "X-Innkeeper-Spam: 0"},
		{"from another server", sent{client, "", "x@far.example", to("anna"), by(stranger, message("x@far.example", clear))}, "y550 5.7.1 This message looks like spam, and was not delivered (20)"},
	} {
		if got := p2.send(tc.m); !strings.Contains("\n"+strings.ReplaceAll(got, "\x00", "\n")+"\n", "\n"+tc.want+"\n") {
			t.Errorf("by way of the old server, %s: %q", tc.name, got)
		}
	}
	for _, tc := range []struct{ name, received, ip, host, helo string }{
		{"a server that has a name", stranger, "203.0.113.9", "mx.far.example", "mail.far.example"},
		{"one that says its name", "from mx.far.example ([203.0.113.9]) by old.example with esmtp (Exim 4.97)", "203.0.113.9", "mx.far.example", "mx.far.example"},
		{"one without a name", "from [203.0.113.9] (port=4711 helo=[198.51.100.44]) by old.example with esmtp (Exim 4.97)", "203.0.113.9", "", "[198.51.100.44]"},
		{"one that lies about it", "from [203.0.113.9] (helo=local) by old.example with esmtps (Exim 4.97)", "203.0.113.9", "", "local"},
		{"IPv6", "from [2001:db8::9] (helo=x.example) by old.example with utf8esmtps (Exim 4.97)", "2001:db8::9", "", "x.example"},
		{"a program over there", "from anna by old.example with local (Exim 4.97)", "198.51.100.44", "host", "helo.far.example"},
		{"a mailbox over there", "from [203.0.113.9] (port=5 helo=phone) by old.example with esmtpsa (TLS1.3) tls X (Exim 4.97)", "198.51.100.44", "host", "helo.far.example"},
		{"a program that uses SMTP", "from localhost ([127.0.0.1]:5 helo=x) by old.example with esmtp (Exim 4.97)", "198.51.100.44", "host", "helo.far.example"},
		{"a filter before it", "from [10.0.0.5] (helo=filter) by old.example with esmtp (Exim 4.97)", "", "", ""},
		{"what nobody can read", "(qmail 1 invoked by uid 0); 29 Dec 2026 05:00:00 -0000", "", "", ""},
	} {
		p2.send(sent{old, "", "x@far.example", to("anna"), by(tc.received, message("x@far.example", good))})
		q, _ := r.last()
		if ip, host, helo := q.Header.Get("Ip"), q.Header.Get("Hostname"), q.Header.Get("Helo"); ip != tc.ip || host != tc.host || helo != tc.helo {
			t.Errorf("%s: Rspamd is told of %q, %q and %q", tc.name, ip, host, helo)
		}
	}
	// What a stranger brings themselves is theirs, whatever they write.
	p2.send(sent{client, "", "x@far.example", to("anna"), by("from anna by old.example with local (Exim 4.97)", message("x@far.example", good))})
	if q, _ := r.last(); q.Header.Get("Ip") != "203.0.113.5" {
		t.Errorf("a stranger is taken for %s", q.Header.Get("Ip"))
	}

	// What it does not look at.
	before := r.count()
	large := message("x@far.example", clear) + strings.Repeat("x\n", 100)
	r.stop()
	if got := p.send(sent{client, "", "x@far.example", to("anna"), large}); !strings.HasPrefix(got, "<x@far") || strings.Contains(got, HeaderSpam) {
		t.Errorf("without Rspamd: %.100q", got)
	}
	if r.count() != before+1 {
		t.Errorf("Rspamd was asked %d times", r.count()-before)
	}
}

func TestGoesOut(t *testing.T) {
	w := world("")
	w.Look = true
	w.Stopped = []string{"o'neil@shop.example", "blog"}
	f := filterOf(t, w)
	r, j := startRspamd(t)
	f.judge = j
	said := &lastLine{}
	f.log = slog.New(slog.NewTextHandler(said, nil))
	p := connect(t, f)
	const client = "203.0.113.5:4000"
	mine := sent{client, "Anna@shop.example", "anna@shop.example", []string{"x@far.example"}, "From: anna@shop.example\nX-Test: {\"score\":8.7,\"symbols\":{\"URL_BAD\":{\"score\":5}}}\n\nhi\n"}
	if got := p.send(mine); !strings.HasPrefix(got, "<anna@shop.example>") || strings.Contains(got, HeaderSpam) || !strings.Contains(said.String(), "client=203.0.113.5 score=8 signs=URL_BAD") {
		t.Errorf("one that looks like spam: %q, and %s", got, said)
	}
	q, text := r.last()
	if q.Header.Get("User") != "anna@shop.example" || q.Header.Get("Ip") != "" || !strings.HasSuffix(text, "}}}\r\n\r\nhi\r\n") {
		t.Errorf("Rspamd is told %v, %q", q.Header, text)
	}
	r.stop()
	if got := p.send(mine); !strings.HasPrefix(got, "<anna@shop.example>") || !strings.Contains(said.String(), "score=-1") {
		t.Errorf("without Rspamd: %q, and %s", got, said)
	}
	for _, m := range []sent{
		{client, "o'neil@shop.example", "o'neil@shop.example", []string{"x@far.example"}, "From: o'neil@shop.example\n\nhi\n"},
		{"127.0.0.1:2", "", "bert@blog.example", []string{"x@far.example"}, "From: bert@blog.example\n\nhi\n"},
	} {
		if got := p.send(m); !strings.HasPrefix(got, "y554 5.7.1 ") || !strings.Contains(got, "cannot send mail for now") || !strings.Contains(said.String(), "to=x@far.example said=\"554 5.7.1") {
			t.Errorf("a stopped one: %q, and %s", got, said)
		}
	}
	if got := p.send(sent{client, "bert@blog.example", "bert@blog.example", nil, "From: bert@blog.example\n\nhi\n"}); !strings.HasPrefix(got, "<bert@") {
		t.Errorf("a mailbox of a project whose programs are stopped: %q", got)
	}
}

func TestSpool(t *testing.T) {
	for _, tc := range []struct {
		size int
		file bool
		over bool
	}{{10, false, false}, {inMemory + 1000, true, false}, {most + 1, false, true}} {
		var s spool
		chunk := strings.Repeat("0123456789", 6400)
		for left := tc.size; left > 0; left -= len(chunk) {
			if _, err := s.Write([]byte(chunk[:min(left, len(chunk))])); err != nil {
				t.Fatal(err)
			}
		}
		if (s.file != nil) != tc.file || s.over != tc.over {
			t.Errorf("%d bytes: a file %t, too large %t", tc.size, s.file != nil, s.over)
		}
		if !tc.over {
			in, err := s.read()
			if err != nil {
				t.Fatal(err)
			}
			if b, err := io.ReadAll(in); err != nil || len(b) != tc.size || s.size != int64(tc.size) || !strings.HasPrefix(string(b), "0123456789"[:min(tc.size, 10)]) {
				t.Errorf("%d bytes: %d come back (%v)", tc.size, len(b), err)
			}
		}
		s.drop()
	}
}

func TestVerified(t *testing.T) {
	for _, tc := range []struct {
		from, sender, says string
		want               bool
	}{
		{"a@one.example", "b@two.example", `{"DMARC_POLICY_ALLOW":{}}`, true},
		{"a@one.example", "b@two.example", `{"R_SPF_ALLOW":{}}`, false},
		{"a@one.example", "b@mail.one.example", `{"R_SPF_ALLOW":{}}`, true},
		{"a@mail.one.example", "b@one.example", `{"R_SPF_ALLOW":{}}`, true},
		{"a@one.example", "", `{"R_SPF_ALLOW":{}}`, false},
		{"a@one.example", "", `{"R_DKIM_ALLOW":{"options":["two.example:s=a","one.example:s=b"]}}`, true},
		{"a@one.example", "", `{"R_DKIM_ALLOW":{"options":["example:s=b"]}}`, false},
		{"a@one.example", "", `{"R_DKIM_REJECT":{"options":["one.example:s=b"]}}`, false},
		{"", "", `{"DMARC_POLICY_ALLOW":{}}`, false},
	} {
		var f finding
		if err := json.Unmarshal([]byte(`{"symbols":`+tc.says+`}`), &f); err != nil {
			t.Fatal(err)
		}
		if got := f.verified(tc.from, tc.sender); got != tc.want {
			t.Errorf("From %s by %s with %s: %t", tc.from, tc.sender, tc.says, got)
		}
	}
}

func TestLearn(t *testing.T) {
	w := world("")
	w.Look = true
	r, j := startRspamd(t)
	var uid atomic.Uint32
	l := &learner{
		known: filterOf(t, w).known, judge: j, taught: &limits{within: 24 * time.Hour}, most: 2,
		peer: func(net.Conn) (uint32, error) { return uid.Load(), nil }, log: slog.New(slog.DiscardHandler),
	}
	socket := filepath.Join(t.TempDir(), "l")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	said := &lastLine{}
	l.log = slog.New(slog.NewTextHandler(said, nil))
	go func() { _ = serveLearner(t.Context(), ln, l) }()
	// As Dovecot does.
	say := func(kind, box, text string) string {
		t.Helper()
		c, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		_, _ = io.WriteString(c, "VERSION\tscript\t4\t0\nenv_USER="+box+"\nenv_HOST=vm\n-\n"+kind+"\n"+box+"\n\n"+text)
		_ = c.(*net.UnixConn).CloseWrite() //nolint:forcetypeassert // it is one
		b, err := io.ReadAll(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	mail, err := post.UserID(100000)
	if err != nil {
		t.Fatal(err)
	}
	uid.Store(mail)
	if got := say("spam", "anna@shop.example", "Subject: x\r\n\r\nhi\r\n"); got != "+\n" {
		t.Error(got)
	}
	if q, text := r.last(); q == nil || q.URL.Path != "/learnspam" || text != "Subject: x\r\n\r\nhi\r\n" {
		t.Errorf("Rspamd is asked %v %q", q, text)
	}
	if got := say("good", "anna@shop.example", "again"); got != "+\n" {
		t.Error(got)
	}
	if q, _ := r.last(); q.URL.Path != "/learnham" {
		t.Errorf("a good one is learned by %s", q.URL.Path)
	}
	asked := r.count()
	refused := func(what, kind, box, text, answer, why string) {
		t.Helper()
		if got := say(kind, box, text); got != answer || !strings.Contains(said.String(), why) || r.count() != asked {
			t.Errorf("%s: %q, and %s", what, got, said)
		}
	}
	refused("a third one", "spam", "anna@shop.example", "third", "+\n", "is enough")
	refused("another project's mailbox", "spam", "bert@blog.example", "x", "+\n", "not the mailbox of")
	refused("one that is not there", "spam", "nobody@shop.example", "x", "+\n", "not the mailbox of")
	refused("neither spam nor good", "both", "anna@shop.example", "x", "-\n", "it is spam or good")
	refused("nothing", "spam", "o'neil@shop.example", "", "+\n", "or empty")
	refused("too much", "spam", strings.Repeat("x", maxHead), "", "-\n", "says too much")
	uid.Store(100000)
	refused("the project's own user", "spam", "o'neil@shop.example", "x", "+\n", "not the mailbox of")
	r.stop()
	uid.Store(mail)
	if got := say("spam", "o'neil@shop.example", "x"); got != "-\n" {
		t.Errorf("without Rspamd: %q", got)
	}
}

// lastLine keeps the last line of a log.
type lastLine struct {
	mu   sync.Mutex
	text string
}

func (l *lastLine) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text = string(b)
	return len(b), nil
}

func (l *lastLine) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text
}
