// SPDX-License-Identifier: AGPL-3.0-only

package programs

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/rest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// rememberFor is how long an answer is kept, and stillGoing how long a call may take. After that,
	// one without an answer has ended, and nobody knows how.
	rememberFor = 24 * time.Hour
	stillGoing  = 5 * time.Minute
	// largestAnswer is how large an answer may be that is kept.
	largestAnswer = 1 << 20
)

var _ rest.Once = (*Service)(nil)

type nobodyElse struct{}

func (nobodyElse) Authenticate(context.Context, *connect.Header) (*auth.Principal, error) {
	return nil, auth.ErrBadKey
}

// Program implements rest.Once.
func (s *Service) Program(ctx context.Context, header http.Header) (*auth.Principal, error) {
	var h connect.Header
	h.SetValues("Authorization", header.Values("Authorization"))
	return s.Beside(nobodyElse{}).Authenticate(ctx, &h)
}

// about binds a sealed answer to its call, so that none can be put in the place of another.
func about(by *auth.Principal, key string) []byte {
	return []byte("program answer " + by.UserID.String() + " " + key)
}

// Begin implements rest.Once.
func (s *Service) Begin(ctx context.Context, by *auth.Principal, key string, request []byte) (rest.State, int, []byte, error) {
	q, now := s.store.Queries(), s.cfg.Now()
	n, err := q.BeginProgramAnswer(ctx, db.BeginProgramAnswerParams{ProgramID: by.UserID, Key: key, Request: request, Now: now, TooOld: now.Add(-rememberFor)})
	if err != nil {
		return 0, 0, nil, err
	}
	if n == 1 {
		return rest.Fresh, 0, nil, nil
	}
	row, err := q.GetProgramAnswer(ctx, db.GetProgramAnswerParams{ProgramID: by.UserID, Key: key})
	switch {
	case err != nil:
		return 0, 0, nil, err // it went away between the two: whoever asks again finds nothing
	case !bytes.Equal(row.Request, request):
		return rest.Another, 0, nil, nil
	case row.Status.Valid:
		body, err := s.cfg.Keyring.Open(row.Answer, about(by, key))
		return rest.Done, int(row.Status.Int32), body, err
	case now.Sub(row.At) < stillGoing:
		return rest.Going, 0, nil, nil
	}
	return rest.Unknown, 0, nil, nil
}

// End implements rest.Once.
func (s *Service) End(ctx context.Context, by *auth.Principal, key string, status int, body []byte) error {
	q := s.store.Queries()
	if status == 0 {
		return q.ForgetProgramAnswer(ctx, db.ForgetProgramAnswerParams{ProgramID: by.UserID, Key: key})
	}
	if len(body) > largestAnswer {
		return nil // nobody knows then, and looks
	}
	sealed, err := s.cfg.Keyring.Seal(body, about(by, key))
	if err != nil {
		return err
	}
	return q.EndProgramAnswer(ctx, db.EndProgramAnswerParams{ProgramID: by.UserID, Key: key, Status: int32(status), Answer: sealed}) //nolint:gosec // a status of HTTP
}
