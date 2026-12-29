// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/support/attach"
)

const (
	// maxFile, maxFiles and maxTogether bound the files of a message.
	maxFile     = 10 << 20
	maxFiles    = 10
	maxTogether = 25 << 20
	// aFilePart is how much of a file comes in one message of the API, which takes 4 MiB. The web app sends
	// JSON, in which it is a third more.
	aFilePart = 2 << 20
	// byEmail is how much goes along with an email. Many providers take 25 MB, and files grow by a
	// third on the way.
	byEmail = 15 << 20
	// fileBurst and fileRefill bound how often one person sends a part of a file.
	fileBurst  = 100
	fileRefill = 5 * time.Second
	// unsentFor is how long a file is kept that nobody has sent.
	unsentFor = 24 * time.Hour
	// filesFor is how long files stay after a ticket was closed, in months.
	filesFor = 6
	// scanEvery is how often it is seen whether files wait for the scanner, and scanAtOnce how much of
	// them goes there together: to begin takes it longer than to look.
	scanEvery  = 30 * time.Second
	scanAtOnce = 50 << 20
	// scanPatience is how long a file waits for a scanner that does not answer.
	scanPatience = time.Hour

	fileComing  = "coming"
	fileWaits   = "waits"
	fileUnseen  = "unseen"
	fileHarmful = "harmful"

	maxSecret = 4000
)

var (
	errNoFile    = connect.NewError(connect.CodeNotFound, "there is no such file")
	errFilesGone = connect.NewError(connect.CodeFailedPrecondition, "a file that you have added is not here any more: add it again")

	fileStates = map[supportv1.TicketFileState]string{
		supportv1.TicketFileState_TICKET_FILE_STATE_WAITS: fileWaits, supportv1.TicketFileState_TICKET_FILE_STATE_CLEAN: "clean", supportv1.TicketFileState_TICKET_FILE_STATE_UNSEEN: fileUnseen,
		supportv1.TicketFileState_TICKET_FILE_STATE_HARMFUL: fileHarmful, supportv1.TicketFileState_TICKET_FILE_STATE_GONE: "gone",
	}
)

// fileState is how it is with a file, for the contract. One that came by email and was not looked at yet
// waits, too.
func fileState(state string) supportv1.TicketFileState {
	if state == fileComing {
		state = fileWaits
	}
	return keyOf(fileStates, state)
}

// Scanner has files looked at for viruses.
type Scanner interface {
	// There reports whether somebody looks.
	There(ctx context.Context, q *db.Queries) (bool, error)
	// Look returns the name of what is in each file, or nothing for one that is clean.
	Look(ctx context.Context, q *db.Queries, files [][]byte) ([]string, error)
}

// looked is a file after a look at it, but for viruses.
type looked struct {
	picture []byte
	kind    string
}

// look sees whether a file is taken, and draws it if it is a picture. One at a time: some need much memory.
func (s *Service) look(ctx context.Context, name string, content []byte) (looked, attach.Why, error) {
	select {
	case s.looking <- struct{}{}:
	case <-ctx.Done():
		return looked{}, "", ctx.Err()
	}
	defer func() { <-s.looking }()
	if why := attach.Refuse(name, content); why != "" {
		return looked{}, why, nil
	}
	var out looked
	out.picture, out.kind, _ = attach.Picture(content)
	return out, "", nil
}

// newFileState is how it is with a file that has just come.
func (s *Service) newFileState(ctx context.Context, q *db.Queries) (string, error) {
	there, err := s.cfg.Scanner.There(ctx, q)
	if there {
		return fileWaits, err
	}
	return fileUnseen, err
}

// AddTicketFile implements the TicketFileService.
func (s *Service) AddTicketFile(ctx context.Context, req *supportv1.AddTicketFileRequest) (*supportv1.AddTicketFileResponse, error) {
	p, looks, err := person(ctx)
	if err != nil {
		return nil, err
	}
	if looks {
		return nil, errNoFile
	}
	if len(req.GetContent()) > aFilePart {
		return nil, form.Invalid("send a file in parts of 2 MB")
	}
	if ok, _ := s.files.AllowPerson(p.UserID); !ok {
		return nil, errOften
	}
	name, size, came, id, err := s.addPart(ctx, p, req)
	if err != nil {
		return nil, s.fail(ctx, "take a part of a file", err)
	}
	out := &supportv1.AddTicketFileResponse{File: &supportv1.TicketFile{Id: id.String(), Name: name, Size: uint64(size)}} //nolint:gosec // checked
	if came < size {
		return out, nil
	}
	if err := s.came(ctx, p.UserID, id, out.GetFile()); err != nil {
		return nil, s.fail(ctx, "look at a file", err)
	}
	out.Complete = true
	return out, nil
}

