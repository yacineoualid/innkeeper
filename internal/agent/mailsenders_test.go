// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

type fakeQueue struct {
	list                   []waiting
	sent                   map[string]string
	held, released, thrown []string
	tried                  []string
	leaving                []string // before they can be held back
	fail                   error
	asked                  int
}

func (q *fakeQueue) List(context.Context) ([]waiting, error) { return q.list, q.fail }

func (q *fakeQueue) Sent(context.Context) (map[string]string, error) { q.asked++; return q.sent, nil }

func (q *fakeQueue) Hold(_ context.Context, ids []string) error {
	q.held = append(q.held, ids...)
	q.list = slices.DeleteFunc(q.list, func(w waiting) bool { return slices.Contains(q.leaving, w.ID) })
	for i, w := range q.list {
		if slices.Contains(ids, w.ID) {
			q.list[i].Name = "hold"
		}
	}
	return nil
}

func (q *fakeQueue) Release(_ context.Context, ids []string) error {
	q.released = append(q.released, ids...)
	return nil
}

func (q *fakeQueue) Delete(_ context.Context, ids []string) error {
	q.thrown = append(q.thrown, ids...)
	return nil
}

func (q *fakeQueue) Try(_ context.Context, ids []string) error {
	q.tried = append(q.tried, ids...)
	return nil
}

func testSenders(t *testing.T) (*senders, *fakeQueue, *time.Time) {
	t.Helper()
	clock := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	q := &fakeQueue{}
	s := newSenders(filepath.Join(t.TempDir(), stopsFile))
	s.now, s.log, s.queue = func() time.Time { return clock }, slog.New(slog.DiscardHandler), q
	s.whose = whoseInTests
	return s, q, &clock
}

func whoseInTests(sender string) (string, string) {
	return map[string]string{"shop": "shop", "anna@example.com": "shop", "bert@example.com": "shop"}[sender], map[string]string{"anna@example.com": "b1", "bert@example.com": "b2"}[sender]
}

func out(id, box, project, client string, score int) string {
	return fmt.Sprintf(`{"time":"x","level":"INFO","msg":"a message goes out","message":%q,"mailbox":%q,"project":%q,"recipients":1,"elsewhere":1,"signed":"","turned":false,"client":%q,"score":%d,"signs":"BAYES_SPAM"}`, id, box, project, client, score)
}

func answered(id, to, dsn, status, text string) string {
	return fmt.Sprintf("%s: to=<%s>, relay=mx.far.example[192.0.2.1]:25, delay=0.2, delays=0.01/0/0.1/0.1, dsn=%s, status=%s (%s)", id, to, dsn, status, text)
}

const noUser = "host mx.far.example[192.0.2.1] said: 550 5.1.1 <x@far.example>: No such user (in reply to RCPT TO command)"

func TestStopsWhoWritesToNobody(t *testing.T) {
	s, _, clock := testSenders(t)
	// Of 100 recipients, 29 are not there. That is less than it takes.
	for i := range 100 {
		id := fmt.Sprintf("A%d", i)
		s.read(out(id, "", "shop", "127.0.0.1", 0))
		if i < 29 {
			s.read(answered(id, fmt.Sprintf("n%d@far.example", i), "5.1.1", "bounced", noUser))
		} else {
			s.read(answered(id, "x@far.example", "2.0.0", "sent", "250 2.0.0 Ok"))
		}
	}
	// What is refused for another reason, or in here, is not held against it.
	for range 50 {
		s.read(answered("A1", "x@far.example", "5.7.1", "bounced", "host mx.far.example[192.0.2.1] said: 550 5.7.1 Blocked using a list"))
		s.read("A1: to=<x@example.com>, relay=host1.example.net[private/innkeeper-lmtp], delay=0.2, delays=0.01/0/0.1/0.1, dsn=5.1.1, status=bounced (nobody)")
		s.read(answered("ZZZ", "x@far.example", "5.1.1", "bounced", noUser)) // nobody knows from whom
	}
	if l := s.stopped(nil); len(l) != 0 {
		t.Fatalf("stopped too early: %v", l)
	}
	for i := range 20 {
		s.read(answered("A1", fmt.Sprintf("m%d@far.example", i), "5.1.1", "bounced", noUser))
	}
	l := s.stopped(nil)
	if len(l) != 1 || l[0].GetSender() != "shop" || l[0].GetAccount() != "shop" || l[0].GetMailboxId() != "" || l[0].GetReason() != agentv1.MailStopReason_MAIL_STOP_REASON_NOBODY_THERE ||
		l[0].GetRefused() != 36 || l[0].GetRecipients() != 107 || len(l[0].GetExamples()) != 5 || !strings.HasPrefix(l[0].GetExamples()[4], "m6@far.example: host mx.far.example[192.0.2.1] said: 550") {
		t.Fatalf("stopped %v", l)
	}
	// The node knows it after a start as well.
	again := newSenders(s.file)
	again.whose = whoseInTests
	if l2 := again.stopped(nil); len(l2) != 1 || l2[0].GetId() != l[0].GetId() || !l2[0].GetAt().AsTime().Equal(*clock) {
		t.Errorf("after a start: %v", l2)
	}
	// One whose project is gone is forgotten.
	again.whose = func(string) (string, string) { return "", "" }
	if l2 := again.stopped(nil); len(l2) != 0 {
		t.Errorf("without the project: %v", l2)
	}
}

