// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

// The mail of an account that comes from another server (ADR-0061). It goes into
// mailboxes that are empty, through the same door as that of a backup.

// moveMailbox is a mailbox that is filled.
type moveMailbox struct {
	want *agentv1.MoveMailbox
	res  *agentv1.MovedMailbox
	// back is where its messages are gathered; nil if it cannot have them.
	back *mailserver.Return
}

// maxNumbers is for the file with the numbers of a folder's messages: a million of them.
const maxNumbers = 128 << 20

// waitMailbox is for how long a move waits for a mailbox: with the first one, the
// server installs its mail server.
const waitMailbox = 15 * time.Minute

// readyMail waits until the mailboxes are there, and empties them. One that is not
// there does not stop the rest.
func (j *moveJob) readyMail(ctx context.Context) error {
	j.boxes = map[string]*moveMailbox{}
	end := time.Now().Add(j.m.waitMailbox)
	for n, w := range j.q.GetMailboxes() {
		b := &moveMailbox{want: w, res: &agentv1.MovedMailbox{Address: w.GetAddress()}}
		j.res.Mailboxes = append(j.res.Mailboxes, b.res)
		j.m.is("mail")
		back, err := j.openMoved(ctx, w, j.mailGather(n), end)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			err = errors.Join(back.Remove(), back.Clear())
		}
		if err != nil {
			b.res.Problem = "Its messages could not be brought here: " + sentences(oneLine(err))
			if back != nil {
				_ = back.Close()
			}
		} else {
			b.back = back
		}
		j.filled = append(j.filled, b)
		if w.GetName() != "" {
			j.boxes[w.GetName()] = b
		}
	}
	return nil
}

func (j *moveJob) openMoved(ctx context.Context, w *agentv1.MoveMailbox, gather string, end time.Time) (*mailserver.Return, error) {
	for {
		box, _, ok := j.liveMailbox(j.acct, w.GetTo())
		err := errors.New("the mailbox is not on this server")
		if ok && j.mailbox != nil {
			var back *mailserver.Return
			if back, err = j.mailbox(box, gather); err == nil {
				if err = back.Known(ctx); err == nil {
					return back, nil
				}
				_ = back.Close()
			}
		}
		if j.mailbox == nil {
			return nil, errors.New("this agent has no mail server")
		}
		if time.Now().After(end) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// mailEntry takes a file of the archive's mail for its mailbox. taken is false for one
// that is of none.
func (j *moveJob) mailEntry(rel string, h *tar.Header, r io.Reader) (taken bool, err error) {
	link := h.Typeflag == tar.TypeLink
	if !link && r == nil {
		return false, nil
	}
	name, in := cpmove.InMail(rel)
	b := j.boxes[strings.ToLower(name)]
	if b == nil {
		return false, nil
	}
	_, message := mailserver.ParseMessage(in)
	if !message && !mailserver.Kept(in) {
		return true, nil // an index or a cache, which Dovecot makes anew
	}
	if b.back == nil {
		return true, nil
	}
	j.m.is("mail")
	if link {
		err = j.sameMessage(b, in, h.Linkname)
	} else {
		if strings.HasSuffix("/"+in, "/dovecot-uidlist") {
			r = mailserver.FurtherOn(io.LimitReader(r, maxNumbers))
		}
		err = b.back.Take(in, h.ModTime, r)
	}
	if err != nil {
		if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
			return true, err // nor is there room for the rest
		}
		if b.res.Problem == "" {
			b.res.Problem = "Not all of its messages could be brought here: " + sentences(oneLine(err))
		}
		return true, nil
	}
	if message {
		b.res.Messages++
		b.res.Bytes += uint64(max(h.Size, 0)) //nolint:gosec // not negative
	}
	return true, nil
}

// sameMessage gathers a message that an archive has once, and that is in two folders:
// so Dovecot copies messages.
func (j *moveJob) sameMessage(b *moveMailbox, in, target string) error {
	rel, ok := mailOf(strings.TrimPrefix(target, "homedir/"))
	name, as := cpmove.InMail(rel)
	of := j.boxes[strings.ToLower(name)]
	if !ok || of == nil || of.back == nil {
		return errors.New("a message is the same as one that does not come along")
	}
	return b.back.TakeSame(in, of.back, as)
}

// placeMail gives the mailboxes what was gathered, and their answers.
func (j *moveJob) placeMail(ctx context.Context) error {
	for _, b := range j.filled {
		if b.back == nil {
			continue
		}
		var err error
		if b.res.GetMessages() > 0 {
			if err = b.back.Put(ctx, true); err == nil {
				// If nobody uses it until its mail is fetched from the old server, it becomes
				// what that one is by then.
				err = b.back.Left()
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if rules := b.want.GetRules(); err == nil && rules != "" {
			err = b.back.PutRules(strings.NewReader(rules))
		}
		if err != nil && b.res.Problem == "" {
			b.res.Problem = "Not all of its mail could be put in place: " + sentences(oneLine(err))
		}
	}
	return nil
}

// closeMail removes what is left of the gathering.
func (j *moveJob) closeMail() {
	for _, b := range j.filled {
		if b.back == nil {
			continue
		}
		if err := errors.Join(b.back.Remove(), b.back.Close()); err != nil {
			j.log.Error("remove what a move gathered of a mailbox", "account", j.acct, "error", err)
		}
	}
}

// mailOf returns the path below the archive's mail, if an entry of the home is there.
func mailOf(sub string) (rel string, ok bool) { return strings.CutPrefix(sub, "mail/") }
