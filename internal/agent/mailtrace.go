// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// What became of a message is read from the journal when somebody asks (ADR-0038,
// decision 15): Postfix's, Dovecot's and ik-mail's lines about it are put together.
// Nothing is stored besides.

const (
	// maxMessages is how many are listed.
	maxMessages = 500
	// maxSaid is how long the words of a server are that are shown.
	maxSaid = 500
)

// traced is a message in Postfix's queue.
type traced struct {
	id, from string
	at       time.Time
	// own is what ik-mail said when it saw it.
	own ownMessage
	// user is who signed in to send it.
	user string
	to   []*result
}

// result is what became of it for a recipient.
type result struct {
	at           time.Time
	to, by, said string
	state        agentv1.MailMessageState
	// next is the ID under which it went on within this server, and session the one
	// of its way into a mailbox.
	next, session string
}

const (
	arrivedThere = agentv1.MailMessageState_MAIL_MESSAGE_STATE_ARRIVED
	inJunk       = agentv1.MailMessageState_MAIL_MESSAGE_STATE_JUNK
	stillWaits   = agentv1.MailMessageState_MAIL_MESSAGE_STATE_WAITING
	wasRefused   = agentv1.MailMessageState_MAIL_MESSAGE_STATE_REFUSED
	notPassedOn  = agentv1.MailMessageState_MAIL_MESSAGE_STATE_NOT_PASSED_ON
)

var (
	lineClient = regexp.MustCompile(`^(\w+): client=.*, sasl_username=(\S+)$`)
	lineFrom   = regexp.MustCompile(`^(\w+): from=<([^>]*)>, size=\d+`)
	lineTo     = regexp.MustCompile(`^(\w+): to=<([^>]*)>,(?: orig_to=<([^>]*)>,)? relay=([^,]+),.* status=(\w+) \((.*)\)$`)
	linePassed = regexp.MustCompile(`^250 2\.0\.0 Ok: queued as (\w+)$`)
	lineBox    = regexp.MustCompile(`^250 2\.0\.0 <[^>]*> (\S+) Saved$`)
	// What was not taken: with an ID once all of it had come, and without one before.
	lineRefused = regexp.MustCompile(`^(\w+): (milter-)?(reject|discard): (\S+) from \S+?\[([0-9A-Fa-f:.]+)\]: (.*?); from=<([^>]*)>(?: to=<([^>]*)>)? proto=\S+(?: helo=<[^>]*>)?(?: sasl_username=<([^>]*)>)?`)
	lineStored  = regexp.MustCompile(`^lmtp\(([^)]*)\)<\d+><([^>]*)>: sieve: .* stored mail into mailbox '(.*)'$`)
)

// tracer puts the lines of a mail server together.
type tracer struct {
	messages map[string]*traced
	order    []*traced
	// folders are where messages went, by the session of their way there.
	folders map[string]string
}

func newTracer() *tracer {
	return &tracer{messages: map[string]*traced{}, folders: map[string]string{}}
}

func (t *tracer) message(id string, at time.Time) *traced {
	m := t.messages[id]
	if m == nil {
		m = &traced{id: id, at: at}
		t.messages[id] = m
		t.order = append(t.order, m)
	}
	return m
}

// of returns what became of a message for a recipient so far, to be changed: later
// lines count.
func (m *traced) of(to, by string) *result {
	for _, r := range m.to {
		if strings.EqualFold(r.to, to) && strings.EqualFold(r.by, by) {
			return r
		}
	}
	r := &result{to: to, by: by}
	m.to = append(m.to, r)
	return r
}

