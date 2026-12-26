// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

// What makes a sender look like a spammer, within an hour (ADR-0038, decision 11).
const (
	senderMinutes = 60
	// Of the recipients, a third and at least manyRefused do not exist.
	manyRefused, refusedPart = 30, 3
	// Of the messages, half and at least manySpam look like spam.
	manySpam, spamPart = 20, 2
	// A mailbox is used from more networks than this.
	manyNetworks = 20

	// maxLetters is how many messages are remembered by who sent them, and
	// maxExamples how many of what was seen are told.
	maxLetters, maxExamples = 100_000, 5
	maxExample              = 200
	// holdAgain is how often a stopped sender's messages are looked for: some may
	// have been on their way when it was stopped.
	holdAgain = time.Minute
)

// stopsFile has the stops, in the agent's state directory.
const stopsFile = "mail-stops.json"

// minute is what a sender did in one.
type minute struct{ sent, refused, messages, spam uint32 }

// behaviour is what a sender did in the last hour.
type behaviour struct {
	minutes  map[int64]*minute
	networks map[netip.Prefix]time.Time
	refused  []string // the last few
	signs    []string
}

// senders watches the node's mailboxes and projects. One that behaves like a spammer
// is stopped at once, and stays so until somebody lets it go: the node's own word
// counts, also while the control plane is away.
type senders struct {
	now   func() time.Time
	log   *slog.Logger
	file  string // empty for none, in tests
	queue mailQueue
	// changed has the mail server hear of the stops, and the control plane.
	changed func()
	// whose returns a sender's project and, of a mailbox, its ID; "" for one that is
	// gone.
	whose func(sender string) (account, mailbox string)
	wake  chan struct{}

	mu      sync.Mutex
	letters map[string]string // who sent a message, by its ID in the queue
	order   []string          // the letters, the oldest first
	seen    map[string]*behaviour
	stops   map[string]*agentv1.MailStop // by the sender
	letGo   map[string]*agentv1.MailLetGo
	waited  map[string]uint64 // recipients that had to wait, by the project's name
}

func newSenders(file string) *senders {
	s := &senders{
		now: time.Now, log: slog.Default(), file: file, queue: postfixQueue{}, changed: func() {},
		whose: func(string) (string, string) { return "", "" }, wake: make(chan struct{}, 1),
		letters: map[string]string{}, seen: map[string]*behaviour{}, stops: map[string]*agentv1.MailStop{},
		letGo: map[string]*agentv1.MailLetGo{}, waited: map[string]uint64{},
	}
	s.load()
	return s
}

func (s *senders) load() {
	if s.file == "" {
		return
	}
	b, err := os.ReadFile(s.file)
	r := &agentv1.MailServerReport{}
	if err == nil {
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, r)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Error("cannot read which senders are stopped", "error", err)
	}
	for _, stop := range r.GetStops() {
		s.stops[stop.GetSender()] = stop
	}
}

// save writes the stops down. The caller holds s.mu.
func (s *senders) save() {
	if s.file == "" {
		return
	}
	b, err := protojson.Marshal(&agentv1.MailServerReport{Stops: s.list()})
	if err == nil {
		err = sysfile.Write(s.file, b, 0o600)
	}
	if err != nil {
		s.log.Error("cannot write down which senders are stopped", "error", err)
	}
}

// list are the stops, the oldest first. The caller holds s.mu.
func (s *senders) list() []*agentv1.MailStop {
	return slices.SortedFunc(maps.Values(s.stops), func(a, b *agentv1.MailStop) int {
		if c := a.GetAt().AsTime().Compare(b.GetAt().AsTime()); c != 0 {
			return c
		}
		return strings.Compare(a.GetSender(), b.GetSender())
	})
}

// What Postfix says of each recipient, once a message is with the next server, or was
// refused there.
var delivered = regexp.MustCompile(`^(\w+): to=<([^>]*)>,(?: orig_to=<[^>]*>,)? relay=([^,]+),.* dsn=(\d\.\d+\.\d+), status=(sent|bounced) \((.*)\)$`)

