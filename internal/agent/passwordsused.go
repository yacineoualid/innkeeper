// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// passwordDaysFile is where the agent keeps the days on which passwords were used.
const passwordDaysFile = "mail-passwords-used.json"

// usedPasswords knows on which day each password of a mailbox was last used, as far as
// the agent has seen it (ADR-0061, decision 4). It keeps no more than the day: whoever
// looks after mailboxes wants to know which passwords are still needed, and not when
// somebody reads their mail.
type usedPasswords struct {
	file string
	now  func() time.Time
	log  *slog.Logger
	// passwords returns the ID of the mailbox of an address, and the hashes of its
	// passwords.
	passwords func(address string) (box string, hashes []string)

	mu    sync.Mutex
	state passwordDays
	dirty bool
}

// passwordDays is what the file has.
type passwordDays struct {
	// Since is the first day on which the agent looked.
	Since string `json:"since"`
	// Days are the last ones, by the mailbox and the password's key.
	Days map[string]string `json:"days"`
}

func newUsedPasswords(file string) *usedPasswords {
	u := &usedPasswords{file: file, now: time.Now, log: slog.Default(), state: passwordDays{Days: map[string]string{}}}
	b, err := os.ReadFile(file) //nolint:gosec // the agent's own file
	if err == nil {
		err = json.Unmarshal(b, &u.state)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		u.log.Error("read when passwords of mailboxes were used; it is counted anew", "error", err)
	}
	if u.state.Days == nil {
		u.state.Days = map[string]string{}
	}
	return u
}

func (u *usedPasswords) today() string { return u.now().UTC().Format(time.DateOnly) }

// read reads one message of the mail server's.
func (u *usedPasswords) read(line string) {
	// Dovecot says who said it before all that anybody else can write.
	text, ok := strings.CutPrefix(line, "stats: ")
	if !ok || !strings.Contains(text, mailserver.PasswordUsed) {
		return
	}
	var e struct {
		Event  string `json:"event"`
		Fields struct {
			User string `json:"user"`
			Name string `json:"passdb_name"`
		} `json:"fields"`
	}
	if json.Unmarshal([]byte(text), &e) != nil || e.Event != mailserver.PasswordUsed {
		return
	}
	n, err := strconv.Atoi(strings.TrimPrefix(e.Fields.Name, mailserver.PasswordsName))
	if err != nil || n < 1 {
		return // one that the panel made
	}
	box, hashes := u.passwords(strings.ToLower(e.Fields.User))
	if n > len(hashes) {
		return // it was taken back meanwhile
	}
	key, day := box+" "+post.PasswordKey(hashes[n-1]), u.today()
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Days[key] < day {
		u.state.Days[key], u.dirty = day, true
	}
}

// of returns when the passwords of a mailbox were last used, without those that were
// not, and since when the agent looks.
func (u *usedPasswords) of(box string, hashes []string) (out []*agentv1.PasswordUse, since string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Since == "" {
		u.state.Since, u.dirty = u.today(), true
	}
	for _, h := range hashes {
		if day := u.state.Days[box+" "+post.PasswordKey(h)]; day != "" {
			out = append(out, &agentv1.PasswordUse{Password: post.PasswordKey(h), Day: day})
		}
	}
	return out, u.state.Since
}

// save writes down what is new, without the passwords that are gone. has are the
// hashes of each mailbox.
func (u *usedPasswords) save(has map[string][]string) {
	keys := map[string]bool{}
	for box, hashes := range has {
		for _, h := range hashes {
			keys[box+" "+post.PasswordKey(h)] = true
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for k := range u.state.Days {
		if !keys[k] {
			delete(u.state.Days, k)
			u.dirty = true
		}
	}
	if !u.dirty {
		return
	}
	b, err := json.Marshal(u.state)
	if err == nil {
		err = sysfile.Write(u.file, b, 0o600)
	}
	if err != nil {
		u.log.Error("write down when passwords of mailboxes were used", "error", err)
		return
	}
	u.dirty = false
}