// line reads a line of any of the three. Those that say nothing of a message are left
// out.
func (t *tracer) line(at time.Time, text string) {
	if o, ok := readOwn(text); ok {
		if o.Said != "" && o.Project != "" {
			m := &traced{at: at, from: o.From, own: ownMessage{Msg: goesOut, Project: o.Project}}
			m.to = []*result{{at: at, to: o.To, said: o.Said, state: wasRefused}}
			t.order = append(t.order, m)
		} else if o.Message != "" {
			t.message(o.Message, at).own = o
		}
		return
	}
	if f := lineStored.FindStringSubmatch(text); f != nil {
		t.folders[f[2]] = f[3]
		return
	}
	if f := lineTo.FindStringSubmatch(text); f != nil {
		m := t.message(f[1], at)
		r := m.of(f[2], f[3])
		r.at, r.said, r.next, r.session = at, f[6], "", ""
		switch f[5] {
		case "sent":
			r.state = arrivedThere
			if p := linePassed.FindStringSubmatch(f[6]); p != nil && strings.HasPrefix(f[4], "127.0.0.1[") {
				r.next = p[1]
			} else if b := lineBox.FindStringSubmatch(f[6]); b != nil {
				r.session = b[1]
			}
		case "bounced", "expired", "undeliverable":
			r.state = wasRefused
		default:
			r.state = stillWaits
		}
		return
	}
	if f := lineFrom.FindStringSubmatch(text); f != nil {
		t.message(f[1], at).from = f[2]
		return
	}
	if f := lineClient.FindStringSubmatch(text); f != nil {
		t.message(f[1], at).user = strings.ToLower(f[2])
		return
	}
	if f := lineRefused.FindStringSubmatch(text); f != nil && (f[8] != "" || f[9] != "") {
		m := &traced{at: at}
		if f[1] == "NOQUEUE" {
			t.order = append(t.order, m)
		} else {
			m = t.message(f[1], at)
		}
		m.from = cmp.Or(f[7], m.from)
		if user := cmp.Or(strings.ToLower(f[9]), m.user); user != "" {
			m.own.Msg, m.own.Mailbox = goesOut, user
		} else if ip, err := netip.ParseAddr(f[5]); f[2] != "" && f[3] == "reject" && err == nil && ip.IsLoopback() {
			return // a program's: ik-mail says whose
		}
		r := m.of(f[8], "")
		r.at, r.said, r.state = at, f[6], wasRefused
		if f[3] == "discard" {
			r.state, r.said = notPassedOn, ""
		}
	}
}

// about says which messages somebody may see: those of a project's senders, and those
// from and to its domains.
type about struct {
	account string
	domains []string
	search  string
}

func (a about) here(address string) bool {
	_, domain, ok := strings.Cut(strings.ToLower(address), "@")
	return ok && slices.Contains(a.domains, domain)
}

// list returns the messages, the newest first, each once for each recipient.
func (t *tracer) list(a about, most int) (out []*agentv1.MailMessage, more bool) {
	search := strings.ToLower(strings.TrimSpace(a.search))
	for _, m := range slices.Backward(t.order) {
		if m.own.Msg == "" && len(m.to) == 0 {
			continue // cut off at the beginning of what was read
		}
		sent := m.own.Msg == goesOut && (m.own.Project == a.account || a.here(m.own.Mailbox))
		if len(m.to) == 0 && sent {
			m.to = []*result{{at: m.at, state: stillWaits}}
		}
		for _, r := range m.to {
			if !sent && !a.here(r.to) && !a.here(r.by) {
				continue
			}
			one := &agentv1.MailMessage{Id: m.id, At: timestamppb.New(m.at), Out: sent, From: m.from, To: r.to, State: r.state, Said: r.said, By: r.by}
			if m.own.Signs != "" || m.own.Score > 0 {
				score := int32(min(max(m.own.Score, 0), 999)) //nolint:gosec // capped
				one.Score, one.Signs = &score, m.own.Signs
			}
			if folder := t.folders[r.session]; r.session != "" {
				if one.Said = ""; folder == "Junk" {
					one.State = inJunk
				}
			}
			// What went on within this server: what became of it in the end.
			if next := t.messages[r.next]; r.next != "" && next != nil {
				one.State, one.Said = stillWaits, ""
				if len(next.to) > 0 {
					one.State, one.Said = next.to[len(next.to)-1].state, next.to[len(next.to)-1].said
				}
			}
			one.Said = shorten(one.Said, maxSaid)
			if search != "" && !strings.Contains(strings.ToLower(one.GetFrom()+" "+one.GetTo()+" "+one.GetBy()), search) {
				continue
			}
			if len(out) == most {
				return out, true
			}
			out = append(out, one)
		}
	}
	return out, false
}

func shorten(text string, most int) string {
	if text = strings.ToValidUTF8(text, "?"); len(text) > most {
		text = strings.ToValidUTF8(text[:most], "") + "…"
	}
	return text
}

