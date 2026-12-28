// SPDX-License-Identifier: AGPL-3.0-only

package rest

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/auth"
)

// onceHeader has a call done once that comes twice (draft-ietf-httpapi-idempotency-key-header).
const onceHeader = "Idempotency-Key"

// longestOnce is how long a key for once may be.
const longestOnce = 255

// State is how it is with a call that may have come before.
type State int

// The states.
const (
	// Fresh is a call that comes for the first time.
	Fresh State = iota
	// Going is one that is still going on.
	Going
	// Unknown is one of which nobody knows how it ended, such as after a crash.
	Unknown
	// Done is one that has its answer.
	Done
	// Another is the same key with another request.
	Another
)

// Once remembers for a day what programs asked for, with a key of their choice.
type Once interface {
	// Program returns the program that a request's key is of; auth.ErrBadKey for none.
	Program(ctx context.Context, header http.Header) (*auth.Principal, error)
	// Begin says how it is with a call. What is Fresh has begun with that.
	Begin(ctx context.Context, by *auth.Principal, key string, request []byte) (State, int, []byte, error)
	// End keeps a call's answer. Without a status, it is as if it had never come.
	End(ctx context.Context, by *auth.Principal, key string, status int, body []byte) error
}

// once does what was asked for, unless it did so before.
func (s *server) once(w http.ResponseWriter, r *http.Request, c call, keys []string, request []byte) {
	key := keys[0]
	if len(keys) != 1 || key == "" || len(key) > longestOnce || strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' }) {
		fail(w, http.StatusBadRequest, "invalid_argument", onceHeader+" has to be one text of at most 255 letters")
		return
	}
	if s.cfg.Once == nil {
		fail(w, http.StatusBadRequest, "invalid_argument", onceHeader+" does not work here")
		return
	}
	by, err := s.cfg.Once.Program(r.Context(), r.Header)
	if err != nil || by == nil {
		// The call itself says best what is wrong with the key.
		s.ask(r.Context(), r, c, request).to(w)
		return
	}
	sum := sha256.Sum256(append([]byte(c.desc.FullName()+"\n"), request...))
	state, status, body, err := s.cfg.Once.Begin(r.Context(), by, key, sum[:])
	if err != nil {
		s.cfg.Log.ErrorContext(r.Context(), "could not look whether a call came before", "error", err)
		fail(w, http.StatusServiceUnavailable, "unavailable", "it could not be looked up whether this came before; try again")
		return
	}
	switch state {
	case Done:
		w.Header().Set("Idempotency-Replayed", "true")
		write(w, status, body)
		return
	case Another:
		fail(w, http.StatusUnprocessableEntity, "invalid_argument", "this "+onceHeader+" came with another request before: take a new one for each")
		return
	case Going:
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusConflict, "aborted", "the first call with this "+onceHeader+" is still going on")
		return
	case Unknown:
		fail(w, http.StatusConflict, "aborted", "nobody knows how the first call with this "+onceHeader+" ended: look whether it was done, and then take a new one")
		return
	case Fresh:
	}
	// It goes to its end also if nobody waits for the answer any more: whoever asks again gets it.
	ctx := context.WithoutCancel(r.Context())
	a := s.ask(ctx, r, c, request)
	switch a.status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		// It never began, and may be asked for again.
		err = s.cfg.Once.End(ctx, by, key, 0, nil)
	case http.StatusInternalServerError, http.StatusGatewayTimeout:
		// Nobody knows what of it was done.
	default:
		err = s.cfg.Once.End(ctx, by, key, a.status, a.body)
	}
	if err != nil {
		// It was done. Whoever asks again hears that nobody knows, and looks.
		s.cfg.Log.ErrorContext(ctx, "could not keep the answer of a call", "error", err)
	}
	a.to(w)
}
