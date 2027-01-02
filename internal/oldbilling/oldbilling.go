// SPDX-License-Identifier: AGPL-3.0-only

// Package oldbilling reads the database of another billing program, and says what would become of it here (ADR-0070).
// It changes nothing: it is a try. Then it has the clients come, one after the other (ADR-0071). WHMCS is the only program that
// it reads.
package oldbilling

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1/oldbillingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/inside"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// mostBytes is the largest dump that can be uploaded.
	mostBytes = 4 << 30
	// maxPart is the longest part of it.
	maxPart = 1 << 20
	// beginningSize is how long the SHA-256 is by which a file is known again.
	beginningSize = 32
	longestName   = 200
	// keptFor is for how long what was read stays after somebody used it last, and stoppedFor for how long an upload does
	// with which nobody goes on.
	keptFor    = 90 * 24 * time.Hour
	stoppedFor = 24 * time.Hour
	// lookEvery is how often Run looks for what is to go.
	lookEvery = time.Hour
	// mostAnswers is how many things one can decide.
	mostAnswers = 200_000
)

// Config configures the service.
type Config struct {
	// Dir is the folder where dumps lie until they are read.
	Dir string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Read reads a dump, and returns what is kept of it, with the old bills or without; nil means in a process of its own, as
	// ReadApart does.
	Read func(ctx context.Context, name string, bills bool) (What, error)
	// Keyring seals the key of another program for as long as it is asked.
	Keyring *secrets.Keyring
	// Reach says what can be asked; nil for what is right for a server on the internet. Trust is whose
	// certificates count; nil for the system's. Pause is how long to wait before asking again; 0 for the usual one.
	// Tests have a program of their own.
	Reach func(to netip.AddrPort, private bool) error
	Trust *tls.Config
	Pause time.Duration

	// Sales, Billing, Move and Suspend do what the step of a client consists of (ADR-0071). Move gives a project to a customer, as
	// customers.Service.Move does, and Suspend a project a reason to stand still, or takes it away.
	Sales   *sales.Service
	Billing *billing.Service
	Move    func(ctx context.Context, tx pgx.Tx, q *db.Queries, by *auth.Principal, project uuid.UUID, to *db.Organization) error
	Suspend sales.Suspend
	Domains Domains

	// Brands have the panel's addresses. Emails says whether there is a relay, Send sends an email of a brand's, now, and InvitationURL is where
	// an invitation leads. LetterPause is how long to wait between two letters; 0 for the usual time.
	Brands        *brands.Book
	Emails        func(ctx context.Context, q *db.Queries) (bool, error)
	Send          func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	InvitationURL func(ctx context.Context, q *db.Queries, brand uuid.UUID, token string) (string, error)
	LetterPause   time.Duration
}

// Domains is what the step needs of the domains in the host's accounts at registrars.
type Domains interface {
	// AskFor asks a registrar how a domain is that nobody here has, and HandOver gives it to a customer, by a contract.
	AskFor(ctx context.Context, seller uuid.UUID, name string) (domains.There, error)
	HandOver(ctx context.Context, tx pgx.Tx, q *db.Queries, by form.Caller, customer, contract uuid.UUID, there domains.There, now time.Time) (uuid.UUID, error)
}

// Service answers the methods of the contract innkeeper.oldbilling.v1.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	wake  chan struct{}
	// wakeAsking is the same for RunAsking, wakeMoving for RunMoving, and wakeWriting for RunWriting.
	wakeAsking, wakeMoving, wakeWriting chan struct{}
	// files is held by whoever touches a dump.
	files sync.Mutex
	// last is what was unpacked last: a page asks for several things at once.
	last struct {
		sync.Mutex
		seller uuid.UUID
		read   time.Time
		kept   *Kept
	}
}

