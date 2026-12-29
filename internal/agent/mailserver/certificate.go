// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"bytes"
	"os"

	"github.com/yacineoualid/innkeeper/internal/agent/edgecert"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// certificate gives the mail server the edge's certificate for its name, or one of
// its own making until there is one. trusted says that it is the edge's.
func (s *Server) certificate(todo sysfile.Todo, host string) (trusted bool, err error) {
	p, trusted := edgecert.Find(s.path("/"), host, s.now())
	if !trusted {
		have, ok := edgecert.Read(s.path(certFile), s.path(keyFile), host, s.now())
		if ok {
			// It may be the edge's from before, whose files were lost.
			return !edgecert.Made(have.Cert), nil
		}
		if p, err = edgecert.Make(host, s.now()); err != nil {
			return false, err
		}
	}
	if have, err := os.ReadFile(s.path(certFile)); err == nil && bytes.Equal(have, p.Cert) {
		if key, err := os.ReadFile(s.path(keyFile)); err == nil && bytes.Equal(key, p.Key) {
			return trusted, nil
		}
	}
	if err := todo.Add(reloadBoth); err != nil {
		return trusted, err
	}
	if err := sysfile.Write(s.path(keyFile), p.Key, 0o600); err != nil {
		return trusted, err
	}
	return trusted, sysfile.Write(s.path(certFile), p.Cert, 0o644)
}

// Renewed reports whether the edge has another certificate for the server's name
// than the mail server. Then the next Ensure takes it.
func (s *Server) Renewed(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := edgecert.Find(s.path("/"), host, s.now())
	if !ok {
		return false
	}
	if have, err := os.ReadFile(s.path(certFile)); err == nil && bytes.Equal(have, p.Cert) {
		return false
	}
	s.last = ""
	return true
}
