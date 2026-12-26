// SPDX-License-Identifier: AGPL-3.0-only

package webmail

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// TicketLifetime is for how long a ticket from the panel works, once.
const TicketLifetime = time.Minute

// grant is what a ticket's file holds. Its name is the SHA-256 of the ticket, so that the
// files do not hold the tickets themselves.
type grant struct {
	User     string `json:"user"`
	Password string `json:"password"`
	Expires  int64  `json:"expires"`
}

// Ticket writes a ticket with which a project's webmail signs somebody in: 256 random
// bits.
func (i *Installer) Ticket(acct string, uid uint32, user, password string, now time.Time) (ticket string, expires time.Time, err error) {
	if err := account.CheckName(acct); err != nil {
		return "", expires, err
	}
	owner, err := post.WebmailUserID(uid)
	if err != nil {
		return "", expires, err
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	ticket = base64.RawURLEncoding.EncodeToString(raw)
	expires = now.Add(TicketLifetime).Truncate(time.Second)
	// Webmail needs the password; the file is its user's only, and goes within a minute.
	body, err := json.Marshal(grant{User: user, Password: password, Expires: expires.Unix()}) //nolint:gosec // see above
	if err != nil {
		return "", expires, err
	}
	sum := sha256.Sum256([]byte(ticket))
	// The folder is webmail's own, which could put a link there: it has nothing to gain
	// from its own ticket, and OpenRoot follows none out of it.
	root, err := os.OpenRoot(i.Path(RunDir + "/" + acct))
	if err != nil {
		return "", expires, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(hex.EncodeToString(sum[:]), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", expires, err
	}
	_, err = f.Write(body)
	if err == nil && os.Geteuid() == 0 {
		err = f.Chown(int(owner), int(owner))
	}
	return ticket, expires, errors.Join(err, f.Close())
}

// Sweep removes the tickets that nobody took in time.
func (i *Installer) Sweep(now time.Time) {
	projects, _ := os.ReadDir(i.Path(RunDir)) // there may be none
	for _, p := range projects {
		root, err := os.OpenRoot(i.Path(RunDir + "/" + p.Name()))
		if err != nil {
			continue
		}
		list, _ := fs.ReadDir(root.FS(), ".")
		for _, e := range list {
			if fi, err := e.Info(); err != nil || now.Sub(fi.ModTime()) > TicketLifetime {
				_ = root.RemoveAll(e.Name())
			}
		}
		_ = root.Close()
	}
}