var _ oldbillingv1connect.OldBillingServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Read == nil {
		cfg.Read = ReadApart
	}
	if cfg.Reach == nil {
		cfg.Reach = inside.Reach
	}
	if cfg.Trust == nil {
		cfg.Trust = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if cfg.Pause == 0 {
		cfg.Pause = 2 * time.Second
	}
	if cfg.LetterPause == 0 {
		cfg.LetterPause = 6 * time.Second // about ten a minute
	}
	return &Service{store: st, cfg: cfg, log: log, wake: make(chan struct{}, 1), wakeAsking: make(chan struct{}, 1), wakeMoving: make(chan struct{}, 1), wakeWriting: make(chan struct{}, 1)}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	oldbillingv1connect.RegisterOldBillingServiceHandler(server, s)
	oldbillingv1connect.RegisterOldBillsServiceHandler(server, s)
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}

func (s *Service) tx(ctx context.Context, do func(q *db.Queries) error) error {
	return s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error { return do(q) })
}

var (
	errNone     = connect.NewError(connect.CodeFailedPrecondition, "nothing was read yet: upload a dump of the database first")
	errNoUpload = connect.NewError(connect.CodeFailedPrecondition, "nothing is being uploaded: choose the file again")
	errReading  = connect.NewError(connect.CodeFailedPrecondition, "a dump is just being read: wait until that is done")
)

// asked is the firm that a call is about.
func asked(ctx context.Context, q *db.Queries) (db.Seller, error) {
	if err := form.Open(ctx, q); err != nil {
		return db.Seller{}, err
	}
	s, err := sellers.Asked(ctx, q)
	if store.IsNotFound(err) {
		return s, connect.NewError(connect.CodeFailedPrecondition, "say who sells first, under Seller and taxes")
	}
	return s, err
}

// file is where the dump for a firm lies.
func (s *Service) file(seller uuid.UUID) string {
	return filepath.Join(s.cfg.Dir, seller.String()+".dump")
}

// have is how much of a dump is there.
func (s *Service) have(seller uuid.UUID) (uint64, error) {
	st, err := os.Stat(s.file(seller))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return uint64(st.Size()), nil //nolint:gosec // never negative
}

