// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
)

// boxKeeper has what people set in webmail, and their contacts; *webmail.Installer is
// one.
type boxKeeper interface {
	Save(account, id string, to io.Writer) error
	Restore(account string, uid uint32, id string, from io.Reader) error
}

// keepWebmail puts what people have in webmail beside their messages, where the backup
// takes it (ADR-0039, decision 6). Without it, the backup has everything else.
func (r *restores) keepWebmail(acct string, uid uint32, boxes map[string]string) {
	if r.webmail == nil || r.mailbox == nil {
		return
	}
	for id, address := range boxes {
		back, err := r.mailbox(mailserver.Mailbox{Project: acct, UID: uid, ID: id, Address: address}, "")
		if err != nil {
			r.log.Warn("cannot keep what people have in webmail", "project", acct, "error", err)
			return
		}
		err = back.PutBeside(mailserver.SettingsIn, func(w io.Writer) error { return r.webmail.Save(acct, id, w) })
		if errors.Is(err, fs.ErrNotExist) {
			err = back.RemoveBeside(mailserver.SettingsIn) // nobody opened it there
		}
		if err = errors.Join(err, back.Close()); err != nil {
			r.log.Warn("cannot keep what a mailbox has in webmail", "project", acct, "mailbox", id, "error", err)
		}
	}
}

// putBesides gives a mailbox that comes back as a whole its rules, and what it had in webmail, unless it has some
// now. Whoever gets their messages back goes without these if that does not work.
func (j *restoreJob) putBesides(ctx context.Context, back *mailserver.Return, id string, m *agentv1.RestoreMailbox) {
	if m.GetFolder() != "" {
		return
	}
	in := path.Join(backup.InMail, id)
	take := func(name string, put func(io.Reader) error) error {
		found := false
		if err := j.reader.List(ctx, path.Join(in, path.Dir(name)), false, func(n backup.Node) error {
			found = found || n.Type == backup.TypeFile && n.Path == path.Join(in, name)
			return nil
		}); err != nil || !found {
			return err
		}
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(j.reader.Copy(ctx, path.Join(in, name), pw)) }()
		err := put(pr)
		_ = pr.Close()
		return err
	}
	err := take(mailserver.RulesIn, back.PutRules)
	if j.webmail != nil {
		err = errors.Join(err, take(mailserver.SettingsIn, func(r io.Reader) error { return j.webmail.Restore(j.acct, j.uid, m.GetTo(), r) }))
	}
	if err != nil && ctx.Err() == nil {
		j.log.Warn("cannot put a mailbox's rules and webmail settings back", "project", j.acct, "mailbox", m.GetTo(), "error", err)
	}
}
