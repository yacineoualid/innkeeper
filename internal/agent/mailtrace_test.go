// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

// mailLog is what Postfix 3.8, Dovecot 2.3 and ik-mail wrote on a server.
const mailLog = `NOQUEUE: reject: RCPT from far.iktest[198.18.53.80]: 451 4.3.0 <anna@moved.iktest>: Recipient address rejected: The mail of this domain is on its way here: please come again; from=<x@far.iktest> to=<anna@moved.iktest> proto=ESMTP helo=<far.iktest>
F2F7F2909: client=localhost[127.0.0.1]
F2F7F2909: message-id=<20261226030113.F2F7F2909@host1.example.com>
{"time":"2026-12-26T03:01:13.99885281Z","level":"INFO","msg":"a message goes out","message":"F2F7F2909","mailbox":"","project":"e2esite","recipients":1,"signed":"moved.iktest","turned":false,"score":3,"signs":"MIME_UNKNOWN"}
F2F7F2909: from=<shop@moved.iktest>, size=366, nrcpt=1 (queue active)
F2F7F2909: to=<olga@far.iktest>, relay=none, delay=0.04, delays=0/0/0.04/0, dsn=4.4.1, status=deferred (connect to far.iktest[172.66.147.243]:25: Connection refused)
F2F7F2909: from=<shop@moved.iktest>, size=366, nrcpt=1 (queue active)
F2F7F2909: to=<olga@far.iktest>, relay=mail.far.iktest[198.18.53.55]:25, delay=0.05, delays=0.02/0.03/0/0, dsn=2.0.0, status=sent (250 2.0.0 Taken)
F2F7F2909: removed
NOQUEUE: milter-reject: MAIL from blog.innkeeper.test[192.0.2.10]: 553 5.7.1 anna@moved.iktest may not send as other@moved.iktest; from=<other@moved.iktest> proto=ESMTP helo=<[127.0.0.1]> sasl_username=<anna@moved.iktest>
{"time":"x","level":"INFO","msg":"a message goes out","message":"949592D52","mailbox":"anna@moved.iktest","project":"","recipients":2,"signed":"moved.iktest","turned":false,"score":-1}
949592D52: from=<anna@moved.iktest>, size=363, nrcpt=2 (queue active)
949592D52: to=<olga@far.iktest>, relay=mail.far.iktest[198.18.53.55]:25, delay=0.04, delays=0.01/0.03/0/0, dsn=2.0.0, status=sent (250 2.0.0 Taken)
949592D52: to=<nobody@far.iktest>, relay=mail.far.iktest[198.18.53.55]:25, delay=0.04, delays=0.01/0.03/0/0, dsn=5.1.1, status=bounced (host mail.far.iktest[198.18.53.55] said: 550 5.1.1 There is nobody of this name (in reply to RCPT TO command))
962B12D6A: client=far.iktest[198.18.53.80]
{"time":"x","level":"INFO","msg":"a message comes in","message":"962B12D6A","from":"x@far.iktest","client":"198.18.53.80","score":9,"signs":"BAYES_SPAM","verified":true}
962B12D6A: from=<x@far.iktest>, size=406, nrcpt=2 (queue active)
lmtp(anna@moved.iktest)<19607><CEH1KQIuL2uXTAAAg+zDdQ>: sieve: msgid=<20261226030122.962B12D6A@host1.example.com>: fileinto action: stored mail into mailbox 'Junk'
962B12D6A: to=<anna@moved.iktest>, orig_to=<info@moved.iktest>, relay=host1.example.com[private/innkeeper-lmtp], delay=0.1, delays=0.08/0.01/0.01/0, dsn=2.0.0, status=sent (250 2.0.0 <anna@moved.iktest> CEH1KQIuL2uXTAAAg+zDdQ Saved)
193532E2B: client=localhost[127.0.0.1]
193532E2B: milter-discard: END-OF-MESSAGE from localhost[127.0.0.1]: milter triggers DISCARD action; from=<SRS0=o388oifcul=ad=far.iktest=x@host1.example.com> to=<olga@far.iktest> proto=ESMTP helo=<host1.example.com>
962B12D6A: to=<olga@far.iktest>, orig_to=<info@moved.iktest>, relay=127.0.0.1[127.0.0.1]:10027, delay=0.03, delays=0.01/0.01/0.01/0.01, dsn=2.0.0, status=sent (250 2.0.0 Ok: queued as 193532E2B)
86F962E03: milter-reject: END-OF-MESSAGE from far.iktest[198.18.53.80]: 5.7.1 This message looks like spam, and was not delivered (15); from=<x@far.iktest> to=<anna@moved.iktest> proto=ESMTP helo=<far.iktest>
BB10D2D77: client=far.iktest[198.18.53.80]
lmtp(anna@moved.iktest)<19607><gGwILgIuL2uXTAAAg+zDdQ>: sieve: msgid=<20261226030122.BB10D2D77@host1.example.com>: stored mail into mailbox 'INBOX'
BB10D2D77: from=<x@far.iktest>, size=416, nrcpt=1 (queue active)
BB10D2D77: to=<anna+shop@moved.iktest>, relay=host1.example.com[private/innkeeper-lmtp], delay=0.01, delays=0.01/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 <anna+shop@moved.iktest> gGwILgIuL2uXTAAAg+zDdQ Saved)
CC10D2D77: from=<x@far.iktest>, size=416, nrcpt=1 (queue active)
CC10D2D77: to=<bert@other.iktest>, relay=host1.example.com[private/innkeeper-lmtp], delay=0.01, delays=0.01/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 <bert@other.iktest> xGwILgIuL2uXTAAAg+zDdQ Saved)
{"time":"x","level":"INFO","msg":"a message goes out","message":"DD10D2D77","mailbox":"","project":"other","recipients":1}
DD10D2D77: from=<other@other.iktest>, size=416, nrcpt=1 (queue active)
DD10D2D77: to=<olga@far.iktest>, relay=mail.far.iktest[198.18.53.55]:25, delay=0.05, delays=0.02/0.03/0/0, dsn=2.0.0, status=sent (250 2.0.0 Taken)
warning: connect to Milter service unix:innkeeper/filter: No such file or directory
connect from far.iktest[198.18.53.80]
{"time":"x","level":"INFO","msg":"a message goes out","message":"EE10D2D77","mailbox":"","project":"e2esite","recipients":1}
EE10D2D77: from=<e2esite@moved.iktest>, size=416, nrcpt=1 (queue active)
{"time":"x","level":"INFO","msg":"a stopped sender wants to send","sender":"e2esite","project":"e2esite","mailbox":"","from":"shop@moved.iktest","to":"anna@moved.iktest","said":"554 5.7.1 e2esite cannot send mail for now"}
NOQUEUE: milter-reject: RCPT from localhost[127.0.0.1]: 554 5.7.1 e2esite cannot send mail for now; from=<shop@moved.iktest> to=<anna@moved.iktest> proto=ESMTP helo=<localhost>
48A642D63: client=blog.innkeeper.test[192.0.2.10], sasl_method=PLAIN, sasl_username=anna@moved.iktest
48A642D63: milter-reject: END-OF-MESSAGE from blog.innkeeper.test[192.0.2.10]: 5.7.1 anna@moved.iktest may not send as boss@far.iktest; from=<anna@moved.iktest> to=<olga@far.iktest> proto=ESMTP helo=<[127.0.0.1]>
NOQUEUE: reject: RCPT from localhost[127.0.0.1]: 550 5.1.1 <gone@moved.iktest>: Recipient address rejected: User unknown in virtual mailbox table; from=<e2esite@moved.iktest> to=<gone@moved.iktest> proto=ESMTP helo=<localhost>`