// read reads one message of Postfix's, ik-mail's or Dovecot's.
func (s *senders) read(m string) {
	if o, ok := readOwn(m); ok {
		s.own(o)
		return
	}
	f := delivered.FindStringSubmatch(m)
	if f == nil || strings.Contains(f[3], "[private/") {
		return // into a mailbox here
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sender := s.letters[f[1]]
	if sender == "" {
		return // it came from elsewhere, or is a report of failure
	}
	b := s.of(sender)
	if f[5] == "sent" {
		b.at(s.now()).sent++
		return
	}
	if !nobodyThere(f[4], f[6]) {
		return
	}
	b.at(s.now()).refused++
	b.refused = remember(b.refused, f[2]+": "+f[6])
	s.judge(sender, b)
}

// own reads what ik-mail says of a message.
func (s *senders) own(o ownMessage) {
	sender := o.sender()
	if sender == "" || o.Msg != goesOut && o.Msg != waits {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if o.Msg == waits {
		if account, _ := s.whose(sender); account != "" {
			s.waited[account]++
		}
		return
	}
	if o.Message != "" {
		if _, again := s.letters[o.Message]; !again {
			s.order = append(s.order, o.Message)
		}
		s.letters[o.Message] = sender
		if n := len(s.order) - maxLetters; n > 0 {
			for _, id := range s.order[:n] {
				delete(s.letters, id)
			}
			s.order = slices.Delete(s.order, 0, n)
		}
	}
	b := s.of(sender)
	// What stays here does no harm to the server's good name. A site's form that
	// robots fill in writes to the site's own mailbox.
	if n := b.at(s.now()); o.Elsewhere > 0 {
		n.messages++
		if o.Score >= maild.JunkFrom {
			n.spam++
			b.signs = remember(b.signs, fmt.Sprintf("%d: %s", o.Score, o.Signs))
		}
	}
	if ip, err := netip.ParseAddr(o.Client); err == nil && o.Mailbox != "" {
		b.networks[networkOf(ip.Unmap())] = s.now()
	}
	s.judge(sender, b)
}

// networkOf is the network of an address, as providers give them to a household.
func networkOf(ip netip.Addr) netip.Prefix {
	bits := 24
	if ip.Is6() {
		bits = 48
	}
	p, _ := ip.Prefix(bits)
	return p
}

func remember(list []string, text string) []string {
	if text = strings.ToValidUTF8(text, "?"); len(text) > maxExample {
		text = strings.ToValidUTF8(text[:maxExample], "") + "…"
	}
	if list = append(list, text); len(list) > maxExamples {
		list = list[1:]
	}
	return list
}

var (
	noSuchUser = regexp.MustCompile(`(?i)no such (user|mailbox|recipient|address|person)|(user|mailbox|recipient|address|account)\b[^.;]{0,60}\b(unknown|not found|not exist|n't exist|unavailable|disabled|inactive|not known|not have)|(unknown|invalid|nonexistent|inactive) (user|recipient|mailbox|address|account)|nobody (here|of this name)`)
	otherwise  = regexp.MustCompile(`(?i)spam|block|black|listed|policy|reputation|\bspf\b|dkim|dmarc|authenticat`)
)

// nobodyThere reports whether a recipient was refused as there is no such address, and
// not for what the message or this server is.
func nobodyThere(dsn, text string) bool {
	switch {
	case dsn == "5.1.7" || dsn == "5.1.8": // the sender's
		return false
	case strings.HasPrefix(dsn, "5.1.") || dsn == "5.2.1" || dsn == "5.4.4":
		return true
	}
	return strings.HasPrefix(dsn, "5.") && !strings.HasPrefix(dsn, "5.7.") && noSuchUser.MatchString(text) && !otherwise.MatchString(text)
}

// of returns what a sender did, without what is too old. The caller holds s.mu.
func (s *senders) of(sender string) *behaviour {
	b := s.seen[sender]
	if b == nil {
		b = &behaviour{minutes: map[int64]*minute{}, networks: map[netip.Prefix]time.Time{}}
		s.seen[sender] = b
	}
	b.forget(s.now())
	return b
}

func (b *behaviour) forget(now time.Time) {
	maps.DeleteFunc(b.minutes, func(at int64, _ *minute) bool { return at <= now.Unix()/60-senderMinutes })
	maps.DeleteFunc(b.networks, func(_ netip.Prefix, at time.Time) bool { return now.Sub(at) >= senderMinutes*time.Minute })
}

func (b *behaviour) at(now time.Time) *minute {
	m := b.minutes[now.Unix()/60]
	if m == nil {
		m = &minute{}
		b.minutes[now.Unix()/60] = m
	}
	return m
}

// judge stops a sender if it behaves like a spammer. The caller holds s.mu.
func (s *senders) judge(sender string, b *behaviour) {
	if s.stops[sender] != nil {
		return
	}
	var sum minute
	for _, m := range b.minutes {
		sum.sent += m.sent
		sum.refused += m.refused
		sum.messages += m.messages
		sum.spam += m.spam
	}
	stop := &agentv1.MailStop{
		Id: uuid.NewString(), At: timestamppb.New(s.now()), Sender: sender, Refused: sum.refused, Recipients: sum.sent + sum.refused,
		Spam: sum.spam, Messages: sum.messages, Networks: uint32(len(b.networks)), //nolint:gosec // few
	}
	switch {
	case sum.refused >= manyRefused && sum.refused*refusedPart >= sum.sent+sum.refused:
		stop.Reason, stop.Examples = agentv1.MailStopReason_MAIL_STOP_REASON_NOBODY_THERE, slices.Clone(b.refused)
	case sum.spam >= manySpam && sum.spam*spamPart >= sum.messages:
		stop.Reason, stop.Examples = agentv1.MailStopReason_MAIL_STOP_REASON_SPAM, slices.Clone(b.signs)
	case len(b.networks) > manyNetworks:
		stop.Reason = agentv1.MailStopReason_MAIL_STOP_REASON_NETWORKS
		for _, n := range slices.SortedFunc(maps.Keys(b.networks), func(x, y netip.Prefix) int { return b.networks[y].Compare(b.networks[x]) })[:maxExamples] {
			stop.Examples = append(stop.Examples, n.String())
		}
	default:
		return
	}
	stop.Account, stop.MailboxId = s.whose(sender)
	if stop.GetAccount() == "" {
		return // it is gone
	}
	s.log.Warn("a sender behaves like a spammer, and is stopped", "sender", sender, "project", stop.GetAccount(), "reason", stop.GetReason(),
		"refused", stop.GetRefused(), "recipients", stop.GetRecipients(), "spam", stop.GetSpam(), "messages", stop.GetMessages(), "networks", stop.GetNetworks())
	s.stops[sender] = stop
	s.save()
	s.poke()
	go s.changed() // it may ask for the stops
}

func (s *senders) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// stopped returns the stops, without those of senders that are gone, and takes what
// somebody let go.
func (s *senders) stopped(letGo []*agentv1.MailLetGo) []*agentv1.MailStop {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sender, stop := range s.stops {
		if account, mailbox := s.whose(sender); account != stop.GetAccount() || mailbox != stop.GetMailboxId() {
			delete(s.stops, sender)
			s.save()
			continue
		}
		for _, l := range letGo {
			if l.GetStopId() == stop.GetId() && s.letGo[stop.GetId()] == nil {
				s.letGo[stop.GetId()] = l
				s.poke()
			}
		}
	}
	var out []*agentv1.MailStop
	for _, stop := range s.list() {
		out = append(out, proto.CloneOf(stop))
	}
	return out
}

// takeWaited returns how many recipients of each project had to wait since the last
// call.
func (s *senders) takeWaited() map[string]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.waited
	s.waited = map[string]uint64{}
	return out
}

// run holds back what stopped senders still have in the queue, and lets go whom
// somebody lets go, until ctx ends.
func (s *senders) run(ctx context.Context) {
	t := time.NewTicker(holdAgain)
	defer t.Stop()
	for {
		if err := s.once(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("cannot hold back the mail of stopped senders; will try again", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-t.C:
		}
	}
}

func (s *senders) once(ctx context.Context) error {
	s.mu.Lock()
	idle := len(s.stops) == 0
	s.mu.Unlock()
	if idle {
		return nil
	}
	list, err := s.queue.List(ctx)
	if err != nil {
		return err
	}
	// Who sent what: as it was seen, or else as the journal has it.
	s.mu.Lock()
	who := make(map[string]string, len(list))
	for _, w := range list {
		who[w.ID] = s.letters[w.ID]
	}
	stops := map[string]*agentv1.MailStop{}
	for sender, stop := range s.stops {
		stops[sender] = proto.CloneOf(stop)
	}
	letGo := maps.Clone(s.letGo)
	s.mu.Unlock()
	if slices.Contains(slices.Collect(maps.Values(who)), "") {
		sent, err := s.queue.Sent(ctx)
		if err != nil {
			return err
		}
		for id, sender := range who {
			if sender == "" {
				who[id] = sent[id]
			}
		}
	}
	news := false
	var errs []error
	for sender, stop := range stops {
		var loose, held []string
		for _, w := range list {
			switch {
			case who[w.ID] != sender:
			case w.Name == "hold":
				held = append(held, w.ID)
			default:
				loose = append(loose, w.ID)
			}
		}
		if l := letGo[stop.GetId()]; l != nil {
			do := s.queue.Delete
			if l.GetSendHeld() {
				do = s.queue.Release
			}
			if err := do(ctx, held); err != nil {
				errs = append(errs, err)
				continue
			}
			s.log.Info("a sender can send again", "sender", sender, "held", len(held), "sent", l.GetSendHeld())
			s.mu.Lock()
			delete(s.stops, sender)
			delete(s.letGo, stop.GetId())
			delete(s.seen, sender)
			s.save()
			s.mu.Unlock()
			news = true
			continue
		}
		if err := s.queue.Hold(ctx, loose); err != nil {
			errs = append(errs, err)
			continue
		}
		if len(loose) > 0 {
			// Some may have left before they could be held back.
			now, err := s.queue.List(ctx)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, w := range now {
				if w.Name == "hold" && slices.Contains(loose, w.ID) {
					held = append(held, w.ID)
				}
			}
		}
		if n := uint32(len(held)); n != stop.GetHeld() { //nolint:gosec // a queue
			s.mu.Lock()
			if now := s.stops[sender]; now.GetId() == stop.GetId() {
				now.Held = n
				s.save()
			}
			s.mu.Unlock()
			news = true
		}
	}
	if news {
		s.changed()
	}
	return errors.Join(errs...)
}