// drop deletes the dump for a firm, if there is one.
func (s *Service) drop(seller uuid.UUID) error {
	if err := os.Remove(s.file(seller)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// BeginOldBillingUpload implements the OldBillingService.
func (s *Service) BeginOldBillingUpload(ctx context.Context, req *oldbillingv1.BeginOldBillingUploadRequest) (*oldbillingv1.BeginOldBillingUploadResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(strings.ReplaceAll(strings.TrimSpace(req.GetName()), `\`, "/"))
	switch {
	case name == "." || name == "/" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > longestName || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) || len(req.GetBeginning()) != beginningSize:
		return nil, form.Invalid("choose the file again")
	case req.GetSize() == 0:
		return nil, form.Invalid("%s is empty", name)
	case req.GetSize() > mostBytes:
		return nil, form.Invalid("%s has %d MB, and %d MB is the most: take only the tables that the guide names, and compress it", name, req.GetSize()>>20, mostBytes>>20)
	}
	s.files.Lock()
	defer s.files.Unlock()
	var have uint64
	now := s.now()
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		had, err := q.LockOldBilling(ctx, seller.ID)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if err == nil && had.ReadingSince != nil {
			return errReading
		}
		if err == nil && had.FileName != "" && uint64(had.FileSize) == req.GetSize() && slices.Equal(had.FileBeginning, req.GetBeginning()) { //nolint:gosec // never negative
			have, err = s.have(seller.ID)
			return err // it goes on
		}
		if err := s.drop(seller.ID); err != nil {
			return err
		}
		if err := q.BeginOldBilling(ctx, db.BeginOldBillingParams{SellerID: seller.ID, Name: name, Size: int64(req.GetSize()), Beginning: req.GetBeginning(), By: &by.User, Now: &now}); err != nil { //nolint:gosec // looked at above
			return err
		}
		return by.Record(ctx, q, audit.ActionOldBillingUploaded, "seller", seller.ID, now, map[string]string{"file": name})
	})
	if err != nil {
		return nil, s.fail(ctx, "begin to upload a database", err)
	}
	return &oldbillingv1.BeginOldBillingUploadResponse{Have: have}, nil
}

// UploadOldBillingPart implements the OldBillingService.
func (s *Service) UploadOldBillingPart(ctx context.Context, req *oldbillingv1.UploadOldBillingPartRequest) (*oldbillingv1.UploadOldBillingPartResponse, error) {
	if n := len(req.GetData()); n == 0 || n > maxPart {
		return nil, form.Invalid("send between 1 byte and 1 MiB at a time")
	}
	s.files.Lock()
	defer s.files.Unlock()
	q := s.store.Queries()
	seller, err := asked(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "take a part of a database", err)
	}
	row, err := q.GetOldBilling(ctx, seller.ID)
	switch {
	case store.IsNotFound(err) || err == nil && row.FileName == "":
		return nil, errNoUpload
	case err != nil:
		return nil, s.fail(ctx, "take a part of a database", err)
	case row.ReadingSince != nil:
		return nil, errReading
	}
	size := uint64(row.FileSize) //nolint:gosec // never negative
	have, err := s.have(seller.ID)
	if err != nil {
		return nil, s.fail(ctx, "take a part of a database", err)
	}
	if req.GetOffset() != have {
		return &oldbillingv1.UploadOldBillingPartResponse{Have: have}, nil // the answer says where to go on
	}
	data := req.GetData()
	if uint64(len(data)) > size-min(have, size) {
		return nil, form.Invalid("this is more than the file has: choose it again")
	}
	if err := s.write(seller.ID, data); err != nil {
		return nil, s.fail(ctx, "keep a part of a database", err)
	}
	if have += uint64(len(data)); have == size {
		now := s.now()
		if _, err := q.BeginToReadOldBilling(ctx, db.BeginToReadOldBillingParams{SellerID: seller.ID, Now: &now}); err != nil {
			return nil, s.fail(ctx, "begin to read a database", err)
		}
		s.Wake()
	}
	return &oldbillingv1.UploadOldBillingPartResponse{Have: have}, nil
}

func (s *Service) write(seller uuid.UUID, data []byte) error {
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.file(seller), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// Wake has Run look at once.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run reads dumps that came, and forgets what nobody uses, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		if err := s.Round(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look after databases of other billing programs", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(lookEvery):
		}
	}
}

// Round reads what waits, one after the other, and forgets what is old.
func (s *Service) Round(ctx context.Context) error {
	q, now := s.store.Queries(), s.now()
	old, err := q.OldBillingsToForget(ctx, db.OldBillingsToForgetParams{UnusedSince: now.Add(-keptFor), StoppedSince: now.Add(-stoppedFor)})
	if err != nil {
		return err
	}
	for _, x := range old {
		s.files.Lock()
		err := s.drop(x.SellerID)
		s.files.Unlock()
		if err == nil && x.OnlyFile {
			err = q.SetOldBillingProblem(ctx, db.SetOldBillingProblemParams{SellerID: x.SellerID, Problem: "The upload was never finished, and is gone."})
		} else if err == nil {
			_, err = q.DeleteOldBilling(ctx, x.SellerID)
		}
		if err != nil {
			return err
		}
	}
	waiting, err := q.OldBillingsBeingRead(ctx)
	if err != nil {
		return err
	}
	if err := s.sweep(ctx, q); err != nil {
		return err
	}
	for _, id := range waiting {
		if err := s.read(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// sweep deletes dumps that belong to nothing, such as to a firm that was removed.
func (s *Service) sweep(ctx context.Context, q *db.Queries) error {
	s.files.Lock()
	defer s.files.Unlock()
	files, err := os.ReadDir(s.cfg.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range files {
		id, err := uuid.Parse(strings.TrimSuffix(f.Name(), ".dump"))
		if err != nil {
			continue
		}
		row, err := q.GetOldBilling(ctx, id)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if err != nil || row.FileName == "" {
			if err := s.drop(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// read reads one dump, keeps what is needed, and deletes it, whatever comes of it.
func (s *Service) read(ctx context.Context, seller uuid.UUID) error {
	q := s.store.Queries()
	last, err := s.isLast(ctx, q, seller)
	if err != nil {
		return err
	}
	read, err := s.cfg.Read(ctx, s.file(seller), last)
	if err == nil {
		_, err = unpack(read.Kept)
	}
	if ctx.Err() != nil {
		return ctx.Err() // it is read when the control plane starts again
	}
	s.files.Lock()
	gone := s.drop(seller)
	s.files.Unlock()
	if gone != nil {
		return gone
	}
	if err != nil {
		why := "Something went wrong while this dump was read. The control plane's log says what."
		var u unreadable
		if errors.As(err, &u) {
			why = strings.ToUpper(u.why[:1]) + u.why[1:] + "."
		} else if errors.Is(err, os.ErrNotExist) {
			why = "The dump is not there any more. Upload it again."
		}
		s.log.WarnContext(ctx, "a dump could not be read", "seller", seller, "error", err)
		return q.SetOldBillingProblem(ctx, db.SetOldBillingProblemParams{SellerID: seller, Problem: why})
	}
	now := s.now()
	return s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.LockOldBilling(ctx, seller); err != nil && !store.IsNotFound(err) {
			return err
		}
		if err := q.ForgetOldWords(ctx, seller); err != nil {
			return err
		}
		if last {
			if err := saveBills(ctx, q, seller, read.Bills); err != nil {
				return err
			}
		}
		return q.SaveOldBook(ctx, db.SaveOldBookParams{SellerID: seller, Book: read.Kept, Now: &now})
	})
}

// isLast says that the dump that waits was sent after the other program was stopped: only this one brings the old bills.
func (s *Service) isLast(ctx context.Context, q *db.Queries, seller uuid.UUID) (bool, error) {
	day, err := q.GetOldMove(ctx, seller)
	if store.IsNotFound(err) || err == nil && day.OldMove.StoppedAt == nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	row, err := q.GetOldBilling(ctx, seller)
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil && row.FileAt != nil && !row.FileAt.Before(*day.OldMove.StoppedAt), err
}

// kept is what was read for a firm, with the answers that were given.
func (s *Service) kept(ctx context.Context, q *db.Queries, seller uuid.UUID) (*Kept, Answers, db.OldBilling, error) {
	var a Answers
	row, err := q.GetOldBilling(ctx, seller)
	if store.IsNotFound(err) || err == nil && row.Book == nil {
		return nil, a, row, errNone
	}
	if err != nil {
		return nil, a, row, err
	}
	if err := json.Unmarshal(row.Answers, &a); err != nil {
		return nil, a, row, fmt.Errorf("the answers for a database: %w", err)
	}
	s.last.Lock()
	defer s.last.Unlock()
	if s.last.seller != seller || !s.last.read.Equal(*row.ReadAt) || s.last.kept == nil {
		k, err := unpack(row.Book)
		if err != nil {
			return nil, a, row, err
		}
		s.last.seller, s.last.read, s.last.kept = seller, *row.ReadAt, k
	}
	return s.last.kept, a, row, nil
}

// ForgetOldBilling implements the OldBillingService.
func (s *Service) ForgetOldBilling(ctx context.Context, _ *oldbillingv1.ForgetOldBillingRequest) (*oldbillingv1.ForgetOldBillingResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	s.files.Lock()
	defer s.files.Unlock()
	err = s.tx(ctx, func(q *db.Queries) error {
		seller, err := asked(ctx, q)
		if err != nil {
			return err
		}
		row, err := q.LockOldBilling(ctx, seller.ID)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.ReadingSince != nil {
			return errReading
		}
		if err := s.drop(seller.ID); err != nil {
			return err
		}
		if _, err := q.DeleteOldBilling(ctx, seller.ID); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionOldBillingForgotten, "seller", seller.ID, s.now(), nil)
	})
	if err != nil {
		return nil, s.fail(ctx, "forget a database", err)
	}
	s.last.Lock()
	s.last.kept = nil
	s.last.Unlock()
	return &oldbillingv1.ForgetOldBillingResponse{}, nil
}