// readTimed calls line with each message of journalctl's JSON output and its time.
func readTimed(r io.Reader, line func(time.Time, string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxJournalLine)
	for sc.Scan() {
		var e struct {
			Message string `json:"MESSAGE"`
			At      string `json:"__REALTIME_TIMESTAMP"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if us, err := strconv.ParseInt(e.At, 10, 64); err == nil {
			line(time.UnixMicro(us), e.Message)
		}
	}
	return sc.Err()
}

// readMailJournal reads what the mail server said since some time.
func readMailJournal(ctx context.Context, since time.Time, line func(time.Time, string)) error {
	args := []string{"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE", "--since=@" + strconv.FormatInt(since.Unix(), 10)}
	for i, u := range append(mailserver.PostfixServices(), mailserver.DovecotService) {
		if i > 0 {
			args = append(args, "+")
		}
		args = append(args, "_SYSTEMD_UNIT="+u)
	}
	return readJournal(ctx, args, func(r io.Reader) error { return readTimed(r, line) })
}

// answer answers what the control plane asks of the mail server.
func (m *mail) answer(ctx context.Context, req *agentv1.AgentRequest) (*agentv1.AgentResponse, bool) {
	if m.fetches != nil {
		if resp, ok := m.fetches.answer(req); ok { //nolint:contextcheck // a fetch outlives the request
			return resp, true
		}
	}
	switch {
	case req.GetListMessages() != nil:
		return m.listMessages(ctx, req), true
	case req.GetListMailQueue() != nil:
		return m.listQueue(ctx, req), true
	case req.GetChangeMailQueue() != nil:
		return m.changeQueue(ctx, req), true
	case req.GetReadMailReports() != nil:
		return m.readReports(ctx, req), true
	case req.GetOpenMailbox() != nil:
		return m.openMailbox(ctx, req), true
	case req.GetCloseMailbox() != nil:
		return m.closeMailbox(ctx, req), true
	}
	return nil, false
}

func (m *mail) listMessages(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	q := req.GetListMessages()
	a := about{account: q.GetAccount(), search: q.GetSearch()}
	for _, o := range m.desired(post.DomainKind) {
		if d := o.GetMailDomain(); !o.GetDeleted() && d.GetAccount() == a.account {
			a.domains = append(a.domains, d.GetName())
		}
	}
	if a.account == "" {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "nobody says whose messages")
	}
	// It may be a good deal of work: for one after the other.
	select {
	case m.reading <- struct{}{}:
		defer func() { <-m.reading }()
	case <-ctx.Done():
		return requestError(req, agentv1.AgentError_CODE_BUSY, "somebody else is reading the mail server's logs")
	}
	t := newTracer()
	if err := m.readJournal(ctx, q.GetSince().AsTime(), t.line); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return requestError(req, agentv1.AgentError_CODE_FAILED, "there is too much to read: choose a shorter time")
		}
		return requestError(req, agentv1.AgentError_CODE_FAILED, "the mail server's logs cannot be read: "+err.Error())
	}
	out := &agentv1.ListMessagesResponse{}
	out.Messages, out.More = t.list(a, maxMessages)
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListMessages{ListMessages: out}}
}

func (m *mail) listQueue(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	list, err := m.queue.List(ctx)
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	slices.SortStableFunc(list, func(a, b waiting) int { return cmp.Compare(a.Arrived, b.Arrived) })
	out := &agentv1.ListMailQueueResponse{Count: uint32(len(list))} //nolint:gosec // a queue
	for _, w := range list[:min(len(list), maxMessages)] {
		q := &agentv1.QueuedMessage{Id: w.ID, At: timestamppb.New(time.Unix(w.Arrived, 0)), SizeBytes: w.Size, From: w.Sender, Held: w.Name == "hold"}
		for _, r := range w.Recipients[:min(len(w.Recipients), 20)] {
			q.To = append(q.To, r.Address)
			q.Why = cmp.Or(q.Why, shorten(r.Why, maxSaid))
		}
		out.Messages = append(out.Messages, q)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListMailQueue{ListMailQueue: out}}
}

func (m *mail) changeQueue(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	q := req.GetChangeMailQueue()
	var err error
	switch {
	case q.GetDelete() && !q.GetTryNow():
		err = m.queue.Delete(ctx, q.GetIds())
	case q.GetTryNow() && !q.GetDelete():
		err = m.queue.Try(ctx, q.GetIds())
	default:
		err = errors.New("nobody says what to do with the messages")
	}
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ChangeMailQueue{ChangeMailQueue: &agentv1.ChangeMailQueueResponse{}}}
}