// addPart keeps a part of a file.
func (s *Service) addPart(ctx context.Context, p *auth.Principal, req *supportv1.AddTicketFileRequest) (name string, size, came int64, id uuid.UUID, err error) {
	q := s.store.Queries()
	if req.GetId() != "" {
		if id, err = uuid.Parse(req.GetId()); err != nil {
			return "", 0, 0, id, errNoFile
		}
		r, err := q.AddToTicketFile(ctx, db.AddToTicketFileParams{ID: id, UserID: p.UserID, Part: req.GetContent()})
		if store.IsNotFound(err) {
			err = errNoFile
		}
		return r.Name, r.Size, r.Came, id, err
	}
	if name = attach.Name(req.GetName()); name == "" {
		return "", 0, 0, id, form.Invalid("a file has a name")
	}
	if req.GetSize() > maxFile {
		return "", 0, 0, id, form.Invalid("%s is larger than 10 MB", name)
	}
	if req.GetSize() == 0 || uint64(len(req.GetContent())) > req.GetSize() {
		return "", 0, 0, id, form.Invalid("%s is empty", name)
	}
	// What is not taken because of its name need not come at all.
	if why := attach.Ending(name); why != "" {
		return "", 0, 0, id, refused(name, why)
	}
	size, came = int64(req.GetSize()), int64(len(req.GetContent())) //nolint:gosec // checked
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		// Of what they have added and not sent, only as much stays as fits into one message.
		all, err := q.UnsentTicketFiles(ctx, p.UserID)
		if err != nil {
			return err
		}
		n, sum := 1, size
		for _, f := range all {
			if n, sum = n+1, sum+f.Size; n <= maxFiles && sum <= maxTogether {
				continue
			}
			if _, err := q.DeleteUnsentTicketFile(ctx, db.DeleteUnsentTicketFileParams{ID: f.ID, UserID: p.UserID}); err != nil {
				return err
			}
		}
		id, err = q.AddTicketFile(ctx, db.AddTicketFileParams{UserID: p.UserID, Name: name, Size: size, Content: req.GetContent(), Now: s.cfg.Now()})
		return err
	})
	return name, size, came, id, err
}

func refused(name string, why attach.Why) error {
	hint := ""
	if why == attach.Program || why == attach.Page || why == attach.Closed {
		hint = ". If it is about your site, put it into your project, and write where it is"
	}
	return form.Invalid("%s is not taken: it is %s%s", name, why, hint)
}

// came looks at a file that is here as a whole.
func (s *Service) came(ctx context.Context, user, id uuid.UUID, out *supportv1.TicketFile) error {
	q := s.store.Queries()
	content, err := q.ContentOfTicketFile(ctx, id)
	if err != nil {
		return err
	}
	l, why, err := s.look(ctx, out.GetName(), content)
	if err != nil {
		return err
	}
	if why != "" {
		if _, err := q.DeleteUnsentTicketFile(ctx, db.DeleteUnsentTicketFileParams{ID: id, UserID: user}); err != nil {
			return err
		}
		return refused(out.GetName(), why)
	}
	state, err := s.newFileState(ctx, q)
	if err != nil {
		return err
	}
	out.State, out.Picture = fileState(state), l.picture != nil
	if err := q.SetTicketFileCame(ctx, db.SetTicketFileCameParams{ID: id, State: state, Picture: l.picture, PictureType: l.kind}); err != nil {
		return err
	}
	s.wakeScanner()
	return nil
}

// RemoveTicketFile implements the TicketFileService.
func (s *Service) RemoveTicketFile(ctx context.Context, req *supportv1.RemoveTicketFileRequest) (*supportv1.RemoveTicketFileResponse, error) {
	p, _, err := person(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoFile
	}
	if _, err := s.store.Queries().DeleteUnsentTicketFile(ctx, db.DeleteUnsentTicketFileParams{ID: id, UserID: p.UserID}); err != nil {
		return nil, s.fail(ctx, "delete a file", err)
	}
	return &supportv1.RemoveTicketFileResponse{}, nil
}