func TestStopsWithinAnHour(t *testing.T) {
	s, _, clock := testSenders(t)
	for i := range 60 {
		s.read(out(fmt.Sprintf("A%d", i), "", "shop", "", 0))
		s.read(answered(fmt.Sprintf("A%d", i), "n@far.example", "5.1.1", "bounced", noUser))
		*clock = clock.Add(3 * time.Minute)
	}
	if l := s.stopped(nil); len(l) != 0 {
		t.Errorf("20 an hour are too many: %v", l)
	}
}

func TestStopsWhoSendsSpam(t *testing.T) {
	s, _, _ := testSenders(t)
	for i := range 20 {
		s.read(out(fmt.Sprintf("A%d", i), "anna@example.com", "", "203.0.113.5", 0))
		s.read(out(fmt.Sprintf("B%d", i), "anna@example.com", "", "203.0.113.5", 7))
		s.read(out(fmt.Sprintf("C%d", i), "bert@example.com", "", "203.0.113.5", 0))
		s.read(out(fmt.Sprintf("D%d", i), "bert@example.com", "", "203.0.113.5", 0))
		s.read(out(fmt.Sprintf("E%d", i), "bert@example.com", "", "203.0.113.5", 7))
		// A form that robots fill in, for the project's own mailbox.
		s.read(strings.Replace(out(fmt.Sprintf("F%d", i), "", "shop", "", 9), `"elsewhere":1`, `"elsewhere":0`, 1))
	}
	l := s.stopped(nil)
	if len(l) != 1 || l[0].GetSender() != "anna@example.com" || l[0].GetMailboxId() != "b1" || l[0].GetReason() != agentv1.MailStopReason_MAIL_STOP_REASON_SPAM || l[0].GetSpam() != 20 || l[0].GetMessages() != 40 || l[0].GetExamples()[0] != "7: BAYES_SPAM" {
		t.Errorf("stopped %v", l)
	}
}

func TestStopsWhoseOthersKnowThePassword(t *testing.T) {
	s, _, _ := testSenders(t)
	for i := range 21 {
		s.read(out(fmt.Sprintf("A%d", i), "anna@example.com", "", fmt.Sprintf("203.0.%d.5", i%20), 0))
		s.read(out(fmt.Sprintf("B%d", i), "", "shop", fmt.Sprintf("203.0.%d.5", i), 0))
	}
	if l := s.stopped(nil); len(l) != 0 {
		t.Errorf("20 networks are too many: %v", l)
	}
	s.read(out("A99", "anna@example.com", "", "2001:db8:1:2::5", 0))
	l := s.stopped(nil)
	if len(l) != 1 || l[0].GetReason() != agentv1.MailStopReason_MAIL_STOP_REASON_NETWORKS || l[0].GetNetworks() != 21 || len(l[0].GetExamples()) != 5 {
		t.Errorf("stopped %v", l)
	}
}

func TestHoldsBackAndLetsGo(t *testing.T) {
	s, q, _ := testSenders(t)
	news := 0
	stop := func(id string) *agentv1.MailStop {
		return &agentv1.MailStop{Id: id, Sender: "anna@example.com", Account: "shop", MailboxId: "b1"}
	}
	s.changed = func() { news++ }
	q.list = []waiting{{ID: "A1", Name: "deferred"}, {ID: "A2", Name: "active"}, {ID: "A3", Name: "deferred"}, {ID: "A4", Name: "hold"}}
	if err := s.once(bg); err != nil || q.asked != 0 {
		t.Errorf("nobody is stopped: %v", err)
	}
	s.letters["A1"], s.letters["A3"] = "anna@example.com", "shop"
	q.sent = map[string]string{"A2": "anna@example.com", "A9": "anna@example.com"} // A4 is from elsewhere
	s.stops["anna@example.com"] = stop("s1")
	if err := s.once(bg); err != nil || strings.Join(q.held, " ") != "A1 A2" || news != 1 || s.stopped(nil)[0].GetHeld() != 2 {
		t.Errorf("held %q, told %d times, %v", q.held, news, err)
	}
	if err := s.once(bg); err != nil || news != 1 {
		t.Errorf("the same is told again: %v", err)
	}
	q.fail = errors.New("no Postfix")
	if err := s.once(bg); err == nil {
		t.Error("nobody says that the queue cannot be read")
	}
	q.fail = nil

	// Another stop's end changes nothing.
	s.stopped([]*agentv1.MailLetGo{{StopId: "s0"}})
	if err := s.once(bg); err != nil || len(s.stopped(nil)) != 1 {
		t.Errorf("let go by another stop's end: %v", err)
	}
	if l := s.stopped([]*agentv1.MailLetGo{{StopId: "s1"}}); len(l) != 1 {
		t.Error("it can send before its mail is dealt with")
	}
	if err := s.once(bg); err != nil || len(s.stopped(nil)) != 0 || strings.Join(q.thrown, " ") != "A1 A2" || len(q.released) != 0 || news != 2 {
		t.Errorf("let go: %v, thrown away %q, sent %q, told %d times", err, q.thrown, q.released, news)
	}

	s.stops["anna@example.com"] = stop("s2")
	s.stopped([]*agentv1.MailLetGo{{StopId: "s1"}, {StopId: "s2", SendHeld: true}})
	if err := s.once(bg); err != nil || len(s.stopped(nil)) != 0 || strings.Join(q.released, " ") != "A1 A2" {
		t.Errorf("let go with what was held back: %v, sent %q", err, q.released)
	}
}

