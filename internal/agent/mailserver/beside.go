// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
)

// Beside a mailbox's messages are its rules, and in a backup what webmail knows of it
// (ADR-0039, decision 6).
const (
	ownRules   = "own-rules"
	rulesName  = "webmail.sieve"
	rulesUsed  = "own-rules.active"
	SettingsIn = "webmail.sqlite"
	// RulesIn is where a mailbox's folder has the rules that webmail writes.
	RulesIn = ownRules + "/" + rulesName
	// maxRules is more than Dovecot takes.
	maxRules = 1 << 20
)

// PutBeside keeps something in the mailbox's folder, in place of what was there of that
// name.
func (r *Return) PutBeside(name string, write func(io.Writer) error) error {
	if err := r.folder(path.Join(r.box.ID, path.Dir(name))); err != nil {
		return err
	}
	to := path.Join(r.box.ID, name)
	made := to + ".innkeeper-new"
	if err := r.root.RemoveAll(made); err != nil {
		return err
	}
	f, err := r.root.OpenFile(made, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(write(f), f.Close()); err != nil {
		return errors.Join(err, r.root.Remove(made))
	}
	return errors.Join(r.own(made), r.root.Rename(made, to))
}

// RemoveBeside takes such a thing away.
func (r *Return) RemoveBeside(name string) error {
	err := r.root.Remove(path.Join(r.box.ID, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// PutRules gives the mailbox the rules of a backup, unless it has some.
func (r *Return) PutRules(from io.Reader) error {
	used := path.Join(r.box.ID, rulesUsed)
	if _, err := r.root.Lstat(used); err == nil {
		return nil
	}
	if err := r.PutBeside(RulesIn, func(w io.Writer) error {
		_, err := io.Copy(w, io.LimitReader(from, maxRules))
		return err
	}); err != nil {
		return err
	}
	return errors.Join(r.root.Symlink(RulesIn, used), r.own(used))
}