// ReadTicketFile implements the TicketFileService.
func (s *Service) ReadTicketFile(ctx context.Context, req *supportv1.ReadTicketFileRequest) (*supportv1.ReadTicketFileResponse, error) {
	p, looks, err := person(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil || looks {
		return nil, errNoFile
	}
	f, err := s.store.Queries().ReadTicketFile(ctx, db.ReadTicketFileParams{ID: id, UserID: p.UserID, Staff: p.Can(auth.PermSupportRead)})
	if store.IsNotFound(err) {
		return nil, errNoFile
	}
	if err != nil {
		return nil, s.fail(ctx, "read a file", err)
	}
	switch f.State {
	case fileComing, fileWaits:
		return nil, connect.NewError(connect.CodeFailedPrecondition, "a server looks at this file for viruses. Try again in a minute")
	case fileHarmful:
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this file was harmful, and is deleted")
	case "gone":
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this file was deleted half a year after the ticket was closed")
	}
	if !req.GetPicture() {
		return &supportv1.ReadTicketFileResponse{Content: f.Content}, nil
	}
	if f.Picture == nil {
		return nil, errNoFile
	}
	return &supportv1.ReadTicketFileResponse{Content: f.Picture, ContentType: f.PictureType}, nil
}

// send puts files that somebody has added into a message of theirs. It returns how large they are.
func send(ctx context.Context, q *db.Queries, message, user uuid.UUID, raw []string) (int64, error) {
	if len(raw) == 0 {
		return 0, nil
	}
	if len(raw) > maxFiles {
		return 0, form.Invalid("ten files with a message are the most")
	}
	ids := make([]uuid.UUID, 0, len(raw))
	for _, r := range raw {
		id, err := uuid.Parse(r)
		if err != nil {
			return 0, errFilesGone
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	rows, err := q.SendTicketFiles(ctx, db.SendTicketFilesParams{MessageID: message, UserID: user, Ids: ids})
	if err != nil {
		return 0, err
	}
	if len(rows) != len(ids) {
		return 0, errFilesGone
	}
	sum := int64(0)
	for _, r := range rows {
		sum += r.Size
	}
	if sum > maxTogether {
		return 0, form.Invalid("files with a message can have 25 MB together")
	}
	return sum, nil
}

// filesIn returns the files of a ticket, by message.
func filesIn(ctx context.Context, q *db.Queries, ticket uuid.UUID) (map[uuid.UUID][]*supportv1.TicketFile, error) {
	rows, err := q.FilesOfTicket(ctx, ticket)
	out := map[uuid.UUID][]*supportv1.TicketFile{}
	for _, f := range rows {
		out[f.MessageID] = append(out[f.MessageID], &supportv1.TicketFile{Id: f.ID.String(), Name: f.Name, Size: uint64(f.Size), State: fileState(f.State), Virus: f.Virus, Picture: f.HasPicture}) //nolint:gosec // checked
	}
	return out, err
}

// keepAttached keeps the files of an email with its message, and returns those that are not taken, with the
// reasons. Only names and sizes are looked at here: the rest takes its time, and nobody can have a file
// before that.
func (s *Service) keepAttached(ctx context.Context, q *db.Queries, message uuid.UUID, in arrived) error {
	n, sum := 0, 0
	for _, f := range in.Files {
		why := attach.Ending(f.Name)
		switch {
		case why != "":
		case n == maxFiles:
			why = "more than ten files"
		case len(f.Data) > maxFile:
			why = "larger than 10 MB"
		case sum+len(f.Data) > maxTogether:
			why = "more than 25 MB together"
		}
		if why != "" {
			if err := q.LeaveOutOfMessage(ctx, db.LeaveOutOfMessageParams{ID: message, Note: attach.Note(f.Name, why)}); err != nil {
				return err
			}
			continue
		}
		n, sum = n+1, sum+len(f.Data)
		if err := q.AddEmailFile(ctx, db.AddEmailFileParams{MessageID: message, Name: f.Name, Content: append([]byte{}, f.Data...), Now: s.cfg.Now()}); err != nil {
			return err
		}
	}
	return nil
}

// lookAtEmailFiles looks at the files that came with emails.
func (s *Service) lookAtEmailFiles(ctx context.Context) error {
	q := s.store.Queries()
	for {
		f, err := q.NextEmailFile(ctx)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		l, why, err := s.look(ctx, f.Name, f.Content)
		if err != nil {
			return err
		}
		if why != "" {
			err := s.store.Tx(ctx, func(q *db.Queries) error {
				if err := q.LeaveOutOfMessage(ctx, db.LeaveOutOfMessageParams{ID: f.MessageID, Note: attach.Note(f.Name, why)}); err != nil {
					return err
				}
				return q.DeleteTicketFile(ctx, f.ID)
			})
			if err != nil {
				return err
			}
			continue
		}
		state, err := s.newFileState(ctx, q)
		if err != nil {
			return err
		}
		if err := q.SetTicketFileCame(ctx, db.SetTicketFileCameParams{ID: f.ID, State: state, Picture: l.picture, PictureType: l.kind}); err != nil {
			return err
		}
	}
}

// goAlong returns the files that go along with an answer by email. later says that the scanner still looks
// at one, and more that they are too large for an email.
func goAlong(ctx context.Context, q *db.Queries, message uuid.UUID) (files []mailer.File, later, more bool, err error) {
	rows, err := q.FilesOfMessage(ctx, message)
	if err != nil {
		return nil, false, false, err
	}
	sum := int64(0)
	for _, f := range rows {
		switch f.State {
		case fileWaits:
			return nil, true, false, nil
		case fileHarmful, "gone":
			continue
		}
		sum += f.Size
		files = append(files, mailer.File{Name: f.Name, Type: "application/octet-stream", Data: f.Content})
	}
	if sum > byEmail {
		return nil, false, true, nil
	}
	return files, false, false, nil
}

func (s *Service) wakeScanner() {
	select {
	case s.scan <- struct{}{}:
	default:
	}
}

// RunScans has files looked at for viruses, until ctx ends.
func (s *Service) RunScans(ctx context.Context) {
	tick := time.NewTicker(scanEvery)
	defer tick.Stop()
	for {
		if err := s.scanFiles(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "nobody could look at files of tickets for viruses", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.scan:
		}
	}
}

// scanFiles has all looked at that wait.
func (s *Service) scanFiles(ctx context.Context) error {
	if err := s.lookAtEmailFiles(ctx); err != nil {
		return err
	}
	q := s.store.Queries()
	for {
		rows, err := q.WaitingTicketFiles(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		var ids []uuid.UUID
		var files [][]byte
		sum := int64(0)
		for _, r := range rows {
			if sum += r.Size; sum > scanAtOnce && len(ids) > 0 {
				break
			}
			content, err := q.ContentOfTicketFile(ctx, r.ID)
			if store.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			ids, files = append(ids, r.ID), append(files, content)
		}
		found, err := s.cfg.Scanner.Look(ctx, q, files)
		if err == nil && len(found) != len(files) {
			err = errors.New("the scanner did not look at all files")
		}
		if err != nil {
			// They do not wait for ever: the page says that nobody has looked.
			_, gerr := q.GiveUpWaitingFiles(ctx, s.cfg.Now().Add(-scanPatience))
			return errors.Join(err, gerr)
		}
		for i, id := range ids {
			if found[i] != "" {
				s.log.WarnContext(ctx, "a file in a ticket was harmful, and is deleted", "file", id, "virus", found[i])
			}
			if err := q.SetTicketFileLooked(ctx, db.SetTicketFileLookedParams{ID: id, Virus: found[i]}); err != nil {
				return err
			}
		}
	}
}

func secretAAD(message uuid.UUID) []byte { return []byte("ticket secret " + message.String()) }

// keepSecret seals something secret that came with a message.
func (s *Service) keepSecret(ctx context.Context, q *db.Queries, message uuid.UUID, secret string) error {
	if secret == "" {
		return nil
	}
	sealed, err := s.cfg.Keyring.Seal([]byte(secret), secretAAD(message))
	if err != nil {
		return err
	}
	return q.SetTicketSecret(ctx, db.SetTicketSecretParams{ID: message, Sealed: sealed})
}

func readSecret(raw string) (string, error) {
	out, err := form.Paragraphs("what is secret", raw, maxSecret)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", nil
	}
	// A password can begin or end with a blank.
	return raw, nil
}

// ReadTicketSecret implements the DeskService.
func (s *Service) ReadTicketSecret(ctx context.Context, req *supportv1.ReadTicketSecretRequest) (*supportv1.ReadTicketSecretResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetMessageId())
	if err != nil {
		return nil, errNoTicket
	}
	out := &supportv1.ReadTicketSecretResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		r, err := q.TicketSecret(ctx, id)
		if store.IsNotFound(err) {
			return connect.NewError(connect.CodeNotFound, "there is nothing secret here any more: it is erased when a ticket is closed")
		}
		if err != nil {
			return err
		}
		if err := answers(ctx, db.Ticket{ResellerID: r.ResellerID}); err != nil {
			return err
		}
		secret, err := s.cfg.Keyring.Open(r.SecretSealed, secretAAD(id))
		if err != nil {
			return fmt.Errorf("open what is secret: %w", err)
		}
		out.Secret = string(secret)
		return by.Record(ctx, q, audit.ActionTicketSecretRead, "ticket", r.TicketID, s.cfg.Now(), map[string]string{"number": r.Number})
	})
	if err != nil {
		return nil, s.fail(ctx, "read something secret in a ticket", err)
	}
	return out, nil
}
