// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"sync"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// An old server leads visitors on to this one (ADR-0064). Whether it does, one can tell by
// asking it for a page that only this edge can answer: a number that nobody else has, for a
// question that is another one each time.

// hereSecret is made when the edge starts, and never leaves it.
var hereSecret = sync.OnceValue(func() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return b
})

// here is the answer for a site and a question.
func here(host, question string) string {
	m := hmac.New(sha256.New, hereSecret())
	_, _ = m.Write([]byte(normalise(host) + "\n" + question))
	return hex.EncodeToString(m.Sum(nil))
}

// maxQuestion is more than the longest question.
const maxQuestion = 64

func serveHere(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("X-Content-Type-Options", "nosniff")
	q := r.URL.Query().Get(edgeapi.HereQuestion)
	if len(q) == 0 || len(q) > maxQuestion || r.Method != http.MethodGet {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_, _ = io.WriteString(w, here(r.Host, q))
}