func trace(lines string) *tracer {
	t, at := newTracer(), time.Unix(1798250000, 0)
	for l := range strings.Lines(lines) {
		t.line(at, strings.TrimSuffix(l, "\n"))
		at = at.Add(time.Second)
	}
	return t
}

func written(list []*agentv1.MailMessage) []string {
	var out []string
	for _, m := range list {
		way := "in"
		if m.GetOut() {
			way = "out"
		}
		line := fmt.Sprintf("%s %s %s>%s %s", m.GetId(), way, m.GetFrom(), m.GetTo(), strings.TrimPrefix(m.GetState().String(), "MAIL_MESSAGE_STATE_"))
		if m.GetBy() != "" {
			line += " by " + m.GetBy()
		}
		if m.Score != nil {
			line += fmt.Sprint(" ", m.GetScore(), " ", m.GetSigns())
		}
		out = append(out, line+": "+m.GetSaid())
	}
	return out
}

func TestTrace(t *testing.T) {
	list, more := trace(mailLog).list(about{account: "e2esite", domains: []string{"moved.iktest"}}, 100)
	want := []string{
		" in e2esite@moved.iktest>gone@moved.iktest REFUSED: 550 5.1.1 <gone@moved.iktest>: Recipient address rejected: User unknown in virtual mailbox table",
		"48A642D63 out anna@moved.iktest>olga@far.iktest REFUSED: 5.7.1 anna@moved.iktest may not send as boss@far.iktest",
		" out shop@moved.iktest>anna@moved.iktest REFUSED: 554 5.7.1 e2esite cannot send mail for now",
		"EE10D2D77 out e2esite@moved.iktest> WAITING: ",
		"BB10D2D77 in x@far.iktest>anna+shop@moved.iktest ARRIVED: ",
		"86F962E03 in x@far.iktest>anna@moved.iktest REFUSED: 5.7.1 This message looks like spam, and was not delivered (15)",
		"962B12D6A in x@far.iktest>anna@moved.iktest JUNK by info@moved.iktest 9 BAYES_SPAM: ",
		"962B12D6A in x@far.iktest>olga@far.iktest NOT_PASSED_ON by info@moved.iktest 9 BAYES_SPAM: ",
		"949592D52 out anna@moved.iktest>olga@far.iktest ARRIVED: 250 2.0.0 Taken",
		"949592D52 out anna@moved.iktest>nobody@far.iktest REFUSED: host mail.far.iktest[198.18.53.55] said: 550 5.1.1 There is nobody of this name (in reply to RCPT TO command)",
		" out other@moved.iktest> REFUSED: 553 5.7.1 anna@moved.iktest may not send as other@moved.iktest",
		"F2F7F2909 out shop@moved.iktest>olga@far.iktest ARRIVED 3 MIME_UNKNOWN: 250 2.0.0 Taken",
		" in x@far.iktest>anna@moved.iktest REFUSED: 451 4.3.0 <anna@moved.iktest>: Recipient address rejected: The mail of this domain is on its way here: please come again",
	}
	if got := written(list); more || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("more %t\n%s\nwant\n%s", more, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if at := list[0].GetAt().AsTime().Unix(); at < 1798250030 {
		t.Errorf("the newest is from %d", at)
	}
	if list, more := trace(mailLog).list(about{account: "e2esite", domains: []string{"moved.iktest"}}, 2); len(list) != 2 || !more {
		t.Errorf("two of them: %d, more %t", len(list), more)
	}
	if list, _ := trace(mailLog).list(about{account: "e2esite", domains: []string{"moved.iktest"}, search: "INFO@"}, 100); len(list) != 2 {
		t.Errorf("by info@: %q", written(list))
	}
	if list, _ := trace(mailLog).list(about{account: "empty"}, 100); len(list) != 0 {
		t.Errorf("another project sees %q", written(list))
	}
}

func TestAnswersForMail(t *testing.T) {
	q := &fakeQueue{list: []waiting{{ID: "B2", Name: "hold", Arrived: 20, Sender: "a@example.com"}, {ID: "A1", Name: "deferred", Arrived: 10, Size: 7}}}
	q.list[1].Recipients = append(q.list[1].Recipients, struct {
		Address string `json:"address"`
		Why     string `json:"delay_reason"`
	}{"x@far.example", "Connection timed out"})
	since := time.Time{}
	m := &mail{queue: q, reading: make(chan struct{}, 1), readJournal: func(_ context.Context, at time.Time, line func(time.Time, string)) error {
		since = at
		for l := range strings.Lines(mailLog) {
			line(at, strings.TrimSuffix(l, "\n"))
		}
		return nil
	}}
	m.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind != "mail_domain" {
			return nil
		}
		gone := mailDomainObj("d2", "gone.iktest", "e2esite")
		gone.Deleted = true
		return []*agentv1.DesiredObject{mailDomainObj("d1", "moved.iktest", "e2esite"), gone}
	})
	ask := func(req *agentv1.AgentRequest) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := m.answer(bg, req)
		if !ok {
			t.Fatal("it does not answer")
		}
		return resp
	}
	at := time.Unix(1798250000, 0)
	list := func(account string) *agentv1.AgentResponse {
		return ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListMessages{ListMessages: &agentv1.ListMessagesRequest{Account: account, Since: timestamppb.New(at)}}})
	}
	if l := list("e2esite").GetListMessages().GetMessages(); len(l) != 13 || !since.Equal(at) {
		t.Errorf("%d messages since %v", len(l), since)
	}
	if e := list("").GetError(); e == nil {
		t.Error("nobody's messages are listed")
	}
	m.readJournal = func(context.Context, time.Time, func(time.Time, string)) error { return errors.New("no journal") }
	if e := list("e2esite").GetError(); !strings.Contains(e.GetMessage(), "no journal") {
		t.Errorf("without a journal: %v", e)
	}

	l := ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListMailQueue{ListMailQueue: &agentv1.ListMailQueueRequest{}}}).GetListMailQueue()
	if l.GetCount() != 2 || l.GetMessages()[0].GetId() != "A1" || l.GetMessages()[0].GetTo()[0] != "x@far.example" || l.GetMessages()[0].GetWhy() != "Connection timed out" || l.GetMessages()[0].GetHeld() || !l.GetMessages()[1].GetHeld() {
		t.Errorf("the queue: %v", l)
	}
	change := func(c *agentv1.ChangeMailQueueRequest) *agentv1.AgentError {
		return ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ChangeMailQueue{ChangeMailQueue: c}}).GetError()
	}
	if e := change(&agentv1.ChangeMailQueueRequest{Ids: []string{"A1"}, TryNow: true}); e != nil || strings.Join(q.tried, " ") != "A1" {
		t.Errorf("tried %q: %v", q.tried, e)
	}
	if e := change(&agentv1.ChangeMailQueueRequest{Ids: []string{"A1", "B2"}, Delete: true}); e != nil || strings.Join(q.thrown, " ") != "A1 B2" {
		t.Errorf("deleted %q: %v", q.thrown, e)
	}
	if e := change(&agentv1.ChangeMailQueueRequest{Ids: []string{"A1"}, Delete: true, TryNow: true}); e == nil {
		t.Error("both at once")
	}
	if _, ok := m.answer(bg, &agentv1.AgentRequest{}); ok {
		t.Error("it answers what it does not know")
	}
}