func TestCountsWhatIsHeldBack(t *testing.T) {
	s, q, _ := testSenders(t)
	news := 0
	s.changed = func() { news++ }
	q.list = []waiting{{ID: "A1", Name: "hold"}, {ID: "A2", Name: "active"}, {ID: "A3", Name: "deferred"}, {ID: "A4", Name: "hold"}}
	q.leaving = []string{"A2"}
	s.letters["A1"], s.letters["A2"], s.letters["A3"], s.letters["A4"] = "shop", "shop", "shop", "anna@example.com"
	s.stops["shop"] = &agentv1.MailStop{Id: "s1", Sender: "shop", Account: "shop"}
	if err := s.once(bg); err != nil || strings.Join(q.held, " ") != "A2 A3" || news != 1 {
		t.Errorf("held %q, told %d times, %v", q.held, news, err)
	}
	if n := s.stopped(nil)[0].GetHeld(); n != 2 {
		t.Errorf("%d messages are said to be held back, want 2: one had left", n)
	}
}

func TestWaited(t *testing.T) {
	s, _, _ := testSenders(t)
	s.read(`{"msg":"a sender has to wait","sender":"anna@example.com","mailbox":"anna@example.com","project":"","most":100}`)
	s.read(`{"msg":"a sender has to wait","sender":"shop","mailbox":"","project":"shop","most":100}`)
	s.read(`{"msg":"a sender has to wait","sender":"old","mailbox":"","project":"old","most":100}`)
	if w := s.takeWaited(); len(w) != 1 || w["shop"] != 2 || len(s.takeWaited()) != 0 {
		t.Errorf("%v had to wait", w)
	}
}

func TestNobodyThere(t *testing.T) {
	for _, tc := range []struct {
		dsn, text string
		want      bool
	}{
		{"5.1.1", "anything", true},
		{"5.1.10", "RecipientNotFound", true},
		{"5.4.4", "Host or domain name not found. Name service error for name=far.example type=A: Host not found", true},
		{"5.0.0", "host x said: 550 Unknown user", true},
		{"5.0.0", "host x said: 550 Requested action not taken: mailbox unavailable", true},
		{"5.5.0", "host x said: 550 This account does not exist here", true},
		{"5.1.8", "Sender address rejected", false},
		{"5.7.1", "Recipient address rejected: user unknown", false},
		{"5.0.0", "host x said: 550 mailbox unavailable: your address is on a blocklist", false},
		{"5.3.4", "message too large", false},
	} {
		if got := nobodyThere(tc.dsn, tc.text); got != tc.want {
			t.Errorf("%s %s: %t", tc.dsn, tc.text, got)
		}
	}
}

func TestReadQueue(t *testing.T) {
	list, err := readQueue(`{"queue_name": "deferred", "queue_id": "4A1B2C", "arrival_time": 1798250000, "message_size": 500, "forced_expire": false, "sender": "a@example.com", "recipients": [{"address": "x@far.example", "delay_reason": "connect to mx: Connection timed out"}]}
{"queue_name": "hold", "queue_id": "4A1B2D", "arrival_time": 1798250000, "message_size": 500, "forced_expire": false, "sender": "", "recipients": [{"address": "y@far.example"}]}
`)
	if err != nil || len(list) != 2 || list[0].ID != "4A1B2C" || list[0].Name != "deferred" || list[0].Arrived != 1798250000 || list[0].Size != 500 || list[0].Sender != "a@example.com" || list[0].Recipients[0].Why != "connect to mx: Connection timed out" || list[1].Name != "hold" {
		t.Errorf("%+v, %v", list, err)
	}
	if list, err := readQueue(""); err != nil || len(list) != 0 {
		t.Errorf("an empty one: %v, %v", list, err)
	}
	if _, err := readQueue("postqueue: fatal"); err == nil {
		t.Error("nonsense is read")
	}
}
