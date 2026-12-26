// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// Whoever may manage a project can open its mailboxes in webmail without their passwords
// (ADR-0039, decision 10). The mailbox gets another one, which works for some hours, and
// from the server itself only. Dovecot reads one such password for each mailbox, so whoever
// opens it as well gets the same, as long as the agent remembers it: only the hash is on
// the disk.
const (
	openedPasswords = passwordFile + "panel"
	openedState     = "/etc/innkeeper/mail/opened.json"
	// maxOpened is how many there may be at once.
	maxOpened = 500
)

// Opened is a mailbox that somebody opened from the panel.
type Opened struct {
	ID      string    `json:"id"`
	Address string    `json:"address"`
	Hash    string    `json:"hash"`
	Until   time.Time `json:"until"`
}

// ErrTooManyOpen says that too many mailboxes are open.
var ErrTooManyOpen = errors.New("too many mailboxes are open from the panel at once")

func (s *Server) opened() ([]Opened, error) {
	b, err := os.ReadFile(s.path(openedState))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Opened
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, nil //nolint:nilerr // nobody loses more than a session
	}
	now := s.now()
	return slices.DeleteFunc(out, func(o Opened) bool { return !now.Before(o.Until) }), nil
}

// openedFile is what Dovecot reads of them: those whose mailboxes there still are.
func (s *Server) openedFile(want Settings) (string, error) {
	list, err := s.opened()
	if err != nil || !want.Webmail {
		return "", err
	}
	there := map[string]bool{}
	for _, d := range want.Domains {
		if d.Closed {
			continue
		}
		for _, b := range d.Boxes {
			there[b.Name+"@"+d.Name] = true
		}
	}
	return openedLines(slices.DeleteFunc(list, func(o Opened) bool { return !there[o.Address] })), nil
}

func openedLines(list []Opened) string {
	var b strings.Builder
	done := map[string]bool{}
	for _, o := range list {
		if done[o.Address] {
			continue
		}
		done[o.Address] = true
		fmt.Fprintf(&b, "%s:%s::::::allow_nets=127.0.0.1\n", o.Address, o.Hash)
	}
	return b.String()
}

// Open gives a mailbox a password that works until some time, from the server itself.
func (s *Server) Open(ctx context.Context, address string, until time.Time) (id, password string, err error) {
	raw := make([]byte, 40)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	id, password = hex.EncodeToString(raw[:8]), base64.RawURLEncoding.EncodeToString(raw[8:])
	err = s.changeOpened(ctx, func(list []Opened) ([]Opened, error) {
		if len(list) >= maxOpened {
			return nil, ErrTooManyOpen
		}
		if known := s.panel[address]; known != "" && slices.ContainsFunc(list, func(o Opened) bool { return o.Address == address && o.Hash == hashOpened(known) }) {
			password = known
		} else {
			// Those who had it open before the agent started again open it once more.
			list = slices.DeleteFunc(list, func(o Opened) bool { return o.Address == address })
		}
		if s.panel == nil {
			s.panel = map[string]string{}
		}
		s.panel[address] = password
		return append(list, Opened{ID: id, Address: address, Hash: hashOpened(password), Until: until}), nil
	})
	return id, password, err
}

// hashOpened is a plain hash, as nobody guesses 256 random bits.
func hashOpened(password string) string {
	sum := sha256.Sum256([]byte(password))
	return "{SHA256}" + base64.StdEncoding.EncodeToString(sum[:])
}

// Close takes such a password back; an empty ID only those whose time is over. Whoever has
// the same mailbox open has to open it again: they know the same password.
func (s *Server) Close(ctx context.Context, id string) error {
	return s.changeOpened(ctx, func(list []Opened) ([]Opened, error) {
		i := slices.IndexFunc(list, func(o Opened) bool { return o.ID == id })
		if i < 0 {
			return list, nil
		}
		address := list[i].Address
		delete(s.panel, address)
		return slices.DeleteFunc(list, func(o Opened) bool { return o.Address == address }), nil
	})
}

func (s *Server) changeOpened(ctx context.Context, change func([]Opened) ([]Opened, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.opened()
	if err != nil {
		return err
	}
	if list, err = change(list); err != nil {
		return err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(s.path(openedState)); errors.Is(err, fs.ErrNotExist) && len(list) == 0 || err == nil && string(old) == string(b) {
		return nil
	}
	if err := sysfile.Write(s.path(openedState), b, 0o600); err != nil {
		return err
	}
	body := openedLines(list)
	if old, err := os.ReadFile(s.path(openedPasswords)); err != nil || string(old) == body {
		return err // there is no webmail, or nothing is new
	}
	made := openedPasswords + ".innkeeper-next"
	if err := sysfile.Write(s.path(made), []byte(body), 0o640); err != nil {
		return err
	}
	if err := s.chown(ctx, "root:dovecot", made); err != nil {
		return err
	}
	if err := s.laterThan(made, openedPasswords); err != nil {
		return err
	}
	return os.Rename(s.path(made), s.path(openedPasswords))
}
