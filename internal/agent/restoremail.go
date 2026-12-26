// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// The mail of a backup (ADR-0037, decision 22). A backup has each mailbox's folder
// under /mail, by the mailbox's ID, and says itself which address that was.

// mailIn is where a backup has the messages of a mailbox.
func mailIn(id string) string { return path.Join(backup.InMail, id, "Maildir") }

// maxMailFolders is how many of a mailbox's folders a list has.
const maxMailFolders = 200

// mailInBackup is a mailbox in a backup.
type mailInBackup struct {
	folders map[string]*agentv1.BackupMailFolder // by its directory
}

func (r *restores) listMail(ctx context.Context, q *agentv1.ListBackupMailboxesRequest) *agentv1.AgentResponse {
	reader, bad := r.reader(ctx, q.GetSource())
	if bad != nil {
		return bad
	}
	facts, err := reader.Server(ctx)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	found := map[string]*mailInBackup{}
	for id := range facts.Mailboxes {
		found[id] = &mailInBackup{folders: map[string]*agentv1.BackupMailFolder{"": {Name: mailserver.Inbox}}}
	}
	if len(found) > 0 {
		err = reader.List(ctx, backup.InMail, true, func(n backup.Node) error {
			id, rest, _ := strings.Cut(strings.TrimPrefix(n.Path, backup.InMail+"/"), "/")
			box, in := found[id], strings.TrimPrefix(rest, "Maildir/")
			if box == nil || in == rest {
				return nil
			}
			dir := ""
			if m, ok := mailserver.ParseMessage(in); ok && n.Type == backup.TypeFile {
				dir = m.Folder
			} else if n.Type != backup.TypeFolder || !strings.HasPrefix(in, ".") || strings.Contains(in, "/") {
				return nil
			} else {
				dir = in
			}
			f := box.folders[dir]
			if f == nil {
				f = &agentv1.BackupMailFolder{Name: mailserver.FolderName(dir)}
				box.folders[dir] = f
			}
			if n.Type == backup.TypeFile {
				f.Messages++
				f.Bytes += n.Size
			}
			return nil
		})
	}
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	out := &agentv1.ListBackupMailboxesResponse{}
	for id, box := range found {
		m := &agentv1.BackupMailbox{Address: facts.Mailboxes[id]}
		for _, f := range box.folders {
			m.Folders = append(m.Folders, f)
			m.Messages += f.GetMessages()
			m.Bytes += f.GetBytes()
		}
		slices.SortFunc(m.Folders, func(a, b *agentv1.BackupMailFolder) int {
			if (a.GetName() == mailserver.Inbox) != (b.GetName() == mailserver.Inbox) {
				if a.GetName() == mailserver.Inbox {
					return -1
				}
				return 1
			}
			return compare(a.GetName(), b.GetName())
		})
		m.Folders = m.Folders[:min(len(m.Folders), maxMailFolders)]
		out.Mailboxes = append(out.Mailboxes, m)
	}
	slices.SortFunc(out.Mailboxes, func(a, b *agentv1.BackupMailbox) int { return compare(a.GetAddress(), b.GetAddress()) })
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListBackupMailboxes{ListBackupMailboxes: out}}
}

// liveMailbox returns a mailbox of the desired state, and how large it may be.
func (r *restores) liveMailbox(acct, id string) (box mailserver.Mailbox, size uint64, ok bool) {
	for _, o := range r.objects(post.DomainKind) {
		d := o.GetMailDomain()
		if o.GetDeleted() || d.GetAccount() != acct {
			continue
		}
		for _, b := range d.GetMailboxes() {
			if b.GetId() == id {
				return mailserver.Mailbox{Project: acct, UID: d.GetUid(), ID: id, Address: b.GetName() + "@" + d.GetName()}, b.GetSizeBytes(), true
			}
		}
	}
	return box, 0, false
}

func mebibytes(n uint64) string { return fmt.Sprintf("%d MiB", (n+1<<20-1)>>20) }

// mailGather names what a part of a restore gathers of a mailbox.
func (j *restoreJob) mailGather(n int) string { return j.st.ID + "-" + fmt.Sprint(n) }

// openMailbox opens the mailbox that an item is for.
func (j *restoreJob) openMailbox(n int, m *agentv1.RestoreMailbox) (*mailserver.Return, uint64, error) {
	box, size, ok := j.liveMailbox(j.acct, m.GetTo())
	if !ok {
		return nil, 0, fmt.Errorf("there is no mailbox %s here any more", m.GetAddress())
	}
	if j.mailbox == nil {
		return nil, 0, errors.New("this agent has no mail server")
	}
	back, err := j.mailbox(box, j.mailGather(n))
	return back, size, err
}

// fetchMail gathers the messages of a backup that a mailbox does not have.
func (j *restoreJob) fetchMail(ctx context.Context, n int, m *agentv1.RestoreMailbox) error {
	id := ""
	for i, address := range j.server.Mailboxes {
		if address == m.GetAddress() {
			id = i
		}
	}
	if id == "" {
		return errNotInBackup
	}
	back, size, err := j.openMailbox(n, m)
	if err != nil && j.st.Whole {
		// The rest of the project comes back without a mail server.
		return j.change(j.acct, j.st, func() {
			j.st.Items[n].Stage, j.st.Items[n].Problem = itemDone, "The mail of "+m.GetAddress()+" could not be put back: "+oneLine(err)
		})
	}
	if err != nil {
		return err
	}
	defer func() { _ = back.Close() }()
	has, used, err := back.Has()
	if err != nil {
		return err
	}
	// What there is, by its path in Maildir.
	want, needs := map[string]backup.Node{}, uint64(0)
	dir, there := "", m.GetFolder() == "" || m.GetFolder() == mailserver.Inbox
	messages := 0
	if err := j.reader.List(ctx, mailIn(id), true, func(f backup.Node) error {
		in, below := strings.CutPrefix(f.Path, mailIn(id)+"/")
		if !below {
			return nil
		}
		msg, ok := mailserver.ParseMessage(in)
		switch {
		case f.Type == backup.TypeFolder:
			if m.GetFolder() != "" && strings.HasPrefix(in, ".") && !strings.Contains(in, "/") && mailserver.FolderName(in) == m.GetFolder() {
				dir, there = in, true
			}
		case f.Type != backup.TypeFile:
		case ok:
			if m.GetFolder() != "" && mailserver.FolderName(msg.Folder) != m.GetFolder() || !msg.Lacks(has) {
				return nil
			}
			want[in] = f
			needs += f.Size
			messages++
		case mailserver.Kept(in):
			want[in] = f
		}
		return nil
	}); err != nil {
		return err
	}
	if !there {
		return errNotInBackup
	}
	if messages == 0 {
		j.putBesides(ctx, back, id, m)
		return j.change(j.acct, j.st, func() { j.st.Items[n].Stage = itemDone })
	}
	if size > 0 && !j.st.Whole && used+needs > size {
		return fmt.Errorf("it has room for %s, and the messages that it lacks take %s: make it larger first", mebibytes(size-min(size, used)), mebibytes(needs))
	}
	if free, err := j.host.FreeSpace(back.Folder()); err != nil {
		return err
	} else if free < needs+backup.MinFree {
		return errors.New("there is not enough room on the server's disk for the messages")
	}
	from := []string{""}
	if m.GetFolder() == mailserver.Inbox {
		from = []string{"cur", "new"} // all other folders are beside them
	} else if m.GetFolder() != "" {
		from = []string{dir}
	}
	if f, ok := want["subscriptions"]; ok && m.GetFolder() != "" {
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(j.reader.Copy(ctx, f.Path, pw)) }()
		err := back.Take("subscriptions", f.Time, io.LimitReader(pr, 1<<20))
		_ = pr.Close()
		if err != nil {
			return err
		}
	}
	for _, sub := range from {
		if sub != "" && sub != dir && !hasBelow(want, sub) {
			continue // such as no message that nobody has seen
		}
		if err := dump.Pipe(func(w io.Writer) error {
			return j.reader.CopyFolder(ctx, path.Join(mailIn(id), sub), backup.Tar, w)
		}, func(r io.Reader) error {
			for a := tar.NewReader(r); ; {
				h, err := a.Next()
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return fmt.Errorf("read the backup's archive: %w", err)
				}
				name := path.Join(sub, path.Clean(h.Name))
				if _, wanted := want[name]; !wanted || h.Typeflag != tar.TypeReg {
					continue
				}
				if err := back.Take(name, h.ModTime, a); err != nil {
					return err
				}
			}
		}); err != nil {
			return err
		}
	}
	j.putBesides(ctx, back, id, m)
	return j.change(j.acct, j.st, func() { j.st.Items[n].Messages = uint64(messages) }) //nolint:gosec // positive
}

func hasBelow(files map[string]backup.Node, dir string) bool {
	for p := range files {
		if strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// putMail gives the mailboxes what was gathered.
func (j *restoreJob) putMail(ctx context.Context) error {
	for n, i := range j.req.GetItems() {
		m, item := i.GetMailbox(), &j.st.Items[n]
		if m == nil || item.Stage == itemDone {
			continue
		}
		back, _, err := j.openMailbox(n, m)
		if err == nil {
			err = errors.Join(back.Put(ctx, m.GetFolder() == ""), back.Close())
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := j.change(j.acct, j.st, func() {
			item.Stage = itemDone
			if err != nil {
				item.Problem, item.Messages = fmt.Sprintf("The messages of %s could not all be put back: %s", m.GetAddress(), strings.TrimRight(oneLine(err), ".")), 0
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// removeMail removes what was gathered of mailboxes.
func (j *restoreJob) removeMail() error {
	var errs []error
	for n, i := range j.req.GetItems() {
		if m := i.GetMailbox(); m != nil {
			if back, _, err := j.openMailbox(n, m); err == nil { // or it went, with all of it
				errs = append(errs, back.Remove(), back.Close())
			}
		}
	}
	return errors.Join(errs...)
}
